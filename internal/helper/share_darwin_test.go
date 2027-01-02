package helper

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// What ifconfig says of the bridge Internet Sharing makes for Wi-Fi, and of
// one a virtual machine has.
const (
	wifiBridge = `bridge104: flags=8863<UP,BROADCAST,SMART,RUNNING,SIMPLEX,MULTICAST> mtu 1500
	options=63<RXCSUM,TXCSUM,TSO4,TSO6>
	ether 02:00:00:00:00:68
	inet 192.168.2.1 netmask 0xffffff00 broadcast 192.168.2.255
	Configuration:
		id 0:0:0:0:0:0 priority 0 hellotime 0 fwddelay 0
		ipfilter disabled flags 0x0
	member: ap1 flags=3<LEARNING,DISCOVER>
	        ifmaxaddr 0 port 12 priority 0 path cost 0
	member: en5 flags=3<LEARNING,DISCOVER>
	        ifmaxaddr 0 port 7 priority 0 path cost 0
	status: active
`
	vmBridge = `bridge100: flags=8a63<UP,BROADCAST,SMART,RUNNING,ALLMULTI,SIMPLEX,MULTICAST> mtu 1500
	inet 192.168.64.1 netmask 0xffffff00 broadcast 192.168.64.255
	member: vmenet0 flags=10003<LEARNING,DISCOVER,CSUM>
	        ifmaxaddr 0 port 23 priority 0 path cost 0
	Address cache:
		02:00:00:00:00:01 Vlan1 vmenet0 352 flags=0<>
	status: active
`
)

func TestBridgeMembers(t *testing.T) {
	if got := parseBridgeMembers(wifiBridge); !reflect.DeepEqual(got, []string{"ap1", "en5"}) {
		t.Errorf("got %v", got)
	}
	if got := parseBridgeMembers(vmBridge); !reflect.DeepEqual(got, []string{"vmenet0"}) {
		t.Errorf("got %v", got)
	}
	if got := parseBridgeMembers("en0: flags=8863<UP>\n\tinet 192.168.1.5\n"); got != nil {
		t.Errorf("got %v", got)
	}
}

func TestTheSettingsOfInternetSharing(t *testing.T) {
	for _, c := range []struct {
		enabled, devices string
		on               bool
		list             []string
	}{
		{"1\n", `["en5"]`, true, []string{"en5"}},
		{"true", `["en5","en7"]`, true, []string{"en5", "en7"}},
		{"0", `[]`, false, []string{}},
		{"false", `["en5"]`, false, []string{"en5"}},
		{"", "", false, nil},
		{"yes", "not json", false, nil},
	} {
		on, list := parseNATPlist(c.enabled, []byte(c.devices))
		if on != c.on || !reflect.DeepEqual(list, c.list) {
			t.Errorf("%q %q: got %v %v", c.enabled, c.devices, on, list)
		}
	}
	n := &natSharing{enabled: true, devices: []string{"en5"}}
	if !n.shares(parseBridgeMembers(wifiBridge)) || n.shares(parseBridgeMembers(vmBridge)) {
		t.Error("a cable shared must pick its bridge and only it")
	}
	if (&natSharing{devices: []string{"en5"}}).shares([]string{"en5"}) || (*natSharing)(nil).shares([]string{"en5"}) {
		t.Error("sharing that is off picks nothing")
	}
}

// forwarding stands in for the sysctl of the system.
func forwarding(t *testing.T, value string, shared []ShareTarget) *string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "share-forwarding")
	read, write, file, find := readForwarding, writeForwarding, forwardingFile, findShared
	t.Cleanup(func() { readForwarding, writeForwarding, forwardingFile, findShared = read, write, file, find })
	current := value
	readForwarding = func() (string, error) { return current, nil }
	writeForwarding = func(v string) error { current = v; return nil }
	forwardingFile = func() string { return path }
	findShared = func() ([]ShareTarget, error) { return shared, nil }
	return &current
}

func TestForwardingIsTurnedOnAndPutBack(t *testing.T) {
	current := forwarding(t, "0", nil)
	if err := ensureForwarding(); err != nil || *current != "1" {
		t.Fatalf("forwarding %s, %v", *current, err)
	}
	info, err := os.Stat(forwardingFile())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("kept %v, %v", info, err)
	}
	// A second turn finds it on and keeps what was first.
	if err := ensureForwarding(); err != nil {
		t.Fatal(err)
	}
	if saved, _ := os.ReadFile(forwardingFile()); string(saved) != "0" {
		t.Fatalf("kept %q", saved)
	}
	if err := restoreForwarding(); err != nil || *current != "0" {
		t.Fatalf("forwarding %s, %v", *current, err)
	}
	if _, err := os.Stat(forwardingFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file stays: %v", err)
	}
	// Nothing changed, nothing to put back.
	if err := restoreForwarding(); err != nil || *current != "0" {
		t.Fatalf("forwarding %s, %v", *current, err)
	}
}

func TestForwardingOnBeforeIsLeftAlone(t *testing.T) {
	current := forwarding(t, "1", nil)
	if err := ensureForwarding(); err != nil || *current != "1" {
		t.Fatalf("forwarding %s, %v", *current, err)
	}
	if _, err := os.Stat(forwardingFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a value not changed was kept: %v", err)
	}
}

// The settings file as the system keeps it: binary, with a password as
// data, which JSON cannot carry.
func TestReadingTheSettingsFile(t *testing.T) {
	if _, err := os.Stat("/usr/bin/plutil"); err != nil {
		t.Skip("no plutil here")
	}
	for name, c := range map[string]struct {
		enabled, devices string
		on               bool
		list             []string
	}{
		"integer": {"<integer>1</integer>", "<array><string>en5</string></array>", true, []string{"en5"}},
		"boolean": {"<true/>", "<array><string>en5</string><string>en7</string></array>", true, []string{"en5", "en7"}},
		"off":     {"<integer>0</integer>", "<array/>", false, []string{}},
		"no list": {"<integer>1</integer>", "", true, nil},
	} {
		devices := ""
		if c.devices != "" {
			devices = "<key>SharingDevices</key>" + c.devices
		}
		xml := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>NAT</key><dict>
<key>AirPort</key><dict><key>Enabled</key><integer>0</integer><key>NetworkPassword</key><data></data></dict>
<key>Enabled</key>` + c.enabled + devices + `
</dict></dict></plist>`
		path := filepath.Join(t.TempDir(), "com.apple.nat.plist")
		if err := os.WriteFile(path, []byte(xml), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("/usr/bin/plutil", "-convert", "binary1", path).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", name, err, out)
		}
		n, err := readNAT(path)
		if err != nil || n == nil || n.enabled != c.on || !reflect.DeepEqual(n.devices, c.list) {
			t.Errorf("%s: got %+v, err=%v", name, n, err)
		}
	}
	if n, err := readNAT(filepath.Join(t.TempDir(), "none")); err != nil || n != nil {
		t.Errorf("a missing file must read as no settings without error, got %+v, %v", n, err)
	}
	corrupt := filepath.Join(t.TempDir(), "corrupt.plist")
	if err := os.WriteFile(corrupt, []byte("not a plist"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := readNAT(corrupt); err == nil || n != nil {
		t.Errorf("a corrupt plist must return an error, got %+v, %v", n, err)
	}
}

// Not knowing whether the system shares, forwarding is left as it is and the
// file waits for the next try.
func TestForwardingIsKeptWhenTheSearchFails(t *testing.T) {
	current := forwarding(t, "0", nil)
	if err := ensureForwarding(); err != nil {
		t.Fatal(err)
	}
	findShared = func() ([]ShareTarget, error) { return nil, errors.New("ifconfig failed") }
	if err := restoreForwarding(); err == nil || *current != "1" {
		t.Fatalf("forwarding %s, %v", *current, err)
	}
	if _, err := os.Stat(forwardingFile()); err != nil {
		t.Fatalf("the file went: %v", err)
	}
	findShared = func() ([]ShareTarget, error) { return nil, nil }
	if err := restoreForwarding(); err != nil || *current != "0" {
		t.Fatalf("forwarding %s, %v", *current, err)
	}
}

// Internet Sharing that is on needs forwarding: it stays on.
func TestForwardingStaysWhileTheSystemShares(t *testing.T) {
	current := forwarding(t, "0", []ShareTarget{shareTarget("bridge104", "192.168.2.0/24")})
	if err := ensureForwarding(); err != nil {
		t.Fatal(err)
	}
	if err := restoreForwarding(); err != nil || *current != "1" {
		t.Fatalf("forwarding %s, %v", *current, err)
	}
	if _, err := os.Stat(forwardingFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file stays: %v", err)
	}
}

// What the system says of its bridges right now; a Mac without sharing
// finds nothing, and never a bridge of a virtual machine.
func TestDetectSharedRuns(t *testing.T) {
	targets, err := detectShared()
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range targets {
		if !tg.Prefix.Addr().IsPrivate() || tg.Prefix != tg.Prefix.Masked() {
			t.Errorf("got %+v", tg)
		}
	}
	if !reflect.DeepEqual(targets, sortTargets(targets)) {
		t.Errorf("not sorted: %v", targets)
	}
}
