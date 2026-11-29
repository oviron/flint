package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// NewSystemProxy returns nil: on Linux the system proxy is a setting of the
// user's desktop, which the app sets itself, and the helper runs the tunnel only.
func NewSystemProxy() SystemProxy { return nil }

// userSystemProxy is the proxy setting of the desktop the app runs in: GNOME
// keeps it in GSettings, KDE Plasma in kioslaverc. Programs of other desktops
// read no common setting, so there the mode is refused and the proxy mode,
// with programs pointed at the port by hand, is what is left.
func userSystemProxy(home string) SystemProxy {
	return &desktopProxy{
		saved: filepath.Join(home, "system-proxy.json"),
		env:   os.Getenv,
		run:   runQuiet,
		look:  exec.LookPath,
	}
}

type desktopProxy struct {
	// saved is the file that keeps what Set replaced and what it wrote.
	saved string
	env   func(string) string
	run   runner
	look  func(string) (string, error)
}

// runner runs a program and gives what it wrote to stdout and to stderr.
type runner func(name string, args ...string) (stdout, stderr string, err error)

// savedProxy is what Set replaced, so that Clear can put it back, also after
// a crash, in the next start of the app.
type savedProxy struct {
	Desktop  string                  `json:"desktop"`
	Settings map[string]savedSetting `json:"settings"`
}

// savedSetting is one key: what it held before, and what Flint wrote there.
// Clear puts back only a key that still holds what Flint wrote: one the
// person changed since is theirs.
type savedSetting struct {
	Was     string `json:"was"`
	Missing bool   `json:"missing,omitempty"` // the key was not set at all
	Ours    string `json:"ours"`
}

// desktopStore reads and writes the keys of one desktop.
type desktopStore interface {
	read(key string) (value string, missing bool, err error)
	write(key, value string, missing bool) error
	// plan says what to write, in order, given what the keys held before.
	// The last entry is the master switch enabling the proxy.
	plan(port int, was map[string]savedSetting) []setting
	// done tells running programs to read the setting again.
	done() error
}

type setting struct{ key, value string }

const (
	desktopGNOME = "gnome"
	desktopKDE   = "kde"
)

func (d *desktopProxy) store(desktop string) (desktopStore, error) {
	switch desktop {
	case desktopGNOME:
		if _, err := d.look("gsettings"); err != nil {
			return nil, errors.New("gsettings is not installed, so the proxy setting of GNOME cannot be changed")
		}
		return gsettings{d.run}, nil
	case desktopKDE:
		for _, version := range []string{"6", "5"} {
			read, err1 := d.look("kreadconfig" + version)
			write, err2 := d.look("kwriteconfig" + version)
			if err1 == nil && err2 == nil {
				_, dbusErr := d.look("dbus-send")
				return kioslaverc{run: d.run, reader: read, writer: write, notify: version == "6", hasDBusSend: dbusErr == nil}, nil
			}
		}
		return nil, errors.New("kreadconfig6 and kwriteconfig6 are not installed, so the proxy setting of KDE Plasma cannot be changed")
	}
	return nil, fmt.Errorf("the system proxy can be set in GNOME and KDE Plasma only, and this desktop is %q: use the proxy mode and point programs at the local port", desktop)
}

// desktop names the desktop the app runs in, as its session says.
func (d *desktopProxy) desktop() string {
	current := d.env("XDG_CURRENT_DESKTOP")
	for _, part := range strings.Split(strings.ToLower(current), ":") {
		switch part {
		case "kde":
			return desktopKDE
		case "gnome", "unity", "budgie", "cinnamon", "x-cinnamon", "pantheon":
			return desktopGNOME
		}
	}
	if current == "" {
		return "none"
	}
	return current
}

func (d *desktopProxy) load() (*savedProxy, error) {
	raw, err := os.ReadFile(d.saved)
	if err != nil {
		return nil, err
	}
	var saved savedProxy
	if err := json.Unmarshal(raw, &saved); err != nil {
		return nil, err
	}
	return &saved, nil
}

func (d *desktopProxy) Set(port int) error {
	// What was there is saved once and before anything changes: a second Set,
	// for another port, must not save our own setting as the thing to go back to.
	desktop := d.desktop()
	saved, err := d.load()
	if err != nil || saved.Desktop != desktop {
		if err == nil && saved.Desktop != desktop {
			_ = os.Remove(d.saved)
		}
		saved = &savedProxy{Desktop: desktop}
	}
	store, err := d.store(saved.Desktop)
	if err != nil {
		return err
	}
	if saved.Settings == nil {
		saved.Settings = map[string]savedSetting{}
		for _, s := range store.plan(port, nil) {
			value, missing, err := store.read(s.key)
			if err != nil {
				return err
			}
			saved.Settings[s.key] = savedSetting{Was: value, Missing: missing}
		}
		if err := d.keep(saved); err != nil {
			return err
		}
	}
	plan := store.plan(port, saved.Settings)
	dirty := false
	defer func() {
		if dirty {
			_ = d.keep(saved)
		}
	}()
	for _, s := range plan {
		entry, ok := saved.Settings[s.key]
		if !ok {
			// A key the person changed while Flint was on is theirs from then on.
			continue
		}
		if entry.Ours != "" {
			now, missing, err := store.read(s.key)
			if err != nil {
				return err
			}
			if missing || now != entry.Ours {
				delete(saved.Settings, s.key)
				dirty = true
				continue
			}
		}
		if err := store.write(s.key, s.value, false); err != nil {
			return err
		}
		entry.Ours = s.value
		saved.Settings[s.key] = entry
		dirty = true
	}
	// Verify the master switch key actually took effect.
	if sw := plan[len(plan)-1]; saved.Settings[sw.key].Ours == sw.value {
		if now, missing, err := store.read(sw.key); err != nil {
			return err
		} else if missing || now != sw.value {
			entry := saved.Settings[sw.key]
			entry.Ours = ""
			saved.Settings[sw.key] = entry
			return fmt.Errorf("the desktop did not take the proxy setting %s", sw.key)
		}
	}
	if err := d.keep(saved); err != nil {
		return err
	}
	dirty = false
	return store.done()
}

func (d *desktopProxy) keep(saved *savedProxy) error {
	raw, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	tmp := d.saved + ".new"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, d.saved)
}

func (d *desktopProxy) Clear() error {
	saved, err := d.load()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		// What cannot be read cannot be put back; it is not kept either.
		_ = os.Remove(d.saved)
		return err
	}
	store, err := d.store(saved.Desktop)
	if err != nil {
		return err
	}
	// Back in the reverse order of Set: the switch first, the addresses after.
	plan := store.plan(0, saved.Settings)
	var failed []error
	for i := len(plan) - 1; i >= 0; i-- {
		key := plan[i].key
		entry, ok := saved.Settings[key]
		if !ok || entry.Ours == "" {
			continue
		}
		now, missing, err := store.read(key)
		if err != nil {
			failed = append(failed, err)
			continue
		}
		if missing || now != entry.Ours {
			continue
		}
		if err := store.write(key, entry.Was, entry.Missing); err != nil {
			failed = append(failed, err)
			continue
		}
		// Verify the master switch restored before clearing the rest.
		if i == len(plan)-1 {
			if now, missing, err := store.read(key); err != nil || missing != entry.Missing || (!missing && now != entry.Was) {
				failed = append(failed, fmt.Errorf("the desktop did not take back the proxy setting %s", key))
			}
		}
	}
	if err := store.done(); err != nil {
		failed = append(failed, err)
	}
	if len(failed) > 0 {
		// The file stays: the next Clear tries again.
		return errors.Join(failed...)
	}
	return os.Remove(d.saved)
}

// gsettings is the proxy setting of GNOME, in the org.gnome.system.proxy
// schemas. Values are read and written in the GVariant text gsettings uses.
type gsettings struct{ run runner }

const gnomeProxy = "org.gnome.system.proxy"

func (g gsettings) call(args ...string) (string, error) {
	out, warnings, err := g.run("gsettings", args...)
	// Without the session's settings service gsettings keeps what it is
	// given in memory, or cannot hand it on; it says so and succeeds, and
	// the desktop would never hear.
	if strings.Contains(warnings, "memory' GSettings backend") || strings.Contains(warnings, "failed to commit") {
		return "", errors.New("gsettings cannot reach the settings of this session")
	}
	return strings.TrimSpace(out), err
}

func (g gsettings) read(key string) (string, bool, error) {
	schema, name, _ := strings.Cut(key, " ")
	value, err := g.call("get", schema, name)
	return value, false, err
}

func (g gsettings) write(key, value string, _ bool) error {
	schema, name, _ := strings.Cut(key, " ")
	_, err := g.call("set", schema, name, value)
	return err
}

func (g gsettings) plan(port int, was map[string]savedSetting) []setting {
	var hosts []string
	if entry, ok := was[gnomeProxy+" ignore-hosts"]; ok {
		hosts = parseStrv(entry.Was)
	}
	var plan []setting
	for _, kind := range []string{"http", "https", "socks"} {
		plan = append(plan,
			setting{gnomeProxy + "." + kind + " host", "'127.0.0.1'"},
			setting{gnomeProxy + "." + kind + " port", strconv.Itoa(port)})
	}
	return append(plan,
		setting{gnomeProxy + " ignore-hosts", formatStrv(withBypass(hosts))},
		setting{gnomeProxy + " mode", "'manual'"})
}

func (gsettings) done() error { return nil }

// parseStrv reads a list of strings as gsettings prints it: ['a', 'b'], or
// @as [] when it is empty.
func parseStrv(text string) []string {
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "@as"))
	text = strings.TrimSuffix(strings.TrimPrefix(text, "["), "]")
	var out []string
	for _, item := range strings.Split(text, ",") {
		item = strings.TrimSpace(item)
		if len(item) >= 2 && (item[0] == '\'' || item[0] == '"') && item[len(item)-1] == item[0] {
			quote := item[0]
			item = item[1 : len(item)-1]
			if quote == '\'' {
				item = strings.ReplaceAll(item, `\'`, `'`)
			}
		}
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func formatStrv(items []string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		quoted[i] = "'" + strings.ReplaceAll(item, "'", `\'`) + "'"
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// withBypass adds to a list of exceptions those the proxy must not take.
func withBypass(list []string) []string {
	out := append([]string{}, list...)
	for _, host := range proxyBypass {
		if !slices.Contains(out, host) {
			out = append(out, host)
		}
	}
	return out
}

// kioslaverc is the proxy setting of KDE Plasma, the group "Proxy Settings"
// of ~/.config/kioslaverc, read and written with the tools of KConfig.
type kioslaverc struct {
	run            runner
	reader, writer string
	// notify: the tools of KDE Frameworks 6 can tell the programs that
	// watch the file, as Plasma's own do.
	notify      bool
	hasDBusSend bool
}

const (
	kdeGroup = "Proxy Settings"
	// kdeMissing is what kreadconfig gives for a key that is not set.
	kdeMissing = "<not set: flint>"
)

func (k kioslaverc) args(key string) []string {
	return []string{"--file", "kioslaverc", "--group", kdeGroup, "--key", key}
}

func (k kioslaverc) read(key string) (string, bool, error) {
	out, _, err := k.run(k.reader, append(k.args(key), "--default", kdeMissing)...)
	if err != nil {
		return "", false, err
	}
	value := strings.TrimSuffix(out, "\n")
	if value == kdeMissing {
		return "", true, nil
	}
	return value, false, nil
}

func (k kioslaverc) write(key, value string, missing bool) error {
	args := k.args(key)
	if k.notify {
		args = append(args, "--notify")
	}
	if missing {
		args = append(args, "--delete")
	} else {
		args = append(args, "--", value)
	}
	_, _, err := k.run(k.writer, args...)
	return err
}

func (k kioslaverc) plan(port int, was map[string]savedSetting) []setting {
	var hosts []string
	// With ReversedException the list held the only hosts that went through
	// the proxy; as exceptions it would mean the opposite, so it is not kept.
	reversed := was["ReversedException"].Was == "true"
	if entry, ok := was["NoProxyFor"]; ok && !entry.Missing && !reversed {
		for _, host := range strings.Split(entry.Was, ",") {
			if host = strings.TrimSpace(host); host != "" {
				hosts = append(hosts, host)
			}
		}
	}
	address := fmt.Sprintf("127.0.0.1 %d", port)
	return []setting{
		{"httpProxy", "http://" + address},
		{"httpsProxy", "http://" + address},
		{"socksProxy", "socks://" + address},
		{"NoProxyFor", strings.Join(withBypass(hosts), ",")},
		{"ReversedException", "false"},
		// 1 is the manual setting; 0 is none.
		{"ProxyType", "1"},
	}
}

// done tells the programs of KDE to read the setting again, as the settings
// page of Plasma does when it saves.
func (k kioslaverc) done() error {
	if !k.hasDBusSend {
		if k.notify {
			return nil
		}
		return errors.New("dbus-send is not installed")
	}
	_, _, err := k.run("dbus-send", "--session", "--type=signal", "/KIO/Scheduler", "org.kde.KIO.Scheduler.reparseSlaveConfiguration", "string:")
	return err
}

// runQuiet runs a program and gives what it wrote; stderr is in the error too.
func runQuiet(name string, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		sub := ""
		if len(args) > 0 {
			sub = " " + args[0]
		}
		return out.String(), errOut.String(), fmt.Errorf("%s%s: %v: %s", filepath.Base(name), sub, err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), errOut.String(), nil
}
