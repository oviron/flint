package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// collector stands in for Bugsink, Aptabase and GitHub at once.
type collector struct {
	*httptest.Server
	mu        sync.Mutex
	envelopes []*http.Request
	bodies    [][]byte
	events    [][]byte
	remote    int
	status    int
}

func newCollector(t *testing.T) *collector {
	c := &collector{status: http.StatusOK}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		c.mu.Lock()
		defer c.mu.Unlock()
		switch {
		case strings.HasSuffix(req.URL.Path, "/envelope/"):
			c.envelopes = append(c.envelopes, req)
			c.bodies = append(c.bodies, body)
		case req.URL.Path == "/api/v0/events":
			c.events = append(c.events, body)
		case req.URL.Path == "/remote":
			c.remote++
			http.NotFound(w, req)
			return
		}
		w.WriteHeader(c.status)
	}))
	t.Cleanup(c.Close)
	return c
}

func (c *collector) requests() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.envelopes) + len(c.events) + c.remote
}

func newReporter(t *testing.T, c *collector, channel string) *Reporter {
	t.Helper()
	withIdentity(t, "/home/tester", "tester", false)
	host := strings.TrimPrefix(c.URL, "http://")
	r := &Reporter{
		Dir:       t.TempDir(),
		Lang:      "ru",
		Version:   "1.2.3",
		Channel:   channel,
		remoteURL: c.URL + "/remote",
		builtIn:   &Endpoints{DSN: "http://publickey@" + host + "/2", StatsURL: c.URL, StatsKey: "A-TEST-1"},
		built:     time.Now(),
		ipsDir:    t.TempDir(),
	}
	r.prepare()
	return r
}

func on() *bool  { b := true; return &b }
func off() *bool { b := false; return &b }

func TestNothingBeforeConsent(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	r.Track("app_open", map[string]any{"mode": "proxy"})
	r.Record(Record{Process: "app", Kind: "exit", Type: "SIGSEGV", Summary: "ended by SIGSEGV"})
	r.send(context.Background())
	if n := c.requests(); n != 0 {
		t.Fatalf("%d requests before consent", n)
	}
	s := r.State()
	if !s.Enabled || s.Asked || s.Queued != 0 || len(s.Pending) != 1 {
		t.Fatalf("state %+v", s)
	}
}

func TestNothingInABuildOfNoChannel(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "")
	if err := r.SetConsent(on(), on()); err == nil {
		t.Fatal("consent taken in a build of no channel")
	}
	r.Track("app_open", nil)
	r.Record(Record{Process: "app", Kind: "exit"})
	r.Collect()
	r.send(context.Background())
	if n := c.requests(); n != 0 {
		t.Fatalf("%d requests", n)
	}
	if entries, _ := os.ReadDir(r.Dir); len(entries) != 0 {
		t.Fatalf("files written: %v", entries)
	}
	if s := r.State(); s.Enabled || s.Privacy == "" {
		t.Fatalf("state %+v", s)
	}
}

func TestCrashGoesOutWithConsent(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	if err := r.SetConsent(on(), off()); err != nil {
		t.Fatal(err)
	}
	r.Record(Record{Process: "core", Kind: "go", Type: "panic", Summary: "boom",
		Frames: []Frame{{Function: "main.main", Module: "main", File: "main.go", AbsPath: "/src/main.go", Line: 3}},
		Detail: "panic: boom", Tags: map[string]string{"signal": "SIGSEGV"}})
	if s := r.State(); s.Queued != 1 || len(s.Pending) != 0 {
		t.Fatalf("state %+v", s)
	}
	if !r.send(context.Background()) {
		t.Fatal("send failed")
	}
	if len(c.envelopes) != 1 {
		t.Fatalf("%d envelopes", len(c.envelopes))
	}
	auth := c.envelopes[0].Header.Get("X-Sentry-Auth")
	if !strings.Contains(auth, "sentry_key=publickey") || !strings.Contains(auth, "sentry_version=7") {
		t.Errorf("auth %q", auth)
	}
	if c.envelopes[0].URL.Path != "/api/2/envelope/" {
		t.Errorf("path %s", c.envelopes[0].URL.Path)
	}
	if ua := c.envelopes[0].Header.Get("User-Agent"); ua != "flint-desktop/1.2.3" {
		t.Errorf("user agent %q", ua)
	}
	lines := bytes.SplitN(c.bodies[0], []byte("\n"), 4)
	var header, item map[string]any
	var e map[string]any
	json.Unmarshal(lines[0], &header)
	json.Unmarshal(lines[1], &item)
	if err := json.Unmarshal(lines[2], &e); err != nil {
		t.Fatal(err)
	}
	if header["event_id"] != e["event_id"] || item["type"] != "event" || int(item["length"].(float64)) != len(lines[2]) {
		t.Errorf("header %v item %v", header, item)
	}
	for key, want := range map[string]any{"platform": "go", "release": "flint-desktop@1.2.3", "environment": "dev", "level": "fatal"} {
		if e[key] != want {
			t.Errorf("%s = %v, want %v", key, e[key], want)
		}
	}
	for _, key := range []string{"user", "server_name"} {
		if _, ok := e[key]; ok {
			t.Errorf("the event carries %s", key)
		}
	}
	contexts := e["contexts"].(map[string]any)
	if len(contexts) != 3 || contexts["device"].(map[string]any)["arch"] == "" {
		t.Errorf("contexts %v", contexts)
	}
	if len(contexts["device"].(map[string]any)) != 1 {
		t.Errorf("the device context says more than the architecture: %v", contexts["device"])
	}
	tags := e["tags"].(map[string]any)
	if tags["process"] != "core" || tags["crash_source"] != "go" || tags["signal"] != "SIGSEGV" {
		t.Errorf("tags %v", tags)
	}
	if s := r.State(); s.Queued != 0 {
		t.Errorf("still queued: %+v", s)
	}
}

func TestStableEventID(t *testing.T) {
	// Java: UUID.nameUUIDFromBytes("flint-pending:abc".getBytes()).
	a, b := stableEventID("abc"), stableEventID("abc")
	if a != b || len(a) != 32 || a[12] != '3' || !strings.ContainsRune("89ab", rune(a[16])) {
		t.Fatalf("%s %s", a, b)
	}
	if stableEventID("abd") == a {
		t.Fatal("two records share an event")
	}
}

func TestCrashBeforeConsentStaysPending(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	start := time.Now()
	r.now = func() time.Time { return start }
	r.Record(Record{Process: "app", Kind: "exit", Time: start.Add(-time.Minute).Unix()})
	r.SetConsent(on(), off())
	// Before the consent: kept, not sent.
	r.Record(Record{Process: "app", Kind: "exit", Time: start.Add(-time.Second).Unix()})
	r.send(context.Background())
	if len(c.envelopes) != 0 || len(r.State().Pending) != 2 {
		t.Fatalf("sent %d, pending %d", len(c.envelopes), len(r.State().Pending))
	}
	// Sent by hand, once, whatever the switch.
	if err := r.SendPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(c.envelopes) != 2 || len(r.State().Pending) != 0 {
		t.Fatalf("sent %d, pending %d", len(c.envelopes), len(r.State().Pending))
	}
}

func TestSendPendingKeepsWhatFailed(t *testing.T) {
	c := newCollector(t)
	c.status = http.StatusInternalServerError
	r := newReporter(t, c, "release")
	r.Record(Record{Process: "app", Kind: "exit"})
	if err := r.SendPending(context.Background()); err == nil {
		t.Fatal("no error")
	}
	if len(r.State().Pending) != 1 {
		t.Fatal("the record went")
	}
	if err := r.DiscardPending(); err != nil || len(r.State().Pending) != 0 {
		t.Fatal("not discarded")
	}
}

func TestPendingAreBounded(t *testing.T) {
	r := newReporter(t, newCollector(t), "dev")
	for i := range MaxPending + 3 {
		r.Record(Record{Process: "app", Kind: "exit", Time: int64(1000 + i), Summary: fmt.Sprint(i)})
	}
	p := r.State().Pending
	if len(p) != MaxPending || p[0].Summary != fmt.Sprint(MaxPending+2) {
		t.Fatalf("%+v", p)
	}
}

func TestOutboxIsBounded(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	r.SetConsent(on(), off())
	for range maxOutbox + 5 {
		r.Record(Record{Process: "app", Kind: "exit"})
	}
	if s := r.State(); s.Queued != maxOutbox {
		t.Fatalf("queued %d", s.Queued)
	}
	// Turning crash reports off drops them.
	r.SetConsent(off(), nil)
	if s := r.State(); s.Queued != 0 {
		t.Fatalf("queued %d", s.Queued)
	}
}

func TestStatistics(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	r.SetConsent(off(), on())
	r.Track("connect", map[string]any{"result": "ok", "mode": "tun", "took_ms": int64(120)})
	if !r.send(context.Background()) || len(c.events) != 1 {
		t.Fatalf("%d batches", len(c.events))
	}
	var events []statsEvent
	if err := json.Unmarshal(c.events[0], &events); err != nil || len(events) != 1 {
		t.Fatal(err, string(c.events[0]))
	}
	e := events[0]
	if e.EventName != "connect" || e.Props["mode"] != "tun" || e.Props["took_ms"] != float64(120) || len(e.SessionID) != 18 {
		t.Errorf("%+v", e)
	}
	for key, want := range map[string]any{"isDebug": true, "osName": osName(), "locale": "ru", "appVersion": "1.2.3", "sdkVersion": "flint-desktop/1.2.3"} {
		if e.SystemProps[key] != want {
			t.Errorf("%s = %v, want %v", key, e.SystemProps[key], want)
		}
	}
	if r.State().Queued != 0 {
		t.Error("still queued")
	}
	// Off: nothing more is kept.
	r.SetConsent(nil, off())
	r.Track("connect", nil)
	if r.State().Queued != 0 {
		t.Error("queued with statistics off")
	}
}

func TestStatisticsQueueIsBounded(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "release")
	r.SetConsent(off(), on())
	for range maxEvents + 20 {
		r.Track("app_open", map[string]any{"mode": "proxy"})
	}
	if q := r.State().Queued; q != maxEvents {
		t.Fatalf("queued %d", q)
	}
	big := strings.Repeat("x", maxPropValue)
	props := map[string]any{}
	for i := range 20 {
		props[fmt.Sprint("p", i)] = big
	}
	for range 400 {
		r.Track("big", props)
	}
	if info, err := os.Stat(r.path(statsFile)); err != nil || info.Size() > maxStatsBytes {
		t.Fatalf("queue of %d bytes", info.Size())
	}
	// Events older than 23 hours are dropped, not sent.
	later := time.Now().Add(24 * time.Hour)
	r.now = func() time.Time { return later }
	r.send(context.Background())
	if len(c.events) != 0 || r.State().Queued != 0 {
		t.Fatalf("%d batches, %d queued", len(c.events), r.State().Queued)
	}
}

func TestClearDropsWhatWaits(t *testing.T) {
	c := newCollector(t)
	c.status = http.StatusBadGateway
	r := newReporter(t, c, "dev")
	r.SetConsent(on(), on())
	r.Record(Record{Process: "app", Kind: "exit"})
	r.Track("app_open", nil)
	if r.send(context.Background()) {
		t.Fatal("a failure reads as sent")
	}
	if q := r.State().Queued; q != 2 {
		t.Fatalf("queued %d", q)
	}
	r.Clear()
	if q := r.State().Queued; q != 0 {
		t.Fatalf("queued %d", q)
	}
}

func TestReport(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	if err := r.Report(context.Background(), "  ", ""); err == nil {
		t.Fatal("an empty report went")
	}
	log := strings.Repeat("dial tcp 203.0.113.7:443 via vpn.example.org\n", 10000)
	if err := r.Report(context.Background(), "it broke at vpn.example.org", log); err != nil {
		t.Fatal(err)
	}
	var e struct {
		Level   string            `json:"level"`
		Message eventMessage      `json:"message"`
		Extra   map[string]string `json:"extra"`
		Tags    map[string]string `json:"tags"`
	}
	lines := bytes.Split(c.bodies[0], []byte("\n"))
	json.Unmarshal(lines[2], &e)
	if e.Level != "info" || e.Message.Formatted != "it broke at <host>" || e.Tags["report"] != "user" {
		t.Errorf("%+v", e)
	}
	if len(e.Extra["log"]) > maxLog || strings.Contains(e.Extra["log"], "203.0.113.7") || strings.Contains(e.Extra["log"], "example") {
		t.Errorf("log of %d bytes, scrubbed: %t", len(e.Extra["log"]), !strings.Contains(e.Extra["log"], "example"))
	}
}

func TestConsentFromTheCommandLine(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	changed := 0
	r.Changed = func() { changed++ }
	r.SetConsent(on(), on())
	r.Track("app_open", nil)
	r.Record(Record{Process: "app", Kind: "exit"})
	if q := r.State().Queued; q != 2 {
		t.Fatalf("queued %d", q)
	}
	// As `flintctl telemetry off` does it, from another process.
	time.Sleep(10 * time.Millisecond)
	if _, err := WriteConsent(r.Dir, off(), off()); err != nil {
		t.Fatal(err)
	}
	before := changed
	r.reloadConsent()
	s := r.State()
	if s.Crashes || s.Stats || !s.Asked || s.Queued != 0 || changed == before {
		t.Fatalf("state %+v, told %d", s, changed-before)
	}
}

func TestCrashFiles(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	core := filepath.Join(t.TempDir(), "crash.log")
	r.Sources = []Source{{Process: "core", Path: core}}
	write := func(text string) {
		f, _ := os.OpenFile(core, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		f.WriteString(text)
		f.Close()
		old := time.Now().Add(-time.Minute)
		os.Chtimes(core, old, old)
	}
	write(samplePanic)
	r.Collect()
	p := r.State().Pending
	if len(p) != 1 || p[0].Process != "core" || p[0].Kind != "go" || p[0].Summary != "runtime error: index out of range [5] with length 3" {
		t.Fatalf("%+v", p)
	}
	// Read once: the mark keeps it from coming again.
	r.Collect()
	if len(r.State().Pending) != 1 {
		t.Fatal("read twice")
	}
	write(samplePanic)
	r.Collect()
	if len(r.State().Pending) != 2 {
		t.Fatal("the second crash was not read")
	}
	// Started anew by its program: read from the start.
	os.Truncate(core, 0)
	write(samplePanic)
	r.Collect()
	if len(r.State().Pending) != 3 {
		t.Fatal("a file started anew was not read")
	}
}

func TestHostCrashFileIsReadAtStart(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	path := r.path(HostCrashFile)
	os.WriteFile(path, []byte(samplePanic), 0o644)
	old := time.Now().Add(-time.Minute)
	os.Chtimes(path, old, old)
	r.Collect()
	if p := r.State().Pending; len(p) != 1 || p[0].Process != "app" {
		t.Fatalf("%+v", p)
	}
}

func TestQueueFilesAreTheOwnersAlone(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	r.SetConsent(on(), on())
	r.Track("app_open", nil)
	r.Record(Record{Process: "app", Kind: "exit"})
	r.SetConsent(off(), nil)
	r.Record(Record{Process: "app", Kind: "exit"})
	if osName() == "Windows" {
		return
	}
	filepath.Walk(r.Dir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v", path, info.Mode().Perm())
		}
		return nil
	})
}

func TestRemoteFetchOnlyWithConsentAndDaily(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	r.send(context.Background())
	if c.remote != 0 {
		t.Fatal("fetched without consent")
	}
	r.SetConsent(off(), on())
	r.send(context.Background())
	r.send(context.Background())
	if c.remote != 1 {
		t.Fatalf("fetched %d times", c.remote)
	}
}
