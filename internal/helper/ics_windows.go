package helper

import (
	"errors"
	"fmt"
	"runtime"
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

// comObject is a COM interface pointer: its first word is the vtable.
type comObject struct{ vtbl *[16]uintptr }

// call calls a method of the vtable and returns its HRESULT.
func (o *comObject) call(slot int, args ...uintptr) uint32 {
	r, _, _ := syscall.SyscallN(o.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return uint32(r)
}

func (o *comObject) release() {
	if o != nil {
		o.call(slotRelease)
	}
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

// icsConnection is one connection as Internet Connection Sharing sees it.
type icsConnection struct {
	guid    string
	conn    *comObject // INetConnection
	cfg     *comObject // INetSharingConfiguration
	enabled bool
	typ     int32
}

func (c *icsConnection) disable() error {
	if err := hresult("DisableSharing", c.cfg.call(slotDisableSharing)); err != nil {
		return err
	}
	c.enabled = false
	return nil
}

// enable shares the connection as typ, turning off first a sharing of the
// other kind.
func (c *icsConnection) enable(typ int32) error {
	if c.enabled && c.typ == typ {
		return nil
	}
	if c.enabled {
		if err := c.disable(); err != nil {
			return err
		}
	}
	if err := hresult("EnableSharing", c.cfg.call(slotEnableSharing, uintptr(typ))); err != nil {
		return err
	}
	c.enabled, c.typ = true, typ
	return nil
}

// icsManager is the manager and every connection it knows, for one call.
type icsManager struct {
	mgr   *comObject // INetSharingManager
	conns []*icsConnection
}

// openICS lists the connections and how each is shared. Runs inside withCOM;
// close releases what it holds.
func openICS() (*icsManager, error) {
	m := &icsManager{}
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidNetSharingManager)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidINetSharingManager)), uintptr(unsafe.Pointer(&m.mgr)))
	if err := hresult("CoCreateInstance", uint32(hr)); err != nil {
		return nil, err
	}
	if m.mgr == nil {
		return nil, errors.New("CoCreateInstance: no sharing manager")
	}
	var installed int16
	if err := hresult("SharingInstalled", m.mgr.call(slotSharingInstalled, uintptr(unsafe.Pointer(&installed)))); err != nil {
		m.close()
		return nil, err
	}
	if installed == 0 {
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
	var all *comObject // INetSharingEveryConnectionCollection
	if err := hresult("EnumEveryConnection", m.mgr.call(slotEnumEveryConnection, uintptr(unsafe.Pointer(&all)))); err != nil {
		return err
	}
	defer all.release()
	var unknown *comObject // IUnknown
	if err := hresult("_NewEnum", all.call(slotNewEnum, uintptr(unsafe.Pointer(&unknown)))); err != nil {
		return err
	}
	defer unknown.release()
	var enum *comObject // IEnumVARIANT
	if err := hresult("QueryInterface(IEnumVARIANT)", unknown.call(slotQueryInterface,
		uintptr(unsafe.Pointer(&iidIEnumVARIANT)), uintptr(unsafe.Pointer(&enum)))); err != nil {
		return err
	}
	defer enum.release()
	for {
		var v variant
		var fetched uint32
		hr := enum.call(slotNext, 1, uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&fetched)))
		if err := hresult("Next", hr); err != nil {
			return err
		}
		if hr == sFalse || fetched == 0 {
			return nil
		}
		err := m.add(&v)
		procVariantClear.Call(uintptr(unsafe.Pointer(&v)))
		if err != nil {
			return err
		}
	}
}

// add takes the connection a VARIANT of the enumerator holds.
func (m *icsManager) add(v *variant) error {
	if v.vt != vtUnknown && v.vt != vtDispatch {
		return nil
	}
	holder := *(**comObject)(unsafe.Pointer(&v.val))
	if holder == nil {
		return nil
	}
	c := &icsConnection{}
	// What is not a connection is not one sharing can use.
	if int32(holder.call(slotQueryInterface, uintptr(unsafe.Pointer(&iidINetConnection)), uintptr(unsafe.Pointer(&c.conn)))) < 0 || c.conn == nil {
		return nil
	}
	// Held from here on, released by close.
	m.conns = append(m.conns, c)

	var props *comObject // INetConnectionProps
	if err := hresult("NetConnectionProps", m.mgr.call(slotNetConnectionProps,
		uintptr(unsafe.Pointer(c.conn)), uintptr(unsafe.Pointer(&props)))); err != nil {
		return err
	}
	var guid *uint16 // BSTR
	hr := props.call(slotGUID, uintptr(unsafe.Pointer(&guid)))
	props.release()
	if err := hresult("Guid", hr); err != nil {
		return err
	}
	c.guid = windows.UTF16PtrToString(guid)
	procSysFreeString.Call(uintptr(unsafe.Pointer(guid)))

	if err := hresult("INetSharingConfigurationForINetConnection", m.mgr.call(slotConfigurationForConnection,
		uintptr(unsafe.Pointer(c.conn)), uintptr(unsafe.Pointer(&c.cfg)))); err != nil {
		return err
	}
	var enabled int16 // VARIANT_BOOL
	if err := hresult("SharingEnabled", c.cfg.call(slotSharingEnabled, uintptr(unsafe.Pointer(&enabled)))); err != nil {
		return err
	}
	c.enabled = enabled != 0
	if c.enabled {
		if err := hresult("SharingConnectionType", c.cfg.call(slotSharingConnectionType, uintptr(unsafe.Pointer(&c.typ)))); err != nil {
			return err
		}
	}
	return nil
}

func (m *icsManager) find(guid string) *icsConnection {
	for _, c := range m.conns {
		if strings.EqualFold(c.guid, guid) {
			return c
		}
	}
	return nil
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

// icsShare shares the tunnel's connection (public) with the targets'
// (private). Before it changes a connection it hands what it was to save:
// tunnel set for the tunnel, guid and was for a target. When another
// connection is public already, nothing is changed: errOtherPublic.
func icsShare(tunGUID string, targets []string, save func(tunnel, guid string, was icsWas) error) error {
	return withCOM(func() error {
		m, err := openICS()
		if err != nil {
			return err
		}
		defer m.close()
		for _, c := range m.conns {
			if c.enabled && c.typ == icsPublic && !strings.EqualFold(c.guid, tunGUID) {
				return errOtherPublic
			}
		}
		tun := m.find(tunGUID)
		if tun == nil {
			return fmt.Errorf("the connection of the tunnel %s was not found", tunGUID)
		}
		if !tun.enabled || tun.typ != icsPublic {
			if err := save(tun.guid, "", icsWas{}); err != nil {
				return err
			}
			if err := tun.enable(icsPublic); err != nil {
				return err
			}
		}
		for _, g := range targets {
			c := m.find(g)
			if c == nil {
				return fmt.Errorf("the connection %s was not found", g)
			}
			if c.enabled && c.typ == icsPrivate {
				continue
			}
			if err := save("", c.guid, icsWas{Enabled: c.enabled, Type: c.typ}); err != nil {
				return err
			}
			if err := c.enable(icsPrivate); err != nil {
				return err
			}
		}
		return nil
	})
}

// icsUndo turns sharing off on the tunnels and puts the other connections
// back as they were. A connection that is gone is skipped.
func icsUndo(tunnels []string, was map[string]icsWas) error {
	return withCOM(func() error {
		m, err := openICS()
		if err != nil {
			return err
		}
		defer m.close()
		var errs []error
		for _, g := range tunnels {
			if c := m.find(g); c != nil && c.enabled {
				errs = append(errs, c.disable())
			}
		}
		for g, w := range was {
			c := m.find(g)
			if c == nil {
				continue
			}
			if w.Enabled {
				errs = append(errs, c.enable(w.Type))
			} else if c.enabled {
				errs = append(errs, c.disable())
			}
		}
		return errors.Join(errs...)
	})
}
