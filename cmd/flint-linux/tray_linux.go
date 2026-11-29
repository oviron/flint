package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"

	traymenu "github.com/oviron/flint/internal/tray"
)

// The icon in the panel is a StatusNotifierItem, the D-Bus protocol KDE,
// the AppIndicator extension of GNOME, Xfce, Cinnamon and the wlroots bars
// show, and its menu goes over com.canonical.dbusmenu. A desktop that shows
// no such icons, GNOME without the extension, gets none: the app runs all the
// same, and starting it from the applications menu opens its window.
const (
	itemPath    = dbus.ObjectPath("/StatusNotifierItem")
	menuPath    = dbus.ObjectPath("/MenuBar")
	itemIface   = "org.kde.StatusNotifierItem"
	menuIface   = "com.canonical.dbusmenu"
	watcherName = "org.kde.StatusNotifierWatcher"
	watcherPath = dbus.ObjectPath("/StatusNotifierWatcher")
	portalName  = "org.freedesktop.portal.Desktop"
	portalPath  = dbus.ObjectPath("/org/freedesktop/portal/desktop")
)

// iconSizes are drawn every time; the panel picks the one it needs.
var iconSizes = []int{16, 22, 24, 32, 48, 64}

type tray struct {
	host  *host
	conn  *dbus.Conn
	name  string
	props *prop.Properties
	done  chan struct{}
	wake  chan struct{}

	mu       sync.Mutex
	light    bool
	iconKey  string
	icons    map[string][]pixmap
	tip      string
	revision uint32
	root     *node
	menuKey  string
	actions  map[int32]func()
	// ids are the IDs given so far, by what the item does.
	ids map[string]int32
	// token is the one the panel gave last to bring a window forward with,
	// until it is used or old.
	token     string
	tokenTime time.Time
	// served is what each panel was last sent of each menu: what its items
	// read, by the ID of the menu, by the panel's name on the bus.
	served map[dbus.Sender]map[int32]string
}

// maxPanels is how many panels' names are kept: one desktop shows one, and a
// panel that restarts comes back under a new name.
const maxPanels = 8

// pixmap is one size of an icon: ARGB32, in network byte order.
type pixmap struct {
	W, H int32
	Data []byte
}

type tooltip struct {
	Icon   string
	Pixmap []pixmap
	Title  string
	Text   string
}

// node is an item of the menu as dbusmenu sends it: (ia{sv}av).
type node struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
	kids     []*node
	// menu is what the items under it read, to tell a panel whether the
	// menu it read is still the one.
	menu string
}

// startTray puts the icon in the panel, if there is a session bus; without
// one the returned tray does nothing.
func startTray(h *host) *tray {
	t := &tray{host: h, actions: map[int32]func(){}, wake: make(chan struct{}, 1)}
	// A connection of its own, to see each call as it comes, in order.
	conn, err := dbus.ConnectSessionBus(dbus.WithIncomingInterceptor(t.intercept))
	if err != nil {
		fmt.Fprintln(os.Stderr, "flint: no session bus, so no icon:", err)
		return t
	}
	t.conn = conn
	t.name = "org.kde.StatusNotifierItem-" + strconv.Itoa(os.Getpid()) + "-1"
	t.rebuild()
	if err := t.export(); err != nil {
		fmt.Fprintln(os.Stderr, "flint: no icon:", err)
		_ = conn.Close()
		t.conn = nil
		return t
	}
	t.done = make(chan struct{})
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	// The watcher may come later, or come back after it restarts, as the
	// panel does: the icon is registered again each time.
	conn.AddMatchSignal(dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, watcherName))
	conn.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.portal.Settings"), dbus.WithMatchMember("SettingChanged"))
	go t.listen(signals)
	go t.runUpdates()
	go t.register()
	go func() {
		t.setLight(lightPanel(conn))
	}()
	h.model.OnChange(t.update)
	return t
}

func (t *tray) listen(signals chan *dbus.Signal) {
	defer close(t.done)
	for s := range signals {
		switch s.Name {
		case "org.freedesktop.DBus.NameOwnerChanged":
			if len(s.Body) == 3 && s.Body[0] == watcherName && s.Body[2] != "" {
				t.register()
			}
		case "org.freedesktop.portal.Settings.SettingChanged":
			if len(s.Body) == 3 && s.Body[0] == "org.freedesktop.appearance" && s.Body[1] == "color-scheme" {
				t.setLight(lightScheme(s.Body[2]))
			}
		}
	}
	// The channel closes with the bus: the session is ending.
}

// gone is closed when the session bus goes away; nil without a bus.
func (t *tray) gone() <-chan struct{} {
	if t == nil || t.done == nil {
		return nil
	}
	return t.done
}

// register asks the watcher to show the icon. With no watcher, as in GNOME
// without the extension, there is no icon until one comes.
func (t *tray) register() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	t.conn.Object(watcherName, watcherPath).CallWithContext(ctx, watcherName+".RegisterStatusNotifierItem", 0, t.name)
}

// remove takes the icon away now, rather than when the process ends.
func (t *tray) remove() {
	if t == nil || t.conn == nil {
		return
	}
	t.conn.ReleaseName(t.name)
}

func (t *tray) export() error {
	t.mu.Lock()
	icon, tip := t.iconLocked()
	t.mu.Unlock()
	str := func(v any) *prop.Prop { return &prop.Prop{Value: v, Emit: prop.EmitFalse} }
	props, err := prop.Export(t.conn, itemPath, prop.Map{
		itemIface: {
			"Category":            str("ApplicationStatus"),
			"Id":                  str(appID),
			"Title":               str("Flint"),
			"Status":              str("Active"),
			"WindowId":            str(int32(0)),
			"IconThemePath":       str(""),
			"IconName":            str(""),
			"IconPixmap":          str(icon),
			"OverlayIconName":     str(""),
			"OverlayIconPixmap":   str([]pixmap{}),
			"AttentionIconName":   str(""),
			"AttentionIconPixmap": str([]pixmap{}),
			"AttentionMovieName":  str(""),
			"ToolTip":             str(tip),
			"ItemIsMenu":          str(false),
			"Menu":                str(menuPath),
		},
	})
	if err != nil {
		return err
	}
	t.props = props
	item := &sni{t}
	if err := t.conn.Export(item, itemPath, itemIface); err != nil {
		return err
	}
	menuProps, err := prop.Export(t.conn, menuPath, prop.Map{
		menuIface: {
			"Version":       str(uint32(3)),
			"TextDirection": str("ltr"),
			"Status":        str("normal"),
			"IconThemePath": str([]string{}),
		},
	})
	if err != nil {
		return err
	}
	menu := &dbusmenu{t}
	if err := t.conn.Export(menu, menuPath, menuIface); err != nil {
		return err
	}
	t.conn.Export(introspect.NewIntrospectable(&introspect.Node{Name: string(itemPath), Interfaces: []introspect.Interface{
		introspect.IntrospectData, prop.IntrospectData,
		{Name: itemIface, Methods: introspect.Methods(item), Properties: props.Introspection(itemIface), Signals: []introspect.Signal{
			{Name: "NewTitle"}, {Name: "NewIcon"}, {Name: "NewAttentionIcon"}, {Name: "NewOverlayIcon"}, {Name: "NewToolTip"},
			{Name: "NewStatus", Args: []introspect.Arg{{Name: "status", Type: "s"}}},
		}},
	}}), itemPath, "org.freedesktop.DBus.Introspectable")
	t.conn.Export(introspect.NewIntrospectable(&introspect.Node{Name: string(menuPath), Interfaces: []introspect.Interface{
		introspect.IntrospectData, prop.IntrospectData,
		{Name: menuIface, Methods: introspect.Methods(menu), Properties: menuProps.Introspection(menuIface), Signals: []introspect.Signal{
			{Name: "ItemsPropertiesUpdated", Args: []introspect.Arg{{Name: "updatedProps", Type: "a(ia{sv})"}, {Name: "removedProps", Type: "a(ias)"}}},
			{Name: "LayoutUpdated", Args: []introspect.Arg{{Name: "revision", Type: "u"}, {Name: "parent", Type: "i"}}},
			{Name: "ItemActivationRequested", Args: []introspect.Arg{{Name: "id", Type: "i"}, {Name: "timestamp", Type: "u"}}},
		}},
	}}), menuPath, "org.freedesktop.DBus.Introspectable")
	reply, err := t.conn.RequestName(t.name, dbus.NameFlagDoNotQueue)
	if err != nil {
		return err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return fmt.Errorf("%s is taken", t.name)
	}
	return nil
}

// update schedules a tray refresh without blocking Model.OnChange callers.
func (t *tray) update() {
	if t == nil || t.conn == nil {
		return
	}
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

func (t *tray) runUpdates() {
	for {
		select {
		case <-t.done:
			return
		case <-t.wake:
			t.sync()
		}
	}
}

// sync pushes any changed icon, tooltip, or menu to the panel.
func (t *tray) sync() {
	t.mu.Lock()
	oldIcon, oldTip := t.iconKey, t.tip
	icon, tip := t.iconLocked()
	newIcon, newTip := t.iconKey != oldIcon, t.tip != oldTip
	t.mu.Unlock()
	if newIcon {
		t.props.SetMust(itemIface, "IconPixmap", icon)
		t.conn.Emit(itemPath, itemIface+".NewIcon")
	}
	if newTip {
		t.props.SetMust(itemIface, "ToolTip", tip)
		t.conn.Emit(itemPath, itemIface+".NewToolTip")
	}
	if revision, changed := t.rebuild(); changed {
		t.conn.Emit(menuPath, menuIface+".LayoutUpdated", revision, int32(0))
	}
}

func (t *tray) setLight(light bool) {
	t.mu.Lock()
	t.light = light
	t.mu.Unlock()
	t.update()
}

// iconLocked draws and caches the icon for the state, once per (state, light).
func (t *tray) iconLocked() ([]pixmap, tooltip) {
	s := t.host.model.Snapshot()
	state := traymenu.State(s)
	t.tip = traymenu.Headline(t.host.lang, s)
	tip := tooltip{Title: "Flint", Text: t.tip}
	key := state + map[bool]string{true: "/light", false: "/dark"}[t.light]
	if key == t.iconKey {
		return nil, tip
	}
	t.iconKey = key
	if cached, ok := t.icons[key]; ok {
		return cached, tip
	}
	ink := traymenu.Ink(t.light)
	icon := make([]pixmap, 0, len(iconSizes))
	for _, size := range iconSizes {
		img := traymenu.Draw(size, state, ink)
		data := make([]byte, len(img.Pix))
		for i := 0; i < len(img.Pix); i += 4 {
			data[i], data[i+1], data[i+2], data[i+3] = img.Pix[i+3], img.Pix[i], img.Pix[i+1], img.Pix[i+2]
		}
		icon = append(icon, pixmap{W: int32(size), H: int32(size), Data: data})
	}
	if t.icons == nil {
		t.icons = map[string][]pixmap{}
	}
	t.icons[key] = icon
	return icon, tip
}

// rebuild makes the menu for the state now; changed says it differs from
// the one before, under a new revision.
//
// An item keeps its ID for as long as it does the same thing, and an ID is
// never given to anything else: a panel may send a click on the menu it
// showed after the menu changed, and the click must not land on another
// server.
func (t *tray) rebuild() (uint32, bool) {
	h := t.host
	items := traymenu.Items(traymenu.Host{Agent: h.agent, Lang: h.lang, Open: t.open, Update: h.updateNow, Quit: h.quit})
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ids == nil {
		t.ids = map[string]int32{}
	}
	actions := map[int32]func(){}
	var key strings.Builder
	var build func(parent string, items []traymenu.Item) ([]*node, string)
	build = func(parent string, items []traymenu.Item) ([]*node, string) {
		var nodes []*node
		var sig strings.Builder
		separators := 0
		for _, item := range items {
			name := item.Key
			switch {
			case item.Title == "":
				separators++
				name = "separator:" + strconv.Itoa(separators)
			case name == "":
				name = "title:" + item.Title
			}
			name = parent + "/" + name
			id, ok := t.ids[name]
			if !ok {
				id = int32(len(t.ids) + 1)
				t.ids[name] = id
			}
			n := &node{ID: id, Props: map[string]dbus.Variant{}}
			if item.Title == "" {
				n.Props["type"] = dbus.MakeVariant("separator")
			} else {
				// An underscore marks the access key; one meant as itself is doubled.
				n.Props["label"] = dbus.MakeVariant(strings.ReplaceAll(item.Title, "_", "__"))
				// Said every time: a panel keeps what it was told of an ID
				// and not told again.
				n.Props["enabled"] = dbus.MakeVariant(!item.Disabled)
			}
			if item.Choice || item.Checked {
				kind := "checkmark"
				if item.Choice {
					kind = "radio"
				}
				state := int32(0)
				if item.Checked {
					state = 1
				}
				n.Props["toggle-type"] = dbus.MakeVariant(kind)
				n.Props["toggle-state"] = dbus.MakeVariant(state)
			}
			if item.Action != nil && !item.Disabled {
				actions[n.ID] = item.Action
			}
			// Direct item signature (for AboutToShow) and full tree key.
			fmt.Fprintf(&sig, "%d|%q|%v|%v|%v|%v;", n.ID, item.Title, item.Disabled, item.Checked, item.Choice, item.Sub != nil)
			fmt.Fprintf(&key, "%d|%q|%v|%v|%v|%v[", n.ID, item.Title, item.Disabled, item.Checked, item.Choice, item.Action != nil && !item.Disabled)
			if item.Sub != nil {
				n.Props["children-display"] = dbus.MakeVariant("submenu")
				n.kids, n.menu = build(name, item.Sub)
			}
			key.WriteString("]")
			nodes = append(nodes, n)
		}
		return nodes, sig.String()
	}
	root := &node{ID: 0, Props: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}}
	root.kids, root.menu = build("", items)
	// The actions are new closures each time; they replace the old ones
	// even when the menu reads the same. A click on an item gone does nothing.
	t.actions = actions
	if key.String() == t.menuKey {
		return t.revision, false
	}
	t.root, t.menuKey = root, key.String()
	t.revision++
	return t.revision, true
}

// find is the node with an ID and the depth asked of it; held under t.mu.
func (t *tray) find(id int32) *node {
	var walk func(n *node) *node
	walk = func(n *node) *node {
		if n.ID == id {
			return n
		}
		for _, k := range n.kids {
			if found := walk(k); found != nil {
				return found
			}
		}
		return nil
	}
	if t.root == nil {
		return nil
	}
	return walk(t.root)
}

// layout is a node with its children down to depth levels; -1 is all.
func layout(n *node, depth int32) node {
	out := node{ID: n.ID, Props: n.Props, Children: []dbus.Variant{}}
	if depth == 0 {
		return out
	}
	for _, k := range n.kids {
		out.Children = append(out.Children, dbus.MakeVariant(layout(k, depth-1)))
	}
	return out
}

// tokenLife is how long a token the panel gave waits for the click it came
// with.
const tokenLife = 10 * time.Second

// intercept sees every message from the bus as it comes, before any call is
// answered. Calls are answered each on its own, in any order, and Plasma
// gives the token just before the click, without waiting for the answer:
// taken here, the token is in before the click is.
func (t *tray) intercept(msg *dbus.Message) {
	if msg.Type != dbus.TypeMethodCall || len(msg.Body) != 1 {
		return
	}
	member, _ := msg.Headers[dbus.FieldMember].Value().(string)
	iface, _ := msg.Headers[dbus.FieldInterface].Value().(string)
	token, _ := msg.Body[0].(string)
	if member == "ProvideXdgActivationToken" && iface == itemIface && token != "" {
		t.mu.Lock()
		t.token, t.tokenTime = token, time.Now()
		t.mu.Unlock()
	}
}

// takeToken is the token the panel gave for the click being answered, if it
// gave one; it is good once.
func (t *tray) takeToken() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	token := t.token
	t.token = ""
	if time.Since(t.tokenTime) > tokenLife {
		return ""
	}
	return token
}

// open shows the window from a click in the panel, with the token the panel
// gave for it: Wayland raises a window over others only with one.
func (t *tray) open(page string) { t.host.openToken(page, t.takeToken()) }

// sni answers the panel: org.kde.StatusNotifierItem.
type sni struct{ t *tray }

// Activate is a click on the icon: it opens the window.
func (s *sni) Activate(x, y int32) *dbus.Error {
	go s.t.open("")
	return nil
}

// ProvideXdgActivationToken comes before a click, from a panel that has a
// token for it (Plasma): intercept keeps it.
func (s *sni) ProvideXdgActivationToken(token string) *dbus.Error { return nil }

func (s *sni) SecondaryActivate(x, y int32) *dbus.Error { return nil }

// ContextMenu is asked only of an item that has no menu of its own.
func (s *sni) ContextMenu(x, y int32) *dbus.Error { return nil }

func (s *sni) Scroll(delta int32, orientation string) *dbus.Error { return nil }

// dbusmenu serves the menu: com.canonical.dbusmenu.
type dbusmenu struct{ t *tray }

type itemProps struct {
	ID    int32
	Props map[string]dbus.Variant
}

type menuEvent struct {
	ID        int32
	Event     string
	Data      dbus.Variant
	Timestamp uint32
}

func (m *dbusmenu) GetLayout(sender dbus.Sender, parent, depth int32, names []string) (uint32, node, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	n := m.t.find(parent)
	if n == nil {
		return 0, node{}, dbus.NewError("com.canonical.dbusmenu.Error", []any{"no item " + strconv.Itoa(int(parent))})
	}
	// A panel that starts again reads under a new name; the names of the
	// panels gone are forgotten all at once, and a panel still there reads
	// its menus once more.
	if m.t.served == nil || m.t.served[sender] == nil && len(m.t.served) >= maxPanels {
		m.t.served = map[dbus.Sender]map[int32]string{}
	}
	if m.t.served[sender] == nil {
		m.t.served[sender] = map[int32]string{}
	}
	served := m.t.served[sender]
	var mark func(n *node, depth int32)
	mark = func(n *node, depth int32) {
		if depth == 0 || n.kids == nil {
			return
		}
		served[n.ID] = n.menu
		for _, k := range n.kids {
			mark(k, depth-1)
		}
	}
	mark(n, depth)
	return m.t.revision, layout(n, depth), nil
}

func (m *dbusmenu) GetGroupProperties(ids []int32, names []string) ([]itemProps, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	out := []itemProps{}
	for _, id := range ids {
		if n := m.t.find(id); n != nil {
			out = append(out, itemProps{n.ID, n.Props})
		}
	}
	return out, nil
}

func (m *dbusmenu) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	if n := m.t.find(id); n != nil {
		if v, ok := n.Props[name]; ok {
			return v, nil
		}
	}
	return dbus.Variant{}, dbus.NewError("com.canonical.dbusmenu.Error", []any{"no property " + name})
}

func (m *dbusmenu) Event(id int32, event string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if event == "clicked" {
		m.t.mu.Lock()
		action := m.t.actions[id]
		m.t.mu.Unlock()
		if action != nil {
			go action()
		}
	}
	return nil
}

func (m *dbusmenu) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	for _, e := range events {
		m.Event(e.ID, e.Event, e.Data, e.Timestamp)
	}
	return []int32{}, nil
}

// AboutToShow is asked as a menu opens: true has the panel read it again.
// It is true only when the menu changed since this panel last read it.
// Plasma reads a submenu only when it first opens, or when told so here, and
// would show one gone stale; the AppIndicator extension of GNOME rebuilds a
// menu it reads again and closes it, so a submenu would never stay open.
func (m *dbusmenu) AboutToShow(sender dbus.Sender, id int32) (bool, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	return m.t.stale(sender, id), nil
}

func (m *dbusmenu) AboutToShowGroup(sender dbus.Sender, ids []int32) ([]int32, []int32, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	updates, missing := []int32{}, []int32{}
	for _, id := range ids {
		switch {
		case m.t.find(id) == nil:
			missing = append(missing, id)
		case m.t.stale(sender, id):
			updates = append(updates, id)
		}
	}
	return updates, missing, nil
}

// stale says the menu with an ID is not the one the panel last read; held
// under t.mu.
func (t *tray) stale(sender dbus.Sender, id int32) bool {
	n := t.find(id)
	if n == nil {
		return false
	}
	menu, ok := t.served[sender][id]
	return !ok || menu != n.menu
}

// lightPanel says whether the panel is light, so the icon is drawn dark: the
// desktop's color scheme says so, but for GNOME, whose top bar is dark in
// either.
func lightPanel(conn *dbus.Conn) bool {
	var v dbus.Variant
	if err := conn.Object(portalName, portalPath).Call("org.freedesktop.portal.Settings.Read", 0, "org.freedesktop.appearance", "color-scheme").Store(&v); err != nil {
		return false
	}
	return lightScheme(v)
}

func lightScheme(v any) bool {
	// Read wraps the value in one more variant than SettingChanged does.
	for {
		inner, ok := v.(dbus.Variant)
		if !ok {
			break
		}
		v = inner.Value()
	}
	scheme, _ := v.(uint32)
	const preferLight = 2
	return scheme == preferLight && !strings.Contains(strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP")), "GNOME")
}

// notify shows a desktop notification, where there is a server for them.
func notify(text string) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").CallWithContext(
		ctx, "org.freedesktop.Notifications.Notify", 0,
		"Flint", uint32(0), appID, "Flint", text, []string{}, map[string]dbus.Variant{}, int32(-1))
}
