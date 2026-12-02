package helper

import (
	"reflect"
	"testing"
)

func TestOnlyTheRulesOfTheCoreAreCleared(t *testing.T) {
	listing := `[{"priority":0,"src":"all","table":"local"},
{"priority":5210,"src":"all","table":"52"},
{"priority":9000,"src":"all","table":"2022"},
{"priority":9251,"src":"all","dst":"198.18.0.0","dstlen":30,"table":"49251"},
{"priority":9252,"not":null,"src":"all","dport":53,"table":"main","suppress_prefixlen":0},
{"priority":9252,"src":"all","iif":"flint","goto":9261},
{"priority":9253,"not":null,"src":"all","iif":"lo","table":"49251"},
{"priority":9255,"src":"10.8.0.0","srclen":16,"table":"100"},
{"priority":9256,"src":"all","table":"49251"},
{"priority":9256,"src":"all","fwmark":"0xca6c","table":"51820"},
{"priority":9261,"src":"all","nop":null},
{"priority":9262,"src":"all","table":"main"},
{"priority":32766,"src":"all","table":"main"}]`
	if got := ourRules(listing, true); !reflect.DeepEqual(got, []int{9251, 9252, 9252, 9253, 9261}) {
		t.Fatalf("got %v", got)
	}
	if got := ourRules("not json", true); got != nil {
		t.Fatalf("got %v", got)
	}
}

func TestOnlyTheRulesOfTheSharedDevicesAreClearedBesideTheCore(t *testing.T) {
	// A rule for a shared device is cleared with the core's.
	share := `[{"priority":9250,"src":"all","iif":"wlp2s0","table":"49251"},
{"priority":9251,"src":"all","dst":"198.18.0.0","dstlen":30,"table":"49251"}]`
	if got := ourRules(share, true); !reflect.DeepEqual(got, []int{9250, 9251}) {
		t.Fatalf("got %v", got)
	}
	// Another table at that priority is someone else's.
	other := `[{"priority":9250,"src":"all","iif":"wlp2s0","table":"100"}]`
	if got := ourRules(other, true); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	// So is a rule that comes in on no interface.
	whole := `[{"priority":9250,"src":"all","table":"49251"}]`
	if got := ourRules(whole, true); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	// A rule of someone else at the priority keeps ours there too: a rule is
	// removed by its priority alone.
	mixed := `[{"priority":9250,"src":"all","iif":"wlp2s0","table":"49251"},
{"priority":9250,"src":"10.8.0.0","srclen":16,"table":"100"}]`
	if got := ourRules(mixed, true); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	// Nothing below it is touched.
	below := `[{"priority":9249,"src":"all","iif":"wlp2s0","table":"49251"}]`
	if got := ourRules(below, true); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

// The rule for a shared device is IPv4 alone: at that priority in IPv6
// nothing is Flint's.
func TestNoShareRuleIsClearedInIPv6(t *testing.T) {
	share := `[{"priority":9250,"src":"all","iif":"wlp2s0","table":"49251"},
{"priority":9251,"src":"all","table":"49251"}]`
	if got := ourRules(share, false); !reflect.DeepEqual(got, []int{9251}) {
		t.Fatalf("got %v", got)
	}
}

// A rule at the priority of sharing with any selector besides the interface
// is someone else's, and so the priority is left alone.
func TestAShareRuleWithMoreSelectorsIsForeign(t *testing.T) {
	for _, extra := range []string{
		`"fwmark":"0x1"`, `"fwmark":"0x1","fwmask":"0xff"`, `"sport":"1000"`, `"dport":53`,
		`"ipproto":"tcp"`, `"oif":"eth0"`, `"dst":"10.0.0.0","dstlen":8`, `"not":null`,
		`"uidrange":"0-1000"`, `"tos":"0x10"`,
	} {
		listing := `[{"priority":9250,"src":"all","iif":"wlp2s0","table":"49251",` + extra + `}]`
		if got := ourRules(listing, true); len(got) != 0 {
			t.Errorf("%s: got %v", extra, got)
		}
		if got := shareRuleIfaces(listing); len(got) != 0 {
			t.Errorf("%s: taken for a share rule", extra)
		}
	}
	src := `[{"priority":9250,"src":"10.42.0.0","srclen":24,"iif":"wlp2s0","table":"49251"}]`
	if got := ourRules(src, true); len(got) != 0 {
		t.Errorf("got %v", got)
	}
	// Without -N a table named in rt_tables reads as a name: not taken.
	named := `[{"priority":9250,"src":"all","iif":"wlp2s0","table":"flint"}]`
	if got := ourRules(named, true); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

// With -N the main table reads as 254.
func TestTheRulesOfTheCoreReadByNumber(t *testing.T) {
	listing := `[{"priority":0,"src":"all","table":"255"},
{"priority":9252,"not":null,"src":"all","dport":53,"table":"254","suppress_prefixlen":0},
{"priority":9253,"src":"all","table":"49251"},
{"priority":32766,"src":"all","table":"254"}]`
	if got := ourRules(listing, true); !reflect.DeepEqual(got, []int{9252, 9253}) {
		t.Fatalf("got %v", got)
	}
}
