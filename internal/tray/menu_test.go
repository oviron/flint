package tray

import (
	"testing"
	"time"

	"github.com/oviron/flint/internal/agent"
	"github.com/oviron/flint/internal/app"
	"github.com/oviron/flint/internal/bridge"
	"github.com/oviron/flint/internal/model"
)

func loaded(t *testing.T, view app.View, status bridge.Status) (*model.Model, chan bridge.Request) {
	t.Helper()
	asked := make(chan bridge.Request, 10)
	m := model.New("en")
	m.Call = func(r bridge.Request) bridge.Reply {
		switch r.Op {
		case "snapshot":
			return bridge.Reply{View: &view}
		case "status":
			return bridge.Reply{Status: &status}
		}
		asked <- r
		return bridge.Reply{}
	}
	m.Refresh()
	for deadline := time.Now().Add(3 * time.Second); !m.Snapshot().Loaded; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the model did not load")
		}
	}
	return m, asked
}

func find(items []Item, title string) *Item {
	for i := range items {
		if items[i].Title == title {
			return &items[i]
		}
		if found := find(items[i].Sub, title); found != nil {
			return found
		}
	}
	return nil
}

func TestItems(t *testing.T) {
	view := app.View{
		Servers: []app.Server{
			{ID: "b1", Name: "Berlin", Group: "default"},
			{ID: "a1", Name: "Amsterdam", Group: "home"},
			{ID: "a2", Name: "Athens", Group: "home"},
		},
		Selected: "a2",
		Policies: []app.Policy{{Name: "all", Builtin: true}, {Name: "mine"}},
		Policy:   "mine",
		Mode:     "proxy",
	}
	m, asked := loaded(t, view, bridge.Status{Installed: true})
	opened := ""
	items := Items(Host{Agent: &agent.Agent{Model: m}, Lang: "en", Open: func(p string) { opened = p }})

	if items[0].Title != "Off" || !items[0].Disabled {
		t.Fatalf("headline %+v", items[0])
	}
	if c := items[1]; c.Title != "Connect" || c.Disabled {
		t.Fatalf("toggle %+v", c)
	}
	servers := find(items, "Server").Sub
	var titles []string
	for _, s := range servers {
		titles = append(titles, s.Title)
	}
	// Groups come in order, each under its name, when there is more than one;
	// the servers added by hand under the name the window gives them.
	if got := []string{"Added by Hand", "Berlin", "home", "Amsterdam", "Athens"}; len(titles) != len(got) {
		t.Fatalf("servers %q", titles)
	} else {
		for i := range got {
			if titles[i] != got[i] {
				t.Fatalf("servers %q", titles)
			}
		}
	}
	if athens := find(servers, "Athens"); athens.Key != "server:a2" || !athens.Choice || !athens.Checked || find(servers, "Berlin").Checked {
		t.Fatal("the selected server is not the one checked")
	}
	if home := find(servers, "home"); home.Action != nil || !home.Disabled || !home.Bold {
		t.Fatalf("group header %+v", home)
	}
	if all := find(items, "Everything through the server"); all == nil || all.Checked || !find(items, "mine").Checked {
		t.Fatal("policies")
	}
	if p := find(items, "Port Only"); !p.Choice || !p.Checked {
		t.Fatal("mode")
	}
	if find(items, "Quit Flint") == nil || find(items, "Settings…") == nil {
		t.Fatal("no quit or settings")
	}

	find(servers, "Berlin").Action()
	select {
	case r := <-asked:
		if r.Op != "select" || r.Server != "b1" {
			t.Fatalf("asked %+v", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("choosing a server asked nothing")
	}
	find(items, "Settings…").Action()
	if opened != "settings" {
		t.Fatalf("opened %q", opened)
	}
}

// Running, the menu says through which server and offers to disconnect;
// with no server, there is nothing to connect to.
func TestItemsState(t *testing.T) {
	m, _ := loaded(t, app.View{Mode: "proxy"}, bridge.Status{Installed: true, Running: true, Captured: true, Server: "Athens", Mode: "proxy"})
	items := Items(Host{Agent: &agent.Agent{Model: m}, Lang: "ru"})
	if items[0].Title != "Подключено: Athens" || items[1].Title != "Отключить" || items[1].Disabled {
		t.Fatalf("running: %q, %q", items[0].Title, items[1].Title)
	}
	if State(m.Snapshot()) != "on" {
		t.Fatal(State(m.Snapshot()))
	}
	m, _ = loaded(t, app.View{Mode: "proxy"}, bridge.Status{Installed: true})
	items = Items(Host{Agent: &agent.Agent{Model: m}, Lang: "en"})
	if !items[1].Disabled || find(items, "No servers yet") == nil {
		t.Fatal("connect offered with no server")
	}
	if routing := find(items, "Routing"); routing == nil || routing.Sub == nil {
		t.Fatal("Routing must remain a submenu even before policies load")
	}
	if State(m.Snapshot()) != "off" {
		t.Fatal(State(m.Snapshot()))
	}
	// Blocked TUN shows Unblock and Connect Again.
	m, _ = loaded(t, app.View{Mode: "tun", Servers: []app.Server{{ID: "s1", Name: "One", Group: "default"}}, Selected: "s1"},
		bridge.Status{Installed: true, Blocked: true, Mode: "tun"})
	items = Items(Host{Agent: &agent.Agent{Model: m}, Lang: "en"})
	if items[0].Title != "Internet is blocked" || items[1].Title != "Connect Again" || find(items, "Unblock") == nil {
		t.Fatalf("blocked tun: %q / %q", items[0].Title, items[1].Title)
	}
	if State(m.Snapshot()) != "blocked" {
		t.Fatal(State(m.Snapshot()))
	}
	// Missing helper in TUN mode shows warning and disables Connect.
	m, _ = loaded(t, app.View{Mode: "tun", Servers: []app.Server{{ID: "s1", Name: "One", Group: "default"}}, Selected: "s1"},
		bridge.Status{Installed: false})
	items = Items(Host{Agent: &agent.Agent{Model: m}, Lang: "en"})
	if items[0].Title != "Helper is not installed" || !items[1].Disabled || State(m.Snapshot()) != "warning" {
		t.Fatalf("missing helper: %q disabled=%v state=%s", items[0].Title, items[1].Disabled, State(m.Snapshot()))
	}
}
