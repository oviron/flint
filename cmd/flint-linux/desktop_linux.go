package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/oviron/flint/internal/build"
	"github.com/oviron/flint/internal/store"
	"github.com/oviron/flint/internal/update"
)

// autostartPath is the entry that starts Flint when the person signs in, as
// the desktops read it (XDG Autostart).
func autostartPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "autostart", appID+".desktop"), nil
}

// programPath returns this copy's path captured at startup, avoiding
// "/proc/self/exe ... (deleted)" if the binary was replaced during an upgrade.
func (h *host) programPath() string {
	if h.exe != "" {
		return h.exe
	}
	exe, _ := os.Executable()
	return exe
}

// startCommand is the Exec line that starts this copy in the panel.
func (h *host) startCommand() string {
	return quoteExec(h.programPath()) + " --background"
}

// quoteExec quotes a program path for the Exec key of a desktop entry: the
// argument quoted, then the value escaped as any string of the file.
func quoteExec(path string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range path {
		switch r {
		case '"', '`', '$', '\\':
			b.WriteByte('\\')
		}
		if r == '%' {
			b.WriteByte('%')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return strings.ReplaceAll(b.String(), `\`, `\\`)
}

// login says whether Flint starts with the session, from this place: the
// entry runs this copy, and the desktop's own settings have not turned it
// off.
func (h *host) login() bool {
	path, err := autostartPath()
	if err != nil {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	ours := false
	want := h.startCommand()
	for _, line := range strings.Split(string(data), "\n") {
		key, value, _ := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch {
		case key == "Exec" && value == want:
			ours = true
		case key == "Hidden" && value == "true", key == "X-GNOME-Autostart-enabled" && value == "false":
			return false
		}
	}
	return ours
}

func (h *host) setLogin(on bool) error {
	path, err := autostartPath()
	if err != nil {
		return err
	}
	if !on {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	entry := "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=Flint\n" +
		// Once the package is removed, the entry is passed over rather than
		// failing at every sign-in.
		"TryExec=" + strings.ReplaceAll(h.programPath(), `\`, `\\`) + "\n" +
		"Exec=" + h.startCommand() + "\n" +
		"Icon=" + appID + "\n" +
		"Terminal=false\n" +
		"NoDisplay=true\n" +
		"X-GNOME-Autostart-enabled=true\n"
	return os.WriteFile(path, []byte(entry), 0o644)
}

// startUpdater looks for new releases. Packages are installed by the
// system's package manager, so the app offers the release page and installs
// nothing itself.
func (h *host) startUpdater() {
	dir, err := store.Dir()
	if err != nil {
		return
	}
	u := &update.Updater{
		Current: build.Version,
		Release: build.Released(),
		// Releases come for every system; one is offered here only with a
		// package for this machine.
		Fits: func(version, name string) bool {
			// The names linux/build.sh gives.
			arch := runtime.GOARCH
			if arch == "amd64" {
				arch = "x64"
			}
			for _, ext := range []string{".deb", ".rpm", ".pkg.tar.zst"} {
				if name == "Flint-"+version+"-linux-"+arch+ext {
					return true
				}
			}
			return false
		},
		Dir:     dir,
		Lang:    h.lang,
		Proxy:   h.agent.LocalProxy,
		Changed: h.agent.Changed,
	}
	h.agent.Updater = u
	u.Start()
}

// updateNow opens the page of the release offered.
func (h *host) updateNow() {
	if u := h.agent.Updater; u != nil {
		if page := u.State().Page; page != "" {
			openURL(page)
		}
	}
}

// openURL opens an address in the person's browser.
func openURL(address string) {
	cmd := exec.Command("xdg-open", address)
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}
