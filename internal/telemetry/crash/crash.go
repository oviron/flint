// Package crash leaves the record of a crash where the app finds it at its
// next start: the Go runtime's report of a fatal error in a file, and the
// last of what a child process wrote before it ended. It sends nothing and
// links nothing that does: the helper and the core use it too.
package crash

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"

	"github.com/oviron/flint/internal/build"
)

// maxFile is how large a crash file may grow before the program that writes
// it starts it anew.
const maxFile = 1 << 20

// Output makes the Go runtime write a fatal error of this program to path
// as well as to stderr; only Flint's own builds do. The file is appended to
// and readable by its owner alone, a file kept from before included: the
// helper gives root's files to the user it serves (Own).
func Output(path string) {
	const mode = 0o600
	if !build.Official() {
		return
	}
	if info, err := os.Stat(path); err == nil && info.Size() > maxFile {
		_ = os.Truncate(path, 0)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, mode)
	if err != nil {
		return
	}
	defer f.Close()
	_ = f.Chmod(mode)
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
}

// Own makes the crash file at path, if there is none, and gives it to the
// user uid, readable by them alone: the helper does so for its own file and
// the tunnel core's, which run as root and which the app reads as the user.
// A program of root's keeps writing to a file it does not own.
func Own(path string, uid int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Chown(uid, -1); err != nil {
		return err
	}
	return f.Chmod(0o600)
}

// Tail keeps the last bytes written to it: the end of a child's stderr,
// for the record of a crash.
type Tail struct {
	mu  sync.Mutex
	max int
	buf []byte
}

// NewTail keeps the last max bytes.
func NewTail(max int) *Tail { return &Tail{max: max} }

func (t *Tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(p)
	if len(p) >= t.max {
		p = p[len(p)-t.max:]
		t.buf = append(t.buf[:0], p...)
		return n, nil
	}
	if over := len(t.buf) + len(p) - t.max; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	t.buf = append(t.buf, p...)
	return n, nil
}

// Bytes is what is kept.
func (t *Tail) Bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.buf...)
}
