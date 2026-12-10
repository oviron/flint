package crash

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTail(t *testing.T) {
	tail := NewTail(8)
	tail.Write([]byte("abc"))
	tail.Write([]byte("defgh"))
	if got := string(tail.Bytes()); got != "abcdefgh" {
		t.Fatal(got)
	}
	tail.Write([]byte("ij"))
	if got := string(tail.Bytes()); got != "cdefghij" {
		t.Fatal(got)
	}
	tail.Write([]byte("0123456789"))
	if got := string(tail.Bytes()); got != "23456789" {
		t.Fatal(got)
	}
}

func TestOwn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the helper's folder decides who reads on Windows")
	}
	dir := t.TempDir()
	// A file kept from before, readable by anyone.
	old := filepath.Join(dir, "crash-helper.log")
	os.WriteFile(old, []byte("x"), 0o644)
	for _, path := range []string{old, filepath.Join(dir, "crash.log")} {
		if err := Own(path, os.Getuid()); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", path, info.Mode(), err)
		}
	}
}
