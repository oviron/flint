package helper

import (
	"log"
	"net"
	"net/netip"

	"github.com/oviron/flint/internal/wfp"
)

// NewWindowsGuard returns the guard of Windows: filters of the Windows
// Filtering Platform that the helper holds. They go away with the helper;
// a helper that starts again finds nothing held.
func NewWindowsGuard(corePath string) Guard {
	return &wfpGuard{core: corePath}
}

type wfpGuard struct {
	core  string
	rules wfp.Guard
	share shareState
}

// Engage puts the filters in place first, the shared devices blocked but
// for the tunnel; forwarding and Internet Connection Sharing come second,
// and their failure is told by ShareProblem, not by an error. When sharing
// goes, as when the device is gone, it is undone before the filters change.
func (g *wfpGuard) Engage(opts GuardOptions) error {
	var luid uint64
	if opts.TUN != "" {
		iface, err := net.InterfaceByName(opts.TUN)
		if err == nil {
			luid, err = wfp.InterfaceLUID(iface.Index)
		}
		if err != nil {
			g.shareOff()
			return err
		}
	}
	var shared []uint64
	if opts.Share {
		for _, t := range opts.Targets {
			l := t.LUID
			if l == 0 && t.Index != 0 {
				l, _ = wfp.InterfaceLUID(t.Index)
			}
			if l != 0 {
				shared = append(shared, l)
			}
		}
	}
	active := opts.sharing() && luid != 0 && len(shared) == len(opts.Targets)
	if !active {
		g.shareOff()
	}
	err := g.rules.Apply(wfp.Rules{
		Core:       g.core,
		TunLUID:    luid,
		Full:       opts.Full,
		LocalV4:    prefixes(append(append([]string{}, localV4...), connectedNetworks()...)),
		LocalV6:    prefixes(localV6),
		ShareLUIDs: shared,
	})
	if err != nil {
		if active {
			g.shareOff()
		}
		return err
	}
	if active {
		targets := make([]ShareTarget, len(opts.Targets))
		for i, t := range opts.Targets {
			t.LUID = shared[i]
			targets[i] = t
		}
		g.share.on(luid, targets)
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
