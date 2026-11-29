package main

import (
	"strconv"
	"testing"

	"github.com/godbus/dbus/v5"
)

// A panel is asked to read a menu again only when it changed since that
// panel read it: GNOME's AppIndicator closes a submenu it reads again.
func TestAboutToShowOnlyForAMenuThatChanged(t *testing.T) {
	item := func(id int32, label string) *node {
		return &node{ID: id, Props: map[string]dbus.Variant{"label": dbus.MakeVariant(label)}}
	}
	server := item(1, "Server")
	server.kids = []*node{item(2, "Amsterdam"), item(3, "Berlin")}
	server.menu = "2:Amsterdam;3:Berlin;"
	root := &node{ID: 0, kids: []*node{server, item(4, "Quit")}, menu: "1:Server;4:Quit;"}
	tr := &tray{root: root}
	m := &dbusmenu{tr}
	shows := func(panel dbus.Sender, id int32) bool {
		t.Helper()
		update, err := m.AboutToShow(panel, id)
		if err != nil {
			t.Fatal(err)
		}
		return update
	}

	if !shows("gnome", 1) {
		t.Fatal("a menu never read is not read")
	}
	// The whole tree, as the AppIndicator extension reads it.
	if _, _, err := m.GetLayout("gnome", 0, -1, nil); err != nil {
		t.Fatal(err)
	}
	if shows("gnome", 0) || shows("gnome", 1) {
		t.Fatal("a menu read as it is is read again")
	}
	// The top only, as Plasma reads it: its submenus are not read yet.
	m.GetLayout("plasma", 0, 1, nil)
	if shows("plasma", 0) || !shows("plasma", 1) {
		t.Fatal("plasma")
	}
	m.GetLayout("plasma", 1, 1, nil)
	if shows("plasma", 1) {
		t.Fatal("a submenu read is read again")
	}

	// The submenu changes: every panel reads it again, and only it.
	tr.mu.Lock()
	server.kids[1].Props["enabled"] = dbus.MakeVariant(false)
	server.menu = "2:Amsterdam;3:Berlin:off;"
	tr.mu.Unlock()
	if !shows("gnome", 1) || !shows("plasma", 1) || shows("gnome", 0) {
		t.Fatal("a changed submenu is not read again")
	}
	updates, missing, _ := m.AboutToShowGroup("gnome", []int32{0, 1, 99})
	if len(updates) != 1 || updates[0] != 1 || len(missing) != 1 || missing[0] != 99 {
		t.Fatalf("group: %v %v", updates, missing)
	}

	// Panels that restart, each under a new name, are not remembered forever.
	for i := 0; i < 3*maxPanels; i++ {
		m.GetLayout(dbus.Sender("panel"+strconv.Itoa(i)), 0, -1, nil)
	}
	if len(tr.served) > maxPanels {
		t.Fatalf("%d panels remembered", len(tr.served))
	}
}
