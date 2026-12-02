package helper

import (
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestOnlyTheAdaptersWindowsSharesOnAreTargets(t *testing.T) {
	hotspot := netip.MustParsePrefix("192.168.137.0/24")
	other := netip.MustParsePrefix("192.168.2.0/24")
	for _, c := range []struct {
		desc, name string
		prefix     netip.Prefix
		want       bool
	}{
		{"Microsoft Wi-Fi Direct Virtual Adapter #2", "Local Area Connection* 10", other, true},
		{"Realtek USB GbE Family Controller", "Ethernet 2", hotspot, true},
		{"Intel(R) Wi-Fi 6 AX201 160MHz", "Wi-Fi", other, false},
		{"Hyper-V Virtual Ethernet Adapter", "vEthernet (Default Switch)", hotspot, false},
		{"Hyper-V Virtual Ethernet Adapter #2", "vEthernet (WSL)", other, false},
		{"VMware Virtual Ethernet Adapter for VMnet8", "VMware Network Adapter VMnet8", hotspot, false},
		{"VirtualBox Host-Only Ethernet Adapter", "Ethernet 3", hotspot, false},
		{"Tailscale Tunnel", "Tailscale", hotspot, false},
		{"WireGuard Tunnel", "wg0", hotspot, false},
		{"TAP-Windows Adapter V9", "OpenVPN TAP", hotspot, false},
		{"Wintun Userspace Tunnel", "Meta", hotspot, false},
		{"Microsoft Teredo Tunneling Adapter", "Teredo", hotspot, false},
		{"Software Loopback Interface 1", "Loopback Pseudo-Interface 1", hotspot, false},
		{"Docker NAT", "DockerNAT", hotspot, false},
		// "adapter" holds no word "tap".
		{"Generic USB Ethernet Adapter", "Ethernet 4", hotspot, true},
	} {
		if got := classifyAdapter(c.desc, c.name, c.prefix); got != c.want {
			t.Errorf("classifyAdapter(%q, %q, %s) = %v, want %v", c.desc, c.name, c.prefix, got, c.want)
		}
	}
}

func TestTheTunnelAdapterIsNeverATarget(t *testing.T) {
	tun := adapter{name: "Meta", v4: []netip.Prefix{netip.MustParsePrefix("198.18.0.0/30")}}
	if !tun.isTunnel() {
		t.Error("the tunnel device is taken for a shared one")
	}
	lan := adapter{name: "Ethernet", v4: []netip.Prefix{netip.MustParsePrefix("192.168.137.0/24")}}
	if lan.isTunnel() {
		t.Error("a shared adapter is taken for the tunnel")
	}
}

func TestWhatSharingChangedIsKept(t *testing.T) {
	t.Setenv("ProgramData", t.TempDir())
	if s, err := loadShare(); err != nil || !s.empty() {
		t.Fatalf("nothing saved reads as %+v, %v", s, err)
	}
	s := &shareSaved{
		Forwarding: map[uint64]bool{0x1234: false},
		Tunnels:    []string{"{00000000-0000-0000-0000-000000000001}"},
		Sharing:    map[string]icsWas{"{00000000-0000-0000-0000-000000000002}": {Enabled: false, Type: icsPrivate}},
	}
	if err := s.store(); err != nil {
		t.Fatal(err)
	}
	// Stored a second time over the first, in one step.
	if err := s.store(); err != nil {
		t.Fatal(err)
	}
	got, err := loadShare()
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(s)
	b, _ := json.Marshal(got)
	if string(a) != string(b) {
		t.Fatalf("read back %s, want %s", b, a)
	}
	entries, _ := os.ReadDir(filepath.Dir(sharePath()))
	if len(entries) != 1 || entries[0].Name() != "share-windows.json" {
		t.Fatalf("the folder holds %v, want the file alone", entries)
	}
	if err := (&shareSaved{}).store(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sharePath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nothing left to put back, yet the file stays: %v", err)
	}
}

func TestAFileThatCannotBeReadIsKept(t *testing.T) {
	t.Setenv("ProgramData", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(sharePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sharePath(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadShare(); err == nil {
		t.Fatal("a broken file reads without an error")
	}
	if _, err := os.Stat(sharePath()); err != nil {
		t.Fatalf("a broken file is gone: %v", err)
	}
}

func TestWhatIsNoLongerSharedIsFound(t *testing.T) {
	if got := staleForwarding(map[uint64]bool{1: false, 2: false, 3: true}, []uint64{1, 3}); !slices.Equal(got, []uint64{2}) {
		t.Errorf("staleForwarding = %v, want [2]", got)
	}
	if got := staleForwarding(map[uint64]bool{3: false, 1: false}, nil); !slices.Equal(got, []uint64{1, 3}) {
		t.Errorf("staleForwarding of all = %v, want [1 3]", got)
	}
	saved := map[string]icsWas{"{A}": {}, "{B}": {Enabled: true, Type: icsPrivate}}
	if got := staleSharing(saved, []string{"{b}"}); !reflect.DeepEqual(got, map[string]icsWas{"{A}": {}}) {
		t.Errorf("staleSharing = %v, want only {A}", got)
	}
	if got := staleTunnels([]string{"{T1}", "{T2}"}, "{t2}"); !slices.Equal(got, []string{"{T1}"}) {
		t.Errorf("staleTunnels = %v, want [{T1}]", got)
	}
}

func TestSharingIsPutBackWithoutTouchingOthers(t *testing.T) {
	conns := []icsState{
		{guid: "{TUN}", enabled: true, typ: icsPublic},
		{guid: "{HOTSPOT}", enabled: true, typ: icsPrivate},
		{guid: "{WAS-PRIVATE}"},
		{guid: "{NOW-PUBLIC}", enabled: true, typ: icsPublic},
	}
	steps, kept := planUndo(conns,
		[]string{"{tun}", "{GONE-TUN}"},
		map[string]icsWas{
			"{HOTSPOT}":     {},                                // made private by Flint: undone
			"{WAS-PRIVATE}": {Enabled: true, Type: icsPrivate}, // private before: back
			"{NOW-PUBLIC}":  {},                                // someone else's now: left
			"{GONE}":        {},                                // not there: skipped
		})
	want := []icsStep{
		{guid: "{TUN}", disable: true, typ: icsPublic},
		{guid: "{HOTSPOT}", disable: true, typ: icsPrivate},
		{guid: "{WAS-PRIVATE}", typ: icsPrivate},
	}
	sortSteps := func(s []icsStep) { slices.SortFunc(s, func(a, b icsStep) int { return cmpString(a.guid, b.guid) }) }
	sortSteps(steps)
	sortSteps(want)
	if !reflect.DeepEqual(steps, want) {
		t.Errorf("steps = %+v, want %+v", steps, want)
	}
	if !slices.Equal(kept, []string{"{GONE-TUN}"}) {
		t.Errorf("kept = %v, want the tunnel that is gone", kept)
	}

	// The tunnel gone with the core: the targets are put back all the same.
	steps, kept = planUndo([]icsState{{guid: "{HOTSPOT}", enabled: true, typ: icsPrivate}},
		[]string{"{TUN}"}, map[string]icsWas{"{HOTSPOT}": {}})
	if !reflect.DeepEqual(steps, []icsStep{{guid: "{HOTSPOT}", disable: true, typ: icsPrivate}}) || !slices.Equal(kept, []string{"{TUN}"}) {
		t.Errorf("without the tunnel: steps %+v, kept %v", steps, kept)
	}
}

func cmpString(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func TestTheTunnelIsSharedWithTheTargets(t *testing.T) {
	conns := []icsState{
		{guid: "{TUN}"},
		{guid: "{HOTSPOT}", enabled: true, typ: icsPrivate},
		{guid: "{CABLE}"},
	}
	steps, was, err := planShare(conns, "{tun}", []string{"{HOTSPOT}", "{CABLE}"})
	if err != nil {
		t.Fatal(err)
	}
	wantSteps := []icsStep{{guid: "{TUN}", typ: icsPublic}, {guid: "{CABLE}", typ: icsPrivate}}
	if !reflect.DeepEqual(steps, wantSteps) {
		t.Errorf("steps = %+v, want %+v", steps, wantSteps)
	}
	if !reflect.DeepEqual(was, map[string]icsWas{"{CABLE}": {}}) {
		t.Errorf("saved = %+v, want only {CABLE} as not shared", was)
	}

	conns[0] = icsState{guid: "{TUN}", enabled: true, typ: icsPublic}
	if steps, _, err := planShare(conns, "{TUN}", []string{"{HOTSPOT}"}); err != nil || len(steps) != 0 {
		t.Errorf("shared already: steps %+v, %v", steps, err)
	}

	other := append([]icsState{{guid: "{WI-FI}", enabled: true, typ: icsPublic}}, conns[1:]...)
	other = append(other, icsState{guid: "{TUN}"})
	if _, _, err := planShare(other, "{TUN}", []string{"{HOTSPOT}"}); !errors.Is(err, errOtherPublic) {
		t.Errorf("another public connection: %v, want errOtherPublic", err)
	}
	if _, _, err := planShare(conns[1:], "{TUN}", nil); err == nil {
		t.Error("a tunnel that is not there is shared")
	}
}

func TestUnreadableConnectionsKeepSavedStateAndBlockShare(t *testing.T) {
	was := map[string]icsWas{
		"{VISIBLE}":    {},
		"{UNREADABLE}": {Enabled: true, Type: icsPrivate},
		"{GONE}":       {},
	}
	conns := []icsState{{guid: "{VISIBLE}", enabled: true, typ: icsPrivate}}

	// When enumeration is complete, unseen entries are dropped.
	if got := unrestoredSharing(conns, was, false, nil); got != nil {
		t.Fatalf("complete enumeration kept %+v, want nil", got)
	}
	// Known unreadable GUID preserves only that GUID's saved state.
	got := unrestoredSharing(conns, was, false, map[string]error{"{unreadable}": errors.New("boom")})
	want := map[string]icsWas{"{UNREADABLE}": {Enabled: true, Type: icsPrivate}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unreadable GUID kept %+v, want %+v", got, want)
	}
	// Incomplete enumeration (unknown GUID failed) preserves every unseen entry.
	got = unrestoredSharing(conns, was, true, nil)
	wantAll := map[string]icsWas{
		"{UNREADABLE}": {Enabled: true, Type: icsPrivate},
		"{GONE}":       {},
	}
	if !reflect.DeepEqual(got, wantAll) {
		t.Fatalf("incomplete enumeration kept %+v, want %+v", got, wantAll)
	}

	var m icsManager
	m.recordUnreadable("{AB12}", errors.New("SharingEnabled failed"))
	if err := m.unreadableError(); err == nil {
		t.Fatal("expected unreadableError for known GUID")
	}
	m.recordUnreadable("", errors.New("NetConnectionProps failed"))
	if !m.incomplete || m.unreadableError() == nil {
		t.Fatal("expected incomplete flag and unreadableError for unknown GUID")
	}
}
