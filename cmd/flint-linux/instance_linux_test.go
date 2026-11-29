package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/oviron/flint/internal/agent"
)

// The first start holds the socket, closed to others from the start; a second
// start is told so and reaches the first through it. A socket left behind is
// replaced by the next holder of the lock.
func TestClaim(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	defer func(f *os.File) { lock = f }(lock)
	l, socket, err := claim()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for path, want := range map[string]os.FileMode{filepath.Dir(socket): 0o700, socket: 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%s: %v, want %v", path, info.Mode().Perm(), want)
		}
	}
	first := lock

	_, again, err := claim()
	var running *runningError
	if !errors.As(err, &running) || again != socket {
		t.Fatalf("second claim: %v %q", err, again)
	}
	got := make(chan agent.Message, 1)
	// answer takes one action and answers it with reply, or closes without
	// a word when reply is empty, as a Flint that quits does.
	answer := func(reply string) {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var m agent.Message
		if line, err := bufio.NewReader(conn).ReadBytes('\n'); err == nil && json.Unmarshal(line, &m) == nil {
			got <- m
			if reply != "" {
				conn.Write([]byte(fmt.Sprintf(`{"id":%d,"event":"reply","reply":%s}`+"\n", m.ID, reply)))
			}
		}
	}
	exe, _ := os.Executable()
	go answer(`{}`)
	if err := passOn(socket, filepath.Dir(exe), agentAction(false, "log", "")); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m.Action != "open" || m.Page != "log" {
		t.Fatalf("passed on %+v", m)
	}
	// A Flint that is quitting refuses, or goes before it answers: this
	// start is to wait and take its place.
	for _, reply := range []string{`{"error":"Flint is quitting"}`, ""} {
		go answer(reply)
		if err := passOn(socket, filepath.Dir(exe), agentAction(true, "", "")); !errors.Is(err, errNotListening) {
			t.Fatalf("answered %q: %v", reply, err)
		}
		<-got
	}
	if err := passOn(socket, "/elsewhere", agentAction(true, "", "")); err == nil {
		t.Fatal("a copy from another folder was brought up")
	}

	// A Flint that starts again as a new version takes the lock over.
	// Dup the fd so two *os.File objects never alias the same fd number
	// (otherwise GC finalization of the first closes a reused fd later).
	fdStr, err := keepLock()
	if err != nil {
		t.Fatal(err)
	}
	fdNum, err := strconv.Atoi(fdStr)
	if err != nil {
		t.Fatal(err)
	}
	dupFD, err := unix.Dup(fdNum)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(lockEnv, strconv.Itoa(dupFD))
	l.Close()
	if l, _, err = claim(); err != nil || int(lock.Fd()) != dupFD {
		t.Fatalf("the lock was not taken over: %v", err)
	}
	if os.Getenv(lockEnv) != "" {
		t.Fatal("the descriptor is left for the children")
	}
	taken := lock

	// The holder is killed: its socket stays, its lock goes.
	l.(interface{ SetUnlinkOnClose(bool) }).SetUnlinkOnClose(false)
	l.Close()
	first.Close()
	taken.Close()
	l, _, err = claim()
	if err != nil {
		t.Fatalf("after the holder died: %v", err)
	}
	l.Close()
	lock.Close()
}

func TestQuoteExec(t *testing.T) {
	for path, want := range map[string]string{
		"/usr/lib/flint/flint":  `"/usr/lib/flint/flint"`,
		`/home/a b/100%/$x"y\z`: `"/home/a b/100%%/\\$x\\"y\\\\z"`,
	} {
		if got := quoteExec(path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
}

// The autostart entry is made and removed, and one the desktop turned off
// reads as off.
func TestLogin(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	h := &host{}
	if err := h.setLogin(true); err != nil || !h.login() {
		t.Fatalf("on: %v %v", err, h.login())
	}
	path, _ := autostartPath()
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("Hidden = true\n")
	f.Close()
	if h.login() {
		t.Fatal("an entry turned off reads as on")
	}
	if err := h.setLogin(false); err != nil || h.login() {
		t.Fatalf("off: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the entry stays: %v", err)
	}
}
