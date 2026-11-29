package app

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/oviron/flint/internal/helper"
	"github.com/oviron/flint/internal/store"
)

// A change that what runs refuses leaves no trace: the next change applies
// only itself, not the refused one.
func TestRefusedChangeIsNotKept(t *testing.T) {
	st := open(t)
	if _, err := Import(st, "default", "hy2://p@a.example:443#one\nhy2://p@b.example:443#two\n"); err != nil {
		t.Fatal(err)
	}
	view, err := Snapshot(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := Select(st, view.Servers[0].ID, ""); err != nil {
		t.Fatal(err)
	}

	running, refuse := true, false
	var applied []helper.Request
	callHelper = func(req helper.Request, _ time.Duration) (helper.Status, error) {
		switch {
		case req.Op == helper.OpStatus:
			return helper.Status{Running: running}, nil
		case req.Op == helper.OpApply && (refuse || req.Port == 7891):
			return helper.Status{Running: running}, errors.New("the local port is taken")
		case req.Op == helper.OpApply:
			applied = append(applied, req)
		}
		return helper.Status{Running: running}, nil
	}
	t.Cleanup(func() { callHelper = helper.Call })

	before, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := SetPort(st, 7891); err == nil {
		t.Fatal("the taken port was accepted")
	}
	refuse = true
	for name, set := range map[string]func() error{
		"lan":     func() error { return SetLAN(st, true) },
		"auth":    func() error { return SetAuth(st, "user:secret") },
		"dns":     func() error { return SetDNS(st, "https://1.1.1.1/dns-query") },
		"protect": func() error { return Protect(st, false) },
		"mode":    func() error { return SetMode(st, helper.ModeSystem) },
		"select":  func() error { return Select(st, view.Servers[1].ID, "") },
	} {
		if err := set(); err == nil {
			t.Fatalf("%s: the refused change was accepted", name)
		}
	}
	after, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("a refused change was kept:\nbefore %+v\nafter  %+v", before, after)
	}
	if len(applied) != 0 {
		t.Fatalf("applied %d requests", len(applied))
	}

	refuse = false
	if err := SetLAN(st, true); err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || applied[0].Port != store.DefaultPort || !applied[0].LAN {
		t.Fatalf("applied %+v, want the default port with the network open", applied)
	}
	if state, _ := st.Load(); state.LocalPort() != store.DefaultPort || !state.LAN {
		t.Fatalf("kept port %d, LAN %v", state.LocalPort(), state.LAN)
	}

	// With nothing running a change is only saved.
	running = false
	if err := SetPort(st, 7891); err != nil {
		t.Fatal(err)
	}
	if state, _ := st.Load(); state.LocalPort() != 7891 || len(applied) != 1 {
		t.Fatalf("port %d, applied %d", state.LocalPort(), len(applied))
	}
}
