package helper

import (
	"encoding/json"
	"net/netip"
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
	if s := loadShare(); !s.empty() {
		t.Fatalf("nothing saved reads as %+v", s)
	}
	s := &shareSaved{
		Forwarding: map[uint64]bool{0x1234: false},
		Tunnels:    []string{"{00000000-0000-0000-0000-000000000001}"},
		Sharing:    map[string]icsWas{"{00000000-0000-0000-0000-000000000002}": {Enabled: false, Type: icsPrivate}},
	}
	if err := s.store(); err != nil {
		t.Fatal(err)
	}
	got := loadShare()
	a, _ := json.Marshal(s)
	b, _ := json.Marshal(got)
	if string(a) != string(b) {
		t.Fatalf("read back %s, want %s", b, a)
	}
	if err := (&shareSaved{}).store(); err != nil {
		t.Fatal(err)
	}
	if s := loadShare(); !s.empty() {
		t.Fatalf("nothing left reads as %+v", s)
	}
}
