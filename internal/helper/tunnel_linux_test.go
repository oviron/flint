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
	if got := ourRules(listing); !reflect.DeepEqual(got, []int{9251, 9252, 9252, 9253, 9261}) {
		t.Fatalf("got %v", got)
	}
	if got := ourRules("not json"); got != nil {
		t.Fatalf("got %v", got)
	}
}
