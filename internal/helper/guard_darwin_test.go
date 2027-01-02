package helper

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// pfVariants are the rules of every kind of guard: full or not, shared or
// not, with the device or without, with no, one and two shared interfaces.
func pfVariants() map[string]GuardOptions {
	targets := [][]ShareTarget{
		nil,
		{shareTarget("bridge104", "192.168.2.0/24")},
		{shareTarget("bridge105", "192.168.3.0/24"), shareTarget("bridge104", "192.168.2.0/24")},
	}
	out := map[string]GuardOptions{}
	for _, full := range []bool{true, false} {
		for _, share := range []bool{true, false} {
			for _, tun := range []string{"utun9", ""} {
				for n, ts := range targets {
					name := fmt.Sprintf("full=%v share=%v tun=%q targets=%d", full, share, tun, n)
					out[name] = GuardOptions{TUN: tun, CoreGID: CoreGID, Full: full, Share: share, Targets: ts}
				}
			}
		}
	}
	return out
}

// pfctl -n reads rules without loading them, and needs no privileges.
func TestTheFirewallAcceptsTheRules(t *testing.T) {
	if _, err := os.Stat("/sbin/pfctl"); err != nil {
		t.Skip("no pfctl here")
	}
	type variant struct {
		rules string
		full  bool
	}
	variants := map[string]variant{
		"full":         {pfRules(GuardOptions{TUN: "utun9", CoreGID: CoreGID, Full: true}, []string{"198.19.248.0/22"}), true},
		"full, no tun": {pfRules(GuardOptions{CoreGID: CoreGID, Full: true}, nil), true},
		"ipv6":         {pfRules(GuardOptions{TUN: "utun9", CoreGID: CoreGID}, nil), false},
	}
	for name, opts := range pfVariants() {
		variants[name] = variant{pfRules(opts, []string{"198.19.248.0/22"}), opts.Full}
	}
	// Sharing that could not be set up keeps the host's tunnel.
	variants["full, sharing blocked"] = variant{pfShareRules(GuardOptions{TUN: "utun9", CoreGID: CoreGID, Full: true, Share: true,
		Targets: []ShareTarget{shareTarget("bridge104", "192.168.2.0/24")}}, "", nil), true}
	for name, v := range variants {
		rules := v.rules
		cmd := exec.Command("/sbin/pfctl", "-vnf", "-")
		cmd.Stdin = strings.NewReader(rules)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) || strings.Contains(string(out), "Operation not permitted") {
			t.Skipf("pfctl cannot be run here: %v: %s", err, out)
		}
		if err != nil {
			t.Errorf("%s: %v\n%s\n%s", name, err, out, rules)
		}
		if v.full != strings.Contains(string(out), guardLabel) {
			t.Errorf("%s: the label that marks a full guard is where it should not be:\n%s", name, out)
		}
		// pf reads every state of a shared device as bound to its interface:
		// a floating one would let it out past the tagged block.
		for _, l := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(l, "pass") && (strings.Contains(l, shareTag) || strings.Contains(l, "port = 67")) && !strings.Contains(l, "keep state (if-bound)") {
				t.Errorf("%s: a floating state for shared devices: %s", name, l)
			}
		}
	}
}

func TestTheRulesOfAFullGuard(t *testing.T) {
	rules := pfRules(GuardOptions{TUN: "utun9", CoreGID: CoreGID, Full: true}, nil)
	for _, want := range []string{"on utun9", "group 49251", "port { 53, 853 }", "192.168.0.0/16", "block return out all"} {
		if !strings.Contains(rules, want) {
			t.Errorf("no %q in:\n%s", want, rules)
		}
	}
	// Without the full guard IPv4 is left alone and the device is not named.
	loose := pfRules(GuardOptions{TUN: "utun9", CoreGID: CoreGID}, nil)
	if strings.Contains(loose, "utun9") || strings.Contains(loose, "block return out all") || !strings.Contains(loose, "block return out inet6 all") {
		t.Errorf("got:\n%s", loose)
	}
}

// index is where the first line starting with prefix is, or -1.
func index(lines []string, prefix string) int {
	for i, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return i
		}
	}
	return -1
}

func TestTheRulesOfASharedGuard(t *testing.T) {
	for name, opts := range pfVariants() {
		rules := pfRules(opts, []string{"198.19.248.0/22"})
		lines := strings.Split(strings.TrimSpace(rules), "\n")
		sharing := opts.Share && len(opts.Targets) > 0

		// pf takes scrub, then nat, then the filter; the first filter rule
		// is the loopback one.
		filter := index(lines, "pass quick on lo0")
		if filter < 0 {
			t.Fatalf("%s: no filter:\n%s", name, rules)
		}
		for i, l := range lines {
			if strings.HasPrefix(l, "scrub") && i > filter || strings.HasPrefix(l, "nat") && i > filter {
				t.Errorf("%s: %q after the filter:\n%s", name, l, rules)
			}
			if strings.HasPrefix(l, "scrub") && index(lines, "nat") >= 0 && i > index(lines, "nat") {
				t.Errorf("%s: scrub after nat:\n%s", name, rules)
			}
		}
		if full := strings.Contains(rules, guardLabel); full != opts.Full {
			t.Errorf("%s: the label is where it should not be:\n%s", name, rules)
		}
		if strings.Contains(rules, "bridge10") && !sharing {
			t.Errorf("%s: a shared interface named while not sharing:\n%s", name, rules)
		}
		if !sharing {
			if strings.Contains(rules, "tagged") || strings.Contains(rules, "scrub") || strings.Contains(rules, "nat ") {
				t.Errorf("%s: sharing rules while not sharing:\n%s", name, rules)
			}
			continue
		}
		if nat := index(lines, "nat"); (nat >= 0) != (opts.TUN != "") {
			t.Errorf("%s: translation must be there exactly with the device:\n%s", name, rules)
		}
		var want []string
		for _, tg := range sortTargets(opts.Targets) {
			want = append(want, fmt.Sprintf("scrub on %s all max-mss 1340", tg.Interface))
		}
		if opts.TUN != "" {
			for _, tg := range sortTargets(opts.Targets) {
				want = append(want, fmt.Sprintf("nat on utun9 inet from %s to any -> (utun9)", tg.Prefix))
			}
		}
		want = append(want, "pass quick on lo0 all flags any")
		for _, tg := range sortTargets(opts.Targets) {
			want = append(want,
				fmt.Sprintf("block drop in quick on %s inet6 from any to ! fe80::/10", tg.Interface),
				fmt.Sprintf("pass in quick on %s inet from %s to (%s) flags any keep state (if-bound)", tg.Interface, tg.Prefix, tg.Interface),
				fmt.Sprintf("pass in quick on %s inet proto udp from any port 68 to { (%s), 255.255.255.255 } port 67 keep state (if-bound)", tg.Interface, tg.Interface),
				fmt.Sprintf("pass in quick on %s inet from %s to any tag FLINT_SHARE keep state (if-bound)", tg.Interface, tg.Prefix),
				fmt.Sprintf("block drop in quick on %s inet all", tg.Interface))
		}
		if opts.TUN != "" {
			want = append(want, "pass out quick on utun9 inet tagged FLINT_SHARE keep state (if-bound)")
		}
		want = append(want, "block drop out quick inet tagged FLINT_SHARE")
		if got := strings.Join(lines[:len(want)], "\n"); got != strings.Join(want, "\n") {
			t.Errorf("%s:\ngot\n%s\nwant\n%s", name, got, strings.Join(want, "\n"))
		}
		// A shared device must not reach the local networks the host does.
		if local := index(lines, "pass out quick inet from any to {"); local >= 0 && local < index(lines, "block drop out quick inet tagged") {
			t.Errorf("%s: the local networks come before the block:\n%s", name, rules)
		}
		if strings.Contains(rules, "bridge100 ") {
			t.Errorf("%s: a bridge that is not shared is named:\n%s", name, rules)
		}
	}
}

// Sharing that cannot be set up blocks the shared devices and keeps the
// tunnel of the host.
func TestBlockedSharingKeepsTheHostTunnel(t *testing.T) {
	opts := GuardOptions{TUN: "utun9", CoreGID: CoreGID, Full: true, Share: true, Targets: []ShareTarget{shareTarget("bridge104", "192.168.2.0/24")}}
	rules := pfShareRules(opts, "", nil)
	if strings.Contains(rules, "nat ") || strings.Contains(rules, "pass out quick on utun9 inet tagged") {
		t.Errorf("shared devices may still go out:\n%s", rules)
	}
	if !strings.Contains(rules, "pass quick on utun9 all flags any") || !strings.Contains(rules, "block drop out quick inet tagged FLINT_SHARE") {
		t.Errorf("got:\n%s", rules)
	}
}

// pf reads the rules, without loading them.
func TestPfAcceptsTheRules(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	targets := []ShareTarget{{Interface: "bridge100", Prefix: netip.MustParsePrefix("192.168.2.0/24")}, {Interface: "bridge101", Prefix: netip.MustParsePrefix("192.168.3.0/24")}}
	for name, rules := range map[string]string{
		"full":                pfRules(GuardOptions{TUN: "utun9", CoreGID: CoreGID, Full: true}, nil),
		"share, full":         pfRules(GuardOptions{TUN: "utun9", CoreGID: CoreGID, Full: true, Share: true, Targets: targets}, nil),
		"share, ipv6":         pfRules(GuardOptions{TUN: "utun9", CoreGID: CoreGID, Share: true, Targets: targets}, nil),
		"share, closed":       pfShareRules(GuardOptions{TUN: "utun9", CoreGID: CoreGID, Full: true, Share: true, Targets: targets}, "", nil),
		"shared only dropped": pfDropShared(GuardOptions{TUN: "utun9", CoreGID: CoreGID, Full: true, Share: true, Targets: targets}, nil),
	} {
		if out, err := pfctl("", "-k", "192.0.2.0/24"); err != nil {
			t.Errorf("ending the connections of a network: %v: %s", err, out)
		}
		if out, err := pfctl(rules, "-n", "-a", pfAnchor, "-f", "-"); err != nil {
			t.Errorf("%s: %v: %s\n%s", name, err, out, rules)
		}
	}
}
