package telemetry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oviron/flint/internal/say"
)

// Source is a file another process's Go runtime writes its fatal errors to,
// which the app reads.
type Source struct {
	// Process is "core" or "helper".
	Process string
	Path    string
}

// Reporter keeps the consent, the crashes kept on this computer and what
// waits to be sent, and sends it. Only the app runs one.
type Reporter struct {
	// Dir is where it keeps its files: <data>/telemetry.
	Dir string
	// Lang is the language of the errors and the locale of statistics.
	Lang string
	// Version is the version of the app; Channel is build.Channel: only
	// "release" and "dev" send anything, and with any other nothing at all
	// is done.
	Version string
	Channel string
	// Sources are the crash files of the core and the helper.
	Sources []Source
	// Changed is told when the state changes.
	Changed func()

	// Replaced in tests.
	now       func() time.Time
	client    *http.Client
	remoteURL string
	builtIn   *Endpoints
	built     time.Time
	ipsDir    string

	rel  release
	wake chan struct{}

	mu             sync.Mutex
	consent        Consent
	consentStamp   fileStamp
	pendingList    []Record
	outboxCount    int
	statsCount     int
	sessionID      string
	sessionTouched time.Time
	// stopSending ends the requests of the send under way, when consent is
	// taken back.
	stopSending context.CancelFunc
	// sendingPending keeps sends of the crashes kept here one at a time;
	// stopPending ends the one under way when they are deleted.
	sendingPending sync.Mutex
	stopPending    context.CancelFunc
	// collecting keeps reads of the crash files one at a time; marksMu
	// the changes of the marks.
	collecting sync.Mutex
	marksMu    sync.Mutex
}

type fileStamp struct {
	mod  time.Time
	size int64
	ok   bool
}

func stampOf(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{mod: info.ModTime(), size: info.Size(), ok: true}
}

// Enabled reports whether a copy of this channel sends anything.
func Enabled(channel string) bool { return channel == "release" || channel == "dev" }

func (r *Reporter) enabled() bool { return r != nil && Enabled(r.Channel) }

// maxOutbox is how many crash reports wait for the network.
const maxOutbox = 50

// gather is how long the reporter waits after something new, so that what
// comes together leaves together.
const gather = 10 * time.Second

// Start reads what is kept, the crashes left since the last start among
// them, and sends what waits while there is consent.
func (r *Reporter) Start() {
	if !r.prepare() {
		return
	}
	r.Collect()
	go r.watch()
	go r.loop()
}

// prepare reads what is kept; false when this copy sends nothing.
func (r *Reporter) prepare() bool {
	if r.now == nil {
		r.now = time.Now
	}
	if r.client == nil {
		r.client = directClient()
	}
	if r.remoteURL == "" {
		r.remoteURL = RemoteURL
	}
	if r.builtIn == nil {
		e := builtInEndpoints()
		r.builtIn = &e
	}
	if r.built.IsZero() {
		r.built = buildTime()
	}
	r.rel = release{Version: r.Version, Channel: r.Channel, OS: osName(), OSVersion: osVersion(), Arch: runtime.GOARCH}
	r.wake = make(chan struct{}, 1)
	if !r.enabled() {
		return false
	}
	_ = os.MkdirAll(r.Dir, 0o700)
	r.mu.Lock()
	r.consentStamp = stampOf(r.path(consentFile))
	r.consent = ReadConsent(r.Dir)
	r.recount()
	r.mu.Unlock()
	return true
}

// State is the state now, as the windows show it.
func (r *Reporter) State() State {
	s := State{Enabled: r.enabled(), Privacy: PrivacyURL}
	if !s.Enabled {
		return s
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s.Asked = r.consent.Asked()
	s.Crashes = r.consent.CrashesOn()
	s.Stats = r.consent.StatsOn()
	for _, p := range r.pendingList {
		s.Pending = append(s.Pending, p.crash())
	}
	s.Queued = r.outboxCount + r.statsCount
	return s
}

func (r *Reporter) changed() {
	if r.Changed != nil {
		r.Changed()
	}
}

func (r *Reporter) poke() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// recount reads again what the state counts; caller holds mu.
func (r *Reporter) recount() {
	r.pendingList = pending{r.path(pendingDir)}.list()
	r.outboxCount = len(r.outbox())
	r.statsCount = r.statsQueued()
}

// outbox lists the reports waiting for the network, oldest first; caller
// holds mu.
func (r *Reporter) outbox() []string {
	entries, _ := os.ReadDir(r.path(outboxDir))
	type file struct {
		path string
		mod  time.Time
	}
	var files []file
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, file{filepath.Join(r.path(outboxDir), e.Name()), info.ModTime()})
	}
	slices.SortStableFunc(files, func(a, b file) int { return a.mod.Compare(b.mod) })
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.path
	}
	return paths
}

// SetConsent sets the switches given, keeping the other as it is; the first
// answer marks the question answered.
func (r *Reporter) SetConsent(crashes, stats *bool) error {
	if !r.enabled() {
		return errOff
	}
	r.mu.Lock()
	unlock, err := lockDir(r.Dir)
	if err == nil {
		var c Consent
		c, err = writeConsent(r.Dir, crashes, stats, r.now())
		if err == nil {
			r.consentStamp = stampOf(r.path(consentFile))
			r.takeConsent(c)
		}
		unlock()
	}
	r.mu.Unlock()
	r.changed()
	r.poke()
	return err
}

// errOff: this copy sends nothing.
var errOff = say.New("this copy sends nothing: only Flint's own builds send reports")

// reloadConsent takes a change of the consent file made elsewhere, as by
// the command line, at once.
func (r *Reporter) reloadConsent() {
	r.mu.Lock()
	changed := r.reloadLocked()
	r.mu.Unlock()
	if changed {
		r.changed()
		r.poke()
	}
}

// reloadLocked reads the consent again when its file changed; caller holds
// mu. Everything that queues or sends asks it first.
func (r *Reporter) reloadLocked() bool {
	stamp := stampOf(r.path(consentFile))
	if stamp == r.consentStamp {
		return false
	}
	r.consentStamp = stamp
	r.takeConsent(ReadConsent(r.Dir))
	return true
}

// takeConsent puts c in force; caller holds mu. A switch turned off drops
// what waits for it, and a consent taken back stops the requests under way:
// what was read for it does not leave.
func (r *Reporter) takeConsent(c Consent) {
	old := r.consent
	r.consent = c
	if !c.StatsOn() {
		os.Remove(r.path(statsFile))
	}
	if !c.CrashesOn() {
		clearDir(r.path(outboxDir))
	}
	if r.stopSending != nil && (ended(old.CrashesSince, c.CrashesSince) || ended(old.StatsSince, c.StatsSince)) {
		r.stopSending()
	}
	r.recount()
}

// ended reports whether the consent turned on at old is no longer the one in
// force, turned off or turned on anew since.
func ended(old, now *time.Time) bool {
	return old != nil && (now == nil || !old.Equal(*now))
}

// Record takes a crash: with crash reports on since before it happened it
// is sent; otherwise it is kept on this computer for the person to decide.
func (r *Reporter) Record(rec Record) {
	if !r.enabled() {
		return
	}
	if rec.ID == "" {
		rec.ID = newID()
	}
	if rec.Time == 0 && rec.At.IsZero() {
		rec.At = r.now()
	}
	if rec.Time == 0 {
		rec.Time = rec.At.Unix()
	}
	r.mu.Lock()
	r.reloadLocked()
	if r.consent.covers(rec.At) {
		r.queueReport(r.rel.crashEvent(rec))
	} else {
		_ = pending{r.path(pendingDir)}.add(rec)
	}
	r.recount()
	r.mu.Unlock()
	r.changed()
	r.poke()
}

// queueReport puts an event in the outbox, which keeps the newest
// maxOutbox; caller holds mu. The file is named for the consent it was
// queued under, and leaves only while that consent is in force.
func (r *Reporter) queueReport(e event) {
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	if writeFile(filepath.Join(r.path(outboxDir), period(r.consent.CrashesSince)+"-"+e.EventID+".json"), data) != nil {
		return
	}
	if files := r.outbox(); len(files) > maxOutbox {
		for _, f := range files[:len(files)-maxOutbox] {
			os.Remove(f)
		}
	}
}

// SendPending sends the crashes kept on this computer, once, whatever the
// switch. Those that did not go stay.
func (r *Reporter) SendPending(ctx context.Context) error {
	if !r.enabled() {
		return errOff
	}
	// One at a time, and only the crashes kept when it was asked for: a
	// crash that comes later waits for its own answer.
	if !r.sendingPending.TryLock() {
		return say.New("the crash reports are being sent already")
	}
	defer r.sendingPending.Unlock()
	parent := ctx
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	r.mu.Lock()
	records := pending{r.path(pendingDir)}.list()
	r.stopPending = cancel
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.stopPending = nil
		r.mu.Unlock()
	}()
	// Asked to send, so the place to send to may be looked up.
	if len(records) > 0 {
		r.fetchEndpoints(ctx)
	}
	var first error
	for _, rec := range records {
		// Deleted meanwhile: it does not leave.
		r.mu.Lock()
		kept := ctx.Err() == nil && pending{r.path(pendingDir)}.has(rec.ID)
		r.mu.Unlock()
		if !kept {
			continue
		}
		if err := r.post(ctx, r.rel.crashEvent(rec)); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		r.mu.Lock()
		pending{r.path(pendingDir)}.remove([]Record{rec})
		r.mu.Unlock()
	}
	r.mu.Lock()
	r.recount()
	r.mu.Unlock()
	r.changed()
	if ctx.Err() != nil && parent.Err() == nil {
		// Deleted while it was sending: nothing is left to send.
		return nil
	}
	return first
}

// DiscardPending deletes the crashes kept on this computer, and stops a
// send of them under way.
func (r *Reporter) DiscardPending() error {
	if !r.enabled() {
		return errOff
	}
	r.mu.Lock()
	clearDir(r.path(pendingDir))
	if r.stopPending != nil {
		r.stopPending()
	}
	r.recount()
	r.mu.Unlock()
	r.changed()
	return nil
}

// Report sends the person's message at once, with the end of the log when
// there is one.
func (r *Reporter) Report(ctx context.Context, text, log string) error {
	if !r.enabled() {
		return errOff
	}
	if strings.TrimSpace(text) == "" {
		return say.New("the report is empty")
	}
	r.fetchEndpoints(ctx)
	return r.post(ctx, r.rel.reportEvent(text, log, r.now()))
}

// Clear drops the reports and events waiting to be sent; the crashes kept
// on this computer stay.
func (r *Reporter) Clear() error {
	if !r.enabled() {
		return errOff
	}
	r.mu.Lock()
	clearDir(r.path(outboxDir))
	os.Remove(r.path(statsFile))
	r.recount()
	r.mu.Unlock()
	r.changed()
	return nil
}

// loop sends what waits, takes changes of the consent and reads the crash
// files now and then.
func (r *Reporter) loop() {
	failures := 0
	timer := time.NewTimer(gather)
	armed, next := true, r.now().Add(gather)
	schedule := func(d time.Duration) {
		at := r.now().Add(d)
		if armed && !at.Before(next) {
			return
		}
		timer.Stop()
		timer.Reset(d)
		armed, next = true, at
	}
	collect := time.NewTicker(time.Hour)
	for {
		select {
		case <-r.wake:
			schedule(gather)
		case <-collect.C:
			r.Collect()
		case <-timer.C:
			armed = false
			if r.send(context.Background()) {
				failures = 0
			} else {
				failures++
				schedule(backoff(failures))
			}
		}
	}
}

// watch takes changes of the consent made elsewhere, apart from the
// sending, which may wait on the network.
func (r *Reporter) watch() {
	for range time.Tick(watchEvery) {
		r.reloadConsent()
	}
}

// watchEvery is how often the consent file is looked at.
var watchEvery = 5 * time.Second

// backoff is 30 s, 1 min, 2 min, … up to an hour.
func backoff(failures int) time.Duration {
	d := 30 * time.Second << min(failures-1, 20)
	return min(d, time.Hour)
}

// send sends the outbox and the statistics; false when it should be tried
// again later.
func (r *Reporter) send(parent context.Context) bool {
	ctx, cancel := context.WithCancel(parent)
	r.mu.Lock()
	r.reloadLocked()
	c := r.consent
	r.stopSending = cancel
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.stopSending = nil
		r.mu.Unlock()
		cancel()
	}()
	if !c.CrashesOn() && !c.StatsOn() {
		return true
	}
	r.fetchEndpoints(ctx)
	ok := true
	if c.CrashesOn() && r.endpoints().crashesOn() {
		ok = r.sendOutbox(ctx)
	}
	if !r.flushStats(ctx) {
		ok = false
	}
	r.mu.Lock()
	r.recount()
	r.mu.Unlock()
	r.changed()
	if ctx.Err() != nil && parent.Err() == nil {
		// Stopped as consent was taken back: what is left is for the new
		// consent, if any, to send.
		r.poke()
		return true
	}
	return ok
}

// sendOutbox sends the crash reports waiting; false when it should be tried
// again later. Before each, the consent is read again, and a report queued
// under a consent no longer in force is dropped. A report the collector
// will never take is dropped too, and the rest still go.
func (r *Reporter) sendOutbox(ctx context.Context) bool {
	r.mu.Lock()
	files := r.outbox()
	r.mu.Unlock()
	for _, path := range files {
		r.mu.Lock()
		r.reloadLocked()
		on, current := r.consent.CrashesOn(), period(r.consent.CrashesSince)
		r.mu.Unlock()
		if !on || ctx.Err() != nil {
			return true
		}
		if !strings.HasPrefix(filepath.Base(path), current+"-") {
			os.Remove(path)
			continue
		}
		data, err := os.ReadFile(path)
		var e event
		if err != nil || json.Unmarshal(data, &e) != nil {
			os.Remove(path)
			continue
		}
		if err := r.post(ctx, e); err != nil && !refused(err) {
			return false
		}
		os.Remove(path)
	}
	return true
}

// period names the consent turned on at since.
func period(since *time.Time) string {
	if since == nil {
		return "0"
	}
	return strconv.FormatInt(since.UnixNano(), 10)
}

// endpoints are where to send now.
func (r *Reporter) endpoints() Endpoints {
	return resolve(readRemote(r.Dir), *r.builtIn, r.built, r.now())
}

// fetchEndpoints reads endpoints.json from the repository, at most once a
// day, and only while the person sends something: with a switch on, or
// once, when asked to send.
func (r *Reporter) fetchEndpoints(ctx context.Context) {
	now := r.now()
	due := false
	r.updateMarks(func(m *marks) {
		last := time.Unix(m.FetchAttempt, 0)
		if rem := readRemote(r.Dir); rem != nil && rem.FetchedAt.After(last) {
			last = rem.FetchedAt
		}
		if due = now.Sub(last) >= fetchEvery; due {
			m.FetchAttempt = now.Unix()
		}
	})
	if !due {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.remoteURL, nil)
	if err != nil {
		return
	}
	req.Header.Set("Accept", "application/vnd.github.raw")
	req.Header.Set("User-Agent", r.rel.client())
	resp, err := r.http().Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil || resp.StatusCode != http.StatusOK {
		return
	}
	storeRemote(r.Dir, body, now)
}

// http is the client of every request, made by prepare: straight to the collector, whatever
// proxy the system or the app sets, so that reports leave also when the
// connection does not come up; and with short timeouts.
func (r *Reporter) http() *http.Client { return r.client }

func directClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: checkRedirect}
}

// checkRedirect follows no redirect of a report or of statistics: a 307 or
// 308 would send the body again, maybe in the clear or to another host, and
// the GET a 301, 302 or 303 turns it into would read as delivered. The
// fetch of endpoints.json, the one GET, follows one within its own host
// over HTTPS alone, as GitHub's for a renamed repository.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if via[0].Method != http.MethodGet || len(via) >= 5 || req.URL.Scheme != "https" || req.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}

// marks are what the reporter remembers between starts beside the consent:
// how far each crash file was read, the newest macOS crash report taken, and
// the last fetch of the endpoints.
type marks struct {
	Offsets      map[string]int64 `json:"offsets,omitempty"`
	IPS          int64            `json:"ips,omitempty"`
	FetchAttempt int64            `json:"fetchAttempt,omitempty"`
}

// updateMarks changes the marks and keeps them.
func (r *Reporter) updateMarks(change func(*marks)) {
	r.marksMu.Lock()
	defer r.marksMu.Unlock()
	m := r.readMarks()
	change(&m)
	r.writeMarks(m)
}

func (r *Reporter) readMarks() marks {
	var m marks
	if data, err := os.ReadFile(r.path(marksFile)); err == nil {
		_ = json.Unmarshal(data, &m)
	}
	if m.Offsets == nil {
		m.Offsets = map[string]int64{}
	}
	return m
}

func (r *Reporter) writeMarks(m marks) {
	if data, err := json.MarshalIndent(m, "", "  "); err == nil {
		_ = writeFile(r.path(marksFile), data)
	}
}

// ReadState is the state the files in dir keep, for the command line, which
// runs no reporter of its own.
func ReadState(dir, channel string) State {
	r := &Reporter{Dir: dir, Channel: channel}
	if r.enabled() {
		r.consent = ReadConsent(dir)
		r.recount()
	}
	return r.State()
}
