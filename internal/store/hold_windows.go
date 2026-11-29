package store

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockFile waits until f is this program's alone. A lock belongs to the
// handle, so two holds of one program wait for each other too.
func lockFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, new(windows.Overlapped))
}
