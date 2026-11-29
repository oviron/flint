package agent

import (
	"bufio"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/oviron/flint/internal/app"
	"github.com/oviron/flint/internal/bridge"
	"github.com/oviron/flint/internal/model"
)

func TestWindow(t *testing.T) {
	m := model.New("en")
	m.Call = func(r bridge.Request) bridge.Reply {
		switch r.Op {
		case "snapshot":
			return bridge.Reply{View: &app.View{Selected: "a"}}
		case "status":
			return bridge.Reply{Status: &bridge.Status{Installed: true}}
		case "link":
			return bridge.Reply{Link: "vless://" + r.Server}
		}
		return bridge.Reply{}
	}
	opened := make(chan string, 1)
	a := &Agent{Model: m, App: func() App { return App{Lang: "en"} }, Open: func(p, _ string) error { opened <- p; return nil }}
	ours, theirs := net.Pipe()
	go a.serve(theirs)
	defer ours.Close()
	enc := json.NewEncoder(ours)
	in := bufio.NewScanner(ours)
	next := func() Event {
		t.Helper()
		ours.SetReadDeadline(time.Now().Add(3 * time.Second))
		if !in.Scan() {
			t.Fatalf("no event: %v", in.Err())
		}
		var e Event
		if err := json.Unmarshal(in.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		return e
	}
	go enc.Encode(Message{Action: "hello"})
	m.Refresh()
	loaded := false
	for !loaded {
		e := next()
		loaded = e.Event == "model" && e.Model.Loaded && e.Model.View.Selected == "a"
	}
	go enc.Encode(Message{ID: 7, Action: "aside", Request: &bridge.Request{Op: "link", Server: "x"}})
	for {
		e := next()
		if e.Event == "reply" {
			if e.ID != 7 || e.Reply.Link != "vless://x" {
				t.Fatalf("reply %+v", e)
			}
			break
		}
	}
	go enc.Encode(Message{Action: "open", Page: "settings"})
	select {
	case p := <-opened:
		if p != "settings" {
			t.Fatal(p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("not opened")
	}
}

// A window in the process hears the state before the reply that changed it,
// and actions the host does itself are refused, not lost.
func TestLocal(t *testing.T) {
	m := model.New("en")
	m.Call = func(r bridge.Request) bridge.Reply {
		switch r.Op {
		case "import":
			return bridge.Reply{View: &app.View{Selected: r.Text}}
		case "status":
			return bridge.Reply{Status: &bridge.Status{Installed: true}}
		}
		return bridge.Reply{}
	}
	a := &Agent{Model: m, App: func() App { return App{Lang: "en"} }}
	events := make(chan Event, 100)
	send, stop := a.Local(func(b []byte) {
		var e Event
		if err := json.Unmarshal(b, &e); err != nil {
			t.Error(err)
		}
		events <- e
	})
	defer stop()
	next := func() Event {
		t.Helper()
		select {
		case e := <-events:
			return e
		case <-time.After(3 * time.Second):
			t.Fatal("no event")
		}
		return Event{}
	}
	for i := range 20 {
		text := string(rune('a' + i))
		b, _ := json.Marshal(Message{ID: i + 1, Action: "do", Request: &bridge.Request{Op: "import", Text: text}})
		send(b)
		seen := ""
		for {
			e := next()
			if e.Event == "model" {
				seen = e.Model.View.Selected
				continue
			}
			if e.ID != i+1 {
				t.Fatalf("reply %+v", e)
			}
			break
		}
		if seen != text {
			t.Fatalf("reply %d came before its state: saw %q", i+1, seen)
		}
	}
	send([]byte(`{"id":99,"action":"quit"}`))
	for {
		e := next()
		if e.Event == "reply" {
			if e.ID != 99 || e.Reply.Error == "" {
				t.Fatalf("quit: %+v", e)
			}
			break
		}
	}
}

// A line up to the limit is read; a longer one ends the connection instead of
// growing without end.
func TestLongLine(t *testing.T) {
	defer func(n int) { maxLine = n }(maxLine)
	maxLine = 4096
	a := &Agent{Model: model.New("en"), App: func() App { return App{} }}
	ours, theirs := net.Pipe()
	go a.serve(theirs)
	defer ours.Close()
	in := bufio.NewScanner(ours)
	line := func(pad int) []byte {
		b, _ := json.Marshal(Message{ID: 1, Action: "nothing", Server: strings.Repeat("x", pad)})
		return append(b, '\n')
	}
	ours.SetDeadline(time.Now().Add(3 * time.Second))
	go ours.Write(line(maxLine - 100))
	if !in.Scan() {
		t.Fatalf("no reply: %v", in.Err())
	}
	var e Event
	if err := json.Unmarshal(in.Bytes(), &e); err != nil || e.ID != 1 {
		t.Fatalf("reply %s", in.Bytes())
	}
	go ours.Write(line(maxLine))
	if in.Scan() {
		t.Fatalf("answered a line over the limit: %s", in.Bytes())
	}
	if err := in.Err(); err != nil {
		t.Fatalf("not closed: %v", err)
	}
}

// The startup token of a second start reaches the host, and from it the
// window, so the window may come forward on Wayland.
func TestOpenToken(t *testing.T) {
	m := model.New("en")
	m.Call = func(r bridge.Request) bridge.Reply { return bridge.Reply{} }
	type open struct{ page, token string }
	opened := make(chan open, 1)
	a := &Agent{Model: m, App: func() App { return App{} }, Open: func(p, tok string) error { opened <- open{p, tok}; return nil }}
	ours, theirs := net.Pipe()
	go a.serve(theirs)
	defer ours.Close()
	ours.SetDeadline(time.Now().Add(3 * time.Second))
	go ours.Write([]byte(`{"id":1,"action":"hello"}` + "\n" + `{"action":"open","page":"log","token":"t-1"}` + "\n"))
	select {
	case o := <-opened:
		if o != (open{"log", "t-1"}) {
			t.Fatalf("opened %+v", o)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("not opened")
	}
	go a.Activate("settings", "t-2")
	in := bufio.NewScanner(ours)
	for in.Scan() {
		var e Event
		json.Unmarshal(in.Bytes(), &e)
		if e.Event == "activate" {
			if e.Page != "settings" || e.Token != "t-2" {
				t.Fatalf("activate %+v", e)
			}
			return
		}
	}
	t.Fatalf("no activate: %v", in.Err())
}

// A host that quits takes nothing more: a second start that asked is told,
// and so goes on to take its place. One that stays says it took the action.
func TestAClosedAgentRefuses(t *testing.T) {
	m := model.New("en")
	m.Call = func(r bridge.Request) bridge.Reply { return bridge.Reply{} }
	opened := make(chan string, 2)
	hellos := make(chan struct{}, 1)
	a := &Agent{Model: m, App: func() App { return App{} },
		Open:  func(p, tok string) error { opened <- p; return nil },
		Hello: func() { hellos <- struct{}{} }}
	ask := func(m Message) error {
		ours, theirs := net.Pipe()
		go a.serve(theirs)
		return Ask(ours, m, 3*time.Second)
	}
	if err := ask(Message{Action: "open", Page: "log"}); err != nil || <-opened != "log" {
		t.Fatalf("open: %v", err)
	}
	if err := ask(Message{Action: "refresh"}); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	// A window that says hello while the agent is open is told to the host.
	ours, theirs := net.Pipe()
	go a.serve(theirs)
	go ours.Write([]byte(`{"action":"hello"}` + "\n"))
	select {
	case <-hellos:
	case <-time.After(3 * time.Second):
		t.Fatal("no hello")
	}
	ours.Close()
	// A hung peer that never answers fails Ask on timeout instead of succeeding.
	ours, theirs = net.Pipe()
	go bufio.NewReader(theirs).ReadBytes('\n')
	if err := Ask(ours, Message{Action: "refresh"}, 100*time.Millisecond); err == nil {
		t.Fatal("Ask succeeded despite timeout")
	}
	theirs.Close()
	a.Close()
	if err := ask(Message{Action: "open", Page: "log"}); err == nil || len(opened) != 0 {
		t.Fatalf("a closed agent took open: %v", err)
	}
	if err := ask(Message{Action: "hello"}); err == nil || len(hellos) != 0 {
		t.Fatalf("a closed agent took hello: %v", err)
	}
}
