package agent

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oviron/flint/internal/bridge"
	"github.com/oviron/flint/internal/model"
	"github.com/oviron/flint/internal/telemetry"
)

// The window's actions about crash reports reach the reporter, and their
// errors read in the window's language. Nothing here may send: the only
// consent given is not to.
func TestTelemetryActions(t *testing.T) {
	m := model.New("ru")
	m.Call = func(r bridge.Request) bridge.Reply {
		return bridge.Reply{Status: &bridge.Status{}}
	}
	r := &telemetry.Reporter{Dir: t.TempDir(), Lang: "ru", Version: "1.2.3", Channel: "dev"}
	a := &Agent{Model: m, Telemetry: r}
	a.App = func() App { return App{Lang: "ru", Telemetry: a.TelemetryState()} }
	r.Changed = a.Changed
	r.Start()
	events := make(chan Event, 100)
	send, stop := a.Local(func(b []byte) {
		var e Event
		if err := json.Unmarshal(b, &e); err != nil {
			t.Error(err)
		}
		events <- e
	})
	defer stop()
	var last *telemetry.State
	ask := func(id int, m Message) string {
		t.Helper()
		m.ID = id
		b, _ := json.Marshal(m)
		send(b)
		for {
			select {
			case e := <-events:
				if e.Event == "model" {
					last = e.App.Telemetry
					continue
				}
				if e.ID != id {
					t.Fatalf("reply %+v", e)
				}
				return e.Reply.Error
			case <-time.After(3 * time.Second):
				t.Fatalf("no reply to %s", m.Action)
			}
		}
	}
	no := false
	if err := ask(1, Message{Action: "consent", Crashes: &no, Stats: &no}); err != "" {
		t.Fatal(err)
	}
	if s := r.State(); !s.Asked || s.Crashes || s.Stats {
		t.Fatalf("state %+v", s)
	}
	r.Record(telemetry.Record{Process: "core", Kind: "exit", Type: "SIGSEGV", Summary: "ended by SIGSEGV"})
	if p := r.State().Pending; len(p) != 1 {
		t.Fatalf("pending %+v", p)
	}
	if err := ask(2, Message{Action: "discardCrashes"}); err != "" {
		t.Fatal(err)
	}
	if last == nil || len(last.Pending) != 0 || !last.Enabled {
		t.Fatalf("the window was shown %+v", last)
	}
	if err := ask(3, Message{Action: "clearTelemetry"}); err != "" {
		t.Fatal(err)
	}
	if err := ask(4, Message{Action: "sendCrashes"}); err != "" {
		t.Fatal(err)
	}
	if err := ask(5, Message{Action: "report", Text: " "}); err != "Сообщение пустое" && err != "сообщение пустое" {
		t.Fatalf("report: %q", err)
	}
}

// A host without a reporter refuses the actions instead of losing them.
func TestTelemetryRefused(t *testing.T) {
	m := model.New("en")
	m.Call = func(r bridge.Request) bridge.Reply { return bridge.Reply{} }
	a := &Agent{Model: m, App: func() App { return App{} }}
	replies := make(chan Event, 10)
	send, stop := a.Local(func(b []byte) {
		var e Event
		json.Unmarshal(b, &e)
		if e.Event == "reply" {
			replies <- e
		}
	})
	defer stop()
	send([]byte(`{"id":1,"action":"consent","crashes":true}`))
	select {
	case e := <-replies:
		if e.Reply.Error == "" {
			t.Fatal("taken")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no reply")
	}
}
