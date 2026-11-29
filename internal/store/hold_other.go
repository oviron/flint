//go:build !windows

package store

import (
	"errors"
	"os"
	"syscall"
)

// lockFile waits until f is this program's alone. Each Hold opens the file
// anew, so two holds of one program wait for each other too.
func lockFile(f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
