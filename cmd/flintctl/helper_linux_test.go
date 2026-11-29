package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheServedUserIsWhoAsked(t *testing.T) {
	t.Setenv("PKEXEC_UID", "")
	t.Setenv("SUDO_UID", "")
	if got := servedUser(1001); got != 1001 {
		t.Fatalf("with neither pkexec nor sudo: %d", got)
	}
	t.Setenv("SUDO_UID", "1002")
	if got := servedUser(0); got != 1002 {
		t.Fatalf("through sudo without flag: %d", got)
	}
	if got := servedUser(1001); got != 1001 {
		t.Fatalf("through sudo with explicit -uid: %d", got)
	}
	t.Setenv("PKEXEC_UID", "1003")
	if got := servedUser(1001); got != 1003 {
		t.Fatalf("through pkexec: %d", got)
	}
	// Root is never the user served.
	t.Setenv("PKEXEC_UID", "0")
	t.Setenv("SUDO_UID", "0")
	if got := servedUser(0); got != 0 {
		t.Fatalf("got %d", got)
	}
}

func TestOnlyRootsFilesRunInPlace(t *testing.T) {
	mine := filepath.Join(t.TempDir(), "flint-helper")
	if err := os.WriteFile(mine, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 && rootOnly(mine) {
		t.Fatal("a file of the user counts as root's")
	}
	if !rootOnly("/") {
		t.Fatal("the root directory is root's")
	}
	if rootOnly("/tmp") {
		t.Fatal("a directory anyone may write to is not root's alone")
	}
}

func TestTheService(t *testing.T) {
	text := unit("/usr/lib/flint", 1000)
	for _, want := range []string{
		"ExecStart=/usr/lib/flint/flint-helper -uid 1000 -core /usr/lib/flint/flint-core\n",
		"KillMode=mixed\n",
		"Restart=always\n",
		"RuntimeDirectory=flint\n",
		"StandardError=append:/var/log/flint-helper.log\n",
		"WantedBy=multi-user.target\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
}
