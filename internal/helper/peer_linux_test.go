package helper

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOnlyTheServedUserGetsIn(t *testing.T) {
	for name, c := range map[string]struct {
		uid  int
		pass bool
	}{
		"the user":   {os.Getuid(), true},
		"a stranger": {os.Getuid() + 1, os.Getuid() == 0},
	} {
		path := filepath.Join(t.TempDir(), "s")
		l, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		guarded := OnlyFor(l, c.uid)
		got := make(chan bool, 1)
		go func() {
			conn, err := guarded.Accept()
			if err == nil {
				conn.Close()
			}
			got <- err == nil
		}()
		conn, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case passed := <-got:
			if passed != c.pass {
				t.Errorf("%s: let in: %v", name, passed)
			}
		case <-time.After(500 * time.Millisecond):
			// A refused connection is closed and Accept waits for the next one.
			if c.pass {
				t.Errorf("%s: not let in", name)
			}
			buf := make([]byte, 1)
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			if _, err := conn.Read(buf); err == nil {
				t.Errorf("%s: the refused connection stays open", name)
			}
		}
		conn.Close()
		l.Close()
	}
}
