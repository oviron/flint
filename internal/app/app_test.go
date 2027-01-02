package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flint-proxy/flint/internal/helper"
	"github.com/flint-proxy/flint/internal/ingest"
	"github.com/flint-proxy/flint/internal/policy"
	"github.com/flint-proxy/flint/internal/store"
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
		"share":   func() error { return SetShare(st, true) },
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

// supervisor stands in for what runs the core: it takes a config, or refuses
// one, and turns off. pause, when set, holds an apply that it took before the
// answer goes back.
type supervisor struct {
	mu       sync.Mutex
	runs     helper.Request
	on       bool
	accepted []helper.Request
	refuse   func(helper.Request) bool
	pause    func(helper.Request)
}

func (s *supervisor) call(req helper.Request, _ time.Duration) (helper.Status, error) {
	s.mu.Lock()
	switch req.Op {
	case helper.OpApply:
		if s.refuse != nil && s.refuse(req) {
			s.mu.Unlock()
			return s.status(), errors.New("refused")
		}
		s.runs, s.on = req, true
		s.accepted = append(s.accepted, req)
	case helper.OpStop:
		s.runs, s.on = helper.Request{}, false
	}
	status, pause := s.status(), s.pause
	s.mu.Unlock()
	if req.Op == helper.OpApply && pause != nil {
		pause(req)
	}
	return status, nil
}

func (s *supervisor) status() helper.Status {
	return helper.Status{Running: s.on, Port: s.runs.Port, Policy: s.runs.Policy, Revision: s.runs.Revision}
}

func (s *supervisor) last() helper.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepted[len(s.accepted)-1]
}

func connected(t *testing.T) (*store.Store, *supervisor) {
	t.Helper()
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
	sup := &supervisor{}
	callHelper = sup.call
	t.Cleanup(func() { callHelper = helper.Call })
	if _, err := On(st); err != nil {
		t.Fatal(err)
	}
	return st, sup
}

// Two programs on one store: a change of one, the port, and meanwhile the
// other changes the port too and turns the tunnel off. What is kept is what
// was taken last, whatever the order.
func TestTwoProgramsKeepWhatRanLast(t *testing.T) {
	st, sup := connected(t)
	other, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	otherDone := make(chan error, 1)
	sup.pause = func(req helper.Request) {
		if req.Port != 7891 {
			return
		}
		// The other program goes while this one waits on its answer. Held
		// out, it waits instead, and this one goes on in a while.
		go func() {
			err := SetPort(other, 7892)
			if err == nil {
				_, err = Off()
			}
			otherDone <- err
		}()
		select {
		case err := <-otherDone:
			otherDone <- err
		case <-time.After(100 * time.Millisecond):
		}
	}
	if err := SetPort(st, 7891); err != nil {
		t.Fatal(err)
	}
	if err := <-otherDone; err != nil {
		t.Fatal(err)
	}
	state, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if last := sup.last(); state.LocalPort() != last.Port {
		t.Fatalf("kept port %d, but the last taken was %d", state.LocalPort(), last.Port)
	}
}

// Turning off does not wait for a program that holds the store.
func TestOffDoesNotWait(t *testing.T) {
	st, sup := connected(t)
	release, err := st.Hold()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	done := make(chan error, 1)
	go func() {
		_, err := Off()
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("turning off waited for the store")
	}
	sup.mu.Lock()
	defer sup.mu.Unlock()
	if sup.on {
		t.Fatal("still on")
	}
}

// A change that cannot be saved does not run.
func TestUnsavedChangeDoesNotRun(t *testing.T) {
	// A folder without the right to write is no such folder on Windows.
	if runtime.GOOS == "windows" {
		t.Skip("a folder cannot be made read-only on Windows")
	}
	st, sup := connected(t)
	dir := filepath.Dir(st.CoreDir())
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if err := SetPort(st, 7893); err == nil {
		t.Fatal("a change that cannot be saved was reported as kept")
	}
	if port := sup.last().Port; port != store.DefaultPort {
		t.Fatalf("runs port %d: a change that cannot be saved ran", port)
	}
}

// An edit of the policy in use that what runs refuses is not kept; an edit of
// another policy is kept at once.
func TestRefusedPolicyIsNotKept(t *testing.T) {
	st, sup := connected(t)
	const old, edited, broken = "MATCH,PROXY\n", "DOMAIN-SUFFIX,example.com,DIRECT\nMATCH,PROXY\n", "DOMAIN-SUFFIX,refused.example,DIRECT\nMATCH,PROXY\n"
	if err := WritePolicy(st, "mine", old); err != nil {
		t.Fatal(err)
	}
	if err := Select(st, "", "mine"); err != nil {
		t.Fatal(err)
	}
	sup.refuse = func(req helper.Request) bool { return strings.Contains(strings.Join(req.Rules, " "), "refused") }

	for _, write := range []func() error{
		func() error { return WritePolicy(st, "mine", broken) },
		func() error {
			return WritePolicyLists(st, "mine", policy.Lists{Direct: []string{"refused.example"}, Rest: "PROXY"})
		},
	} {
		if err := write(); err == nil {
			t.Fatal("refused rules were reported as kept")
		}
		if text, _ := st.PolicyText("mine"); text != old {
			t.Fatalf("kept %q", text)
		}
	}
	// The next change applies what is kept, not the refused rules.
	if err := SetLAN(st, true); err != nil {
		t.Fatal(err)
	}
	if rules := strings.Join(sup.last().Rules, " "); strings.Contains(rules, "refused") {
		t.Fatalf("the next change applied the refused rules: %s", rules)
	}

	if err := WritePolicy(st, "mine", edited); err != nil {
		t.Fatal(err)
	}
	if text, _ := st.PolicyText("mine"); text != edited {
		t.Fatalf("kept %q", text)
	}
	if !strings.Contains(strings.Join(sup.last().Rules, " "), "example.com") {
		t.Fatal("what runs did not take the new rules")
	}

	// A tunnel by another policy, as of another store on the same helper,
	// does not take the rules: they are only kept.
	sup.mu.Lock()
	sup.runs.Policy = "theirs"
	taken := len(sup.accepted)
	sup.mu.Unlock()
	if err := WritePolicy(st, "mine", old); err != nil {
		t.Fatal(err)
	}
	if text, _ := st.PolicyText("mine"); text != old || len(sup.accepted) != taken {
		t.Fatalf("kept %q, applied %d more", text, len(sup.accepted)-taken)
	}

	// A policy not in use is kept as it is: nothing runs by it.
	if err := WritePolicy(st, "other", broken); err != nil {
		t.Fatal(err)
	}
	if text, _ := st.PolicyText("other"); text != broken {
		t.Fatalf("kept %q", text)
	}
}

func TestImportWeakCipherWarningNonBlocking(t *testing.T) {
	st := open(t)
	ssWeak := "ss://" + "YWVzLTEyOC1nY206cGFzcw" + "@s.example:8388#weak-ss\n"
	ssStrong := "ss://" + "YWVzLTI1Ni1nY206cGFzcw" + "@s2.example:8388#strong-ss\n"
	res, err := Import(st, "default", ssWeak+ssStrong)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Imported) != 2 || len(res.Failed) != 0 {
		t.Fatalf("expected 2 imported and 0 failed, got %+v", res)
	}
	if len(res.Warnings) != 1 || res.Warnings[0].Name != "weak-ss" {
		t.Fatalf("expected 1 warning for weak-ss, got %+v", res.Warnings)
	}
	if res.Imported[0].Warning == "" || res.Imported[1].Warning != "" {
		t.Fatalf("unexpected per-server warnings: %+v", res.Imported)
	}
}

// Sharing goes to what runs, and is kept only once it is taken; a backup
// carries it.
func TestShareRunsAndIsBackedUp(t *testing.T) {
	st, sup := connected(t)
	if err := SetShare(st, true); err != nil {
		t.Fatal(err)
	}
	if !sup.last().Share {
		t.Fatalf("what runs was not asked to share: %+v", sup.last())
	}
	if view, err := Snapshot(st); err != nil || !view.Share {
		t.Fatalf("view %+v, %v", view, err)
	}
	sup.mu.Lock()
	sup.refuse = func(req helper.Request) bool { return !req.Share }
	sup.mu.Unlock()
	if err := SetShare(st, false); err == nil {
		t.Fatal("the refused change was accepted")
	}
	if state, _ := st.Load(); !state.Share {
		t.Fatal("a refused change was kept")
	}

	path := filepath.Join(t.TempDir(), "backup.json")
	if err := WriteBackup(st, path); err != nil {
		t.Fatal(err)
	}
	sup.mu.Lock()
	sup.refuse = nil
	sup.mu.Unlock()
	if _, err := Off(); err != nil {
		t.Fatal(err)
	}
	if err := SetShare(st, false); err != nil {
		t.Fatal(err)
	}
	if err := ReadBackup(st, path); err != nil {
		t.Fatal(err)
	}
	if state, _ := st.Load(); !state.Share {
		t.Fatal("the backup lost sharing")
	}
}

func TestSetGroupAndEmptyClashImport(t *testing.T) {
	st := open(t)
	if _, err := Import(st, "default", "proxies: []\n"); err == nil {
		t.Fatal("expected error importing empty proxies: []")
	}

	res1, err := Import(st, "default", "hy2://p@a.example:443#Alpha\nhy2://p@b.example:443#Beta\n")
	if err != nil {
		t.Fatal(err)
	}
	res2, err := Import(st, "Work", "hy2://p@c.example:443#Alpha\n")
	if err != nil {
		t.Fatal(err)
	}
	idA := res1.Imported[0].ID
	idB := res1.Imported[1].ID
	idWorkAlpha := res2.Imported[0].ID

	if err := Select(st, idA, ""); err != nil {
		t.Fatal(err)
	}

	// Move both manual servers to Work: colliding Alpha becomes Alpha (2), IDs & Selected preserved.
	if err := SetGroup(st, []string{idA, idB}, "Work"); err != nil {
		t.Fatal(err)
	}
	view, err := Snapshot(st)
	if err != nil {
		t.Fatal(err)
	}
	if view.Selected != idA {
		t.Fatalf("selected changed: got %q, want %q", view.Selected, idA)
	}
	byID := map[string]Server{}
	for _, s := range view.Servers {
		byID[s.ID] = s
	}
	if byID[idA].Group != "Work" || byID[idA].Name != "Alpha (2)" {
		t.Fatalf("unexpected idA after move: %+v", byID[idA])
	}
	if byID[idB].Group != "Work" || byID[idB].Name != "Beta" {
		t.Fatalf("unexpected idB after move: %+v", byID[idB])
	}
	if byID[idWorkAlpha].Group != "Work" || byID[idWorkAlpha].Name != "Alpha" {
		t.Fatalf("unexpected idWorkAlpha after move: %+v", byID[idWorkAlpha])
	}

	// Moving to own current group is a no-op.
	if err := SetGroup(st, []string{idB}, "Work"); err != nil {
		t.Fatal(err)
	}
	view, _ = Snapshot(st)
	for _, s := range view.Servers {
		if s.ID == idB && s.Name != "Beta" {
			t.Fatalf("moving to same group renamed server to %q", s.Name)
		}
	}

	// Empty group string returns server to "default".
	if err := SetGroup(st, []string{idB}, "  "); err != nil {
		t.Fatal(err)
	}
	view, _ = Snapshot(st)
	for _, s := range view.Servers {
		if s.ID == idB && s.Group != "default" {
			t.Fatalf("expected group default, got %q", s.Group)
		}
	}

	// Subscription-owned servers and subscription group names are refused.
	if err := st.Update(func(state *store.State) error {
		state.Subscriptions = append(state.Subscriptions, store.Subscription{Name: "SubOne", URL: "https://sub.example/list"})
		state.Put("SubOne", ingest.Server{Name: "SubNode", Proxy: map[string]any{"type": "hy2", "server": "s.example", "port": 443, "password": "pw"}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := SetGroup(st, []string{idA}, "SubOne"); err == nil {
		t.Fatal("expected refusal when targeting a subscription name")
	}
	view, _ = Snapshot(st)
	var subServerID string
	for _, s := range view.Servers {
		if s.Group == "SubOne" {
			subServerID = s.ID
			break
		}
	}
	if err := SetGroup(st, []string{subServerID}, "Work"); err == nil {
		t.Fatal("expected refusal when moving a subscription server")
	}
}
