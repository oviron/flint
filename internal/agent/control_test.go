package agent

import (
	"net"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/flint-proxy/flint/internal/bridge"
	"github.com/flint-proxy/flint/internal/model"
)

// controlled asks an agent whose engine is call, as Control does, from a
// client that means the folder data.
func controlled(t *testing.T, data string, call func(bridge.Request) bridge.Reply) func(bridge.Request) bridge.Reply {
	t.Helper()
	t.Setenv("FLINT_HOME", filepath.Join(t.TempDir(), "home"))
	if data == "" {
		dir, err := dataDir()
		if err != nil {
			t.Fatal(err)
		}
		data = dir
	}
	m := model.New("en")
	m.Call = call
	a := &Agent{Model: m, App: func() App { return App{} }}
	return func(req bridge.Request) bridge.Reply {
		client, server := net.Pipe()
		go a.serve(server)
		reply, err := ask(client, Message{Action: "control", Request: &req, Store: data}, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
}

func TestControlTurnsAndSaysHowItWent(t *testing.T) {
	var mu sync.Mutex
	running, refuse := false, false
	var ops []string
	do := controlled(t, "", func(req bridge.Request) bridge.Reply {
		mu.Lock()
		defer mu.Unlock()
		ops = append(ops, req.Op)
		switch req.Op {
		case "on":
			if refuse {
				return bridge.Reply{Error: "no server is selected"}
			}
			running = true
		case "off":
			running = false
		}
		return bridge.Reply{Status: &bridge.Status{Running: running, Captured: running}}
	})
	count := func(op string) int {
		mu.Lock()
		defer mu.Unlock()
		return len(slices.DeleteFunc(slices.Clone(ops), func(o string) bool { return o != op }))
	}
	if r := do(bridge.Request{Op: "on"}); r.Error != "" || r.Status == nil || !r.Status.Running {
		t.Fatalf("on: %+v", r)
	}
	// On already: nothing is started over.
	if r := do(bridge.Request{Op: "on"}); r.Error != "" || count("on") != 1 {
		t.Fatalf("on again: %+v, %v", r, ops)
	}
	if r := do(bridge.Request{Op: "off"}); r.Error != "" || r.Status.Running {
		t.Fatalf("off: %+v", r)
	}
	refuse = true
	if r := do(bridge.Request{Op: "on"}); r.Error != "no server is selected" {
		t.Fatalf("a refused start: %+v", r)
	}
}

func TestControlTakesTurns(t *testing.T) {
	var mu sync.Mutex
	busy, most := 0, 0
	do := controlled(t, "", func(req bridge.Request) bridge.Reply {
		if req.Op != "port" {
			return bridge.Reply{Status: &bridge.Status{}}
		}
		mu.Lock()
		busy++
		most = max(most, busy)
		mu.Unlock()
		time.Sleep(2 * time.Millisecond)
		mu.Lock()
		busy--
		mu.Unlock()
		return bridge.Reply{}
	})
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() { do(bridge.Request{Op: "port", Text: "7890"}) })
	}
	all.Wait()
	if most != 1 {
		t.Errorf("%d changes at once", most)
	}
}

// A setting the tunnel runs with is a change: what runs is read again after
// it, so that the window shows what came of it.
func TestControlReadsWhatRunsAfterASetting(t *testing.T) {
	for _, op := range []string{"select", "port", "protect", "lan", "share", "auth", "dns"} {
		read := make(chan struct{}, 8)
		do := controlled(t, "", func(req bridge.Request) bridge.Reply {
			if req.Op == "status" {
				read <- struct{}{}
			}
			return bridge.Reply{Status: &bridge.Status{}}
		})
		do(bridge.Request{Op: op, Text: "on"})
		select {
		case <-read:
		case <-time.After(3 * time.Second):
			t.Errorf("%s: the status was not read again", op)
		}
	}
}

// A portable copy and an installed one keep data of their own: a command for
// one is not done in the other.
func TestControlRefusesOtherData(t *testing.T) {
	do := controlled(t, "/elsewhere", func(req bridge.Request) bridge.Reply {
		t.Errorf("%s was done", req.Op)
		return bridge.Reply{}
	})
	if r := do(bridge.Request{Op: "remove", Server: "x"}); r.Error != otherStore {
		t.Errorf("%+v", r)
	}
}

// Two commands at once: what is told last is what is so.
func TestTurnsDoNotOvertake(t *testing.T) {
	var mu sync.Mutex
	running := false
	var starts int
	do := controlled(t, "", func(req bridge.Request) bridge.Reply {
		time.Sleep(time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		switch req.Op {
		case "on":
			starts++
			running = true
		case "off":
			running = false
		}
		return bridge.Reply{Status: &bridge.Status{Running: running, Captured: running}}
	})
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			if r := do(bridge.Request{Op: "on"}); !r.Status.Running {
				t.Errorf("on said %+v", r.Status)
			}
		})
	}
	all.Wait()
	if starts != 1 {
		t.Errorf("started %d times", starts)
	}
	all.Go(func() { do(bridge.Request{Op: "on"}) })
	all.Go(func() {
		if r := do(bridge.Request{Op: "off"}); r.Status.Running {
			t.Errorf("off said %+v", r.Status)
		}
	})
	all.Wait()
}
