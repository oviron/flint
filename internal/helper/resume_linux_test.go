package helper

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestATunnelLeftForTheNextHelperComesBack(t *testing.T) {
	s, g := guarded(t)
	s.ResumePath = filepath.Join(t.TempDir(), "resume")
	if err := s.do(protected("first", 1)); err != nil {
		t.Fatal(err)
	}
	s.Leave()
	if info, err := os.Stat(s.ResumePath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("left %v, %v", info, err)
	}
	if !g.Holding() {
		t.Fatalf("the guard came off: %v", g.view().log)
	}
	// The helper started next, as after an upgrade, runs it again and takes
	// the file away.
	next := supervisor(t, true)
	next.Guard, next.TunName, next.ResumePath = g, s.TunName, s.ResumePath
	next.Init()
	waitFor(t, "the tunnel back", func() bool { return next.Status().Running })
	if st := next.Status(); st.Server != "first" || st.Guard != GuardFull {
		t.Fatalf("got %+v", st)
	}
	if _, err := os.Stat(s.ResumePath); !os.IsNotExist(err) {
		t.Fatalf("the file stays: %v", err)
	}
	// Turned off, nothing is left for the one after.
	next.Stop()
	next.Leave()
	if _, err := os.Stat(s.ResumePath); !os.IsNotExist(err) {
		t.Fatalf("an idle helper left a tunnel: %v", err)
	}
}

func TestAnOldOrOpenResumeFileIsNotTaken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume")
	write := func(left time.Time, mode os.FileMode) {
		data, _ := json.Marshal(resume{Left: left, Request: protected("first", 1)})
		_ = os.Remove(path)
		if err := os.WriteFile(path, data, mode); err != nil {
			t.Fatal(err)
		}
		_ = os.Chmod(path, mode)
	}
	s := supervisor(t, true)
	s.ResumePath = path
	write(time.Now().Add(-time.Hour), 0o600)
	if _, ok := s.takeResume(); ok {
		t.Fatal("a tunnel left an hour ago was taken")
	}
	write(time.Now(), 0o644)
	if _, ok := s.takeResume(); ok {
		t.Fatal("a file others may read was taken")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a file refused stays: %v", err)
	}
	write(time.Now(), 0o600)
	if req, ok := s.takeResume(); !ok || req.Server.Name != "first" {
		t.Fatalf("a fresh file was not taken: %+v", req)
	}
}

func TestAResumeIsNotTakenForAnotherUserOrAfterAStop(t *testing.T) {
	s, g := guarded(t)
	s.UserUID = 1000
	s.ResumePath = filepath.Join(t.TempDir(), "resume")
	if err := s.do(protected("first", 1)); err != nil {
		t.Fatal(err)
	}
	s.Leave()
	// Installed again for someone else.
	next := supervisor(t, true)
	next.Guard, next.TunName, next.ResumePath, next.UserUID = g, s.TunName, s.ResumePath, 1001
	if _, ok := next.takeResume(); ok {
		t.Fatal("another user's tunnel was taken")
	}

	// An order to stop that reaches the helper after it left wins.
	s, _ = guarded(t)
	s.ResumePath = filepath.Join(t.TempDir(), "resume")
	if err := s.do(protected("first", 1)); err != nil {
		t.Fatal(err)
	}
	s.Leave()
	s.Stop()
	if _, err := os.Stat(s.ResumePath); !os.IsNotExist(err) {
		t.Fatalf("the stop left the tunnel to come back: %v", err)
	}
}
