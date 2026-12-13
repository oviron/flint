// The bridge is the engine as a C library, for the native windows to link.
// The window runs on the shared model: FlintStart sets it going and hands
// every event to a function of the window's, FlintSend takes the window's
// messages, as internal/agent describes them. It links no core code: the
// core is a process of its own, which the app starts for the local port and
// the system proxy, and the helper for the tunnel.
package main

/*
#include <stdlib.h>

typedef void (*FlintEmit)(const char *event);

static void flint_emit(FlintEmit emit, const char *event) { emit(event); }
*/
import "C"

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"github.com/oviron/flint/internal/agent"
	"github.com/oviron/flint/internal/app"
	"github.com/oviron/flint/internal/build"
	"github.com/oviron/flint/internal/helper"
	"github.com/oviron/flint/internal/model"
	"github.com/oviron/flint/internal/say"
	"github.com/oviron/flint/internal/store"
)

var (
	once  sync.Once
	local func([]byte)
	mdl   *model.Model
)

// FlintStart starts the model with the language the window shows. emit is
// called from one thread at a time, not the main one, with an event as
// JSON that lives until it returns. Only the first call counts.
//
//export FlintStart
func FlintStart(lang *C.char, emit C.FlintEmit) {
	language := C.GoString(lang)
	once.Do(func() {
		say.SetLanguage(language)
		startLocal()
		m := model.New(language)
		mdl = m
		a := &agent.Agent{
			Model:        m,
			RemoveHelper: removeHelper,
		}
		a.InstallHelper = func() error { return installHelper(a.CoreArgs()) }
		a.App = func() agent.App {
			info := agent.App{Lang: language, Version: build.Version, Telemetry: a.TelemetryState()}
			if a.Updater != nil {
				s := a.Updater.State()
				info.Update = &s
			}
			return info
		}
		a.StartTelemetry(language)
		if self, err := os.Executable(); err == nil {
			a.StartCores(filepath.Dir(self))
		}
		startUpdater(a, language)
		local, _ = a.Local(func(event []byte) {
			text := C.CString(string(event))
			defer C.free(unsafe.Pointer(text))
			C.flint_emit(emit, text)
		})
		m.Start()
	})
}

// FlintSend hands the model a message of the window's. It does not wait.
//
//export FlintSend
func FlintSend(message *C.char) {
	if local != nil {
		local([]byte(C.GoString(message)))
	}
}

// FlintStop turns off what runs, as the app quits. It returns once the system
// proxy is put back.
//
//export FlintStop
func FlintStop() {
	if mdl != nil {
		mdl.Quit()
	}
}

// startLocal lets the app run the local port and the system proxy itself;
// the core ships next to the app's executable. Should it fail, every mode
// goes to the helper, as it did before.
func startLocal() {
	self, err := os.Executable()
	if err != nil {
		return
	}
	st, err := store.Open()
	if err != nil {
		return
	}
	_ = helper.RunLocal(filepath.Join(filepath.Dir(self), app.CoreName), st.CoreDir())
}

// installHelper installs the helper through the system's administrator
// prompt and waits for it; extra hands it the chosen core.
func installHelper(extra []string) error {
	args := "helper install -uid " + strconv.Itoa(os.Getuid())
	for _, arg := range extra {
		args += " " + shellQuote(arg)
	}
	return asAdministrator(args)
}

// shellQuote makes s one word of the shell.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// removeHelper removes the helper and what it keeps, the same way.
func removeHelper() error { return asAdministrator("helper uninstall") }

// asAdministrator runs the command line with args through the system's
// administrator prompt and waits for it.
func asAdministrator(args string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	tool := filepath.Join(filepath.Dir(self), "flintctl")
	command := shellQuote(tool) + " " + args
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(command)
	cmd := exec.Command("/usr/bin/osascript", "-e", `do shell script "`+escaped+`" with administrator privileges`)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		text := strings.TrimSpace(stderr.String())
		// -128 is the person pressing Cancel.
		if strings.Contains(text, "-128") {
			return agent.ErrCancelled
		}
		if text == "" {
			return err
		}
		return errors.New(text)
	}
	return nil
}

func main() {}
