package store

import (
	"os"
	"path/filepath"
)

// Hold keeps every other program on this store, and the rest of this one,
// from turning the tunnel on, off or to another setting until release is
// called: what runs and what is kept change as one step. The lock is a file
// in the data folder; the system lets go of it when the program ends.
func (s *Store) Hold() (release func(), err error) {
	f, err := os.OpenFile(filepath.Join(s.dir, "hold.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
