package helper

import (
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"sort"
	"strings"

	"github.com/flint-proxy/flint/internal/compile"
)

// Guard is the firewall side of the tunnel: rules that outlive the core.
//
// The routes of the tunnel only say where traffic should go. A socket bound to
// a network interface ignores them, the tunnel carries no IPv6, and when the
// core dies the routes go with it. The guard closes these three doors.
//
// A guard is declarative: each Engage puts in place what the options ask
// for and takes away what they no longer ask for, sharing included.
type Guard interface {
	// Engage loads the rules. While they are in place, IPv6 leaves the host
	// only towards the local network. With Full set, the same holds for IPv4:
	// what does not go into the tunnel device, come from the core, or stay in
	// the local network is refused. An empty TUN means the device is gone.
	// With Share, the devices on the shared interfaces go into the tunnel
	// and nowhere else. It fails only when the rules of the host could not
	// be loaded; a problem of sharing alone is told by ShareReporter.
	Engage(opts GuardOptions) error
	// Release removes the rules, and undoes what sharing changed in the
	// system, also what a helper that died before left.
	Release() error
	// Holding reports whether the full rules are in place right now.
	Holding() bool
}

// ShareTarget is one interface the system shares its connection on.
type ShareTarget struct {
	// Interface is the name the system gives it: "bridge104", "wlp2s0",
	// "Local Area Connection* 10".
	Interface string
	// Prefix is its IPv4 network, masked: 192.168.2.0/24.
	Prefix netip.Prefix
	// LUID is the locally unique identifier on Windows; 0 elsewhere.
	LUID uint64
	// Index is the interface index when known, else 0.
	Index int
}

// GuardOptions is what the guard is asked to hold.
type GuardOptions struct {
	// TUN is the tunnel device; empty when it is gone, as when the core died
	// under a full guard.
	TUN string
	// CoreGID is the group of the core, on Unix.
	CoreGID int
	// Full is the full guard: Protect.
	Full bool
	// Share lets the devices on Targets through the tunnel.
	Share bool
	// Targets are the shared interfaces found, sorted by Interface; ignored
	// without Share.
	Targets []ShareTarget
}

// sharing says whether the options share the tunnel with anyone right now.
func (o GuardOptions) sharing() bool { return o.Share && len(o.Targets) > 0 }

// ShareReporter is a guard that sets up more than rules for sharing:
// forwarding, the sharing of the system, routing rules. After an Engage that
// succeeded, ShareProblem says why sharing could not be set up in full; nil
// means it is. Such a guard keeps the shared devices blocked while it is not.
type ShareReporter interface{ ShareProblem() error }

// sharedMSS is the largest TCP segment of a shared device: the device MTU
// of a shared tunnel, 1380, less 40 bytes of headers.
const sharedMSS = 1340

// shareLabel names a target for people: "bridge104 (192.168.2.0/24)".
func shareLabel(t ShareTarget) string { return t.Interface + " (" + t.Prefix.String() + ")" }

// shareLabels names every target, in their order; never nil.
func shareLabels(ts []ShareTarget) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, shareLabel(t))
	}
	return out
}

// sortTargets returns a copy sorted by Interface, then Prefix.
func sortTargets(ts []ShareTarget) []ShareTarget {
	if len(ts) == 0 {
		return nil
	}
	out := append([]ShareTarget(nil), ts...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Interface != out[j].Interface {
			return out[i].Interface < out[j].Interface
		}
		return out[i].Prefix.String() < out[j].Prefix.String()
	})
	return out
}

// sameTargets says whether two lists name the same interfaces and networks,
// in any order.
func sameTargets(a, b []ShareTarget) bool {
	if len(a) != len(b) {
		return false
	}
	a, b = sortTargets(a), sortTargets(b)
	for i := range a {
		if a[i].Interface != b[i].Interface || a[i].Prefix != b[i].Prefix || a[i].LUID != b[i].LUID || a[i].Index != b[i].Index {
			return false
		}
	}
	return true
}

// CoreGID is the group the core runs under while the guard is on. The group
// has no members and no name: it exists so that a firewall rule can tell the
// connections of the core from all others, root's included.
const CoreGID = 49251

// The kinds of guard a Status reports.
const (
	GuardIPv6 = "ipv6" // IPv6 is closed; IPv4 past the tunnel is not
	GuardFull = "full" // nothing leaves past the tunnel
)

// guardLabel marks the rule that makes a guard full; Holding looks for it.
const guardLabel = "flint-guard"

// local is where traffic may go without the tunnel: the private ranges, link
// and multicast scopes. The system routes these past the tunnel anyway.
var (
	localV4 = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "224.0.0.0/4", "255.255.255.255/32"}
	localV6 = []string{"fe80::/10", "fc00::/7", "ff00::/8"}
)

// pfRules writes the rules for pf. connected are the networks the host is in
// right now, for those of them that are outside the private ranges.
func pfRules(opts GuardOptions, connected []string) string {
	return pfShareRules(opts, opts.TUN, connected)
}

// shareTag marks a packet that came in from a shared device.
const shareTag = "FLINT_SHARE"

// pfShareRules is pfRules with the device the shared devices may go out on
// given apart: empty keeps them blocked while the host keeps its tunnel.
//
// pf takes the rules of an anchor in sections, all scrub rules first, then
// all translation rules, then the filter; one out of place fails the whole
// anchor.
func pfShareRules(opts GuardOptions, shareTUN string, connected []string) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	tun, full := opts.TUN, opts.Full
	var targets []ShareTarget
	if opts.sharing() {
		targets = sortTargets(opts.Targets)
	}

	// A shared device sends segments for its own link; the tunnel is smaller.
	for _, t := range targets {
		line("scrub on %s all max-mss %d", t.Interface, sharedMSS)
	}
	if shareTUN != "" {
		for _, t := range targets {
			line("nat on %s inet from %s to any -> (%s)", shareTUN, t.Prefix.Masked(), shareTUN)
		}
	}

	// "flags any": a connection opened a moment before the rules were loaded
	// must go on, not only a new one.
	line("pass quick on lo0 all flags any")
	// A shared device reaches this host for its address and names, and
	// everything else it sends is marked to go into the tunnel and nowhere
	// else: not to the local network, the gateway, or past the tunnel.
	// The states are bound to their interface: a state of pf floats by
	// default, and one made on the way in would let the same packet out on
	// any interface without asking the rules below.
	for _, t := range targets {
		network := t.Prefix.Masked()
		line("block drop in quick on %s inet6 from any to ! fe80::/10", t.Interface)
		line("pass in quick on %s inet from %s to (%s) flags any keep state (if-bound)", t.Interface, network, t.Interface)
		// DHCP comes from 0.0.0.0, to this host or to everyone; to anyone
		// else it is tagged like the rest.
		line("pass in quick on %s inet proto udp from any port 68 to { (%s), 255.255.255.255 } port 67 keep state (if-bound)", t.Interface, t.Interface)
		line("pass in quick on %s inet from %s to any tag %s keep state (if-bound)", t.Interface, network, shareTag)
		line("block drop in quick on %s inet all", t.Interface)
	}
	if len(targets) > 0 {
		if shareTUN != "" {
			line("pass out quick on %s inet tagged %s keep state (if-bound)", shareTUN, shareTag)
		}
		line("block drop out quick inet tagged %s", shareTag)
	}
	if tun != "" && full {
		line("pass quick on %s all flags any", tun)
	}
	if opts.CoreGID != 0 {
		line("pass out quick proto { tcp, udp } all group %d flags any", opts.CoreGID)
	}
	if full {
		// Names are resolved inside the tunnel or by the core, never by the
		// resolver of the local network: a name is a leak too.
		line("block return out quick proto { tcp, udp } to any port { 53, 853 }")
		line("pass out quick inet from any to { %s }", strings.Join(append(append([]string{}, localV4...), connected...), ", "))
	}
	line("pass out quick inet6 from any to { %s }", strings.Join(localV6, ", "))
	if full {
		line("block return out all label %q", guardLabel)
	} else {
		line("block return out inet6 all")
	}
	return b.String()
}

// pfDropShared is the rules of the host and the plainest way to keep the
// shared devices in.
func pfDropShared(opts GuardOptions, connected []string) string {
	host := opts
	host.Share, host.Targets = false, nil
	rules := pfRules(host, connected)
	for _, t := range sortTargets(opts.Targets) {
		rules += fmt.Sprintf("block drop in quick on %s all\n", t.Interface)
	}
	return rules
}

// connectedNetworks lists the IPv4 networks of the interfaces that are up,
// leaving out the loopback and the ranges the tunnel uses. A virtual machine
// or a container network sits there, and it is as local as the Wi-Fi.
func connectedNetworks() []string {
	tunnelRange := netip.MustParsePrefix("198.18.0.0/16")
	seen := map[string]bool{}
	interfaces, _ := net.Interfaces()
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			prefix, err := netip.ParsePrefix(ipnet.String())
			if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 8 {
				continue
			}
			prefix = prefix.Masked()
			if prefix.Addr().IsPrivate() || prefix.Addr().IsLinkLocalUnicast() || tunnelRange.Overlaps(prefix) {
				continue
			}
			seen[prefix.String()] = true
		}
	}
	var out []string
	for network := range seen {
		out = append(out, network)
	}
	sort.Strings(out)
	return out
}

type tunIface struct {
	name  string
	flags net.Flags
	addrs []netip.Addr
}

// tunName finds the tunnel device by its address. On Linux and Windows the
// device has a name of its own as well, so another tunnel on the same addresses
// is not taken for Flint's.
func tunName() string {
	raw, _ := net.Interfaces()
	ifaces := make([]tunIface, 0, len(raw))
	for _, iface := range raw {
		addrs, _ := iface.Addrs()
		var parsed []netip.Addr
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok {
				if addr, ok := netip.AddrFromSlice(ipnet.IP); ok {
					parsed = append(parsed, addr.Unmap())
				}
			}
		}
		ifaces = append(ifaces, tunIface{name: iface.Name, flags: iface.Flags, addrs: parsed})
	}
	return tunNameFrom(runtime.GOOS, ifaces)
}

func tunNameFrom(goos string, ifaces []tunIface) string {
	for _, iface := range ifaces {
		if iface.flags&net.FlagUp == 0 {
			continue
		}
		switch goos {
		case "linux":
			if iface.name != compile.LinuxDevice {
				continue
			}
		case "windows":
			if iface.name != compile.WindowsDevice {
				continue
			}
		}
		for _, addr := range iface.addrs {
			if tunPrefix.Contains(addr) {
				return iface.name
			}
		}
	}
	return ""
}
