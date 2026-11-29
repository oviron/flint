package helper

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheNftRulesOfAFullGuard(t *testing.T) {
	rules := nftRules("flint", CoreGID, true, []string{"203.0.113.0/24"})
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
	if gone := nftRules("", CoreGID, true, nil); strings.Contains(gone, `oifname "flint"`) || !strings.Contains(gone, guardLabel) {
		t.Errorf("got:\n%s", gone)
	}
	// Without the full guard IPv4 is left alone and the device is not named.
	loose := nftRules("flint", CoreGID, false, nil)
	if strings.Contains(loose, `oifname "flint"`) || strings.Contains(loose, "ip daddr") || strings.Contains(loose, guardLabel) || !strings.Contains(loose, "meta nfproto ipv6 reject") {
		t.Errorf("got:\n%s", loose)
	}
	// Overlapping connected networks are pruned so nftables does not reject the set.
	overlap := nftRules("flint", CoreGID, true, []string{"100.64.0.0/10", "100.64.1.0/24", "10.1.2.0/24"})
	if !strings.Contains(overlap, "100.64.0.0/10") || strings.Contains(overlap, "100.64.1.0/24") || strings.Contains(overlap, "10.1.2.0/24") {
		t.Errorf("overlapping prefixes were not pruned:\n%s", overlap)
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
		"full":         nftRules("flint", CoreGID, true, []string{"203.0.113.0/24"}),
		"full, no tun": nftRules("", CoreGID, true, nil),
		"ipv6":         nftRules("flint", CoreGID, false, nil),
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
