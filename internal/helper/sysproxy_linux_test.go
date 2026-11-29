package helper

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// fakeDesktop stands in for gsettings, kreadconfig6, kwriteconfig6 and
// dbus-send: it keeps the keys in a map, in the spelling the tools use.
type fakeDesktop struct {
	keys    map[string]string
	signals int
	fail    string
	// warn is what gsettings says on stderr while it succeeds.
	warn string
	// ignore: kwriteconfig succeeds and writes nothing.
	ignore bool
}

func (f *fakeDesktop) run(name string, args ...string) (string, string, error) {
	out, err := f.answer(name, args...)
	if name == "gsettings" {
		return out, f.warn, err
	}
	return out, "", err
}

func (f *fakeDesktop) answer(name string, args ...string) (string, error) {
	if f.fail != "" && name == f.fail {
		return "", errors.New(name + " failed")
	}
	switch name {
	case "gsettings":
		key := args[1] + " " + args[2]
		if args[0] == "set" {
			// gsettings prints a list with ", " and a number bare, as given here.
			f.keys[key] = args[3]
			return "", nil
		}
		return f.keys[key] + "\n", nil
	case "/bin/kreadconfig6":
		value, ok := f.keys[args[5]]
		if !ok {
			return args[7] + "\n", nil
		}
		return value + "\n", nil
	case "/bin/kwriteconfig6":
		if f.ignore {
			return "", nil
		}
		if args[len(args)-1] == "--delete" {
			delete(f.keys, args[5])
		} else {
			f.keys[args[5]] = args[len(args)-1]
		}
		return "", nil
	case "dbus-send":
		f.signals++
		return "", nil
	}
	return "", errors.New("unexpected " + name)
}

func newFake(t *testing.T, desktop string, keys map[string]string) (*desktopProxy, *fakeDesktop) {
	fake := &fakeDesktop{keys: keys}
	return &desktopProxy{
		saved: filepath.Join(t.TempDir(), "system-proxy.json"),
		env: func(name string) string {
			if name == "XDG_CURRENT_DESKTOP" {
				return desktop
			}
			return ""
		},
		run:  fake.run,
		look: func(name string) (string, error) { return "/bin/" + name, nil },
	}, fake
}

func TestTheProxyOfGNOMEIsSetAndPutBack(t *testing.T) {
	before := map[string]string{
		gnomeProxy + " mode":         "'auto'",
		gnomeProxy + " ignore-hosts": "['localhost', '127.0.0.0/8', 'corp.example']",
		gnomeProxy + ".http host":    "'proxy.corp.example'",
		gnomeProxy + ".http port":    "3128",
		gnomeProxy + ".https host":   "''",
		gnomeProxy + ".https port":   "0",
		gnomeProxy + ".socks host":   "''",
		gnomeProxy + ".socks port":   "0",
	}
	keys := map[string]string{}
	for k, v := range before {
		keys[k] = v
	}
	proxy, fake := newFake(t, "ubuntu:GNOME", keys)
	if err := proxy.Set(7890); err != nil {
		t.Fatal(err)
	}
	if keys[gnomeProxy+" mode"] != "'manual'" || keys[gnomeProxy+".socks host"] != "'127.0.0.1'" || keys[gnomeProxy+".https port"] != "7890" {
		t.Fatalf("not set: %v", keys)
	}
	hosts := parseStrv(keys[gnomeProxy+" ignore-hosts"])
	if !slices.Contains(hosts, "corp.example") || !slices.Contains(hosts, "192.168.0.0/16") {
		t.Fatalf("the exceptions are %q", hosts)
	}
	if info, err := os.Stat(proxy.saved); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the saved setting: %v %v", info, err)
	}
	// Another port: what is put back is still what was there before Flint.
	if err := proxy.Set(7891); err != nil {
		t.Fatal(err)
	}
	// The person changes one key meanwhile; it stays theirs.
	keys[gnomeProxy+".http host"] = "'other.example'"
	if err := proxy.Clear(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for k, v := range before {
		want[k] = v
	}
	want[gnomeProxy+".http host"] = "'other.example'"
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("got %v\nwant %v", keys, want)
	}
	if _, err := os.Stat(proxy.saved); !os.IsNotExist(err) {
		t.Fatal("the saved setting stays after it was put back")
	}
	if err := proxy.Clear(); err != nil {
		t.Fatalf("a second Clear: %v", err)
	}
	if fake.signals != 0 {
		t.Fatal("GNOME needs no signal")
	}
}

func TestTheProxyOfKDEIsSetAndPutBack(t *testing.T) {
	// A fresh Plasma has no proxy keys at all.
	keys := map[string]string{"NoProxyFor": "intranet.example"}
	proxy, fake := newFake(t, "KDE", keys)
	if err := proxy.Set(7890); err != nil {
		t.Fatal(err)
	}
	if keys["ProxyType"] != "1" || keys["httpProxy"] != "http://127.0.0.1 7890" || keys["socksProxy"] != "socks://127.0.0.1 7890" {
		t.Fatalf("not set: %v", keys)
	}
	if !strings.HasPrefix(keys["NoProxyFor"], "intranet.example,localhost,") {
		t.Fatalf("the exceptions are %q", keys["NoProxyFor"])
	}
	if fake.signals != 1 {
		t.Fatalf("%d signals to read the setting again", fake.signals)
	}
	if err := proxy.Clear(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(keys, map[string]string{"NoProxyFor": "intranet.example"}) {
		t.Fatalf("got %v", keys)
	}
	if fake.signals != 2 {
		t.Fatalf("%d signals to read the setting again", fake.signals)
	}
}

func TestAReversedListOfKDEIsNotTakenForExceptions(t *testing.T) {
	keys := map[string]string{"ProxyType": "1", "httpProxy": "http://corp 3128", "NoProxyFor": "only-this.example", "ReversedException": "true"}
	proxy, _ := newFake(t, "KDE", keys)
	if err := proxy.Set(7890); err != nil {
		t.Fatal(err)
	}
	if keys["ReversedException"] != "false" || strings.Contains(keys["NoProxyFor"], "only-this.example") {
		t.Fatalf("got %v", keys)
	}
	if err := proxy.Clear(); err != nil {
		t.Fatal(err)
	}
	if keys["ReversedException"] != "true" || keys["NoProxyFor"] != "only-this.example" || keys["httpProxy"] != "http://corp 3128" {
		t.Fatalf("got %v", keys)
	}
}

func TestAPortChangeThatStoppedHalfWayIsStillPutBack(t *testing.T) {
	keys := map[string]string{gnomeProxy + " mode": "'none'", gnomeProxy + ".http port": "0"}
	proxy, fake := newFake(t, "GNOME", keys)
	if err := proxy.Set(7890); err != nil {
		t.Fatal(err)
	}
	// The next port fails to be written: the old one stays in the desktop.
	fake.fail = "gsettings"
	if err := proxy.Set(7891); err == nil {
		t.Fatal("a failed write says nothing")
	}
	fake.fail = ""
	if err := proxy.Clear(); err != nil {
		t.Fatal(err)
	}
	if keys[gnomeProxy+" mode"] != "'none'" || keys[gnomeProxy+".http port"] != "0" {
		t.Fatalf("got %v", keys)
	}
}

func TestAChangeMadeWhileOnIsKeptOnTheNextApply(t *testing.T) {
	keys := map[string]string{gnomeProxy + " mode": "'none'", gnomeProxy + " ignore-hosts": "@as []"}
	proxy, _ := newFake(t, "GNOME", keys)
	if err := proxy.Set(7890); err != nil {
		t.Fatal(err)
	}
	keys[gnomeProxy+" ignore-hosts"] = "['mine.example']"
	// Another server: the same port is set again.
	if err := proxy.Set(7890); err != nil {
		t.Fatal(err)
	}
	if err := proxy.Clear(); err != nil {
		t.Fatal(err)
	}
	if keys[gnomeProxy+" ignore-hosts"] != "['mine.example']" || keys[gnomeProxy+" mode"] != "'none'" {
		t.Fatalf("got %v", keys)
	}
}

func TestAWriteThatDidNotTakeIsAFailure(t *testing.T) {
	keys := map[string]string{}
	proxy, fake := newFake(t, "KDE", keys)
	fake.ignore = true
	if err := proxy.Set(7890); err == nil || !strings.Contains(err.Error(), "did not take") {
		t.Fatalf("got %v", err)
	}
	// Nor is a write back believed that did not read back: the file stays.
	fake.ignore = false
	if err := proxy.Set(7890); err != nil {
		t.Fatal(err)
	}
	fake.ignore = true
	if err := proxy.Clear(); err == nil {
		t.Fatal("a restore that did not take says nothing")
	}
	if _, err := os.Stat(proxy.saved); err != nil {
		t.Fatal("the saved setting is gone")
	}
}

func TestAFailedClearIsTriedAgain(t *testing.T) {
	keys := map[string]string{}
	proxy, fake := newFake(t, "KDE", keys)
	if err := proxy.Set(7890); err != nil {
		t.Fatal(err)
	}
	// After a crash, the next start of the app puts the setting back; a
	// session that cannot be reached yet leaves the file for the next try.
	fake.fail = "dbus-send"
	if err := proxy.Clear(); err == nil {
		t.Fatal("a failed Clear says nothing")
	}
	if _, err := os.Stat(proxy.saved); err != nil {
		t.Fatal("the saved setting is gone after a failed Clear")
	}
	fake.fail = ""
	if err := proxy.Clear(); err != nil || len(keys) != 0 {
		t.Fatalf("%v: %v", err, keys)
	}
}

func TestGSettingsThatCannotReachTheSessionIsAFailure(t *testing.T) {
	for _, warning := range []string{
		"GLib-GIO-Message: Using the 'memory' GSettings backend.  Your settings will not be saved or shared with other applications.",
		"dconf-WARNING **: failed to commit changes to dconf: Cannot autolaunch D-Bus without X11 $DISPLAY",
	} {
		proxy, fake := newFake(t, "GNOME", map[string]string{gnomeProxy + " mode": "'none'"})
		fake.warn = warning
		if err := proxy.Set(7890); err == nil || !strings.Contains(err.Error(), "cannot reach") {
			t.Errorf("%q: %v", warning, err)
		}
	}
}

func TestOtherDesktopsAreRefused(t *testing.T) {
	for _, desktop := range []string{"XFCE", "sway", ""} {
		proxy, fake := newFake(t, desktop, map[string]string{})
		err := proxy.Set(7890)
		if err == nil || !strings.Contains(err.Error(), "GNOME and KDE Plasma only") {
			t.Errorf("%q: %v", desktop, err)
		}
		if len(fake.keys) != 0 {
			t.Errorf("%q: wrote %v", desktop, fake.keys)
		}
		if err := proxy.Clear(); err != nil {
			t.Errorf("%q: Clear with nothing to put back: %v", desktop, err)
		}
	}
}

func TestReadingGSettingsLists(t *testing.T) {
	if got := parseStrv("['localhost', '127.0.0.0/8', '::1']"); !reflect.DeepEqual(got, []string{"localhost", "127.0.0.0/8", "::1"}) {
		t.Fatalf("got %q", got)
	}
	if got := parseStrv("@as []"); len(got) != 0 {
		t.Fatalf("got %q", got)
	}
	if got := formatStrv([]string{"a", "*.local"}); got != "['a', '*.local']" {
		t.Fatalf("got %q", got)
	}
	if got := parseStrv(formatStrv([]string{"a'b", "c"})); !reflect.DeepEqual(got, []string{"a'b", "c"}) {
		t.Fatalf("round-trip quotes: %q", got)
	}
}

func TestStaleDesktopFileDoesNotBlockNewDesktop(t *testing.T) {
	gnomeKeys := map[string]string{gnomeProxy + " mode": "'none'"}
	gnome, _ := newFake(t, "GNOME", gnomeKeys)
	if err := gnome.Set(7890); err != nil {
		t.Fatal(err)
	}
	// User switches desktop to KDE without Clear running first.
	kdeKeys := map[string]string{}
	kde, _ := newFake(t, "KDE", kdeKeys)
	kde.saved = gnome.saved
	// Missing dbus-send on Plasma 6 still succeeds because kwriteconfig6 passes --notify.
	kde.look = func(name string) (string, error) {
		if name == "dbus-send" {
			return "", errors.New("not found")
		}
		return "/bin/" + name, nil
	}
	if err := kde.Set(7891); err != nil {
		t.Fatalf("KDE Set after GNOME crash: %v", err)
	}
	if kdeKeys["ProxyType"] != "1" || kdeKeys["httpProxy"] != "http://127.0.0.1 7891" {
		t.Fatalf("KDE keys: %v", kdeKeys)
	}
	if err := kde.Clear(); err != nil {
		t.Fatalf("KDE Clear without dbus-send: %v", err)
	}
}
