package main

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oviron/flint/internal/app"
	"github.com/oviron/flint/internal/bridge"
	"github.com/oviron/flint/internal/model"
)

// starter answers as the engine at sign-in: the helper may not answer yet,
// and the first tries to turn on may fail.
type starter struct {
	mu     sync.Mutex
	view   app.View
	status bridge.Status
	fail   int
	ons    int
	offs   int
	// broken: the settings cannot be read.
	broken bool
	// snapshot, when set, changes the state as the snapshot is read, and
	// the reply carries the status.
	snapshot func(*starter)
}

func (e *starter) call(r bridge.Request) bridge.Reply {
	e.mu.Lock()
	defer e.mu.Unlock()
	view := e.view
	switch r.Op {
	case "snapshot":
		if e.broken {
			return bridge.Reply{Error: "state.json is damaged"}
		}
		if e.snapshot != nil {
			// With the status that landed meanwhile, as a poll would bring it.
			e.snapshot(e)
			st := e.status
			return bridge.Reply{View: &view, Status: &st}
		}
		return bridge.Reply{View: &view}
	case "on":
		e.ons++
		if e.fail > 0 {
			e.fail--
			s := e.status
			return bridge.Reply{Status: &s, Error: "the network is not up"}
		}
		e.status = bridge.Status{Installed: true, Running: true, Mode: view.Mode}
	case "off":
		e.offs++
		e.status = bridge.Status{Installed: true}
	}
	s := e.status
	return bridge.Reply{Status: &s}
}

func (e *starter) set(f func(*starter)) {
	e.mu.Lock()
	f(e)
	e.mu.Unlock()
}

func (e *starter) turnedOn() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ons
}

// start makes a host whose model talks to e, with tries pause apart, and keeps reading the status, as the model does every five seconds.
func start(t *testing.T, e *starter, pause, within time.Duration) (*host, *model.Model) {
	t.Helper()
	was := atLogin
	atLogin = tries{count: 3, pause: pause, within: within}
	m := model.New("en")
	m.Call = e.call
	m.NoAutoConnect = true
	h := &host{model: m, lang: "en"}
	h.connectAtStart()
	m.Refresh()
	poll := time.NewTicker(5 * time.Millisecond)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-poll.C:
				m.RefreshStatus()
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		poll.Stop()
		atLogin = was
	})
	return h, m
}

func tunView() app.View {
	return app.View{Mode: "tun", Selected: "a", Servers: []app.Server{{ID: "a"}}, AutoConnect: true}
}

// The helper answers after Flint started: the connection comes up then.
func TestConnectAtStartWaitsForTheHelper(t *testing.T) {
	e := &starter{view: tunView()}
	_, m := start(t, e, 20*time.Millisecond, time.Minute)
	time.Sleep(50 * time.Millisecond)
	if n := e.turnedOn(); n != 0 {
		t.Fatalf("turned on %d times without the helper", n)
	}
	e.set(func(e *starter) { e.status = bridge.Status{Installed: true} })
	settle(t, m, "running", func() bool { return m.Snapshot().Status.Running })
	time.Sleep(50 * time.Millisecond)
	if n := e.turnedOn(); n != 1 {
		t.Fatalf("turned on %d times", n)
	}
}

// A try that fails is made again, a few times; then the reason stays shown.
func TestConnectAtStartTriesAgainThenGivesUp(t *testing.T) {
	for _, mode := range []string{"proxy", "tun"} {
		e := &starter{view: tunView(), status: bridge.Status{Installed: true}, fail: 2}
		e.view.Mode = mode
		_, m := start(t, e, 20*time.Millisecond, time.Minute)
		settle(t, m, mode+" running after two failures", func() bool { return m.Snapshot().Status.Running })
		if n := e.turnedOn(); n != 3 {
			t.Fatalf("%s: turned on %d times", mode, n)
		}
		// What the failed tries said is taken back.
		settle(t, m, mode+" problem taken back", func() bool { return m.Snapshot().Problem == "" })
	}

	e := &starter{view: tunView(), status: bridge.Status{Installed: true}, fail: 100}
	_, m := start(t, e, 20*time.Millisecond, time.Minute)
	settle(t, m, "tried three times", func() bool { return e.turnedOn() == 3 })
	time.Sleep(100 * time.Millisecond)
	if n := e.turnedOn(); n != 3 {
		t.Fatalf("turned on %d times", n)
	}
	if p := m.Snapshot().Problem; p != "the network is not up" {
		t.Fatalf("problem %q", p)
	}
}

// The person turning the setting off, or doing something to the connection
// themselves, ends the tries.
func TestConnectAtStartStopsWhenThePersonDecides(t *testing.T) {
	e := &starter{view: tunView(), status: bridge.Status{Installed: true}, fail: 100}
	_, m := start(t, e, 20*time.Millisecond, time.Minute)
	settle(t, m, "tried", func() bool { return e.turnedOn() == 1 })
	e.set(func(e *starter) { e.view.AutoConnect = false })
	m.Refresh()
	time.Sleep(100 * time.Millisecond)
	if n := e.turnedOn(); n != 1 {
		t.Fatalf("setting off: turned on %d times", n)
	}

	e = &starter{view: tunView(), status: bridge.Status{Installed: true, Blocked: true, Mode: "tun"}, fail: 100}
	_, m = start(t, e, 20*time.Millisecond, time.Minute)
	settle(t, m, "loaded", func() bool { return m.Snapshot().Loaded })
	// Blocked from before: the person decides.
	time.Sleep(50 * time.Millisecond)
	if n := e.turnedOn(); n != 0 {
		t.Fatalf("blocked: turned on %d times", n)
	}
	m.TurnOff()
	settle(t, m, "off", func() bool { return !m.Snapshot().Status.Blocked })
	time.Sleep(100 * time.Millisecond)
	if n := e.turnedOn(); n != 0 {
		t.Fatalf("after the person turned it off: turned on %d times", n)
	}
}

// The person's own change while the tries go on ends them.
func TestConnectAtStartLeavesTheConnectionToThePerson(t *testing.T) {
	e := &starter{view: tunView(), status: bridge.Status{Installed: true}, fail: 100}
	_, m := start(t, e, 100*time.Millisecond, time.Minute)
	settle(t, m, "tried", func() bool { return e.turnedOn() == 1 && !m.Snapshot().Busy })
	// The person turns off what the first try may have left.
	e.set(func(e *starter) { e.fail = 0 })
	m.TurnOff()
	time.Sleep(400 * time.Millisecond)
	if n := e.turnedOn(); n != 1 {
		t.Fatalf("turned on %d times after the person acted", n)
	}
}

// A helper that never answers is given up on, and the person is told.
func TestConnectAtStartSaysWhyItGaveUp(t *testing.T) {
	e := &starter{view: tunView()}
	_, m := start(t, e, 20*time.Millisecond, 50*time.Millisecond)
	settle(t, m, "told", func() bool { return strings.Contains(m.Snapshot().Problem, "did not connect at start") })
	if n := e.turnedOn(); n != 0 {
		t.Fatalf("turned on %d times", n)
	}

	// Nobody asked to connect: nothing to say.
	e = &starter{view: tunView()}
	e.view.AutoConnect = false
	_, m = start(t, e, 20*time.Millisecond, 50*time.Millisecond)
	settle(t, m, "loaded", func() bool { return m.Snapshot().Loaded })
	time.Sleep(150 * time.Millisecond)
	if p := m.Snapshot().Problem; p != "" {
		t.Fatalf("problem %q with the setting off", p)
	}
}

// The person picking another mode or server while Flint waits ends the tries:
// a choice is not a request to connect.
func TestConnectAtStartStopsAtAnotherChoice(t *testing.T) {
	e := &starter{view: tunView()}
	_, m := start(t, e, 20*time.Millisecond, time.Minute)
	settle(t, m, "loaded", func() bool { return m.Snapshot().Loaded })
	e.set(func(e *starter) { e.view.Mode = "proxy" })
	m.Refresh()
	settle(t, m, "proxy", func() bool { return m.Snapshot().View.Mode == "proxy" })
	time.Sleep(100 * time.Millisecond)
	if n := e.turnedOn(); n != 0 {
		t.Fatalf("turned on %d times after another mode was picked", n)
	}
}

// A connection that came up by itself just before a try is not turned off by
// it: the try only turns on.
func TestATryDoesNotTurnOffWhatCameUp(t *testing.T) {
	e := &starter{view: tunView(), status: bridge.Status{Installed: true}}
	// The helper brings the tunnel back as the try is about to be sent.
	reads := 0
	e.snapshot = func(e *starter) {
		if reads++; reads > 1 {
			e.status = bridge.Status{Installed: true, Running: true, Mode: "tun"}
		}
	}
	m := model.New("en")
	m.Call = e.call
	m.NoAutoConnect = true
	h := &host{model: m, lang: "en"}
	h.reconnect()
	m.Refresh()
	settle(t, m, "running", func() bool { return m.Snapshot().Status.Running })
	time.Sleep(100 * time.Millisecond)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.offs != 0 || e.ons != 0 {
		t.Fatalf("on %d, off %d", e.ons, e.offs)
	}
}

// Settings that cannot be read say so; the helper is not blamed.
func TestConnectAtStartKeepsTheReasonItCouldNotRead(t *testing.T) {
	e := &starter{view: tunView(), broken: true}
	_, m := start(t, e, 20*time.Millisecond, 50*time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	if p := m.Snapshot().Problem; p != "state.json is damaged" {
		t.Fatalf("problem %q", p)
	}
}
