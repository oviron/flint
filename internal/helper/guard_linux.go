package helper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// nftTable is the table of the rules. It is Flint's alone: the rules of
// firewalld, ufw, docker and the rest live in tables of their own and are
// left as they are. Each table sees every packet, so a packet another table
// drops stays dropped, and one this table refuses is refused whatever the
// others say.
const nftTable = "inet flint"

// NewGuard returns the guard of this system: a table of nftables.
func NewGuard() Guard { return &nftGuard{} }

// nftGuard remembers what it last engaged, for Present and ShareProblem.
type nftGuard struct {
	mu sync.Mutex
	// sharing is whether the rules hold the chain for the shared devices.
	sharing bool
	// shareProblem is why the shared devices are kept from the tunnel.
	shareProblem error
}

var errNoNft = errors.New("nftables is not installed (there is no nft command), so the firewall rules cannot be set")

func lookSbin(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	for _, dir := range []string{"/usr/sbin", "/sbin"} {
		path := dir + "/" + name
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	return "", exec.ErrNotFound
}

func nft(stdin string, args ...string) (string, error) {
	path, err := lookSbin("nft")
	if err != nil {
		return "", errNoNft
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("%v: %s", err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}

// nftRules writes the rules as one nft script: the table is made if it is
// missing, dropped, and made anew with the rules in a single transaction, so
// that there is no moment with half of them, or none.
func nftRules(opts GuardOptions, connected []string) string {
	return nftShareRules(opts, opts.TUN, connected)
}

// nftShareRules is nftRules with the device the shared devices may go to
// given apart: empty keeps them blocked while the host keeps its tunnel.
func nftShareRules(opts GuardOptions, shareTUN string, connected []string) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	tun, full := opts.TUN, opts.Full
	line("table %s", nftTable)
	line("delete table %s", nftTable)
	line("table %s {", nftTable)
	line("\tchain output {")
	// Only what the host itself sends: what it forwards for containers and
	// virtual machines passes another hook.
	line("\t\ttype filter hook output priority filter; policy accept;")
	line("\t\toifname \"lo\" accept")
	if tun != "" && full {
		line("\t\toifname %q accept", tun)
	}
	if opts.CoreGID != 0 {
		line("\t\tmeta skgid %d meta l4proto { tcp, udp } accept", opts.CoreGID)
	}
	if full {
		// Names are resolved inside the tunnel or by the core, never by the
		// resolver of the local network: a name is a leak too.
		line("\t\tmeta l4proto { tcp, udp } th dport { 53, 853 } reject")
		line("\t\tip daddr { %s } accept", strings.Join(disjointPrefixes(localV4, connected), ", "))
	}
	line("\t\tip6 daddr { %s } accept", strings.Join(localV6, ", "))
	if full {
		line("\t\treject comment %q", guardLabel)
	} else {
		line("\t\tmeta nfproto ipv6 reject")
	}
	line("\t}")
	if opts.sharing() {
		// What the shared devices send goes into the tunnel and nowhere
		// else: not out of the interface the host is connected through, not
		// to its gateway or the local network. What reaches the host itself,
		// as its address and names, passes the input hook and is not here.
		// Containers and virtual machines are never among the targets, so
		// their forwarding passes untouched.
		var names []string
		for _, t := range sortTargets(opts.Targets) {
			names = append(names, strconv.Quote(t.Interface))
		}
		shared := "{ " + strings.Join(names, ", ") + " }"
		line("\tchain forward {")
		line("\t\ttype filter hook forward priority filter; policy accept;")
		line("\t\tiifname %s meta nfproto ipv6 drop", shared)
		// The tunnel is smaller than the link of a shared device.
		line("\t\tiifname %s tcp flags syn tcp option maxseg size set %d", shared, sharedMSS)
		line("\t\toifname %s tcp flags syn tcp option maxseg size set %d", shared, sharedMSS)
		if shareTUN != "" {
			line("\t\tiifname %s oifname %q accept", shared, shareTUN)
			line("\t\tiifname %q oifname %s ct state established,related accept", shareTUN, shared)
		}
		line("\t\tiifname %s drop comment %q", shared, shareGuardLabel)
		line("\t}")
		if shareTUN != "" {
			line("\tchain postrouting {")
			line("\t\ttype nat hook postrouting priority srcnat; policy accept;")
			line("\t\tiifname %s oifname %q masquerade", shared, shareTUN)
			line("\t}")
		}
	}
	line("}")
	return b.String()
}

// nftDropShared is the rules of the host and the plainest way to keep the
// shared devices in.
func nftDropShared(opts GuardOptions, connected []string) string {
	host := opts
	host.Share, host.Targets = false, nil
	var b strings.Builder
	b.WriteString(nftRules(host, connected))
	fmt.Fprintf(&b, "table %s {\n\tchain forward {\n\t\ttype filter hook forward priority filter; policy accept;\n", nftTable)
	for _, t := range sortTargets(opts.Targets) {
		fmt.Fprintf(&b, "\t\tiifname %q drop comment %q\n", t.Interface, shareGuardLabel)
	}
	b.WriteString("\t}\n}\n")
	return b.String()
}

// shareGuardLabel marks the rule that keeps the shared devices in.
const shareGuardLabel = "flint-share-guard"

// disjointPrefixes drops any prefix covered by another in the combined lists:
// nftables anonymous interval sets reject overlapping CIDRs.
func disjointPrefixes(lists ...[]string) []string {
	var parsed []netip.Prefix
	for _, list := range lists {
		for _, s := range list {
			if p, err := netip.ParsePrefix(s); err == nil {
				parsed = append(parsed, p.Masked())
			}
		}
	}
	var out []string
	for i, a := range parsed {
		covered := false
		for j, b := range parsed {
			if i == j {
				continue
			}
			if b == a {
				if j < i {
					covered = true
					break
				}
				continue
			}
			if b.Bits() < a.Bits() && b.Contains(a.Addr()) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, a.String())
		}
	}
	return out
}

// Engage loads the rules. With sharing, the rules that keep the shared
// devices blocked go first, so nothing is forwarded before they are in
// place; then the kernel is set up, and only once that worked are the
// shared devices let into the tunnel. Without sharing, what sharing set up
// goes first, then the rules.
func (g *nftGuard) Engage(opts GuardOptions) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	connected := connectedNetworks()
	if !opts.sharing() {
		if err := tearDownShare(); err != nil {
			log.Printf("share: %v", err)
		}
		if err := loadRules(nftRules(opts, connected)); err != nil {
			return err
		}
		g.sharing, g.shareProblem = false, nil
		return nil
	}
	if err := loadRules(nftShareRules(opts, "", connected)); err != nil {
		// A part for sharing this kernel does not know must not cost the host
		// its rules: the devices are only dropped then.
		if errors.Is(err, errNoNft) || loadRules(nftDropShared(opts, connected)) != nil {
			return err
		}
		g.sharing, g.shareProblem = true, err
		return nil
	}
	g.sharing = true
	g.shareProblem = setUpShare(opts)
	if g.shareProblem == nil && opts.TUN != "" {
		// The host rules are in place already: a refusal now is a problem
		// of sharing alone, and the devices stay blocked.
		g.shareProblem = loadRules(nftRules(opts, connected))
	}
	return nil
}

// What Engage and Release do to the system; replaced in tests.
var (
	loadRules     = loadNft
	setUpShare    = setUpSharing
	tearDownShare = tearDownSharing
)

func loadNft(rules string) error {
	if _, err := nft(rules, "-f", "-"); errors.Is(err, errNoNft) {
		return err
	} else if err != nil {
		return fmt.Errorf("the firewall refused the rules: %v", err)
	}
	return nil
}

// ShareProblem says why the shared devices are kept from the tunnel; nil
// when they are not, or nothing is shared.
func (g *nftGuard) ShareProblem() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.shareProblem
}

func (g *nftGuard) Release() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	// What sharing set up goes first, also what a helper that died left:
	// the devices stop being forwarded while the rules still hold them.
	shareErr := tearDownShare()
	if shareErr != nil {
		log.Printf("share: %v", shareErr)
	}
	g.sharing, g.shareProblem = false, nil
	// Making the table first lets the removal succeed when there is none.
	_, err := nft(fmt.Sprintf("table %s\ndelete table %s\n", nftTable, nftTable), "-f", "-")
	if errors.Is(err, errNoNft) {
		// Without nft the helper set no rules, and has no way to take off
		// rules set before nft went.
		return shareErr
	}
	if err != nil {
		return fmt.Errorf("the firewall kept the rules: %v", err)
	}
	return shareErr
}

// Present reports whether the table is loaded with its rules: a flush of the
// table leaves it empty.
func (g *nftGuard) Present() bool {
	g.mu.Lock()
	sharing := g.sharing
	g.mu.Unlock()
	out, err := nft("", append([]string{"list", "table"}, strings.Fields(nftTable)...)...)
	return err == nil && strings.Contains(out, "hook output") && strings.Contains(out, "reject") &&
		(!sharing || strings.Contains(out, "hook forward") && strings.Contains(out, shareGuardLabel))
}

func (g *nftGuard) Holding() bool {
	out, err := nft("", append([]string{"list", "table"}, strings.Fields(nftTable)...)...)
	return err == nil && strings.Contains(out, guardLabel)
}
