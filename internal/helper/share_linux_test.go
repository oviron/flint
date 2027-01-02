package helper

import (
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestOnlyPlainInterfacesMayBeShared(t *testing.T) {
	for _, name := range []string{"wlp2s0", "wlan0", "ap0", "enp3s0", "enx00e04c680001", "eth0.10"} {
		if !sharable(name) {
			t.Errorf("%s is not sharable", name)
		}
	}
	for _, name := range []string{"lo", "flint", "docker0", "br-1a2b3c", "virbr0", "cni0", "cni-podman0", "podman0", "lxdbr0", "veth12ab", "tun0", "tap0", "wg0", "tailscale0", `wl"an`, "wl an", "wl/an"} {
		if sharable(name) {
			t.Errorf("%s is sharable", name)
		}
	}
}

func TestTheAccessPointsOfIw(t *testing.T) {
	const out = `phy#1
	Unnamed/non-netdev interface
		wdev 0x100000002
		addr 02:00:00:00:01:00
		type P2P-device
	Interface wlx0200000001
		ifindex 5
		wdev 0x100000001
		addr 02:00:00:00:01:01
		type managed
phy#0
	Interface wlp2s0
		ifindex 3
		wdev 0x1
		addr 02:00:00:00:00:01
		ssid Hotspot-Example
		type AP
		channel 6 (2437 MHz), width: 20 MHz, center1: 2437 MHz
		txpower 20.00 dBm
	Interface ap0
		ifindex 7
		type AP
`
	if got := parseIwAccessPoints(out); !reflect.DeepEqual(got, []string{"wlp2s0", "ap0"}) {
		t.Fatalf("got %v", got)
	}
	if got := parseIwAccessPoints(""); got != nil {
		t.Fatalf("got %v", got)
	}
}

func TestTheConnectionsOfNmcli(t *testing.T) {
	const out = "wlp2s0:Hotspot\nenp3s0:Wired connection 1\ndocker0:docker0\nlo:lo\np2p-dev-wlp2s0:\nenp4s0:--\nwlp5s0:Home\\: 5\\\\G\n"
	want := map[string]string{
		"wlp2s0":  "Hotspot",
		"enp3s0":  "Wired connection 1",
		"docker0": "docker0",
		"lo":      "lo",
		"wlp5s0":  `Home: 5\G`,
	}
	if got := parseNmcliDevices(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

// fakeProc points the settings of the kernel at files of a test.
func fakeProc(t *testing.T, values map[string]string) string {
	t.Helper()
	old := procSys
	procSys = t.TempDir()
	t.Cleanup(func() { procSys = old })
	for rel, value := range values {
		path := filepath.Join(procSys, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return procSys
}

func readValue(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func TestTheSettingsOfTheKernelArePutBackAsTheyWere(t *testing.T) {
	proc := fakeProc(t, map[string]string{
		"net/ipv4/conf/enp3s0/forwarding": "0",
		"net/ipv4/conf/wlp2s0/rp_filter":  "1",
		"net/ipv4/conf/flint/rp_filter":   "2",
		"net/ipv4/conf/enp3s0/rp_filter":  "1",
	})
	file := filepath.Join(t.TempDir(), "share-sysctl.json")
	forwarding := filepath.Join(proc, "net/ipv4/conf/enp3s0/forwarding")
	wifi, _ := confPath("wlp2s0", "rp_filter")
	tun, _ := confPath("flint", "rp_filter")
	wired, _ := confPath("enp3s0", "rp_filter")

	saved, err := loadSysctls(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{forwarding, wifi, tun} {
		value := "2"
		if path == forwarding {
			value = "1"
		}
		if err := saved.set(path, value); err != nil {
			t.Fatal(err)
		}
	}
	if readValue(t, forwarding) != "1" || readValue(t, wifi) != "2" || readValue(t, tun) != "2" {
		t.Fatal("the settings were not changed")
	}
	// Only what was changed is kept, with the value of before, and the file
	// is the helper's alone.
	var onDisk map[string]string
	if err := json.Unmarshal([]byte(readValue(t, file)), &onDisk); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(onDisk, map[string]string{forwarding: "0", wifi: "1"}) {
		t.Fatalf("saved %v", onDisk)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the file is %v, %v", info.Mode(), err)
	}

	// A helper started anew does not take the changed values for the old ones.
	again, err := loadSysctls(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wifi, []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := again.set(wifi, "2"); err != nil {
		t.Fatal(err)
	}
	if err := again.set(wired, "2"); err != nil {
		t.Fatal(err)
	}
	if again.saved[wifi] != "1" || again.saved[forwarding] != "0" || again.saved[wired] != "1" {
		t.Fatalf("saved %v", again.saved)
	}

	// What is still needed stays; the interface that is no longer shared
	// gets its value back.
	if err := again.restore(map[string]bool{forwarding: true, wifi: true}); err != nil {
		t.Fatal(err)
	}
	if readValue(t, wired) != "1" || readValue(t, wifi) != "2" || readValue(t, forwarding) != "1" {
		t.Fatal("the wrong settings were put back")
	}
	// An interface that went away needs nothing put back.
	if err := os.RemoveAll(filepath.Dir(wifi)); err != nil {
		t.Fatal(err)
	}
	if err := again.restore(nil); err != nil {
		t.Fatal(err)
	}
	if readValue(t, forwarding) != "0" {
		t.Fatal("forwarding was not put back")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("the file stays: %v", err)
	}
}

func TestOnlyANameOfAnInterfaceIsASetting(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", "a\x00"} {
		if _, err := confPath(name, "forwarding"); err == nil {
			t.Errorf("%q is taken", name)
		}
	}
}

func TestTheRulesOfTheSharedDevices(t *testing.T) {
	listing := `[{"priority":0,"src":"all","table":"local"},
{"priority":9250,"src":"all","iif":"wlp2s0","table":"49251"},
{"priority":9250,"src":"all","iif":"old0","table":"49251"},
{"priority":9250,"src":"all","iif":"wlp2s0","table":"49251"},
{"priority":9250,"src":"all","iif":"enp3s0","table":"100"},
{"priority":9250,"src":"all","table":"49251"},
{"priority":9251,"src":"all","iif":"wlp9s0","table":"49251"},
{"priority":32766,"src":"all","table":"main"}]`
	have := shareRuleIfaces(listing)
	if !reflect.DeepEqual(have, []string{"wlp2s0", "old0", "wlp2s0"}) {
		t.Fatalf("got %v", have)
	}
	got := shareRuleBatch(have, []string{"wlp2s0", "enp3s0"}, nil)
	want := "rule del priority 9250 iif old0 lookup 49251\n" +
		"rule del priority 9250 iif wlp2s0 lookup 49251\n" +
		"rule add priority 9250 iif enp3s0 lookup 49251\n"
	if got != want {
		t.Fatalf("got:\n%s", got)
	}
	// What is there already is not touched.
	if got := shareRuleBatch([]string{"wlp2s0"}, []string{"wlp2s0"}, nil); got != "" {
		t.Fatalf("got:\n%s", got)
	}
	if got := shareRuleBatch([]string{"wlp2s0"}, nil, nil); got != "rule del priority 9250 iif wlp2s0 lookup 49251\n" {
		t.Fatalf("got:\n%s", got)
	}
	// Foreign rule on the same (priority, iif, table) with extra selectors
	// (including flow_from/flow_to) poisons deletion for that iif.
	mixed := `[{"priority":9250,"src":"all","iif":"wlp2s0","table":"49251"},
{"priority":9250,"src":"all","iif":"wlp2s0","fwmark":"0x1","table":"49251"},
{"priority":9250,"src":"all","iif":"wlp7s0","dport_start":1,"dport_end":9,"table":"49251"},
{"priority":9250,"src":"all","iif":"enp3s0","flow_from":"10.0.0.0/24","table":"49251"}]`
	haveMixed, poisoned := parseShareRules(mixed)
	if !reflect.DeepEqual(haveMixed, []string{"wlp2s0"}) || !poisoned["wlp2s0"] || !poisoned["enp3s0"] {
		t.Fatalf("parseShareRules(mixed) = %v, %+v", haveMixed, poisoned)
	}
	if got := shareRuleBatch(haveMixed, nil, poisoned); got != "" {
		t.Fatalf("poisoned iif must not be deleted, got:\n%s", got)
	}
	if got := shareRuleIfaces("not json"); got != nil {
		t.Fatalf("got %v", got)
	}
}

// fakeTools answers for iw and nmcli.
type fakeTools map[string]struct {
	out string
	err error
}

func (f fakeTools) run(name string, args ...string) (string, error) {
	answer, ok := f[name+" "+strings.Join(args, " ")]
	if !ok {
		return "", errors.New("unexpected " + name + " " + strings.Join(args, " "))
	}
	return answer.out, answer.err
}

func TestTheSharedInterfacesAreFound(t *testing.T) {
	candidates := []ShareTarget{
		{Interface: "wlp2s0", Prefix: netip.MustParsePrefix("10.42.0.0/24")},
		{Interface: "enp3s0", Prefix: netip.MustParsePrefix("192.168.1.0/24")},
		{Interface: "enx01", Prefix: netip.MustParsePrefix("10.42.1.0/24")},
	}
	absent := struct {
		out string
		err error
	}{err: errToolAbsent}
	tools := fakeTools{
		"iw dev": {out: "phy#0\n\tInterface wlp2s0\n\t\ttype AP\n"},
		"nmcli -t -f DEVICE,CON-UUID device status":         {out: "wlp2s0:Hotspot\nenp3s0:Wired\nenx01:Phone\n"},
		"nmcli -g ipv4.method connection show uuid Hotspot": {out: "shared\n"},
		"nmcli -g ipv4.method connection show uuid Wired":   {out: "auto\n"},
		"nmcli -g ipv4.method connection show uuid Phone":   {out: "shared\n"},
	}
	f := &shareFinder{run: tools.run}
	got, err := f.find(candidates)
	if err != nil || !reflect.DeepEqual(shareLabels(got), []string{"enx01 (10.42.1.0/24)", "wlp2s0 (10.42.0.0/24)"}) {
		t.Fatalf("got %v, %v", shareLabels(got), err)
	}

	// A tool that is not there, or NetworkManager that does not run, skips
	// its test without a word.
	tools["nmcli -t -f DEVICE,CON-UUID device status"] = absent
	if got, err := f.find(candidates); err != nil || !reflect.DeepEqual(shareLabels(got), []string{"wlp2s0 (10.42.0.0/24)"}) {
		t.Fatalf("got %v, %v", shareLabels(got), err)
	}
	tools["iw dev"] = absent
	if got, err := f.find(candidates); err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", shareLabels(got), err)
	}

	// A tool that fails for a moment keeps its last answer: the shared
	// devices keep their rules, and the trouble is told.
	f = &shareFinder{run: tools.run}
	tools["iw dev"] = struct {
		out string
		err error
	}{out: "phy#0\n\tInterface wlp2s0\n\t\ttype AP\n"}
	tools["nmcli -t -f DEVICE,CON-UUID device status"] = struct {
		out string
		err error
	}{out: "enx01:Phone\n"}
	if _, err := f.find(candidates); err != nil {
		t.Fatal(err)
	}
	timeout := errors.New("no answer in time")
	tools["iw dev"] = struct {
		out string
		err error
	}{err: timeout}
	tools["nmcli -g ipv4.method connection show uuid Phone"] = struct {
		out string
		err error
	}{err: timeout}
	got, err = f.find(candidates)
	if !errors.Is(err, timeout) || !reflect.DeepEqual(shareLabels(got), []string{"enx01 (10.42.1.0/24)", "wlp2s0 (10.42.0.0/24)"}) {
		t.Fatalf("got %v, %v", shareLabels(got), err)
	}
}

// Forwarding and the reverse path are set on the interfaces of sharing
// alone; the global switch, and the bridges of others, are left as they are.
func TestSharingSetsUpItsInterfacesAlone(t *testing.T) {
	proc := fakeProc(t, map[string]string{
		"net/ipv4/ip_forward":              "0",
		"net/ipv4/conf/all/forwarding":     "0",
		"net/ipv4/conf/default/forwarding": "0",
		"net/ipv4/conf/virbr0/forwarding":  "1",
		"net/ipv4/conf/wlp2s0/forwarding":  "0",
		"net/ipv4/conf/wlp2s0/rp_filter":   "1",
		"net/ipv4/conf/flint/forwarding":   "0",
		"net/ipv4/conf/flint/rp_filter":    "1",
	})
	file := filepath.Join(t.TempDir(), "share-sysctl.json")
	old := sysctlFile
	sysctlFile = func() string { return file }
	t.Cleanup(func() { sysctlFile = old })
	value := func(rel string) string { return readValue(t, filepath.Join(proc, rel)) }

	// Without the device of the tunnel no routing rule is wanted, and the
	// tunnel's own settings are not touched.
	if err := setUpSharing(GuardOptions{Share: true, Targets: oneTarget}); err != nil {
		t.Fatal(err)
	}
	if value("net/ipv4/conf/wlp2s0/forwarding") != "1" || value("net/ipv4/conf/wlp2s0/rp_filter") != "2" {
		t.Fatal("the shared interface was not set up")
	}
	for rel, want := range map[string]string{
		"net/ipv4/ip_forward": "0", "net/ipv4/conf/all/forwarding": "0", "net/ipv4/conf/default/forwarding": "0",
		"net/ipv4/conf/virbr0/forwarding": "1", "net/ipv4/conf/flint/forwarding": "0", "net/ipv4/conf/flint/rp_filter": "1",
	} {
		if got := value(rel); got != want {
			t.Errorf("%s is %s", rel, got)
		}
	}

	// An interface that cannot forward is told with the message of
	// forwarding, and the rest is still put back on teardown.
	missing := []ShareTarget{oneTarget[0], {Interface: "gone0", Prefix: netip.MustParsePrefix("10.43.0.0/24")}}
	err := setUpSharing(GuardOptions{Share: true, Targets: missing})
	if err == nil || !strings.HasPrefix(err.Error(), "IPv4 forwarding could not be turned on: ") {
		t.Fatalf("got %v", err)
	}
	if err := tearDownSharing(); err != nil {
		t.Fatal(err)
	}
	if value("net/ipv4/conf/wlp2s0/forwarding") != "0" || value("net/ipv4/conf/wlp2s0/rp_filter") != "1" {
		t.Fatal("the shared interface was not put back")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("the file stays: %v", err)
	}
}
