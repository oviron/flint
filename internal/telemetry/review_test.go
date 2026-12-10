package telemetry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOnlyTheLastCrashOfAFileHasATime(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	start := time.Now()
	r.now = func() time.Time { return start }
	r.SetConsent(on(), off())
	core := filepath.Join(t.TempDir(), "crash.log")
	r.Sources = []Source{{Process: "core", Path: core}}
	// One crash from before the consent and one after it, read together:
	// the file's time is the second's.
	os.WriteFile(core, []byte(samplePanic+samplePanic), 0o600)
	written := start.Add(30 * time.Second)
	os.Chtimes(core, written, written)
	r.now = func() time.Time { return start.Add(time.Minute) }
	r.Collect()
	if s := r.State(); s.Queued != 1 || len(s.Pending) != 1 {
		t.Fatalf("queued %d, pending %d", s.Queued, len(s.Pending))
	}
}

func TestConsentTimeIsExact(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	start := time.Date(2026, 12, 10, 12, 0, 0, 500_000_000, time.UTC)
	r.now = func() time.Time { return start }
	r.SetConsent(on(), off())
	// In the same second as the consent, but before it.
	r.Record(Record{Process: "app", Kind: "exit", At: start.Add(-time.Millisecond)})
	// Of unknown time.
	r.Record(Record{Process: "app", Kind: "exit", Time: start.Add(time.Second).Unix()})
	r.Record(Record{Process: "app", Kind: "exit", At: start.Add(time.Millisecond)})
	if s := r.State(); s.Queued != 1 || len(s.Pending) != 2 {
		t.Fatalf("queued %d, pending %d", s.Queued, len(s.Pending))
	}
}

func TestConsentWritersTakeTurns(t *testing.T) {
	for range 20 {
		dir := t.TempDir()
		var wg sync.WaitGroup
		for _, set := range [][2]*bool{{on(), nil}, {nil, on()}, {on(), nil}, {nil, on()}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := WriteConsent(dir, set[0], set[1]); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		if c := ReadConsent(dir); !c.CrashesOn() || !c.StatsOn() {
			t.Fatalf("a change was lost: %+v", c)
		}
		if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) > 0 {
			t.Fatalf("left %v", left)
		}
	}
	// A writer waits for the one holding the lock, as the app's for the
	// command line's.
	dir := t.TempDir()
	unlock, err := lockDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		WriteConsent(dir, off(), off())
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("wrote while the lock was held")
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	<-done
}

func TestTakingConsentBackStopsTheSend(t *testing.T) {
	arrived := make(chan struct{}, 10)
	release := make(chan struct{})
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.HasSuffix(req.URL.Path, "/envelope/") {
			http.NotFound(w, req)
			return
		}
		io.Copy(io.Discard, req.Body)
		posts.Add(1)
		arrived <- struct{}{}
		select {
		case <-req.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	r := newReporter(t, newCollector(t), "dev")
	host := strings.TrimPrefix(server.URL, "http://")
	r.builtIn = &Endpoints{DSN: "http://publickey@" + host + "/2"}
	r.remoteURL = server.URL + "/remote"
	r.SetConsent(on(), off())
	r.Record(Record{Process: "app", Kind: "exit"})
	r.Record(Record{Process: "app", Kind: "exit"})
	sent := make(chan bool)
	go func() { sent <- r.send(context.Background()) }()
	<-arrived
	// As `flintctl telemetry off` does it, while the request waits.
	time.Sleep(10 * time.Millisecond)
	if _, err := WriteConsent(r.Dir, off(), nil); err != nil {
		t.Fatal(err)
	}
	r.reloadConsent()
	select {
	case ok := <-sent:
		if !ok {
			t.Fatal("a stop for consent counted as a failure")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the send went on")
	}
	if n := posts.Load(); n != 1 {
		t.Fatalf("%d posts", n)
	}
	if s := r.State(); s.Queued != 0 {
		t.Fatalf("queued %d", s.Queued)
	}
}

func TestQueuesOfAConsentTakenBackDoNotLeave(t *testing.T) {
	c := newCollector(t)
	r := newReporter(t, c, "dev")
	start := time.Now()
	r.now = func() time.Time { return start }
	r.SetConsent(on(), on())
	r.Record(Record{Process: "app", Kind: "exit"})
	r.Track("app_open", nil)
	// Off and on again from the command line before the app looked.
	time.Sleep(10 * time.Millisecond)
	WriteConsent(r.Dir, off(), off())
	// What the app queued in between, before it saw the change.
	r.queueReport(r.rel.crashEvent(Record{ID: "late", Process: "app", Kind: "exit", Time: start.Unix()}))
	r.trackLocked("late", nil)
	time.Sleep(10 * time.Millisecond)
	WriteConsent(r.Dir, on(), on())
	r.now = func() time.Time { return time.Now() }
	if !r.send(context.Background()) {
		t.Fatal("send failed")
	}
	if len(c.envelopes) != 0 || len(c.events) != 0 {
		t.Fatalf("sent %d reports, %d batches", len(c.envelopes), len(c.events))
	}
	if s := r.State(); s.Queued != 0 {
		t.Fatalf("queued %d", s.Queued)
	}
}

func TestRefusedReportsAreDropped(t *testing.T) {
	for status, want := range map[int]struct {
		posts, queued int
		ok            bool
	}{
		http.StatusBadRequest:            {3, 0, true},
		http.StatusRequestEntityTooLarge: {3, 0, true},
		http.StatusTooManyRequests:       {1, 3, false},
		http.StatusInternalServerError:   {1, 3, false},
	} {
		c := newCollector(t)
		c.status = status
		r := newReporter(t, c, "dev")
		r.SetConsent(on(), off())
		for range 3 {
			r.Record(Record{Process: "app", Kind: "exit"})
		}
		ok := r.send(context.Background())
		if ok != want.ok || len(c.envelopes) != want.posts || r.State().Queued != want.queued {
			t.Errorf("%d: ok %v, posts %d, queued %d", status, ok, len(c.envelopes), r.State().Queued)
		}
	}
}

func TestEventsAreCapped(t *testing.T) {
	rel := release{Version: "1.2.3", Channel: "dev", OS: "macOS", Arch: "arm64"}
	frames := make([]Frame, 20000)
	for i := range frames {
		frames[i] = Frame{Function: fmt.Sprintf("main.f%d", i), Module: "main", File: "main.go", AbsPath: "/src/main.go", Line: i}
	}
	e := rel.crashEvent(Record{ID: "x", Process: "core", Kind: "go", Type: "panic",
		Summary: strings.Repeat("я", 400<<10), Frames: frames, Detail: strings.Repeat("line\n", maxDetail/5)})
	data, _ := json.Marshal(e)
	if len(data) > maxEvent {
		t.Fatalf("%d bytes", len(data))
	}
	got := e.Exception.Values[0].Stacktrace.Frames
	if got[len(got)-1].Function != "main.f19999" {
		t.Fatal("the frames nearest the crash went")
	}
	report := rel.reportEvent(strings.Repeat("word ", 300<<10), strings.Repeat("log\n", 100<<10), time.Now())
	if data, _ := json.Marshal(report); len(data) > maxEvent {
		t.Fatalf("report of %d bytes", len(data))
	}
}

func TestAskedToSendLooksUpWhereTo(t *testing.T) {
	var remote, posts atomic.Int32
	var body atomic.Value
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path == "/remote":
			remote.Add(1)
			io.WriteString(w, body.Load().(string))
		case strings.HasSuffix(req.URL.Path, "/envelope/"):
			posts.Add(1)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(server.Close)
	host := strings.TrimPrefix(server.URL, "https://")
	moved := `{"version":1,"enabled":true,"crashes":{"dsn":"https://k@` + host + `/2"}}`
	body.Store(moved)
	r := newReporter(t, newCollector(t), "dev")
	r.client = server.Client()
	r.remoteURL = server.URL + "/remote"
	// The built-in file is too old to use, and nothing is switched on.
	r.built = time.Now().Add(-200 * 24 * time.Hour)
	r.Record(Record{Process: "app", Kind: "exit"})
	if err := r.SendPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	if remote.Load() != 1 || posts.Load() != 1 {
		t.Fatalf("fetched %d, posted %d", remote.Load(), posts.Load())
	}
	// At most once a day; and a file that says to send nothing is obeyed.
	if err := r.Report(context.Background(), "it broke", ""); err != nil || remote.Load() != 1 {
		t.Fatalf("%v, fetched %d", err, remote.Load())
	}
	os.Remove(r.path(marksFile))
	os.Remove(r.path(endpointsFile))
	body.Store(`{"version":1,"enabled":false}`)
	if err := r.Report(context.Background(), "it broke", ""); err == nil || posts.Load() != 2 {
		t.Fatalf("%v, posted %d", err, posts.Load())
	}
}

func TestExitedFallsBackToStderr(t *testing.T) {
	if os.Getenv("FLINT_TEST_EXIT") != "" {
		os.Exit(2)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestExitedFallsBackToStderr$")
	cmd.Env = append(os.Environ(), "FLINT_TEST_EXIT=1")
	cmd.Run()
	state := cmd.ProcessState
	if state == nil || state.ExitCode() != 2 {
		t.Fatalf("%v", state)
	}
	exitSettle = 10 * time.Millisecond
	t.Cleanup(func() { exitSettle = settle + time.Second })
	wait := func(r *Reporter, n int) {
		t.Helper()
		for range 200 {
			if len(r.State().Pending) == n {
				time.Sleep(50 * time.Millisecond)
				if got := len(r.State().Pending); got != n {
					t.Fatalf("pending %d", got)
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("pending %d, want %d", len(r.State().Pending), n)
	}

	// No crash file: the panic on stderr is the record.
	r := newReporter(t, newCollector(t), "dev")
	r.Sources = []Source{{Process: "core", Path: filepath.Join(t.TempDir(), "crash.log")}}
	r.Exited("core", state, []byte(samplePanic))
	wait(r, 1)
	if p := r.State().Pending[0]; p.Kind != "go" || p.Summary != "runtime error: index out of range [5] with length 3" {
		t.Fatalf("%+v", p)
	}

	// The crash file has it: one record, from the file.
	r = newReporter(t, newCollector(t), "dev")
	core := filepath.Join(t.TempDir(), "crash.log")
	os.WriteFile(core, []byte(samplePanic), 0o600)
	old := time.Now().Add(-time.Minute)
	os.Chtimes(core, old, old)
	r.Sources = []Source{{Process: "core", Path: core}}
	r.Exited("core", state, []byte(samplePanic))
	wait(r, 1)
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		elsewhere.Add(1)
	}))
	t.Cleanup(other.Close)
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, other.URL+req.URL.Path, status)
		}))
		t.Cleanup(first.Close)
		r := newReporter(t, newCollector(t), "dev")
		host := strings.TrimPrefix(first.URL, "http://")
		r.builtIn = &Endpoints{DSN: "http://publickey@" + host + "/2", StatsURL: first.URL, StatsKey: "A-TEST-1"}
		r.remoteURL = first.URL + "/remote"
		r.SetConsent(on(), on())
		r.Record(Record{Process: "app", Kind: "exit"})
		r.Track("app_open", nil)
		if r.send(context.Background()) {
			t.Errorf("%d: a redirect counted as sent", status)
		}
		if err := r.Report(context.Background(), "it broke", ""); err == nil {
			t.Errorf("%d: a redirect counted as sent", status)
		}
	}
	if n := elsewhere.Load(); n != 0 {
		t.Fatalf("%d requests reached the other server", n)
	}
	// The endpoints' fetch may follow one within its host over HTTPS.
	get := func(from, to string) error {
		via, _ := http.NewRequest(http.MethodGet, from, nil)
		req, _ := http.NewRequest(http.MethodGet, to, nil)
		return checkRedirect(req, []*http.Request{via})
	}
	if get("https://api.example/a", "https://api.example/b") != nil ||
		get("https://api.example/a", "https://other.example/b") == nil ||
		get("https://api.example/a", "http://api.example/b") == nil {
		t.Fatal("checkRedirect")
	}
}

func TestDiscardStopsSendingPending(t *testing.T) {
	arrived := make(chan struct{}, 10)
	release := make(chan struct{})
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.HasSuffix(req.URL.Path, "/envelope/") {
			http.NotFound(w, req)
			return
		}
		io.Copy(io.Discard, req.Body)
		posts.Add(1)
		arrived <- struct{}{}
		select {
		case <-req.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	r := newReporter(t, newCollector(t), "dev")
	host := strings.TrimPrefix(server.URL, "http://")
	r.builtIn = &Endpoints{DSN: "http://publickey@" + host + "/2"}
	r.remoteURL = server.URL + "/remote"
	for range 3 {
		r.Record(Record{Process: "app", Kind: "exit"})
	}
	done := make(chan error)
	go func() { done <- r.SendPending(context.Background()) }()
	<-arrived
	if err := r.DiscardPending(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the send went on")
	}
	if n := posts.Load(); n != 1 {
		t.Fatalf("%d posts", n)
	}
	if p := r.State().Pending; len(p) != 0 {
		t.Fatalf("pending %d", len(p))
	}
}

func TestNoRedirectOfAPostWithinTheHost(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		var moved atomic.Int32
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			switch {
			case strings.HasPrefix(req.URL.Path, "/moved"):
				moved.Add(1)
			case req.URL.Path == "/remote":
				http.NotFound(w, req)
			default:
				http.Redirect(w, req, "/moved"+req.URL.Path, status)
			}
		}))
		t.Cleanup(server.Close)
		r := newReporter(t, newCollector(t), "dev")
		client := server.Client()
		client.CheckRedirect = checkRedirect
		r.client = client
		host := strings.TrimPrefix(server.URL, "https://")
		r.builtIn = &Endpoints{DSN: "https://publickey@" + host + "/2", StatsURL: server.URL, StatsKey: "A-TEST-1"}
		r.remoteURL = server.URL + "/remote"
		r.SetConsent(on(), on())
		r.Record(Record{Process: "app", Kind: "exit"})
		r.Track("app_open", nil)
		if r.send(context.Background()) {
			t.Errorf("%d: a redirect counted as sent", status)
		}
		if s := r.State(); s.Queued != 2 {
			t.Errorf("%d: queued %d", status, s.Queued)
		}
		if n := moved.Load(); n != 0 {
			t.Errorf("%d: %d requests followed the redirect", status, n)
		}
	}
}

func TestSendPendingTakesWhatWasKeptWhenAsked(t *testing.T) {
	arrived := make(chan struct{}, 10)
	release := make(chan struct{})
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.HasSuffix(req.URL.Path, "/envelope/") {
			http.NotFound(w, req)
			return
		}
		io.Copy(io.Discard, req.Body)
		posts.Add(1)
		arrived <- struct{}{}
		select {
		case <-req.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	r := newReporter(t, newCollector(t), "dev")
	host := strings.TrimPrefix(server.URL, "http://")
	r.builtIn = &Endpoints{DSN: "http://publickey@" + host + "/2"}
	r.remoteURL = server.URL + "/remote"
	r.Record(Record{Process: "app", Kind: "exit"})
	done := make(chan error)
	go func() { done <- r.SendPending(context.Background()) }()
	<-arrived
	// A second send while the first runs is refused, not queued.
	if err := r.SendPending(context.Background()); err == nil {
		t.Fatal("a second send was taken")
	}
	r.DiscardPending()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// A crash after it waits for its own answer.
	r.Record(Record{Process: "app", Kind: "exit"})
	time.Sleep(50 * time.Millisecond)
	if n, p := posts.Load(), len(r.State().Pending); n != 1 || p != 1 {
		t.Fatalf("%d posts, %d pending", n, p)
	}
}
