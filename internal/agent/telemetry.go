package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/oviron/flint/internal/bridge"
	"github.com/oviron/flint/internal/build"
	"github.com/oviron/flint/internal/helper"
	"github.com/oviron/flint/internal/say"
	"github.com/oviron/flint/internal/store"
	"github.com/oviron/flint/internal/telemetry"
	"github.com/oviron/flint/internal/telemetry/crash"
)

// StartTelemetry sets up crash reports and statistics for a host: the app in
// the menu bar, the notification area or the tray. It reads the crashes left
// since the last start, those of the core and the helper among them, points
// this process's own fatal errors at a file for the next start, and counts
// what the model reports. Call it once the model is made and before it
// starts. Only Flint's own builds do any of it.
func (a *Agent) StartTelemetry(lang string) {
	dir, err := store.Dir()
	if err != nil {
		return
	}
	r := &telemetry.Reporter{
		Dir:     filepath.Join(dir, "telemetry"),
		Lang:    lang,
		Version: build.Version,
		Channel: build.Channel,
		Changed: a.Changed,
		Sources: []telemetry.Source{
			{Process: "core", Path: helper.CoreCrashLog(helper.StateDir())},
			{Process: "helper", Path: helper.HelperCrashLog()},
		},
	}
	if st, err := store.Open(); err == nil {
		// The same folder RunLocal is given, so the file is the one the
		// core is told to write.
		r.Sources = append(r.Sources, telemetry.Source{Process: "core", Path: helper.LocalCoreCrashLog(st.CoreDir())})
	}
	a.Telemetry = r
	// What the file holds from before is read first; then this run's
	// fatal errors go after it.
	r.Start()
	if !telemetry.Enabled(build.Channel) {
		return
	}
	crash.Output(filepath.Join(r.Dir, telemetry.HostCrashFile))
	a.Model.Track = r.Track
	helper.OnLocalCoreDied(func(state *os.ProcessState, output []byte) {
		r.Exited("core", state, output)
	})
	// A dev build crashes on purpose when asked, to check that the crash
	// reaches the collector at the next start.
	if build.Dev() && os.Getenv("FLINT_CRASH_TEST") == "app" {
		go func() {
			time.Sleep(5 * time.Second)
			panic("crash test: FLINT_CRASH_TEST=app")
		}()
	}
}

// TelemetryState is where crash reports and statistics stand, for App; nil
// before StartTelemetry.
func (a *Agent) TelemetryState() *telemetry.State {
	if a.Telemetry == nil {
		return nil
	}
	s := a.Telemetry.State()
	return &s
}

// installHelper installs the helper and counts how it went.
func (a *Agent) installHelper() error {
	err := a.InstallHelper()
	result := "ok"
	switch {
	case errors.Is(err, ErrCancelled):
		result = "cancelled"
	case err != nil:
		result = "error"
	}
	a.Telemetry.Track("helper_install", map[string]any{"result": result})
	return err
}

// telemetry does what a window asks of crash reports and statistics.
func (a *Agent) telemetry(m Message, reply func(error)) {
	r := a.Telemetry
	lang := a.Model.Lang
	inLang := func(err error) error {
		if err == nil {
			return nil
		}
		return errors.New(say.In(lang, err))
	}
	switch m.Action {
	case "consent":
		reply(inLang(r.SetConsent(m.Crashes, m.Stats)))
	case "discardCrashes":
		reply(inLang(r.DiscardPending()))
	case "clearTelemetry":
		reply(inLang(r.Clear()))
	case "sendCrashes":
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			reply(inLang(r.SendPending(ctx)))
		}()
	case "report":
		send := func(log string) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			reply(inLang(r.Report(ctx, m.Text, log)))
		}
		if !m.On {
			go send("")
			return
		}
		// The log the window's Log page shows; cleaned before it goes.
		a.Model.Aside(bridge.Request{Op: "log"}, func(log bridge.Reply) { go send(log.Log) })
	}
}
