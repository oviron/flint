package helper

import (
	"errors"
	"slices"
	"testing"

	"github.com/flint-proxy/flint/internal/wfp"
)

// guardLog records what the guard did, in order.
type guardLog struct {
	steps   []string
	applied []wfp.Rules
	problem error
	// failOn makes the share part fail.
	failOn    error
	failApply map[int]error // by the number of the Apply call, from 1
}

type fakeRules struct{ log *guardLog }

func (f fakeRules) Apply(r wfp.Rules) error {
	f.log.applied = append(f.log.applied, r)
	n := len(f.log.applied)
	if r.ShareAllow {
		f.log.steps = append(f.log.steps, "apply+allow")
	} else {
		f.log.steps = append(f.log.steps, "apply")
	}
	return f.log.failApply[n]
}
func (f fakeRules) Release()      { f.log.steps = append(f.log.steps, "release") }
func (f fakeRules) Holding() bool { return false }

type fakeSharer struct{ log *guardLog }

func (f fakeSharer) on(uint64, []ShareTarget) {
	f.log.steps = append(f.log.steps, "on")
	f.log.problem = f.log.failOn
}
func (f fakeSharer) off() error {
	f.log.steps = append(f.log.steps, "off")
	f.log.problem = nil
	return nil
}
func (f fakeSharer) fail(err error)    { f.log.problem = err }
func (f fakeSharer) problemNow() error { return f.log.problem }

func testGuard(l *guardLog) *wfpGuard {
	return &wfpGuard{
		core:  `C:\flint-core.exe`,
		rules: fakeRules{l},
		share: fakeSharer{l},
		luidOf: func(name string) (uint64, error) {
			if name == "Meta" {
				return 7, nil
			}
			return 0, errors.New("no such interface")
		},
	}
}

var hotspot = ShareTarget{Interface: "Local Area Connection* 10", LUID: 11}

func TestTheSharedDevicesAreLetInOnlyOnceSharingIsUp(t *testing.T) {
	for _, c := range []struct {
		name      string
		opts      GuardOptions
		failOn    error
		failApply map[int]error
		wantErr   bool
		steps     []string
		problem   bool
	}{
		{"not shared", GuardOptions{TUN: "Meta", Full: true}, nil, nil, false,
			[]string{"off", "apply"}, false},
		{"shared, no hotspot yet", GuardOptions{TUN: "Meta", Share: true}, nil, nil, false,
			[]string{"off", "apply"}, false},
		{"shared", GuardOptions{TUN: "Meta", Share: true, Targets: []ShareTarget{hotspot}}, nil, nil, false,
			[]string{"apply", "on", "apply+allow"}, false},
		{"forwarding or ICS failed", GuardOptions{TUN: "Meta", Share: true, Targets: []ShareTarget{hotspot}}, errors.New("refused"), nil, false,
			[]string{"apply", "on"}, true},
		{"the device is gone", GuardOptions{Full: true, Share: true, Targets: []ShareTarget{hotspot}}, nil, nil, false,
			[]string{"off", "apply"}, false},
		{"the host rules failed", GuardOptions{TUN: "Meta", Share: true, Targets: []ShareTarget{hotspot}}, nil, map[int]error{1: errors.New("busy")}, true,
			[]string{"apply", "off"}, false},
		{"opening the share failed", GuardOptions{TUN: "Meta", Share: true, Targets: []ShareTarget{hotspot}}, nil, map[int]error{2: errors.New("busy")}, false,
			[]string{"apply", "on", "apply+allow"}, true},
		{"no such device", GuardOptions{TUN: "Other", Share: true, Targets: []ShareTarget{hotspot}}, nil, nil, true,
			[]string{"off"}, false},
	} {
		l := &guardLog{failOn: c.failOn, failApply: c.failApply}
		g := testGuard(l)
		err := g.Engage(c.opts)
		if (err != nil) != c.wantErr {
			t.Errorf("%s: Engage = %v", c.name, err)
		}
		if !slices.Equal(l.steps, c.steps) {
			t.Errorf("%s: steps %v, want %v", c.name, l.steps, c.steps)
		}
		if (g.ShareProblem() != nil) != c.problem {
			t.Errorf("%s: ShareProblem = %v", c.name, g.ShareProblem())
		}
		for i, r := range l.applied {
			if c.opts.Share && len(c.opts.Targets) > 0 && !slices.Equal(r.ShareLUIDs, []uint64{11}) {
				t.Errorf("%s: Apply %d blocks %v, want the hotspot", c.name, i+1, r.ShareLUIDs)
			}
			if r.ShareAllow && (i == 0 || c.failOn != nil) {
				t.Errorf("%s: Apply %d lets the shared devices in before sharing is up", c.name, i+1)
			}
		}
	}
}

func TestReleaseUndoesSharingBeforeTheFilters(t *testing.T) {
	l := &guardLog{}
	if err := testGuard(l).Release(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(l.steps, []string{"off", "release"}) {
		t.Errorf("steps %v, want off before release", l.steps)
	}
}
