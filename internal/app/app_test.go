package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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

// What is kept is what runs: a change another program applied after this one
// is not saved over it, and one that cannot be saved does not run.
func TestKeptIsWhatRuns(t *testing.T) {
	st := open(t)
	if _, err := Import(st, "default", "hy2://p@a.example:443#one\n"); err != nil {
		t.Fatal(err)
	}
	view, err := Snapshot(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := Select(st, view.Servers[0].ID, ""); err != nil {
		t.Fatal(err)
	}

	var runs helper.Request
	// What a status read after the apply says of the revision: the one
	// applied, a later one, or none, as when the core fell over meanwhile.
	later, none, applied := false, false, false
	callHelper = func(req helper.Request, _ time.Duration) (helper.Status, error) {
		if req.Op == helper.OpApply {
			runs, applied = req, true
		}
		status := helper.Status{Running: true, Port: runs.Port, Revision: runs.Revision}
		if req.Op == helper.OpStatus && applied {
			applied = false
			switch {
			case later:
				status.Revision++
			case none:
				status = helper.Status{}
			}
		}
		return status, nil
	}
	t.Cleanup(func() { callHelper = helper.Call })
	port := func() int {
		state, err := st.Load()
		if err != nil {
			t.Fatal(err)
		}
		return state.LocalPort()
	}

	later = true
	if err := SetPort(st, 7891); err == nil {
		t.Fatal("a change overtaken by another was reported as kept")
	}
	if port() != store.DefaultPort {
		t.Fatalf("kept port %d of the overtaken change", port())
	}

	later, none = false, true
	if err := SetPort(st, 7892); err != nil {
		t.Fatal(err)
	}
	if port() != 7892 {
		t.Fatalf("kept port %d, want 7892: no newer change ran", port())
	}

	// A folder without the right to write is no such folder on Windows.
	if runtime.GOOS == "windows" {
		return
	}
	none = false
	dir := filepath.Dir(st.CoreDir())
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if err := SetPort(st, 7893); err == nil {
		t.Fatal("a change that cannot be saved was reported as kept")
	}
	if port() != 7892 || runs.Port != 7892 {
		t.Fatalf("kept port %d, runs port %d: a change that cannot be saved ran", port(), runs.Port)
	}
}
