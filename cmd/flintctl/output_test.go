package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/flint-proxy/flint/internal/app"
	"github.com/flint-proxy/flint/internal/bridge"
)

func TestJSONStandsAnywhere(t *testing.T) {
	for _, args := range [][]string{{"-json", "select", "x"}, {"select", "--json", "x"}, {"select", "x", "-json"}} {
		if rest, on := takeJSON(args); !on || !slices.Equal(rest, []string{"select", "x"}) {
			t.Errorf("%v: %v %v", args, rest, on)
		}
	}
	if _, on := takeJSON([]string{"select", "--", "-json"}); on {
		t.Error("a name after -- was taken for the flag")
	}
}

func TestJSONOutcome(t *testing.T) {
	line := func(result any, err error) string {
		var out strings.Builder
		writeJSON(&out, result, err)
		return out.String()
	}
	if got := line(nil, nil); got != "{\"ok\":true}\n" {
		t.Errorf("%q", got)
	}
	if got := line([]Delay{{ID: "a", Name: "<b>", MS: 5}}, errors.New("no\nway")); got != `{"ok":false,"result":[{"id":"a","name":"<b>","ms":5}],"error":"no\nway"}`+"\n" {
		t.Errorf("%q", got)
	}
}

// What programs read is read by agents too, and kept in their logs.
func TestTheSetupHoldsNoSecrets(t *testing.T) {
	b, err := json.Marshal(toSetup(app.View{Auth: "user:SECRET", Subscriptions: []app.Subscription{
		{Name: "work", Host: "b.example", Page: "https://b.example/SECRET", Support: "https://b.example/SECRET"},
		{Name: "help", Host: "c.example", Support: "https://t.example/help"},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); strings.Contains(s, "SECRET") || !strings.Contains(s, `"password":true`) || !strings.Contains(s, "t.example/help") {
		t.Errorf("%s", s)
	}
}

func TestTheResolverIsShownWithoutAToken(t *testing.T) {
	for address, want := range map[string]string{
		"1.1.1.1":                              "1.1.1.1",
		"tls://dns.example":                    "tls://dns.example",
		"https://dns.example/dns-query":        "https://dns.example/dns-query",
		"https://dns.example/SECRET":           "https://dns.example/…",
		"https://dns.example/dns-query?SECRET": "https://dns.example/…",
	} {
		if got := shownDNS(address); got != want {
			t.Errorf("%s: %s", address, got)
		}
	}
}

func TestStates(t *testing.T) {
	for want, s := range map[string]bridge.Status{
		"off":     {},
		"on":      {Running: true, Captured: true, Port: 7890, Mode: "proxy"},
		"broken":  {Running: true},
		"blocked": {Blocked: true, Mode: "tun"},
	} {
		if got := toStatus(s); got.State != want || got.Helper != "missing" {
			t.Errorf("%s: %+v", want, got)
		}
	}
	if got := toStatus(bridge.Status{Running: true, Captured: true, Port: 7890}).Proxy; got != "127.0.0.1:7890" {
		t.Error(got)
	}
}

// Sharing is told in every way it can stand, and only while a tunnel runs.
func TestSharingIsTold(t *testing.T) {
	s := bridge.Status{Installed: true, Running: true, Captured: true, Mode: "tun", Server: "a", Share: true}
	for want, set := range map[string]func(*bridge.Status){
		"sharing waits":                    func(*bridge.Status) {},
		"shared with br0 (192.168.2.0/24)": func(s *bridge.Status) { s.ShareTargets = []string{"br0 (192.168.2.0/24)"} },
		"not shared (pf is busy)":          func(s *bridge.Status) { s.ShareProblem = "pf is busy" },
	} {
		s := s
		set(&s)
		if got := toStatus(s); !got.Share || !strings.Contains(got.sentence(), want) {
			t.Errorf("%s: %+v, %s", want, got, got.sentence())
		}
	}
	if got := toStatus(bridge.Status{Installed: true}); got.Share || strings.Contains(got.sentence(), "shar") {
		t.Errorf("%+v", got)
	}
}

func TestServersAreFound(t *testing.T) {
	s := Setup{Servers: []app.Server{{ID: "1", Name: "a"}, {ID: "2", Name: "b"}, {ID: "3", Name: "b"}}}
	if got, err := s.server("a"); err != nil || got.ID != "1" {
		t.Error(got, err)
	}
	if got, err := s.server("3"); err != nil || got.ID != "3" {
		t.Error(got, err)
	}
	for _, ref := range []string{"b", "c", ""} {
		if got, err := s.server(ref); err == nil {
			t.Errorf("%q gave %v", ref, got)
		}
	}
}
