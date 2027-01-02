package wfp

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"runtime"
	"slices"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

type wfpObjectInstaller func(uintptr) error

// baseObjects are the provider and the sublayer the filters of one session
// belong to.
type baseObjects struct {
	provider windows.GUID
	filters  windows.GUID
}

// Rules say what may leave the host.
type Rules struct {
	// Core is the path of the program that carries the tunnel: its own
	// connections go out past the tunnel, to the server.
	Core string
	// TunLUID is the tunnel device; zero when it is gone.
	TunLUID uint64
	// Full closes IPv4 too: what does not go into the device, come from the
	// core or stay in the local network is refused, and names are resolved
	// nowhere but inside the tunnel. Without it only IPv6 is closed.
	Full bool
	// LocalV4 and LocalV6 are where traffic may go without the tunnel.
	LocalV4 []netip.Prefix
	LocalV6 []netip.Prefix
	// ShareLUIDs are the interfaces the host shares its connection on.
	// Nothing they send is forwarded but what ShareAllow lets into the
	// tunnel device; their IPv6 is never forwarded.
	ShareLUIDs []uint64
	// ShareAllow forwards between ShareLUIDs and the tunnel device. It is
	// set only once forwarding and sharing are in place, so a half-made
	// share stays closed.
	ShareAllow bool
}

// closesDNS says whether names are kept from the resolvers outside the tunnel:
// under the full guard, and while the tunnel is shared. Windows answers the
// names of the shared devices itself and asks the resolvers of every adapter
// for them, so without this they would leave past the tunnel from the host.
func (r Rules) closesDNS() bool {
	return r.Full || r.TunLUID != 0 && len(r.ShareLUIDs) > 0
}

// Guard holds one set of rules at a time.
type Guard struct {
	mu      sync.Mutex
	session uintptr
	full    bool
}

// Apply replaces the rules. The new ones are in place before the old ones go,
// so there is no moment with neither.
func (g *Guard) Apply(r Rules) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	session, err := openSession()
	if err != nil {
		return err
	}
	if err := runTransaction(session, func(session uintptr) error { return install(session, r) }); err != nil {
		fwpmEngineClose0(session)
		return err
	}
	if g.session != 0 {
		fwpmEngineClose0(g.session)
	}
	g.session, g.full = session, r.Full
	return nil
}

// Release removes the rules.
func (g *Guard) Release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.session != 0 {
		fwpmEngineClose0(g.session)
	}
	g.session, g.full = 0, false
}

// Holding reports whether the full rules are in place.
func (g *Guard) Holding() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.session != 0 && g.full
}

// InterfaceLUID finds the LUID of a network interface by its index.
func InterfaceLUID(index int) (uint64, error) {
	var luid uint64
	ret, _, _ := convertIndexToLuid.Call(uintptr(index), uintptr(unsafe.Pointer(&luid)))
	if ret != 0 {
		return 0, fmt.Errorf("ConvertInterfaceIndexToLuid: %w", windows.Errno(ret))
	}
	return luid, nil
}

var convertIndexToLuid = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("ConvertInterfaceIndexToLuid")

// openSession opens a dynamic session: what it adds goes away with it, and
// with this process.
func openSession() (uintptr, error) {
	display, err := createWtFwpmDisplayData0("Flint", "Flint guard")
	if err != nil {
		return 0, err
	}
	session := wtFwpmSession0{
		displayData:          *display,
		flags:                cFWPM_SESSION_FLAG_DYNAMIC,
		txnWaitTimeoutInMSec: windows.INFINITE,
	}
	handle := uintptr(0)
	if err := fwpmEngineOpen0(nil, cRPC_C_AUTHN_WINNT, nil, &session, unsafe.Pointer(&handle)); err != nil {
		return 0, wrapErr(err)
	}
	return handle, nil
}

func install(session uintptr, r Rules) error {
	// Condition values are addresses kept as integers: what they point at
	// must neither move nor go until the transaction is done.
	var pinner runtime.Pinner
	defer pinner.Unpin()
	bo := &baseObjects{}
	var err error
	if bo.provider, err = windows.GenerateGUID(); err != nil {
		return err
	}
	if bo.filters, err = windows.GenerateGUID(); err != nil {
		return err
	}
	display, err := createWtFwpmDisplayData0("Flint", "Flint guard")
	if err != nil {
		return err
	}
	if err := fwpmProviderAdd0(session, &wtFwpmProvider0{providerKey: bo.provider, displayData: *display}, 0); err != nil {
		return wrapErr(err)
	}
	sublayer := wtFwpmSublayer0{subLayerKey: bo.filters, displayData: *display, providerKey: &bo.provider, weight: ^uint16(0)}
	if err := fwpmSubLayerAdd0(session, &sublayer, 0); err != nil {
		return wrapErr(err)
	}

	// closed are the layers where what no filter permits is refused; layers
	// are all those with filters.
	closed := []windows.GUID{cFWPM_LAYER_ALE_AUTH_CONNECT_V6}
	if r.Full {
		closed = append(closed, cFWPM_LAYER_ALE_AUTH_CONNECT_V4)
	}
	layers := closed
	if !r.Full && r.closesDNS() {
		layers = append(slices.Clone(closed), cFWPM_LAYER_ALE_AUTH_CONNECT_V4)
	}

	// The core goes anywhere: it carries the tunnel.
	core, err := appID(r.Core)
	if err != nil {
		return fmt.Errorf("the core %s: %w", r.Core, err)
	}
	defer fwpmFreeMemory0(unsafe.Pointer(&core))
	coreCondition := []wtFwpmFilterCondition0{{
		fieldKey:       cFWPM_CONDITION_ALE_APP_ID,
		matchType:      cFWP_MATCH_EQUAL,
		conditionValue: wtFwpConditionValue0{_type: cFWP_BYTE_BLOB_TYPE, value: uintptr(unsafe.Pointer(core))},
	}}
	if err := add(session, bo, "Permit the core", layers, 15, cFWP_ACTION_PERMIT, coreCondition); err != nil {
		return err
	}
	if err := permitLoopback(session, bo, 15); err != nil {
		return err
	}
	if r.TunLUID != 0 {
		device := []wtFwpmFilterCondition0{{
			fieldKey:       cFWPM_CONDITION_IP_LOCAL_INTERFACE,
			matchType:      cFWP_MATCH_EQUAL,
			conditionValue: wtFwpConditionValue0{_type: cFWP_UINT64, value: pinned(&pinner, r.TunLUID)},
		}}
		if err := add(session, bo, "Permit the tunnel device", layers, 15, cFWP_ACTION_PERMIT, device); err != nil {
			return err
		}
	}

	if r.closesDNS() {
		// Names are resolved inside the tunnel or by the core, never by the
		// resolver of the local network: a name is a leak too.
		dns := []wtFwpmFilterCondition0{
			{fieldKey: cFWPM_CONDITION_IP_REMOTE_PORT, matchType: cFWP_MATCH_EQUAL, conditionValue: wtFwpConditionValue0{_type: cFWP_UINT16, value: 53}},
			{fieldKey: cFWPM_CONDITION_IP_REMOTE_PORT, matchType: cFWP_MATCH_EQUAL, conditionValue: wtFwpConditionValue0{_type: cFWP_UINT16, value: 853}},
			{fieldKey: cFWPM_CONDITION_IP_PROTOCOL, matchType: cFWP_MATCH_EQUAL, conditionValue: wtFwpConditionValue0{_type: cFWP_UINT8, value: uintptr(cIPPROTO_UDP)}},
			{fieldKey: cFWPM_CONDITION_IP_PROTOCOL, matchType: cFWP_MATCH_EQUAL, conditionValue: wtFwpConditionValue0{_type: cFWP_UINT8, value: uintptr(cIPPROTO_TCP)}},
		}
		if err := add(session, bo, "Block DNS past the tunnel", layers, 14, cFWP_ACTION_BLOCK, dns); err != nil {
			return err
		}
	}
	if r.Full {
		var v4 []wtFwpV4AddrAndMask
		for _, p := range r.LocalV4 {
			if !p.Addr().Is4() {
				continue
			}
			v4 = append(v4, wtFwpV4AddrAndMask{
				addr: binary.BigEndian.Uint32(p.Masked().Addr().AsSlice()),
				mask: ^uint32(0) << (32 - p.Bits()),
			})
		}
		if len(v4) > 0 {
			pinner.Pin(&v4[0])
			conditions := make([]wtFwpmFilterCondition0, len(v4))
			for i := range v4 {
				conditions[i] = wtFwpmFilterCondition0{
					fieldKey:       cFWPM_CONDITION_IP_REMOTE_ADDRESS,
					matchType:      cFWP_MATCH_EQUAL,
					conditionValue: wtFwpConditionValue0{_type: cFWP_V4_ADDR_MASK, value: uintptr(unsafe.Pointer(&v4[i]))},
				}
			}
			if err := add(session, bo, "Permit the local network (IPv4)", []windows.GUID{cFWPM_LAYER_ALE_AUTH_CONNECT_V4}, 13, cFWP_ACTION_PERMIT, conditions); err != nil {
				return err
			}
			runtime.KeepAlive(v4)
		}
		if err := permitDHCPIPv4(session, bo, 13); err != nil {
			return err
		}
	}

	var v6 []wtFwpV6AddrAndMask
	for _, p := range r.LocalV6 {
		if !p.Addr().Is6() {
			continue
		}
		v6 = append(v6, wtFwpV6AddrAndMask{addr: p.Masked().Addr().As16(), prefixLength: uint8(p.Bits())})
	}
	if len(v6) > 0 {
		pinner.Pin(&v6[0])
		conditions := make([]wtFwpmFilterCondition0, len(v6))
		for i := range v6 {
			conditions[i] = wtFwpmFilterCondition0{
				fieldKey:       cFWPM_CONDITION_IP_REMOTE_ADDRESS,
				matchType:      cFWP_MATCH_EQUAL,
				conditionValue: wtFwpConditionValue0{_type: cFWP_V6_ADDR_MASK, value: uintptr(unsafe.Pointer(&v6[i]))},
			}
		}
		if err := add(session, bo, "Permit the local network (IPv6)", []windows.GUID{cFWPM_LAYER_ALE_AUTH_CONNECT_V6}, 13, cFWP_ACTION_PERMIT, conditions); err != nil {
			return err
		}
		runtime.KeepAlive(v6)
	}
	if err := permitDHCPIPv6(session, bo, 13); err != nil {
		return err
	}
	if err := permitNdp(session, bo, 13); err != nil {
		return err
	}

	for _, f := range shareFilters(r) {
		if err := addForward(session, bo, &pinner, f); err != nil {
			return err
		}
	}

	// The rest is refused: IPv6 always, IPv4 under the full guard.
	return add(session, bo, "Block the rest", closed, 0, cFWP_ACTION_BLOCK, nil)
}

// forwardFilter is one filter of the forwarding layers: packets that arrive
// on one interface and, when nexthop is set, leave on another.
type forwardFilter struct {
	name    string
	layer   windows.GUID
	weight  uint8
	action  wtFwpActionType
	arrival uint64
	nexthop uint64 // 0: any
}

// shareFilters are the filters that keep the shared devices in the tunnel:
// to and from the tunnel device they pass once sharing is allowed, the rest
// they send is dropped.
func shareFilters(r Rules) []forwardFilter {
	var out []forwardFilter
	for _, share := range r.ShareLUIDs {
		if r.TunLUID != 0 && r.ShareAllow {
			out = append(out,
				forwardFilter{"Permit shared devices into the tunnel", cFWPM_LAYER_IPFORWARD_V4, 15, cFWP_ACTION_PERMIT, share, r.TunLUID},
				forwardFilter{"Permit the tunnel to shared devices", cFWPM_LAYER_IPFORWARD_V4, 15, cFWP_ACTION_PERMIT, r.TunLUID, share})
		}
		out = append(out,
			forwardFilter{"Block the rest of shared devices (IPv4)", cFWPM_LAYER_IPFORWARD_V4, 0, cFWP_ACTION_BLOCK, share, 0},
			forwardFilter{"Block the rest of shared devices (IPv6)", cFWPM_LAYER_IPFORWARD_V6, 0, cFWP_ACTION_BLOCK, share, 0})
	}
	return out
}

// addForward adds one forwarding filter. The forwarding layers know the
// arrival and next-hop interfaces only as the physical ones; the adapters of
// Mobile Hotspot and of the tunnel are physical to Windows.
func addForward(session uintptr, bo *baseObjects, pinner *runtime.Pinner, f forwardFilter) error {
	conditions := []wtFwpmFilterCondition0{{
		fieldKey:       cFWPM_CONDITION_IP_PHYSICAL_ARRIVAL_INTERFACE,
		matchType:      cFWP_MATCH_EQUAL,
		conditionValue: wtFwpConditionValue0{_type: cFWP_UINT64, value: pinned(pinner, f.arrival)},
	}}
	if f.nexthop != 0 {
		conditions = append(conditions, wtFwpmFilterCondition0{
			fieldKey:       cFWPM_CONDITION_IP_PHYSICAL_NEXTHOP_INTERFACE,
			matchType:      cFWP_MATCH_EQUAL,
			conditionValue: wtFwpConditionValue0{_type: cFWP_UINT64, value: pinned(pinner, f.nexthop)},
		})
	}
	return add(session, bo, f.name, []windows.GUID{f.layer}, f.weight, f.action, conditions)
}

// pinned puts a copy of a LUID where it neither moves nor goes until the
// pinner is unpinned, and returns its address for a condition value.
func pinned(pinner *runtime.Pinner, luid uint64) uintptr {
	p := new(uint64)
	*p = luid
	pinner.Pin(p)
	return uintptr(unsafe.Pointer(p))
}

func add(session uintptr, bo *baseObjects, name string, layers []windows.GUID, weight uint8, action wtFwpActionType, conditions []wtFwpmFilterCondition0) error {
	display, err := createWtFwpmDisplayData0(name, "")
	if err != nil {
		return err
	}
	filter := wtFwpmFilter0{
		displayData: *display,
		providerKey: &bo.provider,
		subLayerKey: bo.filters,
		weight:      filterWeight(weight),
		action:      wtFwpmAction0{_type: action},
	}
	if len(conditions) > 0 {
		filter.numFilterConditions = uint32(len(conditions))
		filter.filterCondition = &conditions[0]
	}
	for _, layer := range layers {
		filter.layerKey = layer
		id := uint64(0)
		if err := fwpmFilterAdd0(session, &filter, 0, &id); err != nil {
			return wrapErr(fmt.Errorf("%s: %w", name, err))
		}
	}
	runtime.KeepAlive(conditions)
	return nil
}
