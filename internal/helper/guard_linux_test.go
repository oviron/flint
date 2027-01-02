package helper

import (
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTheNftRulesOfAFullGuard(t *testing.T) {
	rules := nftRules(GuardOptions{TUN: "flint", CoreGID: CoreGID, Full: true}, []string{"203.0.113.0/24"})
	for _, want := range []string{
		"table inet flint\ndelete table inet flint\ntable inet flint {",
		"hook output",
		`oifname "lo" accept`,
		`oifname "flint" accept`,
		"meta skgid 49251",
		"th dport { 53, 853 } reject",
		"192.168.0.0/16, 169.254.0.0/16, 224.0.0.0/4, 255.255.255.255/32, 203.0.113.0/24 }",
		"ip6 daddr { fe80::/10, fc00::/7, ff00::/8 } accept",
		`reject comment "flint-guard"`,
	} {
		if !strings.Contains(rules, want) {
			t.Errorf("no %q in:\n%s", want, rules)
		}
	}
	// The core goes out before the block on resolvers, and the block before
	// the local network: a resolver on the LAN is no exception.
	if !(strings.Index(rules, "skgid") < strings.Index(rules, "dport { 53, 853 }") && strings.Index(rules, "dport { 53, 853 }") < strings.Index(rules, "ip daddr")) {
		t.Errorf("the rules are out of order:\n%s", rules)
	}
	// Without the device, nothing goes into it: the name may be someone else's.
	if gone := nftRules(GuardOptions{CoreGID: CoreGID, Full: true}, nil); strings.Contains(gone, `oifname "flint"`) || !strings.Contains(gone, guardLabel) {
		t.Errorf("got:\n%s", gone)
	}
	// Without the full guard IPv4 is left alone and the device is not named.
	loose := nftRules(GuardOptions{TUN: "flint", CoreGID: CoreGID}, nil)
	if strings.Contains(loose, `oifname "flint"`) || strings.Contains(loose, "ip daddr") || strings.Contains(loose, guardLabel) || !strings.Contains(loose, "meta nfproto ipv6 reject") {
		t.Errorf("got:\n%s", loose)
	}
	// Overlapping connected networks are pruned so nftables does not reject the set.
	overlap := nftRules(GuardOptions{TUN: "flint", CoreGID: CoreGID, Full: true}, []string{"100.64.0.0/10", "100.64.1.0/24", "10.1.2.0/24"})
	if !strings.Contains(overlap, "100.64.0.0/10") || strings.Contains(overlap, "100.64.1.0/24") || strings.Contains(overlap, "10.1.2.0/24") {
		t.Errorf("overlapping prefixes were not pruned:\n%s", overlap)
	}
}

// The rules of a guard that shares nothing are the rules of before, to the byte.
func TestTheNftRulesWithoutSharingAreUnchanged(t *testing.T) {
	want := "table inet flint\n" +
		"delete table inet flint\n" +
		"table inet flint {\n" +
		"\tchain output {\n" +
		"\t\ttype filter hook output priority filter; policy accept;\n" +
		"\t\toifname \"lo\" accept\n" +
		"\t\toifname \"flint\" accept\n" +
		"\t\tmeta skgid 49251 meta l4proto { tcp, udp } accept\n" +
		"\t\tmeta l4proto { tcp, udp } th dport { 53, 853 } reject\n" +
		"\t\tip daddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16, 224.0.0.0/4, 255.255.255.255/32, 203.0.113.0/24 } accept\n" +
		"\t\tip6 daddr { fe80::/10, fc00::/7, ff00::/8 } accept\n" +
		"\t\treject comment \"flint-guard\"\n" +
		"\t}\n" +
		"}\n"
	full := GuardOptions{TUN: "flint", CoreGID: CoreGID, Full: true}
	connected := []string{"203.0.113.0/24"}
	if got := nftRules(full, connected); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	// Share asked for, but nothing is shared yet; or targets without Share.
	waiting := full
	waiting.Share = true
	idle := full
	idle.Targets = []ShareTarget{{Interface: "wlp2s0", Prefix: netip.MustParsePrefix("10.42.0.0/24")}}
	for name, opts := range map[string]GuardOptions{"waiting": waiting, "not shared": idle} {
		if got := nftRules(opts, connected); got != want {
			t.Errorf("%s: got:\n%s", name, got)
		}
	}
}

var (
	oneTarget  = []ShareTarget{{Interface: "wlp2s0", Prefix: netip.MustParsePrefix("10.42.0.0/24")}}
	twoTargets = []ShareTarget{
		{Interface: "wlp2s0", Prefix: netip.MustParsePrefix("10.42.0.0/24")},
		{Interface: "enp3s0", Prefix: netip.MustParsePrefix("192.168.2.0/24")},
	}
)

func TestTheNftRulesOfSharing(t *testing.T) {
	rules := nftRules(GuardOptions{TUN: "flint", CoreGID: CoreGID, Full: true, Share: true, Targets: twoTargets}, nil)
	shared := `{ "enp3s0", "wlp2s0" }`
	for _, want := range []string{
		"\tchain forward {\n\t\ttype filter hook forward priority filter; policy accept;\n",
		"\t\tiifname " + shared + " meta nfproto ipv6 drop\n",
		"\t\tiifname " + shared + " tcp flags syn tcp option maxseg size set 1340\n",
		"\t\toifname " + shared + " tcp flags syn tcp option maxseg size set 1340\n",
		"\t\tiifname " + shared + " oifname \"flint\" accept\n",
		"\t\tiifname \"flint\" oifname " + shared + " ct state established,related accept\n",
		"\t\tiifname " + shared + " drop comment \"flint-share-guard\"\n\t}\n",
		"\tchain postrouting {\n\t\ttype nat hook postrouting priority srcnat; policy accept;\n\t\tiifname " + shared + " oifname \"flint\" masquerade\n\t}\n}\n",
		`reject comment "flint-guard"`,
	} {
		if !strings.Contains(rules, want) {
			t.Errorf("no %q in:\n%s", want, rules)
		}
	}
	// IPv6 goes first, the way into the tunnel before the block of the rest.
	order := []string{"hook output", "hook forward", "nfproto ipv6 drop", "maxseg", `} oifname "flint" accept`, "established,related", "flint-share-guard", "hook postrouting"}
	for i := 1; i < len(order); i++ {
		if strings.Index(rules, order[i-1]) > strings.Index(rules, order[i]) {
			t.Errorf("%q comes after %q:\n%s", order[i-1], order[i], rules)
		}
	}
	// The full guard of the host does not hold back the rule for the shared
	// devices: a host guard of IPv6 alone shares as well.
	loose := nftRules(GuardOptions{TUN: "flint", CoreGID: CoreGID, Share: true, Targets: oneTarget}, nil)
	for _, want := range []string{`iifname { "wlp2s0" } oifname "flint" accept`, `iifname { "wlp2s0" } drop comment "flint-share-guard"`, "masquerade", "meta nfproto ipv6 reject"} {
		if !strings.Contains(loose, want) {
			t.Errorf("no %q in:\n%s", want, loose)
		}
	}
	if strings.Contains(loose, `reject comment "flint-guard"`) {
		t.Errorf("a loose guard holds the host:\n%s", loose)
	}
	// Without the device the shared devices are blocked: nothing is let
	// through or translated, the IPv6 and the final drop stay.
	for name, gone := range map[string]string{
		"core died":   nftRules(GuardOptions{CoreGID: CoreGID, Full: true, Share: true, Targets: oneTarget}, nil),
		"set up fail": nftShareRules(GuardOptions{TUN: "flint", CoreGID: CoreGID, Full: true, Share: true, Targets: oneTarget}, "", nil),
	} {
		forward := gone[strings.Index(gone, "chain forward"):]
		if strings.Contains(forward, `"flint"`) || strings.Contains(gone, "postrouting") || strings.Contains(gone, "masquerade") {
			t.Errorf("%s: the shared devices are let through:\n%s", name, gone)
		}
		for _, want := range []string{"hook forward", `iifname { "wlp2s0" } meta nfproto ipv6 drop`, `iifname { "wlp2s0" } drop comment "flint-share-guard"`} {
			if !strings.Contains(gone, want) {
				t.Errorf("%s: no %q in:\n%s", name, want, gone)
			}
		}
	}
	// The host keeps its tunnel while the shared devices are blocked.
	if failed := nftShareRules(GuardOptions{TUN: "flint", CoreGID: CoreGID, Full: true, Share: true, Targets: oneTarget}, "", nil); !strings.Contains(failed, "\t\toifname \"flint\" accept\n") {
		t.Errorf("the host lost its tunnel:\n%s", failed)
	}
}

// nft -c checks the rules against the kernel without loading them; it needs
// root, so the test runs only as root, on a host with nftables.
func TestNftAcceptsTheRules(t *testing.T) {
	path, err := exec.LookPath("nft")
	if err != nil || os.Geteuid() != 0 {
		t.Skip("needs root and nft")
	}
	for name, rules := range map[string]string{
		"full":                 nftRules(GuardOptions{TUN: "flint", CoreGID: CoreGID, Full: true}, []string{"203.0.113.0/24"}),
		"shared only dropped":  nftDropShared(GuardOptions{TUN: "flint", CoreGID: CoreGID, Full: true, Share: true, Targets: twoTargets}, nil),
		"full, no tun":         nftRules(GuardOptions{CoreGID: CoreGID, Full: true}, nil),
		"ipv6":                 nftRules(GuardOptions{TUN: "flint", CoreGID: CoreGID}, nil),
		"share, full":          nftRules(GuardOptions{TUN: "flint", CoreGID: CoreGID, Full: true, Share: true, Targets: twoTargets}, []string{"203.0.113.0/24"}),
		"share, full, no tun":  nftRules(GuardOptions{CoreGID: CoreGID, Full: true, Share: true, Targets: twoTargets}, nil),
		"share, ipv6":          nftRules(GuardOptions{TUN: "flint", CoreGID: CoreGID, Share: true, Targets: oneTarget}, nil),
		"share, ipv6, no tun":  nftRules(GuardOptions{CoreGID: CoreGID, Share: true, Targets: oneTarget}, nil),
		"share, set up failed": nftShareRules(GuardOptions{TUN: "flint", CoreGID: CoreGID, Full: true, Share: true, Targets: oneTarget}, "", nil),
	} {
		file := filepath.Join(t.TempDir(), "rules")
		if err := os.WriteFile(file, []byte(rules), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(path, "-c", "-f", file).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s\n%s", name, err, out, rules)
		}
	}
}

// fakeSystem records what the guard does to the system, in order.
type fakeSystem struct {
	log      []string
	setUp    error
	loadFail func(rules string) error
}

func (f *fakeSystem) install(t *testing.T) {
	t.Helper()
	load, up, down := loadRules, setUpShare, tearDownShare
	t.Cleanup(func() { loadRules, setUpShare, tearDownShare = load, up, down })
	loadRules = func(rules string) error {
		kind := "host"
		switch {
		case strings.Contains(rules, "masquerade"):
			kind = "open"
		case strings.Contains(rules, "hook forward"):
			kind = "closed"
		}
		f.log = append(f.log, "load "+kind)
		if f.loadFail != nil {
			return f.loadFail(rules)
		}
		return nil
	}
	setUpShare = func(GuardOptions) error { f.log = append(f.log, "set up"); return f.setUp }
	tearDownShare = func() error { f.log = append(f.log, "tear down"); return nil }
}

// The shared devices are let into the tunnel only after the kernel is set up
// for them; until then, and when that fails, they are blocked.
func TestTheSharedDevicesAreLetInLast(t *testing.T) {
	sharing := GuardOptions{TUN: "flint", CoreGID: CoreGID, Full: true, Share: true, Targets: oneTarget}
	for _, c := range []struct {
		name     string
		opts     GuardOptions
		setUp    error
		loadFail func(string) error
		want     []string
		problem  bool
		engage   bool
	}{
		{name: "fine", opts: sharing, want: []string{"load closed", "set up", "load open"}},
		{name: "set up failed", opts: sharing, setUp: errors.New("no"), want: []string{"load closed", "set up"}, problem: true},
		{name: "no tunnel", opts: GuardOptions{CoreGID: CoreGID, Full: true, Share: true, Targets: oneTarget}, want: []string{"load closed", "set up"}},
		{name: "open refused", opts: sharing, loadFail: func(rules string) error {
			if strings.Contains(rules, "masquerade") {
				return errors.New("refused")
			}
			return nil
		}, want: []string{"load closed", "set up", "load open"}, problem: true},
		{name: "host refused", opts: sharing, loadFail: func(string) error { return errors.New("refused") }, want: []string{"load closed", "load closed"}, engage: true},
		{name: "a part of sharing refused", opts: sharing, loadFail: func(rules string) error {
			if strings.Contains(rules, "maxseg") {
				return errors.New("refused")
			}
			return nil
		}, want: []string{"load closed", "load closed"}, problem: true},
		{name: "not shared", opts: GuardOptions{TUN: "flint", CoreGID: CoreGID, Full: true}, want: []string{"tear down", "load host"}},
	} {
		f := &fakeSystem{setUp: c.setUp, loadFail: c.loadFail}
		f.install(t)
		g := &nftGuard{}
		err := g.Engage(c.opts)
		if (err != nil) != c.engage || !reflect.DeepEqual(f.log, c.want) || (g.ShareProblem() != nil) != c.problem {
			t.Errorf("%s: engage %v, did %v, problem %v", c.name, err, f.log, g.ShareProblem())
		}
	}
}
