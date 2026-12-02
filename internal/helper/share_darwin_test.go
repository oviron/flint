package helper

import (
	"errors"
	"os"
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
	for raw, want := range map[string]struct {
		on      bool
		devices []string
	}{
		`{"NAT":{"Enabled":1,"SharingDevices":["en5"]}}`:          {true, []string{"en5"}},
		`{"NAT":{"Enabled":true,"SharingDevices":["en5","en7"]}}`: {true, []string{"en5", "en7"}},
		`{"NAT":{"Enabled":0,"SharingDevices":[]}}`:               {false, []string{}},
		`{"NAT":{"AirPort":{"Enabled":1},"Enabled":0}}`:           {false, nil},
		`not json`: {false, nil},
		`{"NAT":{"Enabled":1,"PrimaryInterface":{"Device":"en0"}}}`:      {true, nil},
		`{"NAT":{"Enabled":false,"SharingDevices":["en5"],"Other":"x"}}`: {false, []string{"en5"}},
	} {
		on, devices := parseNATPlist([]byte(raw))
		if on != want.on || !reflect.DeepEqual(devices, want.devices) {
			t.Errorf("%s: got %v %v", raw, on, devices)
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
