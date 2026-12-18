package helper

import (
	"net"
	"net/netip"
	"testing"

	"github.com/oviron/flint/internal/compile"
)

func TestTunNameFrom(t *testing.T) {
	tunIP := []netip.Addr{netip.MustParseAddr("198.18.0.1")}

	t.Run("windows picks Flint only and ignores Meta or third-party TUN", func(t *testing.T) {
		if got := tunNameFrom("windows", []tunIface{
			{name: "Meta", flags: net.FlagUp, addrs: tunIP},
			{name: "other-tun", flags: net.FlagUp, addrs: tunIP},
		}); got != "" {
			t.Fatalf("expected empty when only foreign TUNs are up, got %q", got)
		}

		if got := tunNameFrom("windows", []tunIface{
			{name: "Meta", flags: net.FlagUp, addrs: tunIP},
			{name: compile.WindowsDevice, flags: net.FlagUp, addrs: tunIP},
		}); got != compile.WindowsDevice {
			t.Fatalf("expected %q, got %q", compile.WindowsDevice, got)
		}

		if got := tunNameFrom("windows", []tunIface{
			{name: compile.WindowsDevice, flags: 0, addrs: tunIP},
		}); got != "" {
			t.Fatalf("expected empty when Flint adapter is down, got %q", got)
		}

		if got := tunNameFrom("windows", []tunIface{
			{name: compile.WindowsDevice, flags: net.FlagUp, addrs: []netip.Addr{netip.MustParseAddr("192.168.1.50")}},
		}); got != "" {
			t.Fatalf("expected empty when Flint adapter is outside tunnel prefix, got %q", got)
		}
	})

	t.Run("linux picks LinuxDevice only", func(t *testing.T) {
		if got := tunNameFrom("linux", []tunIface{
			{name: "tun0", flags: net.FlagUp, addrs: tunIP},
			{name: compile.LinuxDevice, flags: net.FlagUp, addrs: tunIP},
		}); got != compile.LinuxDevice {
			t.Fatalf("expected %q, got %q", compile.LinuxDevice, got)
		}
	})

	t.Run("darwin picks up utun on tunnel prefix", func(t *testing.T) {
		if got := tunNameFrom("darwin", []tunIface{
			{name: "utun4", flags: 0, addrs: tunIP},
			{name: "utun5", flags: net.FlagUp, addrs: tunIP},
		}); got != "utun5" {
			t.Fatalf("expected utun5, got %q", got)
		}
	})
}
