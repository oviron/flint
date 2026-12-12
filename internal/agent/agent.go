// Package agent serves the model to the windows of a desktop app that runs
// them as processes of their own, and to a window in its own process. On
// Windows the agent is the process in the notification area: it holds the
// engine and the model, and the window is a separate program that comes and
// goes. They talk over a local connection, one JSON object per line each way.
// On macOS the window links the engine, and Local serves it the same messages
// without a connection.
//
// A window says "hello" first; from then on it is sent the whole state each
// time something changes, and it sends what the person does. Any other
// client, such as a second start of the app, may send a single action.
package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/oviron/flint/internal/bridge"
	"github.com/oviron/flint/internal/cores"
	"github.com/oviron/flint/internal/helper"
	"github.com/oviron/flint/internal/model"
	"github.com/oviron/flint/internal/say"
	"github.com/oviron/flint/internal/telemetry"
	"github.com/oviron/flint/internal/update"
)

// Message is what a client sends.
type Message struct {
	// ID, when set, is repeated in the reply to this message.
	ID int `json:"id,omitempty"`
	// Action is one of:
	//   hello                 this client is a window; state follows
	//   open {page, token}    show the window, at a page if given
	//   toggle, turnOff, refresh, updateAll, dismiss
	//   connect {server}      choose a server and turn on through it
	//   measure {servers}
	//   watch {on}            traffic is on screen, or no longer
	//   change|do|aside|subscription {request, quiet}
	//                         an engine request on that line; replied to
	//   installHelper         asks the system to install the helper; replied to
	//   removeHelper          asks the system to remove the helper; replied to
	//   hotKey {hotKey}       the shortcut that connects; replied to
	//   login {on}            start with the system; replied to
	//   checkUpdate           look for a newer release; replied to
	//   autoUpdate {on}       look once a day, or not
	//   installUpdate         fetch the newer release and install it; replied to
	//   consent {crashes, stats}
	//                         sets the given switches of crash reports and
	//                         statistics; the first answer marks the question
	//                         answered; replied to
	//   sendCrashes           sends the crashes kept on this computer, once,
	//                         whatever the switch; replied to
	//   discardCrashes        deletes the crashes kept on this computer; replied to
	//   report {text, on}     sends the person's message, with the end of the
	//                         log when on; replied to
	//   clearTelemetry        drops the reports and events waiting to be sent;
	//                         replied to
	//   useCore {text}        chooses the core of that line, downloading it
	//                         first if needed; it runs from the next start;
	//                         replied to
	//   removeCore {text}     deletes a downloaded core that is not chosen;
	//                         replied to
	//   quit
	Action  string          `json:"action"`
	Server  string          `json:"server,omitempty"`
	Servers []string        `json:"servers,omitempty"`
	On      bool            `json:"on,omitempty"`
	Page    string          `json:"page,omitempty"`
	Quiet   bool            `json:"quiet,omitempty"`
	Request *bridge.Request `json:"request,omitempty"`
	HotKey  *HotKey         `json:"hotKey,omitempty"`
	// Token, with open, is the startup token the desktop gave the start
	// that asked, for the window to come forward with (XDG activation on
	// Wayland, the startup ID on X11).
	Token string `json:"token,omitempty"`
	// Crashes and Stats, with consent, are the switches to set; one left
	// out stays as it is.
	Crashes *bool `json:"crashes,omitempty"`
	Stats   *bool `json:"stats,omitempty"`
	// Text, with report, is the person's message; with useCore and
	// removeCore, the line of the core.
	Text string `json:"text,omitempty"`
}

// Event is what a client is sent.
type Event struct {
	ID int `json:"id,omitempty"`
	// Event is "model" (the state), "reply" (to a message with an ID) or
	// "activate" (come to the front, at Page if given).
	Event string          `json:"event"`
	Model *model.Snapshot `json:"model,omitempty"`
	App   *App            `json:"app,omitempty"`
	Reply *bridge.Reply   `json:"reply,omitempty"`
	Page  string          `json:"page,omitempty"`
	// Token, with activate, is the startup token to come forward with.
	Token string `json:"token,omitempty"`
}

// HotKey is a system-wide shortcut: the key and modifiers as the system
// numbers them, and how it is written for people. Empty Title is none.
type HotKey struct {
	Key       uint32 `json:"key"`
	Modifiers uint32 `json:"modifiers"`
	Title     string `json:"title"`
}

// App is what the agent itself keeps, beside the engine.
type App struct {
	// Lang is the language the app shows, as the strings files name it.
	Lang   string `json:"lang"`
	HotKey HotKey `json:"hotKey"`
	Login  bool   `json:"login"`
	// NoHotKey: the host offers no system-wide shortcut, and the window
	// leaves the setting out.
	NoHotKey bool `json:"noHotKey,omitempty"`
	// Version is the version of the app, for the about box.
	Version string `json:"version"`
	// Update is where updating stands; nil where the host does not update.
	Update *update.State `json:"update,omitempty"`
	// Telemetry is where crash reports and statistics stand; nil where the
	// host has none.
	Telemetry *telemetry.State `json:"telemetry,omitempty"`
	// Cores are the cores to choose from; nil where the host offers none.
	// The agent fills it in.
	Cores *cores.State `json:"cores,omitempty"`
}

// Agent answers clients.
type Agent struct {
	Model *model.Model
	// App returns the agent's own settings.
	App func() App
	// Open shows the window, at page if not empty, with the startup token of
	// the start that asked, if any. An error, as from a host that is quitting,
	// is the reply.
	Open func(page, token string) error
	// Hello, when set, is called each time a window connects and says
	// hello, once it is told what changes.
	Hello func()
	// InstallHelper asks for the helper to be installed and waits for it.
	InstallHelper func() error
	// RemoveHelper asks for the helper to be removed, with what it keeps,
	// and waits for it.
	RemoveHelper func() error

	installMu  sync.Mutex
	installing bool
	SetHotKey  func(HotKey) error
	SetLogin   func(on bool) error
	Quit       func()
	// Updater finds and installs new releases.
	Updater *update.Updater
	// Cores keeps the downloaded cores and the choice; see StartCores.
	Cores *cores.Manager
	// Telemetry keeps and sends crash reports and statistics; see
	// StartTelemetry.
	Telemetry *telemetry.Reporter
	// A host that does one of these itself leaves it nil, and the action
	// is refused.

	mu      sync.Mutex
	windows map[*client]bool
	closed  bool
}

type client struct {
	agent *Agent
	// write sends one event; writing is held by wmu.
	write func(Event)
	wmu   sync.Mutex

	mu sync.Mutex
	// dirty: the state changed since it was last sent. replies wait for
	// the writer; wake tells it there is something.
	dirty   bool
	replies []Event
	wake    chan struct{}
	watches int
	window  bool
}

func newClient(a *Agent, write func(Event)) *client {
	return &client{agent: a, write: write, wake: make(chan struct{}, 1)}
}

func (c *client) send(e Event) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.write(e)
}

func (c *client) poke() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// reply queues a reply behind the state it follows from.
func (c *client) reply(e Event) {
	c.mu.Lock()
	c.replies = append(c.replies, e)
	c.mu.Unlock()
	c.poke()
}

// maxLine is the longest message a client may send. The largest are imports,
// of files the windows read only up to 1 MB, which JSON may spell a few
// times longer.
var maxLine = 16 << 20

// Serve answers the clients that connect until the listener is closed.
func (a *Agent) Serve(l net.Listener) error {
	for {
		conn, err := l.Accept()
		if err != nil {
			return err
		}
		go a.serve(conn)
	}
}

// Activate tells the windows to come to the front, passing an optional
// startup token; it reports whether there was a window to tell.
func (a *Agent) Activate(page, token string) bool {
	a.mu.Lock()
	var windows []*client
	for c := range a.windows {
		windows = append(windows, c)
	}
	a.mu.Unlock()
	for _, c := range windows {
		c.send(Event{Event: "activate", Page: page, Token: token})
	}
	return len(windows) > 0
}

// LocalProxy is the local port to reach the internet through while the app
// is connected in a mode that has one; "" otherwise.
func (a *Agent) LocalProxy() string {
	st := a.Model.Snapshot().Status
	if !st.Running || st.Mode == helper.ModeTUN || st.Port <= 0 {
		return ""
	}
	return "127.0.0.1:" + strconv.Itoa(st.Port)
}

// appState is what App returns, with the cores the agent keeps.
func (a *Agent) appState() App {
	app := a.App()
	if a.Cores != nil {
		st := a.Cores.State()
		app.Cores = &st
	}
	return app
}

// Tell sends the windows an event of their own, such as "quit".
func (a *Agent) Tell(event string) {
	a.mu.Lock()
	var windows []*client
	for c := range a.windows {
		windows = append(windows, c)
	}
	a.mu.Unlock()
	for _, c := range windows {
		c.send(Event{Event: event})
	}
}

// Changed tells the windows that what App returns has changed.
func (a *Agent) Changed() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for c := range a.windows {
		c.mark()
	}
}

func (c *client) mark() {
	c.mu.Lock()
	c.dirty = true
	c.mu.Unlock()
	c.poke()
}

func (a *Agent) serve(conn net.Conn) {
	enc := json.NewEncoder(conn)
	c := newClient(a, func(e Event) {
		conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if enc.Encode(e) != nil {
			conn.Close()
		}
	})
	defer conn.Close()
	done := make(chan struct{})
	go c.push(done)
	lines := bufio.NewScanner(conn)
	lines.Buffer(make([]byte, min(64*1024, maxLine)), maxLine)
	var stop func()
	// A line longer than maxLine ends the connection.
	for lines.Scan() {
		var m Message
		if json.Unmarshal(lines.Bytes(), &m) == nil {
			if m.Action == "hello" && !c.window && !a.isClosed() {
				stop = c.hello()
				if a.Hello != nil {
					a.Hello()
				}
			}
			a.handle(c, m)
		}
	}
	c.gone(stop)
	close(done)
}

// hello makes the client a window: it is sent the state from now on.
func (c *client) hello() (stop func()) {
	a := c.agent
	c.mu.Lock()
	c.window = true
	c.mu.Unlock()
	a.mu.Lock()
	if a.windows == nil {
		a.windows = map[*client]bool{}
	}
	a.windows[c] = true
	a.mu.Unlock()
	stop = a.Model.OnChange(c.mark)
	c.mark()
	return stop
}

// gone forgets a client; a window that went away stopped watching.
func (c *client) gone(stop func()) {
	a := c.agent
	if stop != nil {
		stop()
	}
	a.mu.Lock()
	delete(a.windows, c)
	a.mu.Unlock()
	c.mu.Lock()
	watches := c.watches
	c.watches = 0
	c.mu.Unlock()
	for range watches {
		a.Model.WatchStats(false)
	}
}

// push sends the state when it changed, at most every few hundredths of a
// second, so a burst of changes is drawn once, and the replies. A reply is
// sent after the state it changed: the model keeps a reply before it hands
// it on, so the change is marked before the reply is queued.
func (c *client) push(done chan struct{}) {
	for {
		select {
		case <-done:
			return
		case <-c.wake:
		}
		c.mu.Lock()
		dirty := c.dirty && c.window
		c.dirty = false
		replies := c.replies
		c.replies = nil
		c.mu.Unlock()
		if dirty {
			snapshot := c.agent.Model.Snapshot()
			app := c.agent.appState()
			c.send(Event{Event: "model", Model: &snapshot, App: &app})
		}
		for _, e := range replies {
			c.send(e)
		}
		if dirty {
			select {
			case <-done:
				return
			case <-time.After(30 * time.Millisecond):
			}
		}
	}
}

// Local serves a window in this process: emit is handed every event as
// JSON, from one goroutine at a time, and send takes the window's messages.
// The window is a window from the start, without a hello; stop ends it.
func (a *Agent) Local(emit func([]byte)) (send func([]byte), stop func()) {
	c := newClient(a, func(e Event) {
		if b, err := json.Marshal(e); err == nil {
			emit(b)
		}
	})
	done := make(chan struct{})
	go c.push(done)
	cancel := c.hello()
	send = func(b []byte) {
		var m Message
		if err := json.Unmarshal(b, &m); err != nil {
			c.reply(Event{Event: "reply", Reply: &bridge.Reply{Error: "bad message"}})
			return
		}
		a.handle(c, m)
	}
	var once sync.Once
	stop = func() {
		once.Do(func() {
			c.gone(cancel)
			close(done)
		})
	}
	return send, stop
}

// ErrCancelled is what InstallHelper returns when the person declined the
// system's prompt: nothing to report, and nothing to go on with.
var ErrCancelled = errors.New("cancelled")

// SetMode chooses how the host is served. The tunnel needs the helper; when it
// is missing or from another version, it is installed first, through the
// system's prompt, and the mode changes only once it is there. Declined, the
// mode stays as it was. While the prompt is up no other mode is taken: the
// answer to it decides.
func (a *Agent) SetMode(mode string, reply func(bridge.Reply)) {
	done := func(r bridge.Reply) {
		if reply != nil {
			reply(r)
		}
	}
	a.installMu.Lock()
	if a.installing {
		a.installMu.Unlock()
		done(bridge.Reply{})
		return
	}
	change := func() { a.Model.Change(bridge.Request{Op: "mode", Text: mode}, false, reply) }
	if mode != helper.ModeTUN || a.InstallHelper == nil {
		a.installMu.Unlock()
		change()
		return
	}
	a.installing = true
	a.installMu.Unlock()
	go func() {
		defer func() {
			a.installMu.Lock()
			a.installing = false
			a.installMu.Unlock()
		}()
		// Asked now, not from the last status: the prompt is costly to show
		// for nothing, and a helper that does not answer must not pass.
		h := helper.Probe()
		if h.Problem != nil {
			a.Model.Report(h.Problem.Error())
			done(bridge.Reply{})
			return
		}
		if h.Installed && !h.Outdated && !h.CorePending {
			change()
			return
		}
		err := a.installHelper()
		a.Model.Refresh()
		if err == nil {
			// What was installed is asked again: the choice of core may have
			// changed while the prompt was up.
			if h := helper.Probe(); h.Problem != nil {
				err = h.Problem
			} else if h.CorePending {
				err = errors.New(say.In(a.Model.Lang, say.New("the helper was installed but does not run the chosen core")))
			}
		}
		switch {
		case err == nil:
			change()
			return
		case !errors.Is(err, ErrCancelled):
			// Shown where every other failure is: the mode did not change.
			a.Model.Report(err.Error())
		}
		done(bridge.Reply{})
	}()
}

// helperWork installs or removes the helper, one at a time: both change the
// same service and files. ready, when set, may refuse before the prompt.
func (a *Agent) helperWork(work func() error, ready func() error) error {
	a.installMu.Lock()
	if a.installing {
		a.installMu.Unlock()
		return errors.New(say.In(a.Model.Lang, say.New("the helper is being installed or removed; wait for it to finish")))
	}
	if ready != nil {
		if err := ready(); err != nil {
			a.installMu.Unlock()
			return err
		}
	}
	a.installing = true
	a.installMu.Unlock()
	defer func() {
		a.installMu.Lock()
		a.installing = false
		a.installMu.Unlock()
	}()
	err := work()
	a.Model.Refresh()
	if errors.Is(err, ErrCancelled) {
		return nil
	}
	return err
}

// removeHelper removes the helper once nothing runs and no guard holds:
// removing it stops a tunnel, lifts the guard, and puts back the system
// proxy the app may have set.
func (a *Agent) removeHelper() error {
	return a.helperWork(a.RemoveHelper, func() error {
		if st := a.Model.Snapshot().Status; st.Running || st.Blocked {
			return errors.New(say.In(a.Model.Lang, say.New("turn the connection off before removing the helper")))
		}
		return nil
	})
}

// Close is for a host that is quitting: from now on nothing is done, and a
// message that wants a reply is told so. A second start of the app waits for
// that reply, so that it takes the place of a host that leaves instead of
// handing its action to one.
func (a *Agent) Close() {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
}

func (a *Agent) isClosed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.closed
}

func (a *Agent) handle(c *client, m Message) {
	reply := func(r bridge.Reply) {
		if m.ID != 0 {
			c.reply(Event{ID: m.ID, Event: "reply", Reply: &r})
		}
	}
	if a.isClosed() {
		reply(bridge.Reply{Error: "Flint is quitting"})
		return
	}
	errReply := func(err error) {
		r := bridge.Reply{}
		if err != nil {
			r.Error = err.Error()
		}
		reply(r)
	}
	model := a.Model
	refused := func(hook bool) bool {
		if !hook {
			reply(bridge.Reply{Error: "not done by the agent here: " + m.Action})
		}
		return !hook
	}
	switch m.Action {
	case "hello":
		reply(bridge.Reply{})
	case "open":
		if !refused(a.Open != nil) {
			errReply(a.Open(m.Page, m.Token))
		}
	case "toggle":
		model.Toggle()
	case "turnOff":
		model.TurnOff()
	case "refresh":
		model.Refresh()
		reply(bridge.Reply{})
	case "updateAll":
		model.UpdateAll()
	case "dismiss":
		model.DismissProblem()
	case "connect":
		model.Connect(m.Server)
	case "measure":
		model.Measure(m.Servers)
	case "watch":
		c.mu.Lock()
		if !m.On && c.watches == 0 {
			c.mu.Unlock()
			return
		}
		if m.On {
			c.watches++
		} else {
			c.watches--
		}
		c.mu.Unlock()
		model.WatchStats(m.On)
	case "change", "do", "aside", "subscription":
		if m.Request == nil {
			reply(bridge.Reply{Error: "no request"})
			return
		}
		switch m.Action {
		case "change":
			if m.Request.Op == "mode" {
				a.SetMode(m.Request.Text, reply)
				return
			}
			model.Change(*m.Request, m.Quiet, reply)
		case "do":
			model.Do(*m.Request, m.Quiet, reply)
		case "aside":
			model.Aside(*m.Request, reply)
		default:
			model.Subscription(*m.Request, reply)
		}
	case "installHelper":
		if refused(a.InstallHelper != nil) {
			return
		}
		go func() {
			errReply(a.helperWork(a.installHelper, func() error {
				// Installing stops the helper, and the tunnel with its guard: a
				// helper that only waits for the chosen core is updated with the
				// connection off.
				if st := a.Model.Snapshot().Status; st.CorePending && !st.Outdated && st.Mode == helper.ModeTUN && (st.Running || st.Blocked) {
					return errors.New(say.In(a.Model.Lang, say.New("turn the tunnel off before updating the helper")))
				}
				return nil
			}))
		}()
	case "removeHelper":
		if refused(a.RemoveHelper != nil) {
			return
		}
		go func() { errReply(a.removeHelper()) }()
	case "hotKey":
		if refused(a.SetHotKey != nil) {
			return
		}
		if m.HotKey == nil {
			m.HotKey = &HotKey{}
		}
		err := a.SetHotKey(*m.HotKey)
		a.Changed()
		errReply(err)
	case "login":
		if refused(a.SetLogin != nil) {
			return
		}
		err := a.SetLogin(m.On)
		a.Changed()
		errReply(err)
	case "checkUpdate", "installUpdate":
		if refused(a.Updater != nil) {
			return
		}
		go func() {
			if m.Action == "checkUpdate" {
				errReply(a.Updater.Check(context.Background()))
			} else {
				errReply(a.Updater.Install(context.Background()))
			}
		}()
	case "autoUpdate":
		if !refused(a.Updater != nil) {
			a.Updater.SetAuto(m.On)
		}
	case "consent", "sendCrashes", "discardCrashes", "report", "clearTelemetry":
		if refused(a.Telemetry != nil) {
			return
		}
		a.telemetry(m, errReply)
	case "useCore", "removeCore":
		if refused(a.Cores != nil) {
			return
		}
		go func() {
			if m.Action == "useCore" {
				errReply(a.Cores.Select(context.Background(), m.Text))
			} else {
				errReply(a.Cores.Remove(m.Text))
			}
		}()
	case "quit":
		if !refused(a.Quit != nil) {
			a.Quit()
		}
	default:
		reply(bridge.Reply{Error: "unknown action " + m.Action})
	}
}

// Ask sends one action with an ID and waits for its reply: the agent took it
// when the reply has no error. A connection that ends first or times out is
// an error too.
func Ask(conn net.Conn, m Message, wait time.Duration) error {
	defer conn.Close()
	m.ID = 1
	if err := json.NewEncoder(conn).Encode(m); err != nil {
		return err
	}
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	lines := bufio.NewScanner(conn)
	lines.Buffer(make([]byte, min(64*1024, maxLine)), maxLine)
	for lines.Scan() {
		var e Event
		if json.Unmarshal(lines.Bytes(), &e) != nil || e.Event != "reply" || e.ID != m.ID {
			continue
		}
		if e.Reply != nil && e.Reply.Error != "" {
			return errors.New(e.Reply.Error)
		}
		return nil
	}
	if err := lines.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}
