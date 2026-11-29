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

// startCommand is the Exec line that starts this copy in the panel.
func startCommand() string {
	exe, _ := os.Executable()
	return quoteExec(exe) + " --background"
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
	for _, line := range strings.Split(string(data), "\n") {
		key, value, _ := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch {
		case key == "Exec" && value == startCommand():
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
		tryExec() +
		"Exec=" + startCommand() + "\n" +
		"Icon=" + appID + "\n" +
		"Terminal=false\n" +
		"NoDisplay=true\n" +
		"X-GNOME-Autostart-enabled=true\n"
	return os.WriteFile(path, []byte(entry), 0o644)
}

// keepLogin adds the program to try to an entry that starts this copy and
// was written before entries named it: such an entry outlives the package.
// The rest of the entry stays as the person may have changed it.
func (h *host) keepLogin() {
	path, err := autostartPath()
	if err != nil || !h.login() {
		return
	}
	// A link is someone's own arrangement, such as dotfiles: it stays a link.
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "\nTryExec=") {
		return
	}
	group := "[Desktop Entry]\n"
	at := strings.Index(string(data), group)
	if at < 0 {
		return
	}
	at += len(group)
	entry := string(data[:at]) + tryExec() + string(data[at:])
	tmp := path + ".tmp"
	if os.WriteFile(tmp, []byte(entry), 0o644) == nil {
		_ = os.Rename(tmp, path)
	}
}

// tryExec is the line that has the desktop pass over the entry once the
// program is gone: the desktops skip an entry whose TryExec is not there.
func tryExec() string {
	exe, _ := os.Executable()
	return "TryExec=" + strings.ReplaceAll(exe, `\`, `\\`) + "\n"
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
