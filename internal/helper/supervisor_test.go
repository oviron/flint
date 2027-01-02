package helper

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flint-proxy/flint/internal/ingest"
	"github.com/flint-proxy/flint/internal/say"
	"github.com/flint-proxy/flint/internal/telemetry/crash"
)

// The test binary doubles as the core: with FAKE_CORE set it speaks the core's
// side of the protocol and refuses any config that names the server "refuse-me".
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_CORE") == "" {
		os.Exit(m.Run())
	}
	// The answers go where -verdicts says, as with the real core.
	verdicts := uintptr(3)
	for i, arg := range os.Args {
		if arg == "-verdicts" && i+1 < len(os.Args) {
			n, _ := strconv.ParseUint(os.Args[i+1], 10, 64)
			verdicts = uintptr(n)
		}
	}
	out := json.NewEncoder(os.NewFile(verdicts, "verdicts"))
	delays := 0
	for {
		var size [4]byte
		if _, err := io.ReadFull(os.Stdin, size[:]); err != nil {
			return
		}
		frame := make([]byte, binary.BigEndian.Uint32(size[:]))
		if _, err := io.ReadFull(os.Stdin, frame); err != nil {
			return
		}
		var reply CoreReply
		if bytes.Contains(frame, []byte("refuse-me")) {
			reply.Error = "the core refused the config"
		}
		if bytes.Contains(frame, []byte("die-now")) {
			os.Exit(3)
		}
		if frame[0] == FrameExit {
			// The address is asked through the server that runs, or the one
			// the request names; each has an exit of its own.
			if bytes.Contains(frame, []byte(`"name":"first"`)) && bytes.Contains(frame, []byte(ExitURL)) {
				reply.Exit = &Exit{IP: "203.0.113.7", Country: "NL"}
			} else if bytes.Contains(frame, []byte(`"name":"other"`)) && bytes.Contains(frame, []byte(ExitURL)) {
				reply.Exit = &Exit{IP: "198.51.100.9", Country: "DE"}
			} else {
				reply.Error = "asked through the wrong server"
			}
		}
		if frame[0] == FrameStats {
			reply.Stats = &Stats{Down: 1000, Open: 1, Connections: []Connection{{ID: "a", Host: "example.org", Port: 443, Via: "first"}}}
		}
		if frame[0] == FrameDelay && reply.Error == "" {
			delays++
			switch {
			case bytes.Contains(frame, []byte("no-answer")):
				reply.Error = "no answer"
			case bytes.Contains(frame, []byte("cut-by-guard")) && delays == 1:
				// The first try fails, the next one, made with the guard
				// loosened, goes through.
				reply.Error = "no answer"
			default:
				reply.Delay = 42
			}
		}
		_ = out.Encode(reply)
	}
}

func supervisor(t *testing.T, captured bool) *Supervisor {
	t.Helper()
	t.Setenv("FAKE_CORE", "1")
	s := &Supervisor{
		CorePath:      os.Args[0],
		HomeDir:       t.TempDir(),
		Captured:      func() bool { return captured },
		DeviceTimeout: 300 * time.Millisecond,
	}
	t.Cleanup(s.Stop)
	return s
}

func request(name string, revision int64) Request {
	return Request{
		Op:       OpApply,
		Mode:     ModeTUN,
		Revision: revision,
		Server:   ingest.Server{Name: name, Proxy: map[string]any{"type": "hysteria2", "server": "a.example", "port": 443, "password": "pw"}},
		Policy:   "all",
		Rules:    []string{"MATCH,PROXY"},
	}
}

func TestApplySwitchStop(t *testing.T) {
	s := supervisor(t, true)
	if err := s.do(request("first", 10)); err != nil {
		t.Fatal(err)
	}
	st := s.Status()
	if !st.Running || !st.Captured || st.Server != "first" || st.Revision != 10 {
		t.Fatalf("got %+v", st)
	}
	pid, since := s.core.Process.Pid, st.Since

	// A switch goes to the same core: the tunnel must not drop in between.
	if err := s.do(request("second", 11)); err != nil {
		t.Fatal(err)
	}
	if st = s.Status(); st.Server != "second" || s.core.Process.Pid != pid || !st.Since.Equal(since) {
		t.Fatalf("a switch restarted the core: %+v", st)
	}

	// A request older than what runs is a late one and changes nothing.
	if err := s.do(request("late", 5)); err == nil || !strings.Contains(err.Error(), "newer choice") {
		t.Fatalf("got %v", err)
	}
	if st = s.Status(); st.Server != "second" {
		t.Fatalf("a late request took effect: %+v", st)
	}

	if err := s.do(Request{Op: OpStop}); err != nil {
		t.Fatal(err)
	}
	if st = s.Status(); st.Running || st.Captured || st.Server != "" {
		t.Fatalf("got %+v after stop", st)
	}
}

func TestARefusedConfigKeepsWhatRuns(t *testing.T) {
	s := supervisor(t, true)
	if err := s.do(request("refuse-me", 1)); err == nil {
		t.Fatal("the first config was refused by the core, apply must fail")
	}
	if st := s.Status(); st.Running {
		t.Fatalf("nothing should run after a refused first config: %+v", st)
	}
	if err := s.do(request("good", 2)); err != nil {
		t.Fatal(err)
	}
	if err := s.do(request("refuse-me", 3)); err == nil {
		t.Fatal("apply must report the refusal")
	}
	if st := s.Status(); !st.Running || st.Server != "good" || st.Revision != 2 {
		t.Fatalf("the working config was lost: %+v", st)
	}
}

func TestNoDeviceMeansNotConnected(t *testing.T) {
	s := supervisor(t, false)
	err := s.do(request("first", 1))
	if err == nil || !strings.Contains(err.Error(), "device did not appear") {
		t.Fatalf("got %v", err)
	}
	if st := s.Status(); st.Running || st.Captured {
		t.Fatalf("a core without a tunnel must not be left running: %+v", st)
	}
}

func TestBadInputNeverReachesTheCore(t *testing.T) {
	s := supervisor(t, true)
	bad := request("first", 1)
	bad.Server.Proxy["private-key"] = "/etc/master.passwd"
	if err := s.do(bad); err == nil {
		t.Fatal("a server with an unknown field must be refused")
	}
	bad = request("first", 1)
	bad.Rules = []string{"SCRIPT,x,PROXY", "MATCH,PROXY"}
	if err := s.do(bad); err == nil {
		t.Fatal("rules outside the policy language must be refused")
	}
	if s.core != nil {
		t.Fatal("the core was started for a refused request")
	}
	if err := s.do(Request{Op: "reboot"}); err == nil {
		t.Fatal("an unknown operation must be refused")
	}
}

func TestADeadCoreIsNoticed(t *testing.T) {
	s := supervisor(t, true)
	if err := s.do(request("first", 1)); err != nil {
		t.Fatal(err)
	}
	if err := s.do(request("die-now", 2)); err == nil {
		t.Fatal("apply to a core that died must fail")
	}
	deadline := time.Now().Add(3 * time.Second)
	for s.Status().Running {
		if time.Now().After(deadline) {
			t.Fatal("a dead core is still reported as running")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestResolversFromResolvConf(t *testing.T) {
	got := parseResolvers("# a comment\nsearch lan\nnameserver 192.168.1.1\nnameserver 198.18.0.2\nnameserver fe80::1%en0\nnameserver 0.0.0.0\nnameserver nonsense\n")
	want := []string{"192.168.1.1"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestDelay(t *testing.T) {
	s := supervisor(t, true)
	measure := Request{Op: OpDelay, Server: request("other", 0).Server}
	if _, err := s.delay(measure); err == nil {
		t.Fatal("with no core there is nothing to measure from")
	}
	if err := s.do(request("first", 10)); err != nil {
		t.Fatal(err)
	}
	ms, err := s.delay(measure)
	if err != nil || ms != 42 {
		t.Fatalf("got %d, %v", ms, err)
	}
	// Measuring another server leaves the running one as it was.
	if st := s.Status(); !st.Running || st.Server != "first" {
		t.Fatalf("got %#v", st)
	}
	// A server the helper would not run is not measured either.
	bad := measure
	bad.Server.Proxy = map[string]any{"type": "http", "server": "a.example", "port": 80}
	if _, err := s.delay(bad); err == nil {
		t.Fatal("a server of a kind that is not allowed must be refused")
	}
}

// fakeGuard remembers what was asked of it.
type fakeGuard struct {
	mu        sync.Mutex
	on        bool
	full      bool
	tun       string
	opts      GuardOptions
	engageErr error
	// looseErr fails an engage of the rules that are not full.
	looseErr error
	problem  error
	log      []string
}

// guardView is what the fake guard was asked, read at one moment.
type guardView struct {
	on, full bool
	tun      string
	opts     GuardOptions
	log      []string
}

// view reads the fake guard under its lock: a core that died is brought back
// on another goroutine, which engages the guard while a test reads it.
func (g *fakeGuard) view() guardView {
	g.mu.Lock()
	defer g.mu.Unlock()
	return guardView{on: g.on, full: g.full, tun: g.tun, opts: g.opts, log: append([]string(nil), g.log...)}
}

func (g *fakeGuard) Engage(opts GuardOptions) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.engageErr != nil {
		return g.engageErr
	}
	if g.looseErr != nil && !opts.Full {
		return g.looseErr
	}
	g.on, g.full, g.tun, g.opts = true, opts.Full, opts.TUN, opts
	entry := fmt.Sprintf("engage tun=%q full=%v", opts.TUN, opts.Full)
	if opts.Share {
		entry += fmt.Sprintf(" share=%v", shareLabels(opts.Targets))
	}
	g.log = append(g.log, entry)
	return nil
}

// ShareProblem makes the fake a ShareReporter.
func (g *fakeGuard) ShareProblem() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.problem
}

func (g *fakeGuard) Release() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.on, g.full = false, false
	g.log = append(g.log, "release")
	return nil
}

func (g *fakeGuard) Holding() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.on && g.full
}

func guarded(t *testing.T) (*Supervisor, *fakeGuard) {
	t.Helper()
	s := supervisor(t, true)
	g := &fakeGuard{}
	s.Guard = g
	s.TunName = func() string { return "utun9" }
	s.RecoverAfter = []time.Duration{20 * time.Millisecond}
	return s, g
}

func protected(name string, revision int64) Request {
	req := request(name, revision)
	req.Protect = true
	return req
}

// kill makes the fake core die the way a crash would.
func kill(s *Supervisor) {
	_, _ = s.delay(Request{Op: OpDelay, Server: request("die-now", 0).Server})
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("did not happen: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestGuardFollowsTheTunnel(t *testing.T) {
	s, g := guarded(t)
	if err := s.do(request("first", 1)); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Guard != GuardIPv6 || g.view().full || g.view().tun != "utun9" {
		t.Fatalf("without protect only IPv6 is closed: %+v, %v", st, g.view().log)
	}
	if err := s.do(protected("first", 2)); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Guard != GuardFull || st.GuardProblem != "" || !g.Holding() {
		t.Fatalf("got %+v, %v", st, g.view().log)
	}
	s.Stop()
	if st := s.Status(); st.Guard != "" || g.view().on {
		t.Fatalf("the guard must come off with the tunnel: %+v, %v", st, g.view().log)
	}
}

func TestACoreThatDiesUnderAFullGuardLeavesTheHostBlocked(t *testing.T) {
	s, g := guarded(t)
	// No recovery in this test: see what is true while there is none.
	s.RecoverAfter = []time.Duration{}
	if err := s.do(protected("first", 1)); err != nil {
		t.Fatal(err)
	}
	kill(s)
	waitFor(t, "blocked", func() bool { return s.Status().Blocked })
	st := s.Status()
	if st.Running || st.Captured || st.Server != "first" || !g.Holding() || g.view().tun != "" {
		t.Fatalf("got %+v, %v", st, g.view().log)
	}
	// Turning it off is what opens the host again.
	s.Stop()
	if st := s.Status(); st.Blocked || g.view().on {
		t.Fatalf("got %+v, %v", st, g.view().log)
	}
}

func TestACoreThatDiesUnderAFullGuardIsBroughtBack(t *testing.T) {
	s, g := guarded(t)
	if err := s.do(protected("first", 1)); err != nil {
		t.Fatal(err)
	}
	kill(s)
	// Right after the kill the status is still that of the core that died: the
	// guard went on with it, holds alone, and goes on again with the next one.
	waitFor(t, "the core is back", func() bool {
		st := s.Status()
		return len(g.view().log) >= 3 && st.Running && !st.Blocked
	})
	if st := s.Status(); st.Server != "first" || st.Guard != GuardFull || !g.Holding() || g.view().tun != "utun9" {
		t.Fatalf("got %+v, %v", st, g.view().log)
	}
	// The guard never came off in between.
	for _, entry := range g.view().log {
		if entry == "release" {
			t.Fatalf("the guard was released on the way: %v", g.view().log)
		}
	}
}

func TestACoreThatDiesWithoutProtectTurnsEverythingOff(t *testing.T) {
	s, g := guarded(t)
	if err := s.do(request("first", 1)); err != nil {
		t.Fatal(err)
	}
	kill(s)
	waitFor(t, "off", func() bool { return !s.Status().Running })
	time.Sleep(60 * time.Millisecond) // a recovery, if one was started, would have run
	if st := s.Status(); st.Blocked || st.Running || g.view().on {
		t.Fatalf("got %+v, %v", st, g.view().log)
	}
}

func TestAGuardThatCutsTheCoreOffIsLoosened(t *testing.T) {
	s, g := guarded(t)
	if err := s.do(protected("cut-by-guard", 1)); err != nil {
		t.Fatal(err)
	}
	st := s.Status()
	if !st.Running || st.Guard != GuardIPv6 || st.GuardProblem == "" || g.view().full {
		t.Fatalf("got %+v, %v", st, g.view().log)
	}
}

func TestADeadServerIsNotBlamedOnTheGuard(t *testing.T) {
	s, g := guarded(t)
	if err := s.do(protected("no-answer", 1)); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Guard != GuardFull || st.GuardProblem != "" || !g.Holding() {
		t.Fatalf("got %+v, %v", st, g.view().log)
	}
}

func TestAGuardLeftByADeadHelperKeepsTheHostBlocked(t *testing.T) {
	s, g := guarded(t)
	g.on, g.full = true, true
	s.Init()
	if st := s.Status(); !st.Blocked || st.Running {
		t.Fatalf("got %+v", st)
	}
	if err := s.do(protected("first", 1)); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Blocked || !st.Running {
		t.Fatalf("connecting must end the block: %+v", st)
	}
}

// fakeProxy is the system proxy as the tests see it.
type fakeProxy struct {
	mu   sync.Mutex
	port int
	log  []string
}

func (p *fakeProxy) Set(port int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.port = port
	p.log = append(p.log, fmt.Sprintf("set %d", port))
	return nil
}

func (p *fakeProxy) Clear() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.port != 0 {
		p.log = append(p.log, "clear")
	}
	p.port = 0
	return nil
}

func (p *fakeProxy) current() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.port
}

func withModes(t *testing.T) (*Supervisor, *fakeGuard, *fakeProxy) {
	t.Helper()
	s, g := guarded(t)
	p := &fakeProxy{}
	s.SystemProxy = p
	s.HomeDir = t.TempDir()
	s.Listening = func(int) bool { return true }
	s.PortFree = func(int) bool { return true }
	return s, g, p
}

func inMode(mode string, port int, revision int64) Request {
	req := protected("first", revision)
	req.Mode, req.Port = mode, port
	return req
}

func TestTheProxyModesTouchOnlyWhatTheyPromise(t *testing.T) {
	s, g, p := withModes(t)
	if err := s.do(inMode(ModeProxy, 7890, 1)); err != nil {
		t.Fatal(err)
	}
	st := s.Status()
	if !st.Running || !st.Captured || st.Mode != ModeProxy || st.Port != 7890 || st.Guard != "" || g.view().on || p.current() != 0 {
		t.Fatalf("a plain proxy changes nothing in the system: %+v, %v, %v", st, g.view().log, p.log)
	}
	pid := s.core.Process.Pid

	// The same core serves the system mode: only the system setting changes.
	if err := s.do(inMode(ModeSystem, 7890, 2)); err != nil {
		t.Fatal(err)
	}
	if st = s.Status(); st.Mode != ModeSystem || p.current() != 7890 || s.core.Process.Pid != pid {
		t.Fatalf("got %+v, %v", st, p.log)
	}
	if err := s.do(inMode(ModeProxy, 7890, 3)); err != nil {
		t.Fatal(err)
	}
	if p.current() != 0 || s.core.Process.Pid != pid {
		t.Fatalf("leaving the system mode must put the system proxy back: %v", p.log)
	}

	// The tunnel needs another core, and brings the guard.
	if err := s.do(inMode(ModeTUN, 7890, 4)); err != nil {
		t.Fatal(err)
	}
	if st = s.Status(); st.Mode != ModeTUN || st.Guard != GuardFull || s.core.Process.Pid == pid {
		t.Fatalf("got %+v, %v", st, g.view().log)
	}
	// And back: the guard comes off with the tunnel.
	if err := s.do(inMode(ModeSystem, 7890, 5)); err != nil {
		t.Fatal(err)
	}
	if st = s.Status(); st.Mode != ModeSystem || st.Guard != "" || g.view().on || p.current() != 7890 {
		t.Fatalf("got %+v, %v, %v", st, g.view().log, p.log)
	}
	s.Stop()
	if p.current() != 0 {
		t.Fatalf("stopping must put the system proxy back: %v", p.log)
	}
}

func TestACoreThatDiesInTheSystemModeWithoutProtectFreesTheSystem(t *testing.T) {
	s, _, p := withModes(t)
	req := inMode(ModeSystem, 7890, 1)
	req.Protect = false
	if err := s.do(req); err != nil {
		t.Fatal(err)
	}
	kill(s)
	waitFor(t, "off", func() bool { return !s.Status().Running })
	time.Sleep(60 * time.Millisecond) // a recovery, if one was started, would have run
	if st := s.Status(); st.Blocked || st.Running || p.current() != 0 {
		t.Fatalf("the system must not be left pointing at a dead port: %+v, %v", st, p.log)
	}
}

func TestACoreThatDiesInTheSystemModeUnderProtectKeepsTheSystemProxy(t *testing.T) {
	s, _, p := withModes(t)
	s.RecoverAfter = []time.Duration{}
	if err := s.do(inMode(ModeSystem, 7890, 1)); err != nil {
		t.Fatal(err)
	}
	kill(s)
	waitFor(t, "blocked", func() bool { return s.Status().Blocked })
	if st := s.Status(); st.Running || st.Mode != ModeSystem || p.current() != 7890 {
		t.Fatalf("programs must stop, not go out directly: %+v, %v", st, p.log)
	}

	// A helper that starts anew finds the mark and stays blocked.
	again := &Supervisor{CorePath: s.CorePath, Captured: s.Captured, SystemProxy: p, HomeDir: s.HomeDir}
	again.Init()
	if st := again.Status(); !st.Blocked || st.Mode != ModeSystem || p.current() != 7890 {
		t.Fatalf("got %+v, %v", st, p.log)
	}

	s.Stop()
	if st := s.Status(); st.Blocked || p.current() != 0 {
		t.Fatalf("turning it off frees the system: %+v, %v", st, p.log)
	}
	fresh := &Supervisor{CorePath: s.CorePath, Captured: s.Captured, SystemProxy: p, HomeDir: s.HomeDir}
	fresh.Init()
	if st := fresh.Status(); st.Blocked {
		t.Fatalf("nothing is kept after it was turned off: %+v", st)
	}
}

func TestACoreThatDiesInTheSystemModeUnderProtectIsBroughtBack(t *testing.T) {
	s, _, p := withModes(t)
	if err := s.do(inMode(ModeSystem, 7890, 1)); err != nil {
		t.Fatal(err)
	}
	kill(s)
	waitFor(t, "the core is back", func() bool { st := s.Status(); return st.Running && !st.Blocked })
	if st := s.Status(); st.Mode != ModeSystem || p.current() != 7890 {
		t.Fatalf("got %+v, %v", st, p.log)
	}
	for _, entry := range p.log {
		if entry == "clear" {
			t.Fatalf("the system proxy was cleared on the way: %v", p.log)
		}
	}
}

func TestLeavingABlockedTunnelForAProxyModeTakesTheGuardOff(t *testing.T) {
	s, g, p := withModes(t)
	s.RecoverAfter = []time.Duration{}
	if err := s.do(inMode(ModeTUN, 7890, 1)); err != nil {
		t.Fatal(err)
	}
	kill(s)
	waitFor(t, "blocked", func() bool { return s.Status().Blocked })
	if err := s.do(inMode(ModeSystem, 7890, 2)); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); !st.Running || st.Blocked || st.Guard != "" || g.view().on || p.current() != 7890 {
		t.Fatalf("got %+v, %v, %v", st, g.view().log, p.log)
	}
}

func TestTheLocalPortIsChecked(t *testing.T) {
	s, _, _ := withModes(t)
	for _, req := range []Request{inMode(ModeProxy, 0, 1), inMode(ModeSystem, 80, 1), inMode(ModeTUN, 70000, 1), inMode("else", 7890, 1), inMode("", 7890, 1)} {
		if err := s.do(req); err == nil {
			t.Errorf("mode %q with port %d must be refused", req.Mode, req.Port)
		}
	}
	s.PortFree = func(int) bool { return false }
	err := s.do(inMode(ModeProxy, 7890, 2))
	if err == nil || !strings.Contains(err.Error(), "taken") {
		t.Fatalf("got %v", err)
	}
	if st := s.Status(); st.Running {
		t.Fatalf("got %+v", st)
	}
}

func TestAPortThatDoesNotOpenMeansNotConnected(t *testing.T) {
	s, _, p := withModes(t)
	s.Listening = func(int) bool { return false }
	err := s.do(inMode(ModeSystem, 7890, 1))
	if err == nil || !strings.Contains(err.Error(), "port did not open") {
		t.Fatalf("got %v", err)
	}
	if st := s.Status(); st.Running || p.current() != 0 {
		t.Fatalf("got %+v, %v", st, p.log)
	}
}

func TestStats(t *testing.T) {
	s := supervisor(t, true)
	if _, err := s.stats(); err == nil {
		t.Fatal("with nothing running there are no numbers")
	}
	if err := s.do(request("first", 1)); err != nil {
		t.Fatal(err)
	}
	stats, err := s.stats()
	if err != nil || stats.Down != 1000 || len(stats.Connections) != 1 || stats.Connections[0].Host != "example.org" {
		t.Fatalf("got %+v, %v", stats, err)
	}
}

func TestExit(t *testing.T) {
	s := supervisor(t, true)
	if _, err := s.exit(Request{}); err == nil {
		t.Fatal("with nothing running there is no exit")
	}
	if err := s.do(request("first", 1)); err != nil {
		t.Fatal(err)
	}
	exit, err := s.exit(Request{})
	if err != nil || exit.IP != "203.0.113.7" || exit.Country != "NL" {
		t.Fatalf("got %+v, %v", exit, err)
	}
	// Another server is asked about through the running core.
	if exit, err := s.exit(Request{Server: request("other", 2).Server}); err != nil || exit.Country != "DE" {
		t.Fatalf("got %+v, %v", exit, err)
	}
	// A server the helper would not run is not given to the core either.
	bad := request("other", 2).Server
	bad.Proxy = map[string]any{"name": bad.Name, "type": "nonsense", "server": "x", "port": 1}
	if _, err := s.exit(Request{Server: bad}); err == nil {
		t.Fatal("a server outside the allow-list went to the core")
	}
}

func TestAHelperThatLeavesKeepsAFullGuard(t *testing.T) {
	s, g := guarded(t)
	if err := s.do(protected("first", 1)); err != nil {
		t.Fatal(err)
	}
	s.Leave()
	if st := s.Status(); st.Running || !g.Holding() || g.view().tun != "" {
		t.Fatalf("got %+v, %v", st, g.view().log)
	}
	// The helper started after it, as on an upgrade, finds the host closed.
	next := supervisor(t, true)
	next.Guard = g
	next.Init()
	if st := next.Status(); !st.Blocked || st.Guard != GuardFull {
		t.Fatalf("got %+v", st)
	}

	// Without protect nothing was promised, and nothing stays.
	s, g = guarded(t)
	if err := s.do(request("first", 1)); err != nil {
		t.Fatal(err)
	}
	s.Leave()
	if g.view().on {
		t.Fatalf("got %v", g.view().log)
	}
}

// An app that starts again in its own place, as after an upgrade, leaves a
// protected system proxy pointed at the port; the next one finds it blocked.
func TestLeavingKeepsAProtectedSystemProxy(t *testing.T) {
	s, _, p := withModes(t)
	if err := s.do(inMode(ModeSystem, 7890, 1)); err != nil {
		t.Fatal(err)
	}
	s.Leave()
	if st := s.Status(); st.Running || p.current() != 7890 {
		t.Fatalf("got %+v, %v", st, p.log)
	}
	next := &Supervisor{SystemProxy: p, HomeDir: s.HomeDir}
	next.Init()
	if st := next.Status(); !st.Blocked || st.Mode != ModeSystem || p.current() != 7890 {
		t.Fatalf("got %+v, %v", st, p.log)
	}
	// Leaving again, blocked from before, keeps it as well.
	next.Leave()
	if p.current() != 7890 {
		t.Fatalf("got %v", p.log)
	}

	// Without protect it is put back.
	s, _, p = withModes(t)
	req := inMode(ModeSystem, 7890, 1)
	req.Protect = false
	if err := s.do(req); err != nil {
		t.Fatal(err)
	}
	s.Leave()
	if p.current() != 0 {
		t.Fatalf("got %v", p.log)
	}
}

// presentGuard can tell whether its rules are loaded.
type presentGuard struct{ *fakeGuard }

func (g presentGuard) Present() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.on
}

func TestAGuardRemovedBySomethingElseIsPutBack(t *testing.T) {
	s, g := guarded(t)
	s.Guard = presentGuard{g}
	s.RecoverAfter = []time.Duration{}
	if err := s.do(protected("first", 1)); err != nil {
		t.Fatal(err)
	}
	s.Reassert()
	engaged := len(g.view().log)
	s.Reassert()
	if len(g.view().log) != engaged {
		t.Fatalf("rules in place are left alone: %v", g.view().log)
	}
	// A reload of the firewall drops the table.
	g.mu.Lock()
	g.on, g.full = false, false
	g.mu.Unlock()
	s.Reassert()
	if v := g.view(); !v.on || !v.full || v.tun != "utun9" {
		t.Fatalf("got %v", v.log)
	}
	// Blocked after the core died, the rules come back without the device.
	kill(s)
	waitFor(t, "blocked", func() bool { return s.Status().Blocked })
	g.mu.Lock()
	g.on, g.full = false, false
	g.mu.Unlock()
	s.Reassert()
	if v := g.view(); !v.on || !v.full || v.tun != "" {
		t.Fatalf("got %v", v.log)
	}
	// A transient Reassert failure sets GuardProblem; a subsequent success clears it.
	g.mu.Lock()
	g.on, g.full, g.engageErr = false, false, fmt.Errorf("busy")
	g.mu.Unlock()
	s.Reassert()
	if s.Status().GuardProblem == "" {
		t.Fatal("expected GuardProblem after failed Reassert")
	}
	g.mu.Lock()
	g.engageErr = nil
	g.mu.Unlock()
	s.Reassert()
	if p := s.Status().GuardProblem; p != "" {
		t.Fatalf("GuardProblem stayed %q after Reassert recovered", p)
	}
	// Shutdown refuses further applies.
	s.Shutdown(false)
	if err := s.do(protected("second", 2)); err == nil {
		t.Fatal("expected apply after Shutdown to fail")
	}
	s.Reassert()
	if g.view().on {
		t.Fatalf("got %v", g.view().log)
	}
}

func TestOnlyIfRunningDoesNotStartStoppedCore(t *testing.T) {
	s := supervisor(t, true)
	req := request("first", 10)
	req.OnlyIfRunning = true
	if err := s.do(req); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Running {
		t.Fatalf("OnlyIfRunning started a stopped core: %+v", st)
	}
}

// shareTarget is a made-up shared interface.
func shareTarget(name, prefix string) ShareTarget {
	return ShareTarget{Interface: name, Prefix: netip.MustParsePrefix(prefix)}
}

// sharing is a guarded supervisor whose system shares on what found returns.
func sharing(t *testing.T) (*Supervisor, *fakeGuard, *sharedFinder) {
	t.Helper()
	s, g := guarded(t)
	f := &sharedFinder{targets: []ShareTarget{shareTarget("bridge104", "192.168.2.0/24")}}
	s.DetectShared = f.find
	return s, g, f
}

// sharedFinder stands in for the search of shared interfaces.
type sharedFinder struct {
	mu      sync.Mutex
	targets []ShareTarget
	calls   int
	during  func()
	err     error
}

func (f *sharedFinder) find() ([]ShareTarget, error) {
	f.mu.Lock()
	f.calls++
	targets, during, err := append([]ShareTarget(nil), f.targets...), f.during, f.err
	f.mu.Unlock()
	if during != nil {
		during()
	}
	return targets, err
}

func (f *sharedFinder) set(targets ...ShareTarget) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.targets = targets
}

func (f *sharedFinder) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func shared(name string, revision int64) Request {
	req := protected(name, revision)
	req.Share = true
	return req
}

func TestASharedTunnelEngagesTheGuardWithItsTargets(t *testing.T) {
	s, g, _ := sharing(t)
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	v := g.view()
	if !v.opts.Share || v.opts.TUN != "utun9" || !v.opts.Full || len(v.opts.Targets) != 1 || v.opts.Targets[0].Interface != "bridge104" {
		t.Fatalf("got %+v", v.opts)
	}
	st := s.Status()
	if !st.Share || len(st.ShareTargets) != 1 || st.ShareTargets[0] != "bridge104 (192.168.2.0/24)" || st.ShareProblem != "" {
		t.Fatalf("got %+v", st)
	}
	// Outside the tunnel sharing is nothing.
	req := shared("first", 2)
	req.Mode, req.Port = ModeProxy, 17893
	s.PortFree, s.Listening = func(int) bool { return true }, func(int) bool { return true }
	if err := s.do(req); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Share || len(st.ShareTargets) != 0 {
		t.Fatalf("got %+v", st)
	}
}

func TestSharingIsKeptThroughTheSelfTest(t *testing.T) {
	s, g, _ := sharing(t)
	if err := s.do(shared("cut-by-guard", 1)); err != nil {
		t.Fatal(err)
	}
	v := g.view()
	if len(v.log) < 2 {
		t.Fatalf("got %v", v.log)
	}
	for _, entry := range v.log {
		if !strings.Contains(entry, "share=[bridge104 (192.168.2.0/24)]") {
			t.Fatalf("an engage lost sharing: %v", v.log)
		}
	}
	if st := s.Status(); st.Guard != GuardIPv6 || !st.Share {
		t.Fatalf("got %+v", st)
	}
}

func TestSharedDevicesStayBlockedWhenTheCoreDies(t *testing.T) {
	s, g, _ := sharing(t)
	s.RecoverAfter = []time.Duration{}
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	kill(s)
	waitFor(t, "blocked", func() bool { return s.Status().Blocked })
	v := g.view()
	if v.opts.TUN != "" || !v.opts.Full || !v.opts.Share || len(v.opts.Targets) != 1 {
		t.Fatalf("got %+v", v.opts)
	}
	if st := s.Status(); !st.Share || len(st.ShareTargets) != 1 {
		t.Fatalf("got %+v", st)
	}

	// Leaving under a full guard keeps the shared devices closed too.
	s, g, _ = sharing(t)
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	s.Leave()
	if v := g.view(); v.opts.TUN != "" || !v.opts.Full || !v.opts.Share || len(v.opts.Targets) != 1 || !g.Holding() {
		t.Fatalf("got %+v", v.opts)
	}
}

func TestAShareProblemIsToldInTheLanguageAsked(t *testing.T) {
	s, g, _ := sharing(t)
	problem := say.New("the helper is stopping")
	g.mu.Lock()
	g.problem = problem
	g.mu.Unlock()
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.ShareProblem != problem.Error() {
		t.Fatalf("got %+v", st)
	}
	ru := s.Answer(Request{Op: OpStatus, Lang: "ru"}).Status
	if ru.ShareProblem == "" || ru.ShareProblem == problem.Error() || !ru.Share || len(ru.ShareTargets) != 1 {
		t.Fatalf("got %+v", ru)
	}
	// A guard that does not go on is the problem of sharing too.
	g.mu.Lock()
	g.problem, g.engageErr = nil, fmt.Errorf("no firewall")
	g.mu.Unlock()
	if err := s.do(shared("first", 2)); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.ShareProblem != "no firewall" {
		t.Fatalf("got %+v", st)
	}
}

func TestReassertFollowsTheSharedInterfaces(t *testing.T) {
	s, g, f := sharing(t)
	s.RecoverAfter = []time.Duration{}
	// Not shared: nothing is looked for.
	if err := s.do(protected("first", 1)); err != nil {
		t.Fatal(err)
	}
	s.Reassert()
	if n := f.count(); n != 0 {
		t.Fatalf("looked %d times without sharing", n)
	}

	if err := s.do(shared("first", 2)); err != nil {
		t.Fatal(err)
	}
	engaged := len(g.view().log)
	s.Reassert()
	if len(g.view().log) != engaged {
		t.Fatalf("the same interfaces engaged again: %v", g.view().log)
	}
	// The system shares on one more.
	f.set(shareTarget("bridge105", "192.168.3.0/24"), shareTarget("bridge104", "192.168.2.0/24"))
	s.Reassert()
	v := g.view()
	if len(v.log) != engaged+1 || len(v.opts.Targets) != 2 || v.opts.Targets[0].Interface != "bridge104" || v.opts.TUN != "utun9" || !v.opts.Full {
		t.Fatalf("got %+v, %v", v.opts, v.log)
	}
	if st := s.Status(); len(st.ShareTargets) != 2 {
		t.Fatalf("got %+v", st)
	}
	// And stops sharing: the guard lets nobody through.
	f.set()
	s.Reassert()
	if v := g.view(); len(v.opts.Targets) != 0 || !v.opts.Share {
		t.Fatalf("got %+v", v.opts)
	}
	if st := s.Status(); !st.Share || st.ShareTargets == nil || len(st.ShareTargets) != 0 {
		t.Fatalf("got %+v", st)
	}

	// Blocked, the targets follow without the device.
	f.set(shareTarget("bridge104", "192.168.2.0/24"))
	kill(s)
	waitFor(t, "blocked", func() bool { return s.Status().Blocked })
	s.Reassert()
	if v := g.view(); v.opts.TUN != "" || len(v.opts.Targets) != 1 || !v.opts.Full {
		t.Fatalf("got %+v", v.opts)
	}
}

func TestReassertDropsWhatAnOrderOvertook(t *testing.T) {
	s, g, f := sharing(t)
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	f.set(shareTarget("bridge105", "192.168.3.0/24"))
	f.mu.Lock()
	f.during = func() { s.Stop() }
	f.mu.Unlock()
	s.Reassert()
	if v := g.view(); v.on || v.log[len(v.log)-1] != "release" {
		t.Fatalf("a stale search engaged the guard: %v", v.log)
	}
}

func TestReassertDoesNotHoldTheSupervisorWhileLooking(t *testing.T) {
	s, _, f := sharing(t)
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	looking, done := make(chan struct{}), make(chan struct{})
	f.mu.Lock()
	f.during = func() { close(looking); <-done }
	f.mu.Unlock()
	go s.Reassert()
	<-looking
	answered := make(chan struct{})
	go func() { s.Status(); close(answered) }()
	select {
	case <-answered:
	case <-time.After(2 * time.Second):
		t.Fatal("the status waited for the search")
	}
	f.mu.Lock()
	f.during = nil
	f.mu.Unlock()
	close(done)
}

// A search that fails keeps the shared devices where they were, and brings
// back rules that went missing with what they had.
func TestReassertKeepsTheTargetsWhenTheSearchFails(t *testing.T) {
	s, g, f := sharing(t)
	s.Guard = presentGuard{g}
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	engaged := len(g.view().log)
	f.mu.Lock()
	f.targets, f.err = nil, errors.New("ifconfig failed")
	f.mu.Unlock()
	s.Reassert()
	if v := g.view(); len(v.log) != engaged || len(v.opts.Targets) != 1 {
		t.Fatalf("a failed search changed the rules: %+v, %v", v.opts, v.log)
	}
	if st := s.Status(); len(st.ShareTargets) != 1 {
		t.Fatalf("got %+v", st)
	}
	// The firewall drops the rules meanwhile.
	g.mu.Lock()
	g.on, g.full = false, false
	g.mu.Unlock()
	s.Reassert()
	if v := g.view(); !v.on || !v.full || len(v.opts.Targets) != 1 || v.opts.Targets[0].Interface != "bridge104" {
		t.Fatalf("got %+v, %v", v.opts, v.log)
	}
}

// Full rules that cannot be loosened for the test stay, and say why.
func TestAGuardThatCannotBeLoosenedSaysSo(t *testing.T) {
	s, g := guarded(t)
	g.mu.Lock()
	g.looseErr = errors.New("pf is busy")
	g.mu.Unlock()
	if err := s.do(protected("cut-by-guard", 1)); err != nil {
		t.Fatal(err)
	}
	st := s.Status()
	if st.Guard != GuardFull || st.GuardProblem != "pf is busy" || !g.Holding() {
		t.Fatalf("got %+v, %v", st, g.view().log)
	}
}

// Stop disarms sharing before the core exits (while the tunnel device still
// exists), keeping the host guard on until Release.
func TestStopDisarmsSharingBeforeHalt(t *testing.T) {
	s, g := guarded(t)
	s.DetectShared = func() ([]ShareTarget, error) {
		return []ShareTarget{{Interface: "bridge104", Prefix: netip.MustParsePrefix("192.168.2.0/24")}}, nil
	}
	req := protected("one", 1)
	req.Share = true
	if err := s.do(req); err != nil {
		t.Fatal(err)
	}
	s.Stop()
	v := g.view()
	if n := len(v.log); n < 3 || v.log[n-2] != `engage tun="" full=true share=[bridge104 (192.168.2.0/24)]` || v.log[n-1] != "release" {
		t.Fatalf("log = %v", v.log)
	}
	if !v.opts.Share || v.opts.TUN != "" {
		t.Fatalf("expected fail-closed share before halt, got %+v", v.opts)
	}
}

func TestReassertRecoversAfterInitialEngageFailure(t *testing.T) {
	s, g := guarded(t)
	g.mu.Lock()
	g.engageErr = errors.New("pf busy")
	g.mu.Unlock()
	s.DetectShared = func() ([]ShareTarget, error) {
		return []ShareTarget{{Interface: "bridge104", Prefix: netip.MustParsePrefix("192.168.2.0/24")}}, nil
	}
	req := protected("one", 1)
	req.Share = true
	if err := s.do(req); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Guard != "" || st.GuardProblem == "" {
		t.Fatalf("expected empty guard on initial failure, got %+v", st)
	}
	g.mu.Lock()
	g.engageErr = nil
	g.mu.Unlock()
	s.Reassert()
	st := s.Status()
	if st.Guard != GuardFull || st.GuardProblem != "" || len(st.ShareTargets) != 1 {
		t.Fatalf("expected Reassert to recover full guard and share, got %+v", st)
	}
}

func TestStartReassertStopsCleanly(t *testing.T) {
	s := &Supervisor{}
	stop := s.StartReassert()
	stop()
	stop()
}

// The app reads the crash file of the core it runs where the core is told
// to keep its files.
func TestLocalCoreCrashLogIsInTheCoresHome(t *testing.T) {
	home := t.TempDir()
	s := &Supervisor{CorePath: "flint-core", HomeDir: home}
	cmd, err := s.coreCommand(false)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.Index(cmd.Args, "-home")
	if i < 0 || filepath.Dir(LocalCoreCrashLog(home)) != cmd.Args[i+1] {
		t.Fatalf("%v, %s", cmd.Args, LocalCoreCrashLog(home))
	}
}

type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

// A log that cannot be written does not stop the pipe being read, and the
// tail still keeps the end.
func TestCoreOutputIsDrainedWhenTheLogFails(t *testing.T) {
	tail := crash.NewTail(64)
	w := keepDraining{tail, failing{}}
	if n, err := w.Write([]byte("panic: boom\n")); n != 12 || err != nil {
		t.Fatalf("%d, %v", n, err)
	}
	if string(tail.Bytes()) != "panic: boom\n" {
		t.Fatalf("%q", tail.Bytes())
	}
}

// A core that fails by itself before it answers its first config is told
// to Died, though the supervisor gives up on it; a core asked to stop is
// not.
func TestDiedTellsAFailureFromAStop(t *testing.T) {
	s := supervisor(t, true)
	ends := make(chan *os.ProcessState, 4)
	s.Died = func(state *os.ProcessState, _ []byte) { ends <- state }
	if err := s.do(request("die-now", 1)); err == nil {
		t.Fatal("no error")
	}
	select {
	case state := <-ends:
		if state.ExitCode() != 3 {
			t.Fatalf("%v", state)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the early end was not told")
	}
	if err := s.do(request("first", 2)); err != nil {
		t.Fatal(err)
	}
	if err := s.do(Request{Op: OpStop}); err != nil {
		t.Fatal(err)
	}
	select {
	case state := <-ends:
		t.Fatalf("a stop was told as a failure: %v", state)
	case <-time.After(300 * time.Millisecond):
	}
}

// A search that fails with nothing known is a problem to show: a hotspot may
// be on, and nobody would know that its devices are not guarded.
func TestAFailedFirstSearchIsTold(t *testing.T) {
	s, g, f := sharing(t)
	f.targets, f.err = nil, errors.New("nmcli did not answer")
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); !strings.Contains(st.ShareProblem, "nmcli did not answer") {
		t.Fatalf("got %+v", st)
	}
	f.mu.Lock()
	f.targets, f.err = []ShareTarget{shareTarget("bridge104", "192.168.2.0/24")}, nil
	f.mu.Unlock()
	s.Reassert()
	if st := s.Status(); st.ShareProblem != "" || len(g.view().opts.Targets) != 1 {
		t.Fatalf("got %+v, %v", st, g.view().log)
	}
}

// What a failed search did find is guarded, beside what was known.
func TestAFailedSearchKeepsWhatItFound(t *testing.T) {
	s, g, f := sharing(t)
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.targets, f.err = []ShareTarget{shareTarget("wlan1", "10.42.0.0/24")}, errors.New("nmcli did not answer")
	f.mu.Unlock()
	s.Reassert()
	if v := g.view(); len(v.opts.Targets) != 2 {
		t.Fatalf("got %+v", v.opts)
	}
}

// Sharing that could not be set up is tried again after a while.
func TestAShareProblemIsTriedAgain(t *testing.T) {
	s, g, _ := sharing(t)
	g.problem = errors.New("another connection is shared")
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	engaged := len(g.view().log)
	s.Reassert()
	if n := len(g.view().log); n != engaged {
		t.Fatalf("tried again at once: %v", g.view().log)
	}
	g.mu.Lock()
	g.problem = nil
	g.mu.Unlock()
	s.mu.Lock()
	s.shareTried = time.Now().Add(-shareRetry)
	s.mu.Unlock()
	s.Reassert()
	if st := s.Status(); st.ShareProblem != "" || len(g.view().log) != engaged+1 {
		t.Fatalf("got %+v, %v", st, g.view().log)
	}
}

// A helper that starts after one that died under a full guard keeps the
// shared devices closed whenever it loads the rules again.
func TestAHelperStartedAnewKeepsSharedDevicesClosed(t *testing.T) {
	s, g, f := sharing(t)
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	// The rules of a new hotspot are refused: the file names both networks, as
	// either set of rules may be in place when the helper dies.
	f.set(shareTarget("bridge105", "192.168.3.0/24"))
	g.mu.Lock()
	g.engageErr = errors.New("busy")
	g.mu.Unlock()
	s.Reassert()
	// Nor is the new one forgotten when the next search fails.
	f.mu.Lock()
	f.targets, f.err = nil, errors.New("nmcli did not answer")
	f.mu.Unlock()
	s.Reassert()
	f.mu.Lock()
	f.err = nil
	f.mu.Unlock()
	if held, ok := s.loadShareHeld(); !ok || len(held) != 2 {
		t.Fatalf("the file holds %v", held)
	}
	next := &Supervisor{Guard: g, HomeDir: s.HomeDir, DetectShared: f.find, Captured: s.Captured, TunName: s.TunName}
	next.Init()
	if st := next.Status(); !st.Blocked || len(st.ShareTargets) != 2 {
		t.Fatalf("got %+v", st)
	}
	// Refused at the start, the rules are loaded as soon as that works, also
	// when the search does not.
	g.mu.Lock()
	g.engageErr = nil
	g.mu.Unlock()
	f.mu.Lock()
	f.err = errors.New("nmcli did not answer")
	f.mu.Unlock()
	next.Reassert()
	if v := g.view(); v.opts.TUN != "" || !v.opts.Full || len(v.opts.Targets) != 2 {
		t.Fatalf("got %+v", v.opts)
	}
	next.Leave()
	if v := g.view(); !v.opts.Full || !v.opts.Share || len(v.opts.Targets) != 2 {
		t.Fatalf("got %+v", v.opts)
	}
	// Turned off, nothing is held for later.
	next.Stop()
	if _, ok := next.loadShareHeld(); ok {
		t.Fatal("the shared interfaces are still kept")
	}
}

// Sharing is undone before the core makes the device anew, and is back when
// the core refuses the change.
func TestSharingIsUndoneBeforeTheDeviceChanges(t *testing.T) {
	s, g, _ := sharing(t)
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	before := len(g.view().log)
	if err := s.do(protected("refuse-me", 2)); err == nil {
		t.Fatal("the config was not refused")
	}
	log := g.view().log[before:]
	if len(log) != 2 || !strings.HasPrefix(log[0], `engage tun="" full=true share`) || !strings.HasPrefix(log[1], `engage tun="utun9" full=true share`) {
		t.Fatalf("got %v", log)
	}
	if err := s.do(protected("first", 3)); err != nil {
		t.Fatal(err)
	}
	if v := g.view(); v.opts.Share || v.opts.TUN != "utun9" {
		t.Fatalf("got %+v", v.opts)
	}
}

// A search begun before the core was brought back does not undo what the
// guard was engaged with then.
func TestAnOldSearchDoesNotUndoARecovery(t *testing.T) {
	s, g, f := sharing(t)
	f.set()
	if err := s.do(shared("first", 1)); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.during = func() {
		f.mu.Lock()
		f.during, f.targets = nil, []ShareTarget{shareTarget("bridge104", "192.168.2.0/24")}
		f.mu.Unlock()
		s.mu.Lock()
		s.engage(s.last)
		s.mu.Unlock()
	}
	f.mu.Unlock()
	s.Reassert()
	if v := g.view(); len(v.opts.Targets) != 1 {
		t.Fatalf("the old search won: %v", v.log)
	}
}
