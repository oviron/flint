// Flint for Linux: the process that stays while the person is signed in. It
// holds the engine and the model, keeps the icon in the panel, and starts the
// window, a program of its own, when it is asked for; the window lives only
// while it is open. It links no toolkit, so it stays light.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/oviron/flint/internal/agent"
	"github.com/oviron/flint/internal/app"
	"github.com/oviron/flint/internal/build"
	"github.com/oviron/flint/internal/helper"
	"github.com/oviron/flint/internal/model"
	"github.com/oviron/flint/internal/say"
	"github.com/oviron/flint/internal/store"
)

// appID names the app to the desktop: its .desktop file, icon and window.
const appID = "io.github.oviron.flint"

type host struct {
	lang     string
	dir      string
	socket   string
	listener net.Listener
	model    *model.Model
	agent    *agent.Agent
	tray     *tray

	mu      sync.Mutex
	window  *os.Process
	closing bool
	// startup is the token the desktop gave this start to bring a window
	// forward with; it is good for the first window only.
	startup string

	quitting sync.Once
}

func main() {
	background := flag.Bool("background", false, "start in the panel, without the window")
	page := flag.String("page", "", "the page to open: servers, routing, connections, log or settings")
	flag.Parse()

	lang := language()
	say.SetLanguage(lang)
	exe, err := os.Executable()
	if err != nil {
		fail(lang, err)
	}
	h := &host{lang: lang, dir: filepath.Dir(exe), startup: startupToken()}
	// Signing out ends the session's processes with SIGTERM, and its bus
	// with them: either ends the app as Quit does, so the system proxy is
	// put back while the session can still be changed. Caught from the
	// start: the model may turn the tunnel on before the icon is up.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	// One Flint per person: a second start brings up the first. One that
	// is quitting no longer listens; it is waited for, and this start
	// takes its place.
	var listener net.Listener
	var socket string
	for deadline := time.Now().Add(75 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		listener, socket, err = claim()
		var running *runningError
		if !errors.As(err, &running) {
			break
		}
		action := agentAction(*background, *page, h.startup)
		if err = passOn(socket, h.dir, action); err == nil {
			return
		}
		if !errors.Is(err, errNotListening) || time.Now().After(deadline) {
			fail(lang, err)
		}
	}
	if err != nil {
		fail(lang, err)
	}
	h.listener, h.socket = listener, socket

	// The local port and the system proxy run here; the helper is for the
	// tunnel alone. Should this fail, every mode goes to the helper.
	if st, err := store.Open(); err == nil {
		_ = helper.RunLocal(filepath.Join(h.dir, app.CoreName), st.CoreDir())
	}
	h.model = model.New(lang)
	h.agent = &agent.Agent{
		Model:         h.model,
		App:           h.app,
		OpenToken:     h.openToken,
		InstallHelper: h.installHelper,
		RemoveHelper:  h.removeHelper,
		SetLogin:      h.setLogin,
		Quit:          h.quit,
	}
	go func() {
		<-signals
		h.quit()
	}()
	h.startUpdater()
	go h.agent.Serve(listener)
	h.model.Start()
	t := startTray(h)
	h.mu.Lock()
	h.tray = t
	h.mu.Unlock()
	if !*background {
		go h.open(*page)
	}
	<-t.gone()
	h.quit()
}

// startupToken takes the token the desktop gave this start to bring a
// window forward with, so that no later window reuses it.
func startupToken() string {
	token := os.Getenv("XDG_ACTIVATION_TOKEN")
	if token == "" {
		token = os.Getenv("DESKTOP_STARTUP_ID")
	}
	os.Unsetenv("XDG_ACTIVATION_TOKEN")
	os.Unsetenv("DESKTOP_STARTUP_ID")
	return token
}

// language is the language of the session, if the app speaks it.
func language() string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(name); v != "" {
			if strings.HasPrefix(v, "ru") {
				return "ru"
			}
			return "en"
		}
	}
	return "en"
}

func agentAction(background bool, page, token string) agent.Message {
	if background {
		return agent.Message{Action: "refresh"}
	}
	return agent.Message{Action: "open", Page: page, Token: token}
}

// fail says why Flint cannot start, where the person sees it, and exits.
func fail(lang string, err error) {
	alert(say.In(lang, err))
	os.Exit(1)
}

// open shows the window, starting it if it is not running.
func (h *host) open(page string) { h.openToken(page, "") }

// openToken is open for a start that brought a startup token, with which the
// window may come forward; the host's own token serves its first window.
func (h *host) openToken(page, token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return
	}
	if token == "" {
		token, h.startup = h.startup, ""
	}
	if h.agent.ActivateToken(page, token) {
		return
	}
	// Started and not yet connected: it shows itself when it is.
	if h.window != nil {
		return
	}
	args := []string{"--socket", h.socket}
	// The window keeps its own settings beside the engine's.
	if dir, err := store.Dir(); err == nil {
		args = append(args, "--data", dir)
	}
	if page != "" {
		args = append(args, "--page", page)
	}
	cmd := exec.Command(filepath.Join(h.dir, "flint-window"), args...)
	cmd.Env = os.Environ()
	if token != "" {
		name := "DESKTOP_STARTUP_ID"
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			name = "XDG_ACTIVATION_TOKEN"
		}
		cmd.Env = append(cmd.Env, name+"="+token)
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		go alert(say.In(h.lang, say.Errorf("the window did not open: %w", err)))
		return
	}
	h.window = cmd.Process
	go func() {
		cmd.Wait()
		h.mu.Lock()
		h.window = nil
		h.mu.Unlock()
	}()
}

func (h *host) quit() {
	h.quitting.Do(func() {
		h.mu.Lock()
		// No window opens from now on, and a new start waits for the lock,
		// which goes with this process, instead of reaching one that leaves.
		h.closing = true
		h.listener.Close()
		if h.window != nil {
			h.window.Signal(syscall.SIGTERM)
		}
		t := h.tray
		h.mu.Unlock()
		t.remove()
		// Quitting turns the connection off, whatever the mode.
		h.model.Quit()
		os.Exit(0)
	})
}

func (h *host) app() agent.App {
	// There is no system-wide shortcut on Linux yet: Wayland gives one only
	// through a portal.
	a := agent.App{Lang: h.lang, Login: h.login(), NoHotKey: true, Version: build.Version}
	if h.agent != nil && h.agent.Updater != nil {
		s := h.agent.Updater.State()
		a.Update = &s
	}
	return a
}

// installHelper installs the helper, through the system's password prompt.
func (h *host) installHelper() error {
	return h.elevated("install", say.Errorf("the helper was not installed; to see why, run %s as administrator", "flintctl helper install"))
}

// removeHelper removes the helper and what it keeps, through the system's
// password prompt.
func (h *host) removeHelper() error {
	return h.elevated("uninstall", say.Errorf("the helper was not removed; to see why, run %s as administrator", "flintctl helper uninstall"))
}

// elevated runs the command line's helper command as root through polkit
// and waits for it. failed says what did not happen, with the command to run
// by hand.
func (h *host) elevated(verb string, failed error) error {
	flintctl := filepath.Join(h.dir, "flintctl")
	cmd := exec.Command("pkexec", flintctl, "helper", verb)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if out.Len() > 0 {
		// Run through the prompt, the command has no terminal to say why.
		fmt.Fprintf(os.Stderr, "pkexec %s helper %s:\n%s", flintctl, verb, out.Bytes())
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &exit) && exit.ExitCode() == 126:
		// The person dismissed the prompt.
		return agent.ErrCancelled
	case errors.Is(err, exec.ErrNotFound),
		errors.As(err, &exit) && exit.ExitCode() == 127 && bytes.Contains(out.Bytes(), []byte("authentication agent")):
		return errors.New(say.In(h.lang, say.Errorf("nothing here can ask for the administrator's password; run %s in a terminal", "sudo "+flintctl+" helper "+verb)))
	}
	return errors.New(say.In(h.lang, failed))
}

// alert tells the person something went wrong: on the terminal, if any, and
// as a desktop notification.
func alert(text string) {
	fmt.Fprintln(os.Stderr, "flint:", text)
	notify(text)
}
