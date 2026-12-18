package app

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oviron/flint/internal/ingest"
	"github.com/oviron/flint/internal/say"
	"github.com/oviron/flint/internal/store"
)

// Subscription is a subscription as a front end shows it. The address is a
// secret, so only its host is shown.
type Subscription struct {
	Name    string `json:"name"`
	Host    string `json:"host"`
	Updated int64  `json:"updated"` // unix seconds, 0 when never
	Used    int64  `json:"used"`
	Total   int64  `json:"total"`
	Expire  int64  `json:"expire"`
	Problem string `json:"problem"`
	Agent   string `json:"agent"`
	Every   int    `json:"every"`
	Skip    string `json:"skip"`
}

func subscriptions(state store.State) []Subscription {
	out := []Subscription{}
	for _, sub := range state.Subscriptions {
		view := Subscription{Name: sub.Name, Used: sub.Used, Total: sub.Total, Expire: sub.Expire, Problem: sub.Problem,
			Agent: sub.Agent, Every: sub.Every, Skip: sub.Skip}
		if u, err := url.Parse(sub.URL); err == nil {
			view.Host = u.Host
		}
		if !sub.Updated.IsZero() {
			view.Updated = sub.Updated.Unix()
		}
		out = append(out, view)
	}
	return out
}

// The client a provider sees. Providers pick the format by this name; one
// they do not know gets the plain list of links, which is what is read here.
const (
	subscriptionAgent = "Flint/0.1"
	happAgent         = "Happ/3.6.0"
	happHWIDHeader    = "x-hwid"
)

// defaultHours is how often a subscription is read when the provider did not say.
const defaultHours = 12

// fetched is what a subscription address answered.
type fetched struct {
	body                string
	title               string
	hours               int
	used, total, expire int64
}

// fetchSubscription reads a subscription. When no custom client name is set, it
// tries the honest Flint agent and the Happ client identity concurrently,
// keeping the response with more valid servers (and the honest one on a tie).
func fetchSubscription(st *store.Store, address, agent string) (fetched, error) {
	if agent != "" {
		return fetchOne(address, agent, "")
	}
	hwid, hwidErr := st.EnsureHWID()
	var (
		honestRes, happRes fetched
		honestErr, happErr error
		wg                 sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		honestRes, honestErr = fetchOne(address, subscriptionAgent, "")
	}()
	if hwidErr == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			happRes, happErr = fetchOne(address, happAgent, hwid)
		}()
	} else {
		happErr = hwidErr
	}
	wg.Wait()

	if happErr == nil {
		happServers, _, _ := ingest.ParseAll(happRes.body)
		if honestErr != nil {
			if len(happServers) > 0 {
				return happRes, nil
			}
			return fetched{}, honestErr
		}
		honestServers, _, _ := ingest.ParseAll(honestRes.body)
		if len(happServers) > len(honestServers) {
			return happRes, nil
		}
	}
	if honestErr == nil {
		return honestRes, nil
	}
	return fetched{}, honestErr
}

func fetchOne(address, agent, hwid string) (fetched, error) {
	if agent == "" {
		agent = subscriptionAgent
	}
	var out fetched
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		return out, say.New("the address does not read as one")
	}
	req.Header.Set("User-Agent", agent)
	if hwid != "" {
		req.Header.Set(happHWIDHeader, hwid)
	}
	client := http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		// The error of the client quotes the address, and the address is a secret.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return out, say.Errorf("the provider did not answer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out, say.Errorf("the provider answered %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return out, say.Errorf("the answer broke off: %w", err)
	}
	out.body = string(raw)
	out.title = subscriptionTitle(resp.Header)
	out.hours, _ = strconv.Atoi(strings.TrimSpace(resp.Header.Get("Profile-Update-Interval")))
	// upload=1; download=2; total=3; expire=4
	for _, part := range strings.Split(resp.Header.Get("Subscription-Userinfo"), ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if !ok || err != nil {
			continue
		}
		switch key {
		case "upload", "download":
			out.used += n
		case "total":
			out.total = n
		case "expire":
			// A date past what calendars write is not one.
			if n > 0 && n <= 253402300799 {
				out.expire = n
			}
		}
	}
	return out, nil
}

// subscriptionTitle reads the display name a provider sends in Profile-Title
// (plain or `base64:`) or Content-Disposition's filename.
func subscriptionTitle(h http.Header) string {
	if raw := strings.TrimSpace(h.Get("Profile-Title")); raw != "" {
		if len(raw) >= len("base64:") && strings.EqualFold(raw[:len("base64:")], "base64:") {
			encoded := strings.TrimRight(strings.TrimSpace(raw[len("base64:"):]), "=")
			for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
				if decoded, err := enc.DecodeString(encoded); err == nil {
					if name := cleanTitle(string(decoded)); name != "" {
						return name
					}
					break
				}
			}
		} else if name := cleanTitle(raw); name != "" {
			return name
		}
	}
	if disp := strings.TrimSpace(h.Get("Content-Disposition")); disp != "" {
		if _, params, err := mime.ParseMediaType(disp); err == nil {
			if file := strings.TrimSpace(params["filename"]); file != "" {
				file = filepath.Base(file)
				ext := strings.ToLower(filepath.Ext(file))
				switch ext {
				case ".yaml", ".yml", ".txt", ".json", ".conf":
					file = strings.TrimSuffix(file, filepath.Ext(file))
				}
				if name := cleanTitle(file); name != "" {
					return name
				}
			}
		}
	}
	return ""
}

func cleanTitle(s string) string {
	if !utf8.ValidString(s) {
		return ""
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return ""
		}
	}
	if runes := []rune(s); len(runes) > 100 {
		s = strings.TrimSpace(string(runes[:100]))
	}
	return s
}

// AddSubscription names an address as the source of a new group and reads it.
// A subscription that gave no server is not kept.
func AddSubscription(st *store.Store, name, address string) (ImportResult, error) {
	name = strings.TrimSpace(name)
	resolved, err := ingest.ResolveSubscriptionURL(address)
	if err != nil {
		return ImportResult{}, err
	}
	u, err := url.Parse(resolved)
	if err != nil {
		return ImportResult{}, say.New("a subscription address starts with https://")
	}
	taken := func(state store.State, candidate string) error {
		for _, sub := range state.Subscriptions {
			if sub.Name == candidate {
				return say.Errorf("there is a subscription named %q already", candidate)
			}
		}
		for _, e := range state.Servers {
			if e.Group == candidate {
				return say.Errorf("the group %q has servers that were added by hand; choose another name", candidate)
			}
		}
		return nil
	}
	if name != "" {
		state, err := st.Load()
		if err != nil {
			return ImportResult{}, err
		}
		if err := taken(state, name); err != nil {
			return ImportResult{}, err
		}
	}
	// The provider is asked with nothing held: it may take a while.
	got, err := fetchSubscription(st, resolved, "")
	if err != nil {
		return ImportResult{Imported: []Server{}, Failed: []Failure{}}, err
	}
	if name == "" {
		name = got.title
	}
	if name == "" {
		name = u.Hostname()
	}
	var result ImportResult
	err = st.Update(func(state *store.State) error {
		if err := taken(*state, name); err != nil {
			return err
		}
		state.Subscriptions = append(state.Subscriptions, store.Subscription{Name: name, URL: resolved})
		result, err = update(state, len(state.Subscriptions)-1, got)
		return err
	})
	return result, err
}

// errMoved: the subscription was changed while it was being read; what was
// read is of the old one and is let go.
var errMoved = errors.New("the subscription changed meanwhile")

// UpdateSubscription reads a subscription again. When that fails the servers
// it had stay, and the reason is kept for the list to show.
func UpdateSubscription(st *store.Store, name string) (ImportResult, error) {
	state, err := st.Load()
	if err != nil {
		return ImportResult{}, err
	}
	i := subscriptionIndex(state, name)
	if i < 0 {
		return ImportResult{}, say.Errorf("no subscription %q", name)
	}
	asked := state.Subscriptions[i]
	// The provider is asked with nothing held, and what it gave goes into
	// the state as it is then: a change saved meanwhile stays.
	got, fetchErr := fetchSubscription(st, asked.URL, asked.Agent)
	var result ImportResult
	var readErr error
	err = st.Update(func(state *store.State) error {
		i := subscriptionIndex(*state, name)
		if i < 0 {
			return say.Errorf("no subscription %q", name)
		}
		if sub := state.Subscriptions[i]; sub.URL != asked.URL || sub.Agent != asked.Agent || sub.Skip != asked.Skip {
			return errMoved
		}
		if readErr = fetchErr; readErr == nil {
			result, readErr = update(state, i, got)
		}
		if readErr != nil {
			state.Subscriptions[i].Problem = say.Text(readErr)
		}
		return nil
	})
	if errors.Is(err, errMoved) {
		return ImportResult{Imported: []Server{}, Failed: []Failure{}}, nil
	}
	if err != nil {
		return result, err
	}
	return result, readErr
}

func subscriptionIndex(state store.State, name string) int {
	for i := range state.Subscriptions {
		if state.Subscriptions[i].Name == name {
			return i
		}
	}
	return -1
}

// UpdateDue reads again every subscription whose time has come, and says how
// many it read. One that fails does not stop the others.
func UpdateDue(st *store.Store) (int, error) {
	state, err := st.Load()
	if err != nil {
		return 0, err
	}
	done := 0
	for _, sub := range state.Subscriptions {
		hours := sub.Every
		if hours <= 0 {
			hours = sub.Hours
		}
		if hours <= 0 {
			hours = defaultHours
		}
		if time.Since(sub.Updated) < time.Duration(hours)*time.Hour {
			continue
		}
		_, _ = UpdateSubscription(st, sub.Name)
		done++
	}
	return done, nil
}

// EditSubscription changes how a subscription is read: the address, when a
// new one is given; the client name told to the provider; how often, in
// hours, zero leaving it to the provider; and the words that leave servers
// out. Then it reads the subscription again.
func EditSubscription(st *store.Store, name, address, agent string, every int, skip string) (ImportResult, error) {
	address, agent = strings.TrimSpace(address), strings.TrimSpace(agent)
	if address != "" {
		resolved, err := ingest.ResolveSubscriptionURL(address)
		if err != nil {
			return ImportResult{}, err
		}
		address = resolved
	}
	if every < 0 || every > 24*30 {
		return ImportResult{}, say.New("the interval is a number of hours, up to a month")
	}
	if strings.ContainsAny(agent, "\r\n") || len(agent) > 200 {
		return ImportResult{}, say.New("the client name is one short line")
	}
	err := st.Update(func(state *store.State) error {
		i := subscriptionIndex(*state, name)
		if i < 0 {
			return say.Errorf("no subscription %q", name)
		}
		sub := &state.Subscriptions[i]
		if address != "" {
			sub.URL = address
		}
		sub.Agent, sub.Every, sub.Skip = agent, every, strings.TrimSpace(skip)
		return nil
	})
	if err != nil {
		return ImportResult{}, err
	}
	return UpdateSubscription(st, name)
}

// RemoveSubscription deletes a subscription and its servers.
func RemoveSubscription(st *store.Store, name string) error {
	release, err := st.Hold()
	if err != nil {
		return err
	}
	defer release()
	state, err := st.Load()
	if err != nil {
		return err
	}
	for _, e := range state.Servers {
		if e.Group == name && e.ID == state.Selected {
			if running() {
				return say.New("the tunnel runs through a server of this subscription: turn it off or pick another first")
			}
			break
		}
	}
	return st.Update(func(state *store.State) error {
		found := false
		subs := state.Subscriptions[:0]
		for _, sub := range state.Subscriptions {
			if sub.Name == name {
				found = true
				continue
			}
			subs = append(subs, sub)
		}
		if !found {
			return say.Errorf("no subscription %q", name)
		}
		kept := state.Servers[:0]
		for _, e := range state.Servers {
			if e.Group != name {
				kept = append(kept, e)
				continue
			}
			if e.ID == state.Selected {
				state.Selected = ""
			}
		}
		state.Subscriptions, state.Servers = subs, kept
		return nil
	})
}

// update puts what the subscription at index i gave into the state: its servers
// replace the ones the group had, and a server that keeps its name keeps its ID.
func update(state *store.State, i int, got fetched) (ImportResult, error) {
	result := ImportResult{Imported: []Server{}, Failed: []Failure{}}
	sub := &state.Subscriptions[i]
	parsed, refused, n := ingest.ParseAll(got.body)
	for _, r := range refused {
		result.Failed = append(result.Failed, Failure{Entry: r.Entry, Reason: r.Reason})
	}
	var servers []ingest.Server
	names := map[string]int{}
	var skip []string
	for _, word := range strings.Split(sub.Skip, ",") {
		if word = strings.ToLower(strings.TrimSpace(word)); word != "" {
			skip = append(skip, word)
		}
	}
	skipped := 0
next:
	for _, server := range parsed {
		for _, word := range skip {
			if strings.Contains(strings.ToLower(server.Name), word) {
				skipped++
				continue next
			}
		}
		// Two servers of one name would be one row; the later ones get a number.
		names[server.Name]++
		if count := names[server.Name]; count > 1 {
			server.Name = fmt.Sprintf("%s (%d)", server.Name, count)
		}
		servers = append(servers, server)
	}
	if len(servers) == 0 {
		if n == 0 {
			return result, say.New("the provider gave an empty list")
		}
		if len(result.Failed) == 0 {
			return result, say.Errorf("all %d servers were left out by the words to skip", skipped)
		}
		return result, say.Errorf("none of the %d entries could be read; the first: %s", n, result.Failed[0].Reason)
	}

	fresh := map[string]bool{}
	for _, server := range servers {
		e := state.Put(sub.Name, server)
		fresh[e.ID] = true
		w := ingest.CipherWarning(e.Proxy)
		result.Imported = append(result.Imported, Server{ID: e.ID, Name: e.Name, Group: e.Group, Protocol: protocol(e.Proxy), Warning: w})
		if w != "" {
			result.Warnings = append(result.Warnings, Warning{Name: e.Name, Reason: w})
		}
	}
	kept := state.Servers[:0]
	for _, e := range state.Servers {
		if e.Group == sub.Name && !fresh[e.ID] {
			// A server the provider took away. A tunnel that runs through it
			// goes on until it is turned off; the choice is just gone.
			if e.ID == state.Selected {
				state.Selected = ""
			}
			continue
		}
		kept = append(kept, e)
	}
	state.Servers = kept
	sub.Updated, sub.Problem = time.Now(), ""
	sub.Hours, sub.Used, sub.Total, sub.Expire = got.hours, got.used, got.total, got.expire
	return result, nil
}
