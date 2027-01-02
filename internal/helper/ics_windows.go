package helper

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Internet Connection Sharing through INetSharingManager (HNetCfg.HNetShare),
// called through its vtables: the interfaces and their order are those of
// NetCon.h and OAIdl.h in the Windows SDK.

var (
	procCoCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	oleaut32             = windows.NewLazySystemDLL("oleaut32.dll")
	procSysFreeString    = oleaut32.NewProc("SysFreeString")
	procVariantClear     = oleaut32.NewProc("VariantClear")
)

var (
	// CLSID_NetSharingManager, 5C63C1AD-3956-4FF8-8486-40034758315B.
	clsidNetSharingManager = windows.GUID{Data1: 0x5c63c1ad, Data2: 0x3956, Data3: 0x4ff8, Data4: [8]byte{0x84, 0x86, 0x40, 0x03, 0x47, 0x58, 0x31, 0x5b}}
	// IID_INetSharingManager, C08956B7-1CD3-11D1-B1C5-00805FC1270E.
	iidINetSharingManager = windows.GUID{Data1: 0xc08956b7, Data2: 0x1cd3, Data3: 0x11d1, Data4: [8]byte{0xb1, 0xc5, 0x00, 0x80, 0x5f, 0xc1, 0x27, 0x0e}}
	// IID_INetConnection, C08956A1-1CD3-11D1-B1C5-00805FC1270E.
	iidINetConnection = windows.GUID{Data1: 0xc08956a1, Data2: 0x1cd3, Data3: 0x11d1, Data4: [8]byte{0xb1, 0xc5, 0x00, 0x80, 0x5f, 0xc1, 0x27, 0x0e}}
	// IID_IEnumVARIANT, 00020404-0000-0000-C000-000000000046.
	iidIEnumVARIANT = windows.GUID{Data1: 0x00020404, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

// Vtable slots. IUnknown takes 0..2, IDispatch 3..6.
const (
	slotQueryInterface = 0
	slotRelease        = 2

	// INetSharingManager : IDispatch.
	slotSharingInstalled           = 7  // get_SharingInstalled(VARIANT_BOOL*)
	slotConfigurationForConnection = 10 // get_INetSharingConfigurationForINetConnection(INetConnection*, INetSharingConfiguration**)
	slotEnumEveryConnection        = 11 // get_EnumEveryConnection(INetSharingEveryConnectionCollection**)
	slotNetConnectionProps         = 12 // get_NetConnectionProps(INetConnection*, INetConnectionProps**)

	// INetSharingEveryConnectionCollection : IDispatch.
	slotNewEnum = 7 // get__NewEnum(IUnknown**)

	// IEnumVARIANT : IUnknown.
	slotNext = 3 // Next(ULONG, VARIANT*, ULONG*)

	// INetConnectionProps : IDispatch.
	slotGUID = 7 // get_Guid(BSTR*)

	// INetSharingConfiguration : IDispatch.
	slotSharingEnabled        = 7  // get_SharingEnabled(VARIANT_BOOL*)
	slotSharingConnectionType = 8  // get_SharingConnectionType(SHARINGCONNECTIONTYPE*)
	slotDisableSharing        = 9  // DisableSharing()
	slotEnableSharing         = 10 // EnableSharing(SHARINGCONNECTIONTYPE)
)

const (
	icsPublic  int32 = 0 // ICSSHARINGTYPE_PUBLIC
	icsPrivate int32 = 1 // ICSSHARINGTYPE_PRIVATE

	clsctxAll  = 0x17 // CLSCTX_INPROC_SERVER | CLSCTX_INPROC_HANDLER | CLSCTX_LOCAL_SERVER | CLSCTX_REMOTE_SERVER
	vtUnknown  = 13
	vtDispatch = 9
	sFalse     = 1
)

// errOtherPublic: another connection is shared already, and it is left so.
var errOtherPublic = errors.New("another connection is shared")

// icsState is how one connection is shared right now.
type icsState struct {
	guid    string
	enabled bool
	typ     int32
}

func (c icsState) is(typ int32) bool { return c.enabled && c.typ == typ }

func findState(conns []icsState, guid string) (icsState, bool) {
	for _, c := range conns {
		if strings.EqualFold(c.guid, guid) {
			return c, true
		}
	}
	return icsState{}, false
}

// icsStep is one change: share a connection as typ, or, with disable, stop
// sharing it if it is still shared as typ.
type icsStep struct {
	guid    string
	disable bool
	typ     int32
}

// planUndo is what puts the saved connections back: the tunnels stop being
// public, and every other connection goes back to how it was, unless it is
// public now, which is someone else's. kept are the tunnels that are not
// there to be undone; they stay saved.
func planUndo(conns []icsState, tunnels []string, was map[string]icsWas) (steps []icsStep, kept []string) {
	for _, g := range tunnels {
		c, ok := findState(conns, g)
		if !ok {
			kept = append(kept, g)
			continue
		}
		if c.is(icsPublic) {
			steps = append(steps, icsStep{guid: c.guid, disable: true, typ: icsPublic})
		}
	}
	for g, w := range was {
		c, ok := findState(conns, g)
		if !ok || c.is(icsPublic) {
			continue
		}
		switch {
		case w.Enabled && w.Type == icsPrivate && !c.is(icsPrivate):
			steps = append(steps, icsStep{guid: c.guid, typ: icsPrivate})
		case !w.Enabled && c.is(icsPrivate):
			steps = append(steps, icsStep{guid: c.guid, disable: true, typ: icsPrivate})
		}
	}
	return steps, kept
}

// planShare is what makes the tunnel public and the targets private, and
// what each changed connection was, to be saved first. Another public
// connection is left alone: errOtherPublic.
func planShare(conns []icsState, tun string, targets []string) (steps []icsStep, was map[string]icsWas, err error) {
	for _, c := range conns {
		if c.is(icsPublic) && !strings.EqualFold(c.guid, tun) {
			return nil, nil, errOtherPublic
		}
	}
	t, ok := findState(conns, tun)
	if !ok {
		return nil, nil, fmt.Errorf("the connection of the tunnel %s was not found", tun)
	}
	if !t.is(icsPublic) {
		steps = append(steps, icsStep{guid: t.guid, typ: icsPublic})
	}
	was = map[string]icsWas{}
	for _, g := range targets {
		c, ok := findState(conns, g)
		if !ok {
			return nil, nil, fmt.Errorf("the connection %s was not found", g)
		}
		if c.is(icsPrivate) {
			continue
		}
		was[c.guid] = icsWas{Enabled: c.enabled, Type: c.typ}
		steps = append(steps, icsStep{guid: c.guid, typ: icsPrivate})
	}
	return steps, was, nil
}

// unrestoredSharing keeps the saved entries of connections that were not seen,
// so that they are put back later: one could not be read, or its adapter is
// unplugged and keeps its sharing until it is back.
func unrestoredSharing(conns []icsState, was map[string]icsWas) map[string]icsWas {
	var kept map[string]icsWas
	for g, w := range was {
		if _, ok := findState(conns, g); ok {
			continue
		}
		if kept == nil {
			kept = map[string]icsWas{}
		}
		kept[g] = w
	}
	return kept
}

// icsShare reconciles sharing with the tunnel and the targets: what was done
// for connections that are no longer the tunnel or a target is put back, and
// the tunnel is made public and the targets private. Each change is saved in
// saved, and stored, before it is made.
func icsShare(tunGUID string, targets []string, saved *shareSaved) error {
	return withICS(func(m *icsManager) error {
		// Refuse to change ICS unless every connection's sharing state was read,
		// so a foreign public connection can never be silently clobbered.
		if err := m.unreadableError(); err != nil {
			return err
		}
		stale := staleSharing(saved.Sharing, targets)
		steps, kept := planUndo(m.states(), staleTunnels(saved.Tunnels, tunGUID), stale)
		if err := m.run(steps); err != nil {
			return err
		}
		for g := range stale {
			// One that is unplugged stays saved until it is back.
			if _, ok := findState(m.states(), g); ok {
				delete(saved.Sharing, g)
			}
		}
		// A tunnel the person made public by hand is theirs, and stays so.
		ours := slicesContainFold(saved.Tunnels, tunGUID) || !m.public(tunGUID)
		saved.Tunnels = kept
		if ours && !slicesContainFold(saved.Tunnels, tunGUID) {
			saved.Tunnels = append(saved.Tunnels, tunGUID)
		}

		steps, was, err := planShare(m.states(), tunGUID, targets)
		if err != nil {
			// The tunnel is saved only once it is made public.
			if !m.public(tunGUID) {
				saved.Tunnels = slicesWithout(saved.Tunnels, tunGUID)
			}
			if serr := saved.store(); serr != nil {
				log.Printf("share: %v", serr)
			}
			return err
		}
		for g, w := range was {
			if _, ok := saved.Sharing[g]; ok {
				continue // what was there first is kept
			}
			if saved.Sharing == nil {
				saved.Sharing = map[string]icsWas{}
			}
			saved.Sharing[g] = w
		}
		if err := saved.store(); err != nil {
			return err
		}
		return m.run(steps)
	})
}

// icsRestore puts back everything saved holds and leaves in it only the
// tunnels and saved states that could not yet be observed to undo.
func icsRestore(saved *shareSaved) error {
	return withICS(func(m *icsManager) error {
		conns := m.states()
		steps, kept := planUndo(conns, saved.Tunnels, saved.Sharing)
		if err := m.run(steps); err != nil {
			return err
		}
		saved.Tunnels = kept
		saved.Sharing = unrestoredSharing(conns, saved.Sharing)
		return nil
	})
}

func slicesContainFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

func slicesWithout(list []string, s string) []string {
	var out []string
	for _, v := range list {
		if !strings.EqualFold(v, s) {
			out = append(out, v)
		}
	}
	return out
}

// comObject is a COM interface pointer: its first word is the vtable.
type comObject struct{ vtbl *[16]uintptr }

// call calls a method of the vtable and returns its HRESULT. Arguments that
// are addresses of Go memory come from pin, so they stay put through it.
func (o *comObject) call(slot int, args ...uintptr) uint32 {
	r, _, _ := syscall.SyscallN(o.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return uint32(r)
}

func (o *comObject) release() {
	if o != nil {
		o.call(slotRelease)
	}
}

// pin keeps v where it is until p is unpinned and returns its address, to
// hand to COM.
func pin[T any](p *runtime.Pinner, v *T) uintptr {
	p.Pin(v)
	return uintptr(unsafe.Pointer(v))
}

// hresult turns a failed HRESULT into an error.
func hresult(what string, hr uint32) error {
	if int32(hr) >= 0 {
		return nil
	}
	return fmt.Errorf("%s: %w", what, windows.Errno(hr))
}

// variant is a VARIANT: 16 bytes on 32-bit Windows, 24 on 64-bit.
type variant struct {
	vt  uint16
	_   [3]uint16
	val uintptr
	_   uintptr
}

// withCOM runs fn on a thread of its own with COM started, and ends COM
// there when fn returns. Nothing of COM outlives the call.
func withCOM(fn func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil {
			// S_FALSE: COM was started on this thread already, and is ended
			// by the same CoUninitialize.
			if errno, ok := err.(syscall.Errno); !ok || errno != sFalse {
				done <- fmt.Errorf("CoInitializeEx: %w", err)
				return
			}
		}
		defer windows.CoUninitialize()
		done <- fn()
	}()
	return <-done
}

// withICS runs fn with the sharing manager and every connection it knows.
func withICS(fn func(*icsManager) error) error {
	return withCOM(func() error {
		m, err := openICS()
		if err != nil {
			return err
		}
		defer m.close()
		return fn(m)
	})
}

// icsConnection is one connection as Internet Connection Sharing sees it.
type icsConnection struct {
	icsState
	conn *comObject // INetConnection
	cfg  *comObject // INetSharingConfiguration
}

// read takes how the connection is shared from the system.
func (c *icsConnection) read() error {
	var p runtime.Pinner
	defer p.Unpin()
	enabled := new(int16) // VARIANT_BOOL
	if err := hresult("SharingEnabled", c.cfg.call(slotSharingEnabled, pin(&p, enabled))); err != nil {
		return err
	}
	c.enabled, c.typ = *enabled != 0, 0
	if c.enabled {
		typ := new(int32)
		if err := hresult("SharingConnectionType", c.cfg.call(slotSharingConnectionType, pin(&p, typ))); err != nil {
			return err
		}
		c.typ = *typ
	}
	return nil
}

// do makes one step, reading the connection again first: a step that is
// done already is skipped, a disable only takes off sharing of its own
// kind, and a public connection is never made private.
func (c *icsConnection) do(s icsStep) error {
	if err := c.read(); err != nil {
		return err
	}
	if s.disable {
		if !c.is(s.typ) {
			return nil
		}
		return hresult("DisableSharing", c.cfg.call(slotDisableSharing))
	}
	if c.is(s.typ) {
		return nil
	}
	if c.enabled {
		if c.typ == icsPublic {
			return nil
		}
		if err := hresult("DisableSharing", c.cfg.call(slotDisableSharing)); err != nil {
			return err
		}
	}
	return hresult("EnableSharing", c.cfg.call(slotEnableSharing, uintptr(s.typ)))
}

// icsManager is the manager and every connection it knows, for one call.
type icsManager struct {
	mgr           *comObject // INetSharingManager
	conns         []*icsConnection
	unreadableErr error
	unreadable    map[string]error // lowercased GUID -> error when GUID is known
}

// openICS lists the connections and how each is shared. Runs inside withCOM;
// close releases what it holds.
func openICS() (*icsManager, error) {
	var p runtime.Pinner
	defer p.Unpin()
	m := &icsManager{}
	mgr := new(*comObject)
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidNetSharingManager)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidINetSharingManager)), pin(&p, mgr))
	if err := hresult("CoCreateInstance", uint32(hr)); err != nil {
		return nil, err
	}
	if m.mgr = *mgr; m.mgr == nil {
		return nil, errors.New("CoCreateInstance: no sharing manager")
	}
	installed := new(int16)
	if err := hresult("SharingInstalled", m.mgr.call(slotSharingInstalled, pin(&p, installed))); err != nil {
		m.close()
		return nil, err
	}
	if *installed == 0 {
		m.close()
		return nil, errors.New("sharing is not installed")
	}
	if err := m.list(); err != nil {
		m.close()
		return nil, err
	}
	return m, nil
}

func (m *icsManager) list() error {
	var p runtime.Pinner
	defer p.Unpin()
	all := new(*comObject) // INetSharingEveryConnectionCollection
	if err := hresult("EnumEveryConnection", m.mgr.call(slotEnumEveryConnection, pin(&p, all))); err != nil {
		return err
	}
	defer (*all).release()
	unknown := new(*comObject) // IUnknown
	if err := hresult("_NewEnum", (*all).call(slotNewEnum, pin(&p, unknown))); err != nil {
		return err
	}
	defer (*unknown).release()
	enum := new(*comObject) // IEnumVARIANT
	if err := hresult("QueryInterface(IEnumVARIANT)", (*unknown).call(slotQueryInterface,
		uintptr(unsafe.Pointer(&iidIEnumVARIANT)), pin(&p, enum))); err != nil {
		return err
	}
	defer (*enum).release()
	for {
		v := new(variant)
		fetched := new(uint32)
		hr := (*enum).call(slotNext, 1, pin(&p, v), pin(&p, fetched))
		if err := hresult("Next", hr); err != nil {
			return err
		}
		if hr == sFalse || *fetched == 0 {
			return nil
		}
		m.add(v)
		procVariantClear.Call(uintptr(unsafe.Pointer(v)))
	}
}

// add takes the connection a VARIANT of the enumerator holds. One that cannot
// be read is recorded so sharing refuses to clobber an unseen public ICS
// connection and restore keeps any saved state for unseen GUIDs.
func (m *icsManager) add(v *variant) {
	if v.vt != vtUnknown && v.vt != vtDispatch {
		m.recordUnreadable("", fmt.Errorf("unexpected VARIANT vt=%d", v.vt))
		return
	}
	holder := *(**comObject)(unsafe.Pointer(&v.val))
	if holder == nil {
		m.recordUnreadable("", errors.New("empty connection object"))
		return
	}
	c, err := m.connection(holder)
	if err != nil {
		var guid string
		if c != nil {
			guid = c.guid
			c.cfg.release()
			c.conn.release()
		}
		m.recordUnreadable(guid, err)
		log.Printf("share: a connection is left out: %v", err)
		return
	}
	m.conns = append(m.conns, c)
}

func (m *icsManager) recordUnreadable(guid string, err error) {
	if guid == "" {
		if m.unreadableErr == nil {
			m.unreadableErr = err
		}
		return
	}
	if m.unreadable == nil {
		m.unreadable = map[string]error{}
	}
	m.unreadable[strings.ToLower(guid)] = err
}

func (m *icsManager) unreadableError() error {
	if m.unreadableErr != nil {
		return fmt.Errorf("could not read all network connections: %w", m.unreadableErr)
	}
	if len(m.unreadable) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m.unreadable))
	for k := range m.unreadable {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	k := keys[0]
	return fmt.Errorf("could not read sharing state for %s: %w", k, m.unreadable[k])
}

func (m *icsManager) connection(holder *comObject) (*icsConnection, error) {
	var p runtime.Pinner
	defer p.Unpin()
	conn := new(*comObject)
	if err := hresult("QueryInterface(INetConnection)", holder.call(slotQueryInterface,
		uintptr(unsafe.Pointer(&iidINetConnection)), pin(&p, conn))); err != nil {
		return nil, err
	}
	c := &icsConnection{conn: *conn}
	if c.conn == nil {
		return nil, errors.New("QueryInterface(INetConnection): nothing")
	}

	props := new(*comObject) // INetConnectionProps
	if err := hresult("NetConnectionProps", m.mgr.call(slotNetConnectionProps,
		uintptr(unsafe.Pointer(c.conn)), pin(&p, props))); err != nil {
		return c, err
	}
	guid := new(*uint16) // BSTR
	hr := (*props).call(slotGUID, pin(&p, guid))
	(*props).release()
	if err := hresult("Guid", hr); err != nil {
		return c, err
	}
	c.guid = windows.UTF16PtrToString(*guid)
	procSysFreeString.Call(uintptr(unsafe.Pointer(*guid)))

	cfg := new(*comObject)
	if err := hresult("INetSharingConfigurationForINetConnection", m.mgr.call(slotConfigurationForConnection,
		uintptr(unsafe.Pointer(c.conn)), pin(&p, cfg))); err != nil {
		return c, err
	}
	c.cfg = *cfg
	if c.cfg == nil {
		return c, errors.New("INetSharingConfigurationForINetConnection: nothing")
	}
	return c, c.read()
}

// states is how every connection is shared, as read last.
func (m *icsManager) states() []icsState {
	out := make([]icsState, 0, len(m.conns))
	for _, c := range m.conns {
		out = append(out, c.icsState)
	}
	return out
}

func (m *icsManager) public(guid string) bool {
	s, ok := findState(m.states(), guid)
	return ok && s.is(icsPublic)
}

// run makes the steps in order and goes on after a failed one.
func (m *icsManager) run(steps []icsStep) error {
	var errs []error
	for _, s := range steps {
		for _, c := range m.conns {
			if strings.EqualFold(c.guid, s.guid) {
				errs = append(errs, c.do(s))
				break
			}
		}
	}
	return errors.Join(errs...)
}

func (m *icsManager) close() {
	for _, c := range m.conns {
		c.cfg.release()
		c.conn.release()
	}
	m.conns = nil
	m.mgr.release()
	m.mgr = nil
}
