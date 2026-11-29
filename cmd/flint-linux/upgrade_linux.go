package main

import (
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/oviron/flint/internal/helper"
	"github.com/oviron/flint/internal/say"
)

// A package upgrade replaces the programs under a running Flint and restarts
// the helper; the Flint in the panel would go on as the old version, which
// the new helper no longer takes orders from. So the package's scripts send
// every Flint they installed SIGUSR1 once they are done, and the Flint looks
// at its own program: replaced, it starts again as the new one, in the same
// process, and puts back what was on; removed, it quits. A Flint that was not
// replaced, as one started after the upgrade, has nothing to do.

// resumeEnv tells the new version what was on: "on" or "off".
const resumeEnv = "FLINT_RESUME"

// packageChanged is what the signal of a package manager leads to. The
// program is told from the one now at its path by the file it was at start:
// on Linux /proc/self/exe would tell as well, but not under an emulator,
// which reports the path.
func (h *host) packageChanged() {
	if h.self == nil {
		return
	}
	now, err := os.Stat(h.exe)
	switch {
	case err != nil:
		// Removed: there is nothing to start again. Quitting turns every
		// mode off, as it always does.
		h.quit()
	case !os.SameFile(h.self, now):
		h.restart(h.exe)
	}
}

// restart replaces this process with the program at path, the new version,
// and has it put back what was on: the window and the connection.
func (h *host) restart(path string) {
	h.quitting.Do(func() {
		h.agent.Close()
		h.mu.Lock()
		h.closing = true
		h.listener.Close()
		window, gone := h.window, h.windowGone
		t := h.tray
		h.mu.Unlock()
		args := []string{path}
		if window == nil {
			args = append(args, "--background")
		} else {
			window.Signal(syscall.SIGTERM)
			// The new window must not find this one: it would hand its page
			// to it and leave.
			select {
			case <-gone:
			case <-time.After(5 * time.Second):
				window.Kill()
				<-gone
			}
		}
		// A change of the connection already under way ends first, and
		// what it left is what counts.
		for deadline := time.Now().Add(10 * time.Second); h.model.Snapshot().Busy && time.Now().Before(deadline); {
			time.Sleep(50 * time.Millisecond)
		}
		h.keepOn()
		env := os.Environ()
		if h.on.Load() {
			env = append(env, resumeEnv+"=on")
		} else {
			env = append(env, resumeEnv+"=off")
		}
		t.remove()
		// The tunnel stays with the helper, which the package has restarted
		// already. The core of the proxy modes ends with this version; a
		// system proxy the person protected stays pointed at its port until
		// the new version is up.
		helper.LeaveLocal()
		// What this process holds open closes on exec, the bus with it,
		// all but the lock: the new version takes it over, so that a start
		// in between does not become the Flint in its place.
		if fd, err := keepLock(); err == nil {
			env = append(env, lockEnv+"="+fd)
		}
		err := syscall.Exec(path, args, env)
		alert(say.In(h.lang, say.Errorf("the new version of Flint did not start: %w", err)))
		h.model.Quit()
		os.Exit(1)
	})
}

// keepOn remembers whether the connection is on, for a restart. A status
// taken while the tunnel's helper is away or from another version says
// nothing about it: during an upgrade the helper is restarted before this
// Flint is told.
func (h *host) keepOn() {
	s := h.model.Snapshot()
	if s.Loaded && s.HelperReady && !s.Busy {
		h.on.Store(s.Status.Running || s.Status.Blocked)
	}
}

// reconnect turns the connection on again, as it was before the upgrade that
// started this Flint, once its mode can run: the tunnel needs the helper of
// this version. Blocked counts as off: the guard held the host closed for the
// connection to come back. A helper that is still starting may refuse; it is
// tried three times, a few seconds apart. A minute on, it gives up, and the
// person decides.
func (h *host) reconnect() {
	var mu sync.Mutex
	var stop func()
	until := time.Now().Add(time.Minute)
	var next time.Time
	tries := 0
	check := func() {
		s := h.model.Snapshot()
		mu.Lock()
		defer mu.Unlock()
		if stop == nil {
			return
		}
		now := time.Now()
		// What runs counts once the helper of this version says so: the old
		// one may still hold the tunnel it is about to lose.
		ready := s.Loaded && !s.Busy && s.HelperReady
		switch {
		case now.After(until) || tries == 3 || ready && s.Status.Running:
			stop()
			stop = nil
		case ready && !now.Before(next):
			tries++
			next = now.Add(4 * time.Second)
			go h.model.Toggle()
		}
	}
	mu.Lock()
	stop = h.model.OnChange(check)
	mu.Unlock()
}
