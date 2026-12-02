package helper

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/oviron/flint/internal/say"
)

// hotspotPrefix is the network Windows gives the private side of Mobile
// Hotspot and Internet Connection Sharing.
var hotspotPrefix = netip.MustParsePrefix("192.168.137.0/24")

// virtualNames mark the adapters of virtual machines, containers and other
// tunnels: their networks are never shared through this one.
var virtualNames = []string{"loopback", "wintun", "vethernet", "hyper-v", "wsl", "docker", "vmware", "virtualbox", "tailscale", "wireguard"}

// classifyAdapter says whether an adapter, by its description, its name and
// one of its IPv4 networks, is one Windows shares its connection on: the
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
	return prefix.IsValid() && prefix.Addr().Is4() && prefix.Masked() == hotspotPrefix
}

// adapter is what detection and sharing need to know of a network adapter.
type adapter struct {
	name  string // the friendly name: "Local Area Connection* 10"
	desc  string
	guid  string // the name of the adapter: "{…}", the GUID of its connection
	luid  uint64
	index int
	up    bool
	v4    []netip.Prefix // masked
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
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			addr, ok := netip.AddrFromSlice(u.Address.IP())
			if !ok || !addr.Unmap().Is4() || u.OnLinkPrefixLength > 32 {
				continue
			}
			item.v4 = append(item.v4, netip.PrefixFrom(addr.Unmap(), int(u.OnLinkPrefixLength)).Masked())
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
				out = append(out, ShareTarget{Interface: a.name, Prefix: p, LUID: a.luid, Index: a.index})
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
	// Tunnels are the connections of the tunnel, by GUID, that sharing was
	// turned on for: it is turned off on them, whatever it was.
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

// loadShare reads the file; a missing one is nothing saved, and one that
// cannot be read cannot be put back, so it goes.
func loadShare() *shareSaved {
	s := &shareSaved{}
	raw, err := os.ReadFile(sharePath())
	if err != nil {
		return s
	}
	if err := json.Unmarshal(raw, s); err != nil {
		log.Printf("share: %s cannot be read, dropped: %v", sharePath(), err)
		_ = os.Remove(sharePath())
		return &shareSaved{}
	}
	return s
}

// store writes the file, or removes it when nothing is left to put back.
func (s *shareSaved) store() error {
	if s.empty() {
		if err := os.Remove(sharePath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(StateDir(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(sharePath(), raw, 0o600)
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

// shareState is the part of sharing beyond the filters: forwarding and
// Internet Connection Sharing. It keeps what it changed in sharePath.
type shareState struct {
	mu      sync.Mutex
	problem error
}

// on forwards between the tunnel and the targets and has Windows share the
// tunnel with them. What fails is told by the problem; the filters keep the
// shared devices from anything but the tunnel either way.
func (s *shareState) on(tunLUID uint64, targets []ShareTarget) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.problem = nil

	saved := loadShare()
	luids := []uint64{tunLUID}
	for _, t := range targets {
		luids = append(luids, t.LUID)
	}
	for _, luid := range luids {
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
	err = icsShare(tunGUID, private, func(tunnel string, guid string, was icsWas) error {
		if tunnel != "" {
			for _, g := range saved.Tunnels {
				if strings.EqualFold(g, tunnel) {
					return nil
				}
			}
			saved.Tunnels = append(saved.Tunnels, tunnel)
			return saved.store()
		}
		if _, ok := saved.Sharing[guid]; ok {
			return nil
		}
		if saved.Sharing == nil {
			saved.Sharing = map[string]icsWas{}
		}
		saved.Sharing[guid] = was
		return saved.store()
	})
	switch {
	case errors.Is(err, errOtherPublic):
		s.problem = say.New("Internet Connection Sharing already serves another connection, so the tunnel is not shared")
	case err != nil:
		s.problem = say.Errorf("Internet Connection Sharing could not be set up: %w", err)
	}
}

// off puts back what sharing changed: sharing on the tunnel is turned off
// before the device goes, and forwarding is as it was. It reads the file, so
// it also undoes what a helper that died before left.
func (s *shareState) off() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.problem = nil
	saved := loadShare()
	if saved.empty() {
		return nil
	}
	var errs []error
	if len(saved.Tunnels) > 0 || len(saved.Sharing) > 0 {
		if err := icsUndo(saved.Tunnels, saved.Sharing); err != nil {
			errs = append(errs, fmt.Errorf("connection sharing: %w", err))
		} else {
			saved.Tunnels, saved.Sharing = nil, nil
		}
	}
	for luid, was := range saved.Forwarding {
		err := setForwarding(luid, was)
		// An interface that is gone has nothing to put back.
		if err == nil || errors.Is(err, windows.ERROR_NOT_FOUND) || errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			delete(saved.Forwarding, luid)
			continue
		}
		errs = append(errs, fmt.Errorf("IPv4 forwarding: %w", err))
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
