package helper

import (
	"log"
	"net"
	"net/netip"

	"github.com/flint-proxy/flint/internal/wfp"
)

// NewWindowsGuard returns the guard of Windows: filters of the Windows
// Filtering Platform that the helper holds. They go away with the helper;
// a helper that starts again finds nothing held.
func NewWindowsGuard(corePath string) Guard {
	return &wfpGuard{core: corePath, rules: &wfp.Guard{}, share: &shareState{}, luidOf: interfaceLUID}
}

// ruleHolder holds the filters: wfp.Guard, or a fake in tests.
type ruleHolder interface {
	Apply(wfp.Rules) error
	Release()
	Holding() bool
}

// sharer sets up and undoes forwarding and Internet Connection Sharing:
// shareState, or a fake in tests.
type sharer interface {
	on(tunLUID uint64, targets []ShareTarget)
	off() error
	fail(err error)
	problemNow() error
}

type wfpGuard struct {
	core   string
	rules  ruleHolder
	share  sharer
	luidOf func(name string) (uint64, error)
}

func interfaceLUID(name string) (uint64, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return 0, err
	}
	return wfp.InterfaceLUID(iface.Index)
}

// Engage puts the filters of the host in place with the shared devices
// blocked, then sets up forwarding and Internet Connection Sharing, and only
// when both are in place lets the shared devices into the tunnel. A failure
// of the share part is told by ShareProblem, not by an error, and keeps them
// blocked. When sharing goes, as when the device is gone, it is undone
// before the filters change.
func (g *wfpGuard) Engage(opts GuardOptions) error {
	var luid uint64
	if opts.TUN != "" {
		l, err := g.luidOf(opts.TUN)
		if err != nil {
			g.shareOff()
			return err
		}
		luid = l
	}
	var targets []ShareTarget
	var shared []uint64
	if opts.Share {
		for _, t := range opts.Targets {
			if t.LUID == 0 && t.Index != 0 {
				t.LUID, _ = wfp.InterfaceLUID(t.Index)
			}
			if t.LUID != 0 {
				targets = append(targets, t)
				shared = append(shared, t.LUID)
			}
		}
	}
	active := len(targets) > 0 && luid != 0
	if !active {
		g.shareOff()
	}
	rules := wfp.Rules{
		Core:       g.core,
		TunLUID:    luid,
		Full:       opts.Full,
		LocalV4:    prefixes(append(append([]string{}, localV4...), connectedNetworks()...)),
		LocalV6:    prefixes(localV6),
		ShareLUIDs: shared,
	}
	if err := g.rules.Apply(rules); err != nil {
		if active {
			g.shareOff()
		}
		return err
	}
	if !active {
		return nil
	}
	g.share.on(luid, targets)
	if g.share.problemNow() != nil {
		return nil
	}
	rules.ShareAllow = true
	if err := g.rules.Apply(rules); err != nil {
		// The host rules and the blocks from before hold.
		g.share.fail(err)
	}
	return nil
}

// shareOff undoes sharing for an Engage, which goes on whatever it says.
func (g *wfpGuard) shareOff() {
	if err := g.share.off(); err != nil {
		log.Printf("share: %v", err)
	}
}

// Release undoes sharing, also what a helper that died before left, and
// then removes the filters.
func (g *wfpGuard) Release() error {
	err := g.share.off()
	g.rules.Release()
	return err
}

func (g *wfpGuard) Holding() bool { return g.rules.Holding() }

// ShareProblem says why sharing is not set up in full; nil when it is.
func (g *wfpGuard) ShareProblem() error { return g.share.problemNow() }

func prefixes(list []string) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range list {
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p)
		}
	}
	return out
}
