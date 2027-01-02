package main

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/flint-proxy/flint/internal/agent"
	"github.com/flint-proxy/flint/internal/app"
	"github.com/flint-proxy/flint/internal/bridge"
	"github.com/flint-proxy/flint/internal/helper"
)

// answerWait is how long the app may take: a subscription is read, or the
// person answers the system's prompt about the helper.
const answerWait = 5 * time.Minute

// engine does a request in the app when it runs, so that its window shows
// what came of it and changes take turns, and here on its files when it does
// not.
func engine(req bridge.Request) (bridge.Reply, error) {
	reply, err := agent.Control(req, answerWait)
	if errors.Is(err, agent.ErrNotRunning) {
		reply, err = bridge.Handle(req), nil
	}
	if err == nil && reply.Error != "" {
		err = errors.New(reply.Error)
	}
	return reply, err
}

func appRuns() bool {
	_, err := agent.Control(bridge.Request{Op: "status"}, 10*time.Second)
	return err == nil
}

// inApp: the helper runs the tunnel only, so the other modes need the app.
const inApp = "the local port and the system proxy run inside the Flint app: open it and try again"

// startApp starts the app this program came with, without its window, and
// waits until it answers.
func startApp() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	cmd := appCommand(filepath.Dir(self))
	if cmd == nil {
		return errors.New(inApp)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if appRuns() {
			return nil
		}
	}
	return errors.New(inApp)
}

// appCommand starts the app beside this program, in dir; nil when there is
// none, as in a copy built by hand.
func appCommand(dir string) *exec.Cmd {
	name, args := "", []string{"--background"}
	switch runtime.GOOS {
	case "darwin":
		bundle := filepath.Dir(filepath.Dir(dir))
		if filepath.Ext(bundle) != ".app" {
			return nil
		}
		open := []string{"-g"}
		if home := os.Getenv("FLINT_HOME"); home != "" {
			open = append(open, "--env", "FLINT_HOME="+home)
		}
		return exec.Command("/usr/bin/open", append(append(open, bundle, "--args"), args...)...)
	case "windows":
		name = "Flint.exe"
	default:
		name = "flint"
	}
	path := filepath.Join(dir, name)
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return nil
	}
	return exec.Command(path, args...)
}

// Status is what runs, for whoever reads it: a person or a program.
type Status struct {
	// State is "on", "off", "blocked" (the tunnel is gone and nothing leaves
	// past it) or "broken" (the core runs and carries nothing).
	State  string `json:"state"`
	Mode   string `json:"mode,omitempty"`
	Server string `json:"server,omitempty"`
	Policy string `json:"policy,omitempty"`
	Since  int64  `json:"since,omitempty"` // unix seconds
	// Proxy is the local port, where the mode has one.
	Proxy string `json:"proxy,omitempty"`
	LAN   bool   `json:"lan,omitempty"`
	Guard string `json:"guard,omitempty"`
	// GuardProblem is why the guard is less than asked for.
	GuardProblem string `json:"guardProblem,omitempty"`
	// Share: the tunnel is shared with the devices on ShareTargets, the
	// networks the system shares; with none it waits for one. ShareProblem is
	// why their devices are kept offline.
	Share        bool     `json:"share,omitempty"`
	ShareTargets []string `json:"shareTargets,omitempty"`
	ShareProblem string   `json:"shareProblem,omitempty"`
	Core         string   `json:"core,omitempty"`
	// Helper is what the tunnel needs: "ready", "missing" or "outdated".
	Helper string `json:"helper"`
	App    bool   `json:"app"` // the app is open
}

func readStatus() (Status, error) {
	reply, err := engine(bridge.Request{Op: "status"})
	if err != nil || reply.Status == nil {
		return Status{}, err
	}
	out := toStatus(*reply.Status)
	out.App = appRuns()
	return out, nil
}

func toStatus(s bridge.Status) Status {
	out := Status{State: "off", Helper: "ready"}
	switch {
	case !s.Installed:
		out.Helper = "missing"
	case s.Outdated:
		out.Helper = "outdated"
	}
	if s.Core != nil && s.Core.Line != "" {
		out.Core = coreName(s.Core.Line) + " " + s.Core.Mihomo
	}
	switch {
	case s.Blocked:
		out.State = "blocked"
	case s.Running && !s.Captured:
		out.State = "broken"
	case s.Running:
		out.State = "on"
	default:
		return out
	}
	out.Mode, out.Server, out.Policy, out.Since = s.Mode, s.Server, s.Policy, s.Since
	out.LAN, out.Guard, out.GuardProblem = s.LAN, s.Guard, s.GuardProblem
	out.Share, out.ShareTargets, out.ShareProblem = s.Share, s.ShareTargets, s.ShareProblem
	if s.Port != 0 {
		out.Proxy = localAddress(s.Port)
	}
	return out
}

// turn turns the connection on or off and says what runs then. Off is the
// app's too: with none there is only the tunnel to end.
func turn(on bool) (Status, error) {
	if !on {
		return readStatusAfter(turnOff())
	}
	reply, err := engine(bridge.Request{Op: "snapshot"})
	if err != nil {
		return Status{}, err
	}
	if reply.View != nil && reply.View.Mode != helper.ModeTUN && !appRuns() {
		if err := startApp(); err != nil {
			return Status{}, err
		}
	}
	_, err = engine(bridge.Request{Op: "on"})
	return readStatusAfter(err)
}

func turnOff() error {
	reply, err := agent.Control(bridge.Request{Op: "off"}, answerWait)
	if errors.Is(err, agent.ErrNotRunning) {
		// With no app and no helper there is nothing that could be on.
		if _, err := app.Off(); err != nil && !helper.IsNotInstalled(err) {
			return err
		}
		return nil
	}
	if err == nil && reply.Error != "" {
		err = errors.New(reply.Error)
	}
	return err
}

func readStatusAfter(err error) (Status, error) {
	if err != nil {
		return Status{}, err
	}
	return readStatus()
}

// setMode changes the mode. In the app the tunnel may first ask for the
// helper; declined, the mode stays as it was and the reply holds no view.
func setMode(mode string) error {
	reply, err := engine(bridge.Request{Op: "mode", Text: mode})
	if err == nil && (reply.View == nil || reply.View.Mode != mode) {
		return errors.New("the mode did not change: the tunnel needs the helper, which was not installed")
	}
	return err
}

// Setup is what there is to choose from and what is chosen. It holds no
// keys, addresses of servers or subscriptions, or passwords.
type Setup struct {
	Servers       []app.Server       `json:"servers"`
	Selected      string             `json:"selected"`
	Policies      []app.Policy       `json:"policies"`
	Policy        string             `json:"policy"`
	Subscriptions []app.Subscription `json:"subscriptions"`
	Mode          string             `json:"mode"`
	Port          int                `json:"port"`
	Protect       bool               `json:"protect"`
	LAN           bool               `json:"lan"`
	Password      bool               `json:"password"` // others on the network are asked for one
	DNS           string             `json:"dns"`
	Share         bool               `json:"share"` // the devices the system shares its connection with use the tunnel
	AutoConnect   bool               `json:"autoConnect"`
}

func readSetup() (Setup, error) {
	reply, err := engine(bridge.Request{Op: "snapshot"})
	if err != nil || reply.View == nil {
		return Setup{}, err
	}
	return toSetup(*reply.View), nil
}

func toSetup(v app.View) Setup {
	out := Setup{Servers: v.Servers, Selected: v.Selected, Policies: v.Policies, Policy: v.Policy, Mode: v.Mode, Port: v.Port,
		Protect: v.Protect, LAN: v.LAN, Password: v.Auth != "", DNS: shownDNS(v.DNS), Share: v.Share, AutoConnect: v.AutoConnect,
		Subscriptions: []app.Subscription{}}
	for _, s := range v.Subscriptions {
		out.Subscriptions = append(out.Subscriptions, withoutTokens(s))
	}
	return out
}

// shownDNS is the resolver without what may be the token of an account: the
// path of an address of DNS over HTTPS, unless it is the usual one.
func shownDNS(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || (u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/" || u.Path == "/dns-query")) {
		return address
	}
	return u.Scheme + "://" + u.Host + "/…"
}

// withoutTokens leaves out the provider's page, which may carry the token of
// the account, and a support link on the host of either.
func withoutTokens(s app.Subscription) app.Subscription {
	if at := linkHost(s.Support); at == linkHost(s.Page) || at == linkHost("https://"+s.Host) {
		s.Support = ""
	}
	s.Page = ""
	return s
}

// Delay is what measuring a server gave: milliseconds, or why not.
type Delay struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	MS    int    `json:"ms,omitempty"`
	Error string `json:"error,omitempty"`
}

// measure measures the servers named by ID or name, all of them when none
// is, one after another; each is told as it comes.
func measure(refs []string, told func(Delay)) error {
	setup, err := readSetup()
	if err != nil {
		return err
	}
	servers := setup.Servers
	if len(refs) > 0 {
		servers = nil
		for _, ref := range refs {
			s, err := setup.server(ref)
			if err != nil {
				told(Delay{Name: ref, Error: err.Error()})
				continue
			}
			servers = append(servers, s)
		}
	}
	for _, s := range servers {
		d := Delay{ID: s.ID, Name: s.Name}
		if reply, err := engine(bridge.Request{Op: "delay", Server: s.ID}); err != nil {
			d.Error = err.Error()
		} else {
			d.MS = reply.Delay
		}
		told(d)
	}
	return nil
}

// server finds a server by its ID or name.
func (s Setup) server(ref string) (app.Server, error) {
	var found []app.Server
	for _, server := range s.Servers {
		if server.ID == ref {
			return server, nil
		}
		if server.Name == ref {
			found = append(found, server)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return app.Server{}, errors.New("no server " + ref)
	}
	return app.Server{}, errors.New("several servers are named " + ref + ": use the ID")
}
