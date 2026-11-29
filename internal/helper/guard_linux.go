package helper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"time"
)

// nftTable is the table of the rules. It is Flint's alone: the rules of
// firewalld, ufw, docker and the rest live in tables of their own and are
// left as they are. Each table sees every packet, so a packet another table
// drops stays dropped, and one this table refuses is refused whatever the
// others say.
const nftTable = "inet flint"

// NewGuard returns the guard of this system: a table of nftables.
func NewGuard() Guard { return nftGuard{} }

type nftGuard struct{}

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
func nftRules(tun string, coreGID int, full bool, connected []string) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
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
	if coreGID != 0 {
		line("\t\tmeta skgid %d meta l4proto { tcp, udp } accept", coreGID)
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
	line("}")
	return b.String()
}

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

func (nftGuard) Engage(tun string, coreGID int, full bool) error {
	if _, err := nft(nftRules(tun, coreGID, full, connectedNetworks()), "-f", "-"); errors.Is(err, errNoNft) {
		return err
	} else if err != nil {
		return fmt.Errorf("the firewall refused the rules: %v", err)
	}
	return nil
}

func (nftGuard) Release() error {
	// Making the table first lets the removal succeed when there is none.
	_, err := nft(fmt.Sprintf("table %s\ndelete table %s\n", nftTable, nftTable), "-f", "-")
	if errors.Is(err, errNoNft) {
		// Without nft the helper set no rules, and has no way to take off
		// rules set before nft went.
		return nil
	}
	if err != nil {
		return fmt.Errorf("the firewall kept the rules: %v", err)
	}
	return nil
}

// Present reports whether the table is loaded with its rules: a flush of the
// table leaves it empty.
func (nftGuard) Present() bool {
	out, err := nft("", append([]string{"list", "table"}, strings.Fields(nftTable)...)...)
	return err == nil && strings.Contains(out, "hook output") && strings.Contains(out, "reject")
}

func (nftGuard) Holding() bool {
	out, err := nft("", append([]string{"list", "table"}, strings.Fields(nftTable)...)...)
	return err == nil && strings.Contains(out, guardLabel)
}
