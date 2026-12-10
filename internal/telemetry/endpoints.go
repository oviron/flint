package telemetry

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"time"

	builtin "github.com/oviron/flint/telemetry"
)

// Endpoints is where reports and statistics go, if anywhere: Flint's own
// Bugsink (the Sentry protocol) and Aptabase. An empty part is off. The DSN
// and the Aptabase key are public by design: they only let a client submit
// events.
type Endpoints struct {
	DSN      string
	StatsURL string
	StatsKey string
}

func (e Endpoints) crashesOn() bool { return e.DSN != "" }
func (e Endpoints) statsOn() bool   { return e.StatsURL != "" && e.StatsKey != "" }

// envelopeURL is https://host/api/<project>/envelope/, the endpoint behind
// the DSN, and sentryKey its public key.
func (e Endpoints) envelopeURL() string {
	u, err := url.Parse(e.DSN)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host + "/api" + strings.TrimRight(u.Path, "/") + "/envelope/"
}

func (e Endpoints) sentryKey() string {
	u, err := url.Parse(e.DSN)
	if err != nil || u.User == nil {
		return ""
	}
	return u.User.Username()
}

func (e Endpoints) eventsURL() string { return strings.TrimRight(e.StatsURL, "/") + "/api/v0/events" }

const (
	day = 24 * time.Hour
	// remoteMaxAge: a fetched file is trusted this long; past it the app
	// falls back to what it was built with.
	remoteMaxAge = 30 * day
	// builtInMaxAge: the built-in endpoints are used this long after the
	// build; an older copy, whose collectors may have moved, sends nothing.
	builtInMaxAge = 180 * day
	// fetchEvery is how often the app looks for a newer file.
	fetchEvery = day
)

// RemoteURL is endpoints.json on the main branch.
const RemoteURL = "https://api.github.com/repos/oviron/flint/contents/telemetry/endpoints.json?ref=main"

// remote is endpoints.json as last fetched: it can move the endpoints, or
// turn everything off (enabled: false), without a release.
type remote struct {
	Enabled   bool
	Endpoints Endpoints
	FetchedAt time.Time
}

// resolve chooses: a fresh remote file wins, its off switch included; then
// the built-in endpoints while the build is young enough; then nothing.
func resolve(r *remote, builtIn Endpoints, built, now time.Time) Endpoints {
	switch {
	case r != nil && now.Sub(r.FetchedAt) <= remoteMaxAge:
		if r.Enabled {
			return r.Endpoints
		}
		return Endpoints{}
	case !built.IsZero() && now.Sub(built) <= builtInMaxAge:
		return builtIn
	}
	return Endpoints{}
}

var appKey = regexp.MustCompile(`^[A-Za-z0-9-]{1,100}$`)

// parseEndpoints reads endpoints.json, checked as Android checks it; ok is
// false when it is not one. A part that does not check is off.
func parseEndpoints(data []byte) (enabled bool, e Endpoints, ok bool) {
	var file struct {
		Version int   `json:"version"`
		Enabled *bool `json:"enabled"`
		Crashes *struct {
			DSN string `json:"dsn"`
		} `json:"crashes"`
		Stats *struct {
			URL    string `json:"url"`
			AppKey string `json:"appKey"`
		} `json:"stats"`
	}
	if json.Unmarshal(data, &file) != nil || file.Version != 1 {
		return false, Endpoints{}, false
	}
	if file.Crashes != nil && isDSN(file.Crashes.DSN) {
		e.DSN = file.Crashes.DSN
	}
	if file.Stats != nil && isHTTPS(file.Stats.URL, 200) && appKey.MatchString(file.Stats.AppKey) {
		e.StatsURL, e.StatsKey = file.Stats.URL, file.Stats.AppKey
	}
	return file.Enabled != nil && *file.Enabled, e, true
}

func isHTTPS(address string, max int) bool {
	u, err := url.Parse(address)
	return err == nil && len(address) <= max && u.Scheme == "https" && u.Host != ""
}

func isDSN(dsn string) bool {
	u, err := url.Parse(dsn)
	return err == nil && isHTTPS(dsn, 300) && u.User != nil && u.User.Username() != "" && strings.Trim(u.Path, "/") != ""
}

// builtInEndpoints are those the app was built with.
func builtInEndpoints() Endpoints {
	enabled, e, ok := parseEndpoints(builtin.Endpoints)
	if !ok || !enabled {
		return Endpoints{}
	}
	return e
}

// buildTime is when the commit the app was built from was made; zero when
// the build does not say, and then the built-in endpoints do not count.
func buildTime() time.Time {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return time.Time{}
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.time" {
			t, err := time.Parse(time.RFC3339, s.Value)
			if err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

// storedRemote is the file a fetch is kept in.
type storedRemote struct {
	FetchedAt int64           `json:"fetchedAt"`
	Config    json.RawMessage `json:"config"`
}

func readRemote(dir string) *remote {
	data, err := os.ReadFile(filepath.Join(dir, endpointsFile))
	if err != nil {
		return nil
	}
	var s storedRemote
	if json.Unmarshal(data, &s) != nil {
		return nil
	}
	enabled, e, ok := parseEndpoints(s.Config)
	if !ok {
		return nil
	}
	return &remote{Enabled: enabled, Endpoints: e, FetchedAt: time.Unix(s.FetchedAt, 0)}
}

// storeRemote keeps a fetched file that reads as one, with when it came.
func storeRemote(dir string, body []byte, now time.Time) bool {
	if _, _, ok := parseEndpoints(body); !ok {
		return false
	}
	data, err := json.Marshal(storedRemote{FetchedAt: now.Unix(), Config: body})
	return err == nil && writeFile(filepath.Join(dir, endpointsFile), data) == nil
}
