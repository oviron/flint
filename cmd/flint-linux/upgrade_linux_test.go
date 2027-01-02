package main

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/flint-proxy/flint/internal/agent"
	"github.com/flint-proxy/flint/internal/app"
	"github.com/flint-proxy/flint/internal/bridge"
	"github.com/flint-proxy/flint/internal/model"
)

// engine answers the model as the engine would, with the status it is set
// to, and counts the connections turned on.
type engine struct {
	mu     sync.Mutex
	status bridge.Status
	ons    int
}

func (e *engine) set(s bridge.Status) {
	e.mu.Lock()
	e.status = s
	e.mu.Unlock()
}

func (e *engine) call(r bridge.Request) bridge.Reply {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch r.Op {
	case "snapshot":
		return bridge.Reply{View: &app.View{Mode: "tun", Selected: "a", Servers: []app.Server{{ID: "a"}}}}
	case "on":
		e.ons++
		e.status = bridge.Status{Installed: true, Running: true, Mode: "tun"}
	}
	s := e.status
	return bridge.Reply{Status: &s}
}

func (e *engine) turnedOn() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ons
}

func settle(t *testing.T, m *model.Model, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not %s: %+v", what, m.Snapshot().Status)
		}
	}
}

// What was on is remembered from a status the tunnel's helper gave; the
// helper away or from another version, as in the middle of an upgrade, does
// not make it off.
func TestKeepOn(t *testing.T) {
	e := &engine{status: bridge.Status{Installed: true, Running: true, Mode: "tun"}}
	m := model.New("en")
	m.Call = e.call
	h := &host{model: m}
	m.OnChange(h.keepOn)
	m.Refresh()
	settle(t, m, "on", h.on.Load)
	for _, s := range []bridge.Status{{}, {Installed: true, Outdated: true}, {Installed: true, Outdated: true, Blocked: true, Mode: "tun"}} {
		e.set(s)
		m.RefreshStatus()
		settle(t, m, "read", func() bool {
			got := m.Snapshot().Status
			got.ShareTargets = nil
			return reflect.DeepEqual(got, s)
		})
		if !h.on.Load() {
			t.Fatalf("%+v made it off", s)
		}
	}
	e.set(bridge.Status{Installed: true})
	m.RefreshStatus()
	settle(t, m, "off", func() bool { return !h.on.Load() })
}

// After the upgrade the connection comes back once the helper of this
// version answers, blocked or off, and only once.
func TestReconnect(t *testing.T) {
	e := &engine{status: bridge.Status{Installed: true, Outdated: true, Running: true, Mode: "tun"}}
	m := model.New("en")
	m.Call = e.call
	h := &host{model: m}
	h.reconnect()
	m.Refresh()
	settle(t, m, "loaded", func() bool { return m.Snapshot().Loaded })
	// The old helper still runs the tunnel: not yet.
	e.set(bridge.Status{Installed: true, Blocked: true, Mode: "tun", Guard: "full"})
	m.RefreshStatus()
	settle(t, m, "turned on", func() bool { return e.turnedOn() == 1 })
	settle(t, m, "running", func() bool { return m.Snapshot().Status.Running })
	e.set(bridge.Status{Installed: true})
	m.RefreshStatus()
	settle(t, m, "off", func() bool { return !m.Snapshot().Status.Running })
	m.RefreshStatus()
	time.Sleep(100 * time.Millisecond)
	if n := e.turnedOn(); n != 1 {
		t.Fatalf("turned on %d times", n)
	}
}

// A window that is starting is told, once it connects, what was asked of it
// in the meantime: the page and the newer token.
func TestLaterActivation(t *testing.T) {
	m := model.New("en")
	m.Call = func(bridge.Request) bridge.Reply { return bridge.Reply{} }
	h := &host{model: m}
	h.agent = &agent.Agent{Model: m, App: func() agent.App { return agent.App{} }, Open: h.openToken, Hello: h.hello}
	socket := filepath.Join(t.TempDir(), "app.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go h.agent.Serve(l)
	self, _ := os.FindProcess(os.Getpid())
	h.window = self
	h.openToken("settings", "second")
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	conn.Write([]byte(`{"id":1,"action":"hello"}` + "\n"))
	in := bufio.NewScanner(conn)
	for in.Scan() {
		var e agent.Event
		json.Unmarshal(in.Bytes(), &e)
		if e.Event == "activate" {
			if e.Page != "settings" || e.Token != "second" {
				t.Fatalf("activate %+v", e)
			}
			return
		}
	}
	t.Fatalf("no activate: %v", in.Err())
}
