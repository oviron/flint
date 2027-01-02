package helper

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/flint-proxy/flint/internal/say"
)

// hotspotPrefix is the network Windows gives the private side of Mobile
// Hotspot and Internet Connection Sharing.
var hotspotPrefix = netip.MustParsePrefix("192.168.137.0/24")

// virtualNames mark the adapters of virtual machines, containers and other
// tunnels: their networks are never shared through this one.
var virtualNames = []string{"loopback", "wintun", "vethernet", "hyper-v", "wsl", "docker", "vmware", "virtualbox", "tailscale", "wireguard"}

// classifyAdapter says whether an adapter, by its description, its name and
// one of its IPv4 addresses, is one Windows shares its connection on: the
// adapter of Mobile Hotspot, or one in the network sharing gives out.
func classifyAdapter(desc, name string, prefix netip.Prefix) bool {
	text := strings.ToLower(desc + " " + name)
	for _, v := range virtualNames {
		if strings.Contains(text, v) {
			return false
		}
	}
	words := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, w := range words {
		if w == "tap" || strings.HasPrefix(w, "tunnel") {
			return false
		}
	}
	if strings.Contains(text, "microsoft wi-fi direct virtual adapter") {
		return true
	}
	// The host that shares has the first address; one connected to the hotspot
	// of another computer has some other, and its way out is no target.
	return prefix.IsValid() && prefix.Masked() == hotspotPrefix && prefix.Addr() == hotspotPrefix.Addr().Next()
}

// adapter is what detection and sharing need to know of a network adapter.
type adapter struct {
	name  string // the friendly name: "Local Area Connection* 10"
	desc  string
	guid  string // the name of the adapter: "{…}", the GUID of its connection
	luid  uint64
	index int
	up    bool
	v4    []netip.Prefix // the address and the length of its network
}

// adapters lists the adapters with IPv4. One call to the system, no process
// and no COM: it runs every few seconds while sharing is on.
func adapters() ([]adapter, error) {
	const flags = windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER
	b := make([]byte, 16<<10)
	for {
		size := uint32(len(b))
		err := windows.GetAdaptersAddresses(windows.AF_INET, flags, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&b[0])), &size)
		if err == nil {
			if size == 0 {
				return nil, nil
			}
			break
		}
		if !errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) || size <= uint32(len(b)) {
			return nil, fmt.Errorf("GetAdaptersAddresses: %w", err)
		}
		b = make([]byte, size)
	}
	var out []adapter
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&b[0])); a != nil; a = a.Next {
		item := adapter{
			name:  windows.UTF16PtrToString(a.FriendlyName),
			desc:  windows.UTF16PtrToString(a.Description),
			guid:  windows.BytePtrToString(a.AdapterName),
			luid:  a.Luid,
			index: int(a.IfIndex),
			up:    a.OperStatus == windows.IfOperStatusUp && a.IfType != windows.IF_TYPE_SOFTWARE_LOOPBACK,
		}
		// Tunnels of the system (Teredo, 6to4, IP-HTTPS) share nothing.
		if a.IfType == windows.IF_TYPE_TUNNEL {
			continue
		}
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			addr, ok := netip.AddrFromSlice(u.Address.IP())
			if !ok || !addr.Unmap().Is4() || u.OnLinkPrefixLength > 32 {
				continue
			}
			item.v4 = append(item.v4, netip.PrefixFrom(addr.Unmap(), int(u.OnLinkPrefixLength)))
		}
		out = append(out, item)
	}
	return out, nil
}

// detectShared finds the adapters Mobile Hotspot or Internet Connection
// Sharing serves. The tunnel device, the loopback and virtual adapters are
// never among them.
func detectShared() ([]ShareTarget, error) {
	list, err := adapters()
	if err != nil {
		return nil, err
	}
	var out []ShareTarget
	for _, a := range list {
		if !a.up || len(a.v4) == 0 || a.isTunnel() {
			continue
		}
		for _, p := range a.v4 {
			if classifyAdapter(a.desc, a.name, p) {
				out = append(out, ShareTarget{Interface: a.name, Prefix: p.Masked(), LUID: a.luid, Index: a.index})
				break
			}
		}
	}
	return sortTargets(out), nil
}

// isTunnel says whether the adapter is the device of the tunnel.
func (a adapter) isTunnel() bool {
	for _, p := range a.v4 {
		if tunPrefix.Overlaps(p) {
			return true
		}
	}
	return false
}

// shareSaved is what sharing changed in the system and how it was before,
// kept in a file so that a helper started after a crash puts it back.
type shareSaved struct {
	// Forwarding is IPv4 forwarding as it was, by interface LUID, on each
	// interface it was turned on for.
	Forwarding map[uint64]bool `json:"forwarding,omitempty"`
	// Tunnels are the connections of the tunnel, by GUID, that were made the
	// public side of sharing: it is turned off on them. One that is gone
	// stays here until it is back, as the adapter of the tunnel comes back
	// under its GUID.
	Tunnels []string `json:"tunnels,omitempty"`
	// Sharing is Internet Connection Sharing as it was, by connection GUID,
	// on each other connection it was changed on.
	Sharing map[string]icsWas `json:"sharing,omitempty"`
}

// icsWas is the sharing of one connection.
type icsWas struct {
	Enabled bool  `json:"enabled"`
	Type    int32 `json:"type"`
}

func (s *shareSaved) empty() bool {
	return len(s.Forwarding) == 0 && len(s.Tunnels) == 0 && len(s.Sharing) == 0
}

func sharePath() string { return filepath.Join(StateDir(), "share-windows.json") }

// ShareLeft is the file with what sharing changed and could not put back yet,
// as on an adapter that is unplugged; "" when there is none.
func ShareLeft() string {
	if _, err := os.Stat(sharePath()); err != nil {
		return ""
	}
	return sharePath()
}

// loadShare reads the file; a missing one is nothing saved. One that cannot
// be read is an error and stays where it is: what it holds is still to be
// put back, by hand if need be.
func loadShare() (*shareSaved, error) {
	s := &shareSaved{}
	raw, err := os.ReadFile(sharePath())
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, s); err != nil {
		return nil, fmt.Errorf("%s: %w", sharePath(), err)
	}
	return s, nil
}

// store replaces the file in one step, or removes it when nothing is left to
// put back: a crash leaves the old file or the new one, never half of one.
func (s *shareSaved) store() error {
	path := sharePath()
	if s.empty() {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writePrivateFile(path, raw)
}

// staleForwarding are the interfaces forwarding was turned on for that are
// no longer the tunnel or a target, in order.
func staleForwarding(saved map[uint64]bool, keep []uint64) []uint64 {
	var out []uint64
	for luid := range saved {
		if !slices.Contains(keep, luid) {
			out = append(out, luid)
		}
	}
	slices.Sort(out)
	return out
}

// staleSharing are the saved connections that are no longer targets, with
// how they were.
func staleSharing(saved map[string]icsWas, keep []string) map[string]icsWas {
	out := map[string]icsWas{}
	for g, was := range saved {
		if !slices.ContainsFunc(keep, func(k string) bool { return strings.EqualFold(k, g) }) {
			out[g] = was
		}
	}
	return out
}

// staleTunnels are the saved tunnel connections other than the one now.
func staleTunnels(saved []string, now string) []string {
	var out []string
	for _, g := range saved {
		if !strings.EqualFold(g, now) {
			out = append(out, g)
		}
	}
	return out
}

var procSetIPInterfaceEntry = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("SetIpInterfaceEntry")

// ipv4Row reads the IPv4 settings of an interface.
func ipv4Row(luid uint64) (windows.MibIpInterfaceRow, error) {
	row := windows.MibIpInterfaceRow{Family: windows.AF_INET, InterfaceLuid: luid}
	if err := windows.GetIpInterfaceEntry(&row); err != nil {
		return row, fmt.Errorf("GetIpInterfaceEntry: %w", err)
	}
	return row, nil
}

// setForwarding turns IPv4 forwarding on an interface on or off.
func setForwarding(luid uint64, on bool) error {
	row, err := ipv4Row(luid)
	if err != nil {
		return err
	}
	if (row.ForwardingEnabled != 0) == on {
		return nil
	}
	row.ForwardingEnabled = 0
	if on {
		row.ForwardingEnabled = 1
	}
	// SetIpInterfaceEntry refuses an IPv4 row with the site prefix length
	// that GetIpInterfaceEntry fills in.
	row.SitePrefixLength = 0
	if r, _, _ := procSetIPInterfaceEntry.Call(uintptr(unsafe.Pointer(&row))); r != 0 {
		return fmt.Errorf("SetIpInterfaceEntry: %w", windows.Errno(r))
	}
	return nil
}

// gone says whether an error means the interface is not there any more.
func gone(err error) bool {
	return errors.Is(err, windows.ERROR_NOT_FOUND) || errors.Is(err, windows.ERROR_FILE_NOT_FOUND)
}

// restoreForwarding puts forwarding back on the given interfaces and drops
// them from saved, also one that is gone; the others stay saved.
func restoreForwarding(saved *shareSaved, luids []uint64) error {
	var errs []error
	for _, luid := range luids {
		if err := setForwarding(luid, saved.Forwarding[luid]); err != nil && !gone(err) {
			errs = append(errs, fmt.Errorf("IPv4 forwarding: %w", err))
			continue
		}
		delete(saved.Forwarding, luid)
	}
	return errors.Join(errs...)
}

// shareState is the part of sharing beyond the filters: forwarding and
// Internet Connection Sharing. It keeps what it changed in sharePath.
type shareState struct {
	mu      sync.Mutex
	problem error
}

// on forwards between the tunnel and the targets and has Windows share the
// tunnel with them, and puts back what it did for targets that are gone.
// What fails is told by the problem; the guard then keeps the shared devices
// blocked.
func (s *shareState) on(tunLUID uint64, targets []ShareTarget) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.problem = nil

	saved, err := loadShare()
	if err != nil {
		s.problem = say.Errorf("IPv4 forwarding could not be turned on: %w", err)
		return
	}
	keep := []uint64{tunLUID}
	for _, t := range targets {
		keep = append(keep, t.LUID)
	}
	if err := restoreForwarding(saved, staleForwarding(saved.Forwarding, keep)); err != nil {
		log.Printf("share: %v", err)
	}
	if err := saved.store(); err != nil {
		s.problem = say.Errorf("IPv4 forwarding could not be turned on: %w", err)
		return
	}
	for _, luid := range keep {
		row, err := ipv4Row(luid)
		if err != nil {
			s.problem = say.Errorf("IPv4 forwarding could not be turned on: %w", err)
			return
		}
		if row.ForwardingEnabled != 0 {
			continue
		}
		// What was there first is kept, before it is changed.
		if _, ok := saved.Forwarding[luid]; !ok {
			if saved.Forwarding == nil {
				saved.Forwarding = map[uint64]bool{}
			}
			saved.Forwarding[luid] = false
			if err := saved.store(); err != nil {
				s.problem = say.Errorf("IPv4 forwarding could not be turned on: %w", err)
				return
			}
		}
		if err := setForwarding(luid, true); err != nil {
			s.problem = say.Errorf("IPv4 forwarding could not be turned on: %w", err)
			return
		}
	}

	list, err := adapters()
	if err != nil {
		s.problem = say.Errorf("Internet Connection Sharing could not be set up: %w", err)
		return
	}
	guidOf := func(luid uint64) string {
		for _, a := range list {
			if a.luid == luid {
				return a.guid
			}
		}
		return ""
	}
	tunGUID := guidOf(tunLUID)
	if tunGUID == "" {
		s.problem = say.Errorf("Internet Connection Sharing could not be set up: %w", errors.New("the adapter of the tunnel was not found"))
		return
	}
	var private []string
	for _, t := range targets {
		g := guidOf(t.LUID)
		if g == "" {
			s.problem = say.Errorf("Internet Connection Sharing could not be set up: %w", fmt.Errorf("the adapter %s was not found", t.Interface))
			return
		}
		private = append(private, g)
	}
	err = icsShare(tunGUID, private, saved)
	switch {
	case errors.Is(err, errOtherPublic):
		s.problem = say.New("Internet Connection Sharing already serves another connection, so the tunnel is not shared")
	case err != nil:
		s.problem = say.Errorf("Internet Connection Sharing could not be set up: %w", err)
	}
}

// fail tells a problem found after on: the share was not opened.
func (s *shareState) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.problem = say.Errorf("Internet Connection Sharing could not be set up: %w", err)
}

// off puts back what sharing changed: sharing on the tunnel is turned off
// and the other connections and forwarding are as they were. It reads the
// file, so it also undoes what a helper that died before left.
func (s *shareState) off() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.problem = nil
	saved, err := loadShare()
	if err != nil {
		return err
	}
	if saved.empty() {
		return nil
	}
	var errs []error
	if len(saved.Tunnels) > 0 || len(saved.Sharing) > 0 {
		if err := icsRestore(saved); err != nil {
			errs = append(errs, fmt.Errorf("connection sharing: %w", err))
		}
	}
	luids := staleForwarding(saved.Forwarding, nil)
	if err := restoreForwarding(saved, luids); err != nil {
		errs = append(errs, err)
	}
	if err := saved.store(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// problemNow is why sharing is not set up in full; nil when it is.
func (s *shareState) problemNow() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.problem
}
