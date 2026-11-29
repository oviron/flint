package main

import (
	"sync"
	"time"

	"github.com/oviron/flint/internal/bridge"
	"github.com/oviron/flint/internal/model"
	"github.com/oviron/flint/internal/say"
)

// tries is how the host turns the connection on by itself: once its mode can
// run, up to count times, at least pause apart, and not after within.
type tries struct {
	count  int
	pause  time.Duration
	within time.Duration
}

// atLogin is how hard the setting to connect at start is kept. Started at
// sign-in, Flint may come before the helper answers, and a try may fail on
// what is not up yet, the helper among it: one that is starting can look
// there and refuse. So it tries every 15 seconds for two minutes.
var atLogin = tries{count: 8, pause: 15 * time.Second, within: 2 * time.Minute}

// connectAtStart keeps the setting to connect when Flint starts: the model
// tries once, when it first hears from the engine, and on Linux that is often
// before the helper answers. It stops once the connection runs, when the
// setting is turned off, when no server is chosen, when the connection is
// blocked (what the guard holds was left from before, for the person to
// decide), or when the person changes the connection, the mode or the
// server. Gone past the limit without a single try, it says why.
func (h *host) connectAtStart() {
	h.keepConnecting(atLogin, func(s model.Snapshot) bool {
		return s.View.AutoConnect && chosen(s) && !s.Status.Blocked
	}, func() {
		h.model.Report(say.In(h.lang, say.New("Flint did not connect at start: the helper did not answer")))
	})
}

func chosen(s model.Snapshot) bool {
	for _, server := range s.View.Servers {
		if server.ID == s.View.Selected {
			return true
		}
	}
	return false
}

// keepConnecting turns the connection on by itself as t says. The mode can
// run once the first answers came and the helper, if the mode needs one,
// takes this app's requests; a try that is on its way is waited for. It stops
// once the connection runs, once keep, when given, says no more, or when the
// person changes the connection (work in progress it did not start is
// theirs), its mode or its server. gaveUp, when given, is called when the limit passes before a
// single try. What a failed try said is taken back once a later one works.
func (h *host) keepConnecting(t tries, keep func(model.Snapshot) bool, gaveUp func()) {
	var mu sync.Mutex
	var stop func()
	until := time.Now().Add(t.within)
	var next time.Time
	done := 0
	// asked: a try was sent and has not ended; started: it was seen on its way.
	asked, started := false, false
	// failed is the problem a failed try left.
	failed := ""
	// choice is the mode and the server the tries are for.
	choice := ""
	var check func()
	try := func() {
		// What keep looks at is read again in the line of changes, after
		// whatever the person sent before: a setting turned off just now
		// is seen. Toggle turns off what runs, so it is sent only while
		// nothing runs and the tries go on.
		h.model.Do(bridge.Request{Op: "snapshot"}, true, func(bridge.Reply) {
			s := h.model.Snapshot()
			mu.Lock()
			on := stop != nil && time.Now().Before(until) && !s.Status.Running && !s.Busy && (keep == nil || keep(s))
			if !on {
				asked = false
			}
			mu.Unlock()
			if on {
				h.model.TurnOn()
				return
			}
			check()
		})
	}
	check = func() {
		mu.Lock()
		defer mu.Unlock()
		if stop == nil {
			return
		}
		s := h.model.Snapshot()
		end := func() {
			stop()
			stop = nil
		}
		now := time.Now()
		if s.Busy {
			if !asked {
				end()
				return
			}
			started = true
			return
		}
		if s.Loaded {
			picked := s.View.Mode + "|" + s.View.Selected
			if choice == "" {
				choice = picked
			} else if picked != choice {
				end()
				return
			}
		}
		if asked && started {
			asked, started = false, false
			if !s.Status.Running {
				failed = s.Problem
			}
		}
		ready := s.Loaded && s.HelperReady
		switch {
		case ready && s.Status.Running:
			end()
			if failed != "" && s.Problem == failed {
				go h.model.DismissProblem()
			}
		case s.Loaded && keep != nil && !keep(s), done == t.count && !asked:
			end()
		case now.After(until):
			end()
			// Nothing read, nothing was waited for: what went wrong is shown.
			if done == 0 && gaveUp != nil && s.Loaded {
				go gaveUp()
			}
		case ready && !asked && !now.Before(next):
			done++
			next = now.Add(t.pause)
			asked = true
			go try()
		}
	}
	mu.Lock()
	stop = h.model.OnChange(check)
	mu.Unlock()
}
