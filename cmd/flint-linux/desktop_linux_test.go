package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An entry written before entries named the program to try gets the line,
// and keeps what the person changed in it.
func TestKeepLoginAddsTryExecAndKeepsTheRest(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := autostartPath()
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	old := "[Desktop Entry]\nType=Application\nName=Flint\nExec=" + startCommand() + "\nOnlyShowIn=KDE;\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &host{}
	h.keepLogin()
	data, _ := os.ReadFile(path)
	if got := string(data); !strings.HasPrefix(got, "[Desktop Entry]\n"+tryExec()) || !strings.HasSuffix(got, "OnlyShowIn=KDE;\n") || !h.login() {
		t.Fatalf("entry:\n%s", got)
	}
	// Once there, it is not added again.
	h.keepLogin()
	if again, _ := os.ReadFile(path); string(again) != string(data) {
		t.Fatalf("entry changed again:\n%s", again)
	}
	// An entry that is a link stays a link, and what it points at is not changed.
	target := filepath.Join(t.TempDir(), "flint.desktop")
	if err := os.WriteFile(target, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Remove(path)
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	h.keepLogin()
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced: %v", err)
	}
	if kept, _ := os.ReadFile(target); string(kept) != old {
		t.Fatalf("the linked entry changed:\n%s", kept)
	}
}
