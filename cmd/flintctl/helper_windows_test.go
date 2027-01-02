package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveAllBut(t *testing.T) {
	base := filepath.Join(t.TempDir(), "base")
	keep := filepath.Join(base, "state", "keep.json")
	fill := func() {
		for _, f := range []string{keep, filepath.Join(base, "state", "other"), filepath.Join(base, "bin", "x")} {
			if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	there := func(path string) bool { _, err := os.Stat(path); return err == nil }
	fill()
	if err := removeAllBut(base, keep); err != nil {
		t.Fatal(err)
	}
	if !there(keep) || there(filepath.Join(base, "state", "other")) || there(filepath.Join(base, "bin")) {
		t.Fatal("not what was to stay")
	}
	fill()
	if err := removeAllBut(base, ""); err != nil || there(base) {
		t.Fatalf("still there, %v", err)
	}
}
