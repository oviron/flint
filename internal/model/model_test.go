package model

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flint-proxy/flint/internal/app"
	"github.com/flint-proxy/flint/internal/bridge"
	"github.com/flint-proxy/flint/internal/helper"
)

// engine is a fake engine: one server, and a tunnel that goes on and off.
type engine struct {
	mu      sync.Mutex
	running bool
	auto    bool
	ops     []string
}

func (e *engine) call(r bridge.Request) bridge.Reply {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ops = append(e.ops, r.Op)
	view := &app.View{Servers: []app.Server{{ID: "a", Name: "A"}}, Selected: "a", AutoConnect: e.auto}
	status := func() *bridge.Status {
		return &bridge.Status{Installed: true, Running: e.running, Captured: e.running, Server: "A", Mode: "proxy"}
	}
	switch r.Op {
	case "snapshot":
		return bridge.Reply{View: view}
	case "status":
		return bridge.Reply{Status: status()}
	case "on":
		e.running = true
		return bridge.Reply{Status: status()}
	case "off":
		e.running = false
		return bridge.Reply{Status: status()}
	case "delay":
		if r.Server == "a" {
			return bridge.Reply{Delay: 42}
		}
		return bridge.Reply{Error: "timeout"}
	case "stats":
		return bridge.Reply{Stats: &helper.Stats{Down: 10, Up: 1}}
	case "exit":
		return bridge.Reply{Exit: &helper.Exit{IP: "192.0.2.1", Country: "NL"}}
	}
	return bridge.Reply{}
}

func (e *engine) count(op string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, o := range e.ops {
		if o == op {
			n++
		}
	}
	return n
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never: %s", what)
}

func TestAutoConnectOnce(t *testing.T) {
	e := &engine{auto: true}
	m := New("en")
	m.Call = e.call
	m.Refresh()
	eventually(t, "connected at start", func() bool { return m.Snapshot().Status.Running })
	m.Refresh()
	m.Refresh()
	time.Sleep(100 * time.Millisecond)
	if n := e.count("on"); n != 1 {
		t.Fatalf("turned on %d times", n)
	}
}

func TestToggleAndMeasure(t *testing.T) {
	e := &engine{}
	m := New("en")
	m.Call = e.call
	changes := 0
	var mu sync.Mutex
	cancel := m.OnChange(func() { mu.Lock(); changes++; mu.Unlock() })
	m.Refresh()
	eventually(t, "loaded", func() bool { return m.Snapshot().Loaded })
	if m.Snapshot().Status.Running {
		t.Fatal("connected without being asked")
	}
	m.Toggle()
	eventually(t, "on", func() bool { s := m.Snapshot(); return s.Status.Running && !s.Busy })
	m.Measure([]string{"a", "b"})
	eventually(t, "measured", func() bool {
		d := m.Snapshot().Delays
		return d["a"].State == "ms" && d["b"].State == "failed"
	})
	if got := m.Snapshot().Delays["a"].MS; got != 42 {
		t.Fatalf("delay %d", got)
	}
	m.WatchStats(true)
	eventually(t, "traffic and exit", func() bool {
		s := m.Snapshot()
		return s.Stats != nil && len(s.History) > 0 && s.Exit != nil && s.Exit.Country == "NL"
	})
	m.WatchStats(false)
	if s := m.Snapshot(); s.Stats != nil || len(s.History) != 0 {
		t.Fatal("traffic kept with no one watching")
	}
	m.Toggle()
	eventually(t, "off", func() bool { return !m.Snapshot().Status.Running })
	cancel()
	mu.Lock()
	defer mu.Unlock()
	if changes == 0 {
		t.Fatal("no change was told")
	}
}

// Quitting turns off after what was asked before it, and nothing asked after
// it turns the tunnel back on.
func TestQuitComesAfterQueuedChanges(t *testing.T) {
	e := &engine{}
	m := New("en")
	m.Call = e.call
	m.Change(bridge.Request{Op: "on"}, false, nil)
	m.Quit()
	m.Change(bridge.Request{Op: "on"}, false, nil)
	time.Sleep(50 * time.Millisecond)
	e.mu.Lock()
	defer e.mu.Unlock()
	var changes []string
	for _, op := range e.ops {
		if op == "on" || op == "off" {
			changes = append(changes, op)
		}
	}
	if len(changes) != 2 || changes[0] != "on" || changes[1] != "off" || e.running {
		t.Fatalf("got %v, running %v", changes, e.running)
	}
}

// Before the first status the share list is already a list: a window decodes
// the snapshot with it required.
func TestTheShareListIsNeverNull(t *testing.T) {
	m := New("en")
	m.Call = func(bridge.Request) bridge.Reply { return bridge.Reply{} }
	s := m.Snapshot()
	if s.Status.ShareTargets == nil {
		t.Fatal("the share list is nil")
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"shareTargets":[]`) {
		t.Fatalf("got %s", raw)
	}
}

func TestShareNote(t *testing.T) {
	idleWant := map[string]string{
		"darwin":  "Route devices connected through Internet Sharing (Wi-Fi or cable) through TUN, with IPv6 and direct leaks blocked.",
		"windows": "Route devices connected through Mobile Hotspot or Internet Connection Sharing through TUN, with IPv6 and direct leaks blocked.",
		"linux":   "Route devices connected through Wi-Fi Hotspot or shared connections through TUN, with IPv6 and direct leaks blocked.",
	}
	waitWant := map[string]string{
		"darwin":  "Waiting for Internet Sharing…",
		"windows": "Waiting for Mobile Hotspot or Internet Connection Sharing…",
		"linux":   "Waiting for a hotspot or a shared connection…",
	}
	for _, goos := range []string{"darwin", "windows", "linux"} {
		if got := shareNote("en", goos, bridge.Status{}); got != idleWant[goos] {
			t.Errorf("idle %s en: %q", goos, got)
		}
		if got := shareNote("ru", goos, bridge.Status{}); got == idleWant[goos] || got == "" {
			t.Errorf("idle %s ru not translated: %q", goos, got)
		}
		waiting := bridge.Status{Running: true, Mode: helper.ModeTUN, Share: true}
		if got := shareNote("en", goos, waiting); got != waitWant[goos] {
			t.Errorf("wait %s en: %q", goos, got)
		}
		if got := shareNote("ru", goos, waiting); got == waitWant[goos] || got == "" {
			t.Errorf("wait %s ru not translated: %q", goos, got)
		}
		active := bridge.Status{Running: true, Mode: helper.ModeTUN, Share: true, ShareTargets: []string{"if0 (192.168.2.0/24)"}}
		if got := shareNote("en", goos, active); got != "Active: if0 (192.168.2.0/24)" {
			t.Errorf("active %s en: %q", goos, got)
		}
		if got := shareNote("ru", goos, active); got != "Активно: if0 (192.168.2.0/24)" {
			t.Errorf("active %s ru: %q", goos, got)
		}
		problem := bridge.Status{Running: true, Mode: helper.ModeTUN, Share: true, ShareTargets: []string{"if0 (192.168.2.0/24)"}, ShareProblem: "blocked"}
		if got := shareNote("en", goos, problem); got != "blocked" {
			t.Errorf("problem %s: %q", goos, got)
		}
		// Inert outside TUN mode.
		proxy := bridge.Status{Running: true, Mode: helper.ModeProxy, Share: true}
		if got := shareNote("en", goos, proxy); got != idleWant[goos] {
			t.Errorf("proxy %s: %q", goos, got)
		}
	}
}

// The statistics hear the app open, a connection come up, and the person
// turn it off; with fixed labels only.
func TestTrack(t *testing.T) {
	e := &engine{}
	m := New("en")
	m.Call = e.call
	var mu sync.Mutex
	var names []string
	var props []map[string]any
	m.Track = func(name string, p map[string]any) {
		mu.Lock()
		names, props = append(names, name), append(props, p)
		mu.Unlock()
	}
	seen := func(n int) bool {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			got := len(names)
			mu.Unlock()
			if got >= n {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}
	m.Refresh()
	if !seen(1) {
		t.Fatal("no app_open")
	}
	m.Toggle()
	if !seen(2) {
		t.Fatal("no connect")
	}
	m.Toggle()
	if !seen(3) {
		t.Fatal("no disconnect")
	}
	mu.Lock()
	defer mu.Unlock()
	if names[0] != "app_open" || props[0]["servers"] != "1" {
		t.Errorf("%s %v", names[0], props[0])
	}
	if names[1] != "connect" || props[1]["result"] != "ok" || props[1]["mode"] != "proxy" {
		t.Errorf("%s %v", names[1], props[1])
	}
	if names[2] != "disconnect" || props[2]["reason"] != "user" {
		t.Errorf("%s %v", names[2], props[2])
	}
}
