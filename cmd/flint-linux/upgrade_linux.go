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
		if h.on.Load() {
			args = append(args, "--reconnect")
		}
		t.remove()
		// The tunnel stays with the helper, which the package has restarted
		// already. The core of the proxy modes ends with this version; a
		// system proxy the person protected stays pointed at its port until
		// the new version is up.
		helper.LeaveLocal()
		// What this process holds open, the lock and the bus, closes on exec.
		err := syscall.Exec(path, args, os.Environ())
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
// connection to come back. A minute on, it gives up, and the person decides.
func (h *host) reconnect() {
	var mu sync.Mutex
	var stop func()
	until := time.Now().Add(time.Minute)
	check := func() {
		s := h.model.Snapshot()
		mu.Lock()
		if stop == nil {
			mu.Unlock()
			return
		}
		late := time.Now().After(until)
		if !late && (!s.Loaded || s.Busy || !s.HelperReady) {
			mu.Unlock()
			return
		}
		stop()
		stop = nil
		mu.Unlock()
		if !late && !s.Status.Running {
			h.model.Toggle()
		}
	}
	mu.Lock()
	stop = h.model.OnChange(check)
	mu.Unlock()
}
