package wfp

import "testing"

func TestTheSharedDevicesGoIntoTheTunnelOnly(t *testing.T) {
	const tun, a, b = 7, 11, 12
	type want struct {
		layer   string
		weight  uint8
		permit  bool
		arrival uint64
		nexthop uint64
	}
	describe := func(fs []forwardFilter) []want {
		var out []want
		for _, f := range fs {
			layer := "?"
			switch f.layer {
			case cFWPM_LAYER_IPFORWARD_V4:
				layer = "v4"
			case cFWPM_LAYER_IPFORWARD_V6:
				layer = "v6"
			}
			out = append(out, want{layer, f.weight, f.action == cFWP_ACTION_PERMIT, f.arrival, f.nexthop})
		}
		return out
	}
	for _, c := range []struct {
		name  string
		rules Rules
		want  []want
	}{
		{"not shared", Rules{TunLUID: tun}, nil},
		{"one, sharing not up yet", Rules{TunLUID: tun, ShareLUIDs: []uint64{a}}, []want{
			{"v4", 0, false, a, 0},
			{"v6", 0, false, a, 0},
		}},
		{"one, with the tunnel", Rules{TunLUID: tun, ShareLUIDs: []uint64{a}, ShareAllow: true}, []want{
			{"v4", 15, true, a, tun},
			{"v4", 15, true, tun, a},
			{"v4", 0, false, a, 0},
			{"v6", 0, false, a, 0},
		}},
		{"two, with the tunnel gone", Rules{ShareLUIDs: []uint64{a, b}, ShareAllow: true}, []want{
			{"v4", 0, false, a, 0},
			{"v6", 0, false, a, 0},
			{"v4", 0, false, b, 0},
			{"v6", 0, false, b, 0},
		}},
	} {
		got := describe(shareFilters(c.rules))
		if len(got) != len(c.want) {
			t.Errorf("%s: %d filters, want %d: %+v", c.name, len(got), len(c.want), got)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: filter %d = %+v, want %+v", c.name, i, got[i], c.want[i])
			}
		}
	}
}

func TestNamesAreClosedWhileShared(t *testing.T) {
	for _, c := range []struct {
		rules Rules
		want  bool
	}{
		{Rules{TunLUID: 7}, false},
		{Rules{TunLUID: 7, ShareLUIDs: []uint64{11}}, true},
		// With no tunnel there is no other resolver to ask.
		{Rules{ShareLUIDs: []uint64{11}}, false},
		{Rules{Full: true}, true},
	} {
		if got := c.rules.closesDNS(); got != c.want {
			t.Errorf("%+v: %v", c.rules, got)
		}
	}
}
