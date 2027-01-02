package helper

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flint-proxy/flint/internal/build"
	"github.com/flint-proxy/flint/internal/compile"
	"github.com/flint-proxy/flint/internal/ingest"
	"github.com/flint-proxy/flint/internal/policy"
	"github.com/flint-proxy/flint/internal/say"
	"github.com/flint-proxy/flint/internal/telemetry/crash"
)

// tunPrefix is the address range of the tunnel device the core creates.
var tunPrefix = netip.MustParsePrefix("198.18.0.0/30")

// Supervisor runs at most one core process and answers requests about it.
type Supervisor struct {
	// CorePath is the core binary; it reads frames on stdin and answers on a
	// descriptor of its own.
	CorePath string
	// PickCore, when set, names the core each start runs, asked anew every
	// time: the person's choice, for the proxy modes the app runs. "" or
	// unset is CorePath.
	PickCore func() string
	// Captured reports whether the tunnel device exists; replaced in tests.
	Captured func() bool
	// Resolvers reads the resolvers of the network the host is on; replaced in tests.
	Resolvers func() []string
	// DeviceTimeout is how long to wait for the device after the core accepted
	// a config; zero means eight seconds.
	DeviceTimeout time.Duration
	// Guard keeps traffic from leaving past the tunnel; nil where there is none.
	Guard Guard
	// CoreGID, when not zero, is the group the core runs under, so that the
	// guard can tell its connections from all others.
	CoreGID int
	// TunName finds the tunnel device; replaced in tests.
	TunName func() string
	// SystemProxy sets the proxy of the system; nil where that is not written yet.
	SystemProxy SystemProxy
	// UserUID, when above zero, is the user the core runs as when it needs no
	// privileges: in the proxy modes it has no business being root.
	UserUID int
	// UserSID is the same on Windows: the account the helper serves.
	UserSID string
	// HomeDir is where the core keeps its files; empty means StateDir.
	HomeDir string
	// Listening reports whether the local port answers; replaced in tests.
	Listening func(port int) bool
	// PortFree reports whether the local port can be taken; replaced in tests.
	PortFree func(port int) bool
	// RecoverAfter are the waits before each try to bring back a core that
	// died under a full guard; nil means the default.
	RecoverAfter []time.Duration
	// Log takes the output of the cores; nil means stderr, where launchd
	// writes it to the log file. A Windows service has no stderr.
	Log io.Writer
	// TunnelOnly: the helper runs the tunnel alone; the app runs the other
	// modes itself, and a second core on the same port would only fight it.
	TunnelOnly bool
	// AfterTunnel, when set, removes what a core of the tunnel may leave
	// behind; it is called whenever such a core has ended.
	AfterTunnel func() error
	// ResumePath, when set, is where Leave puts the tunnel that runs for the
	// supervisor started next to bring back (ResumeFile).
	ResumePath string
	// OnExit, when set, is called when a core exits and nothing remains active.
	OnExit func()
	// DetectShared finds the interfaces the system shares its connection on;
	// replaced in tests. Init sets it to detectShared when nil.
	DetectShared func() ([]ShareTarget, error)
	// Died, when set, is told how a core that was not asked to stop ended,
	// with the last of what it wrote, for the record of a crash.
	Died func(state *os.ProcessState, output []byte)

	mu      sync.Mutex
	core    *exec.Cmd
	toCore  io.WriteCloser
	replies *bufio.Reader
	exited  chan struct{}
	// killed is set when halt has to kill the core that runs: its end is
	// then the supervisor's doing, not the core's.
	killed *atomic.Bool
	status Status
	// directDNS is what Resolvers gave when the core was started. It is read
	// only then: with the tunnel up the system resolver is the core itself.
	directDNS []string
	// last is the request that runs, or ran when the core died.
	last Request
	// lastTargets are the shared interfaces the guard was last engaged with.
	lastTargets []ShareTarget
	// engaged counts the engages for what runs: a search begun before the
	// last one says nothing about it.
	engaged int
	// stale: the rules in place are not those last asked for, as the firewall
	// refused them, or are of a helper that died. They are loaded again soon.
	stale bool
	// shareTried is when the guard was last asked to share.
	shareTried time.Time
	// lang is the language of the last apply, given to a core when it starts.
	lang string
	// orders counts what the user asked for; a recovery started before the
	// latest order gives up.
	orders int
	// guardProven: the full guard was seen to let the core through.
	guardProven bool
	// inited: Init has run. stopping: the process is shutting down.
	inited, stopping bool
	// closeAfterStart releases what only the start of a core needed.
	closeAfterStart func()
	// started is the program of the core that runs, or ran last.
	started string
}

// corePath is the core the next start runs.
func (s *Supervisor) corePath() string {
	if s.PickCore != nil {
		if path := s.PickCore(); path != "" {
			return path
		}
	}
	return s.CorePath
}

// Serve answers requests until the listener is closed.
func (s *Supervisor) Serve(l net.Listener) error {
	s.Init()
	for {
		conn, err := l.Accept()
		if err != nil {
			return err
		}
		go s.handle(conn)
	}
}

// Init prepares the supervisor and recovers any state left by a previous run.
// Safe to call before Serve so signal handlers never race against startup.
func (s *Supervisor) Init() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inited {
		return
	}
	s.inited = true
	if s.Captured == nil {
		s.Captured = tunPresent
	}
	if s.Resolvers == nil {
		s.Resolvers = systemResolvers
	}
	if s.TunName == nil {
		s.TunName = tunName
	}
	if s.Listening == nil {
		s.Listening = portAnswers
	}
	if s.PortFree == nil {
		s.PortFree = portFree
	}
	if s.HomeDir == "" {
		s.HomeDir = StateDir()
	}
	if s.DetectShared == nil {
		s.DetectShared = detectShared
	}
	s.afterTunnel()
	// What is found at start was left by a helper that died while something
	// ran. What protection held stays held: the person turned it on and
	// nothing took it off. The rest is put back.
	if s.Guard != nil {
		if s.Guard.Holding() {
			log.Printf("a full guard is in place from before: staying blocked until told otherwise")
			s.status = Status{Blocked: true, Mode: ModeTUN, Guard: GuardFull}
			if targets, ok := s.loadShareHeld(); ok {
				// The shared devices stay closed with the host.
				s.last.Share, s.lastTargets = true, targets
				s.status.Share, s.status.ShareTargets = true, shareLabels(targets)
				// Loaded anew: this guard then knows what it holds, and the
				// device of the dead core is let through no more. The file
				// holds no less than the rules did.
				if err := s.Guard.Engage(s.blockedOptions()); err != nil {
					log.Printf("guard: %v", err)
					s.stale = true
				}
			}
		} else {
			s.release()
		}
	}
	if s.SystemProxy != nil {
		if _, err := os.Stat(s.keepPath()); err == nil && !s.status.Blocked {
			log.Printf("the system proxy is kept from before: staying blocked until told otherwise")
			s.status = Status{Blocked: true, Mode: ModeSystem}
		} else {
			s.clearProxy()
		}
	}
	if req, ok := s.takeResume(); ok {
		if err := s.check(req); err != nil {
			log.Printf("the tunnel left from before is not brought back: %v", err)
		} else {
			s.last = req
			s.lang = req.Lang
			if s.status.Blocked {
				s.status.Server, s.status.Policy = req.Server.Name, req.Policy
			}
			go s.bringBack(req, s.orders)
		}
	}
}

// keepPath is a mark that the system proxy is to stay set when the core is
// gone. It is a file so that a helper that starts anew knows it too.
func (s *Supervisor) keepPath() string {
	return filepath.Join(s.HomeDir, "system-proxy.keep")
}

func (s *Supervisor) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Minute))
	var req Request
	if err := json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&req); err != nil {
		return
	}
	_ = json.NewEncoder(conn).Encode(s.Answer(req))
}

// Answer handles one request: what a connection to the helper gets, and what
// the app gets from the supervisor it runs itself.
func (s *Supervisor) Answer(req Request) Response {
	var resp Response
	var err error
	switch req.Op {
	case OpDelay:
		resp.Delay, err = s.delay(req)
	case OpStats:
		resp.Stats, err = s.stats()
	case OpExit:
		resp.Exit, err = s.exit(req)
	case OpClose:
		err = s.closeConnection(req.ID)
	default:
		err = s.do(req)
	}
	if err != nil {
		resp.Error = say.In(req.Lang, err)
	}
	resp.Status = s.Status()
	if resp.Status.guardErr != nil {
		resp.Status.GuardProblem = say.In(req.Lang, resp.Status.guardErr)
	}
	if resp.Status.shareErr != nil {
		resp.Status.ShareProblem = say.In(req.Lang, resp.Status.shareErr)
	}
	return resp
}

func (s *Supervisor) do(req Request) error {
	switch req.Op {
	case OpStatus:
		return nil
	case OpStop:
		s.Stop()
		return nil
	case OpApply:
		return s.apply(req)
	}
	return say.Errorf("unknown operation %q", req.Op)
}

// Status is the current state.
func (s *Supervisor) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	if st.Mode == ModeTUN {
		st.Captured = st.Running && s.Captured()
	} else {
		st.Captured = st.Running && s.Listening(st.Port)
	}
	st.Version, st.Build = Version, build.Version
	if st.guardErr != nil {
		st.GuardProblem = st.guardErr.Error()
	}
	if st.shareErr != nil {
		st.ShareProblem = st.shareErr.Error()
	}
	path := s.corePath()
	if st.Running && s.started != "" {
		path = s.started
	}
	st.Core = identify(path)
	return st
}

func (s *Supervisor) apply(req Request) error {
	if err := s.check(req); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return say.New("the helper is stopping")
	}
	if req.OnlyIfRunning && !active(s.status) {
		return nil
	}
	s.orders++
	// A core started for this request answers in its language.
	s.lang = req.Lang
	return s.run(req)
}

// check refuses a request to run that is not whole or not valid.
func (s *Supervisor) check(req Request) error {
	if err := ingest.Check(req.Server); err != nil {
		return err
	}
	if err := policy.Check(req.Rules); err != nil {
		return say.Errorf("the routing policy was refused: %w", err)
	}
	// The mode is always said: a request that forgot it must not end up
	// capturing the whole machine.
	switch req.Mode {
	case ModeTUN:
		if req.Port != 0 && (req.Port < 1024 || req.Port > 65535) {
			return say.Errorf("the local port must be between 1024 and 65535, not %d", req.Port)
		}
	case ModeSystem, ModeProxy:
		if s.TunnelOnly {
			return say.New("the helper runs the tunnel only: the local port and the system proxy run inside the Flint app")
		}
		if req.Port < 1024 || req.Port > 65535 {
			return say.Errorf("the local port must be between 1024 and 65535, not %d", req.Port)
		}
	case "":
		return say.New("the request does not say the mode")
	default:
		return say.Errorf("unknown mode %q", req.Mode)
	}
	if req.Auth != "" {
		if err := compile.CheckAuth(req.Auth); err != nil {
			return err
		}
	}
	if req.DNS != "" {
		if err := compile.CheckDNS(req.DNS); err != nil {
			return err
		}
	}
	return nil
}

// run starts the core with the request, or moves a running core to it.
// Caller holds mu.
func (s *Supervisor) run(req Request) error {
	if s.core != nil && req.Revision < s.status.Revision {
		return say.New("a newer choice is already applied")
	}
	tunnel := req.Mode == ModeTUN
	if req.Mode == ModeSystem && s.SystemProxy == nil {
		return say.New("setting the system proxy is not supported on this system yet")
	}
	// The tunnel needs a core with root's rights, the proxy modes one without:
	// neither can become the other, so the running one ends first.
	if s.core != nil && tunnel != (s.status.Mode == ModeTUN) {
		s.halt()
		s.release()
		s.clearProxy()
		s.status = Status{}
	}
	fresh := s.core == nil
	if req.Port != 0 && (fresh || req.Port != s.status.Port) && !s.PortFree(req.Port) {
		return say.Errorf("the local port %d is taken by another program; choose another in the settings", req.Port)
	}
	if fresh && s.Resolvers != nil {
		s.directDNS = s.Resolvers()
	}
	config, err := compile.Config(compile.Input{
		Server:    req.Server,
		Policy:    policy.Policy{Name: req.Policy, Rules: req.Rules},
		TUN:       tunnel,
		LocalPort: req.Port,
		OS:        runtime.GOOS,
		DirectDNS: s.directDNS,
		LAN:       req.LAN,
		Auth:      req.Auth,
		RemoteDNS: req.DNS,
		Share:     tunnel && req.Share,
	})
	if err != nil {
		return err
	}
	if fresh {
		if err := s.start(tunnel); err != nil {
			return err
		}
	}
	// Without sharing the device has another MTU, so the core makes it anew:
	// what was set up on the one there is now is undone while it is there.
	disarmed := !fresh && tunnel && s.last.Share && !req.Share && s.Guard != nil && len(s.lastTargets) > 0
	if disarmed {
		s.disarmShare()
	}
	if _, err := s.send(FrameConfig, config); err != nil {
		if fresh {
			s.giveUp()
		} else if disarmed && s.core != nil {
			s.engage(s.last)
		}
		// A running core that refused the config keeps the one it had.
		return err
	}

	// The core reports success before the device or the port exists; wait for
	// the thing itself, since only it means traffic can go through.
	ready, missing := s.Captured, say.New("the tunnel device did not appear")
	if !tunnel {
		ready, missing = func() bool { return s.Listening(req.Port) }, say.New("the local port did not open")
	}
	wait := s.DeviceTimeout
	if wait == 0 {
		wait = 8 * time.Second
	}
	deadline := time.Now().Add(wait)
	for !ready() {
		if time.Now().After(deadline) {
			s.giveUp()
			return say.Errorf("the core started but %w; see the helper log", missing)
		}
		time.Sleep(100 * time.Millisecond)
	}

	// The system is told about the port only once the port answers.
	if req.Mode == ModeSystem {
		if err := s.SystemProxy.Set(req.Port); err != nil {
			s.giveUp()
			return say.Errorf("the system proxy was not set: %w", err)
		}
		if req.Protect {
			_ = os.WriteFile(s.keepPath(), nil, 0o600)
		} else {
			_ = os.Remove(s.keepPath())
		}
	} else {
		s.clearProxy()
	}
	if !tunnel {
		// A guard that held the host closed after a tunnel died has no place
		// in a proxy mode: it would cut this core off as well.
		s.release()
	}

	since := s.status.Since
	if fresh {
		since = time.Now()
	}
	s.status = Status{Running: true, Mode: req.Mode, Port: req.Port, LAN: req.LAN, Server: req.Server.Name, Policy: req.Policy, Revision: req.Revision, Since: since, Share: tunnel && req.Share}
	s.last = req
	if tunnel {
		// The guard goes on before anyone is told the tunnel is up.
		s.engage(req)
	}
	return nil
}

// clearProxy puts the system proxy back as it was. Caller holds mu.
func (s *Supervisor) clearProxy() {
	if s.SystemProxy == nil {
		return
	}
	_ = os.Remove(s.keepPath())
	if err := s.SystemProxy.Clear(); err != nil {
		log.Printf("system proxy: %v", err)
	}
}

// giveUp ends a core that did not come up. A full guard that was holding
// stays: a failed try to reconnect must not open what was closed.
func (s *Supervisor) giveUp() {
	s.halt()
	if was := s.status; was.Blocked {
		s.status = Status{Blocked: true, Mode: was.Mode, Port: was.Port, Guard: was.Guard, Server: was.Server, Policy: was.Policy, Share: was.Share, ShareTargets: was.ShareTargets}
		return
	}
	s.clearProxy()
	s.release()
	s.status = Status{}
}

// engage puts the guard on for what runs now. A guard that does not go on
// does not stop the tunnel: the status says what protection there is.
// Caller holds mu.
func (s *Supervisor) engage(req Request) {
	if s.Guard == nil {
		return
	}
	tun := s.TunName()
	var targets []ShareTarget
	var detectErr error
	if req.Share && s.DetectShared != nil {
		var found []ShareTarget
		found, detectErr = s.DetectShared()
		targets = s.knownTargets(found, detectErr)
	}
	opts := GuardOptions{TUN: tun, CoreGID: s.CoreGID, Full: req.Protect, Share: req.Share, Targets: targets}
	if req.Share {
		s.keepShareHeld(mergeTargets(targets, s.lastTargets))
	}
	before := s.lastTargets
	failed := s.engageGuard(req, opts)
	s.lastTargets, s.shareTried = targets, time.Now()
	s.engaged++
	if failed == nil {
		s.stale = false
		if req.Share {
			s.keepShareHeld(targets)
		} else {
			s.dropShareHeld()
		}
	} else {
		// The rules of before may still be in place.
		s.stale = true
		s.lastTargets = mergeTargets(targets, before)
	}
	s.status.ShareTargets, s.status.shareErr = nil, nil
	if req.Share {
		s.status.ShareTargets = shareLabels(targets)
		s.status.shareErr = s.shareProblem()
		if failed != nil {
			s.status.shareErr = failed
		} else if s.status.shareErr == nil {
			s.status.shareErr = notLookedUp(targets, detectErr)
		}
	}
}

// knownTargets is what to guard after a search: what it found and, when it
// failed, also what was guarded before, so that a hotspot that is still on is
// not let out by a moment of trouble. Caller holds mu.
func (s *Supervisor) knownTargets(found []ShareTarget, err error) []ShareTarget {
	if err == nil {
		return sortTargets(found)
	}
	log.Printf("share: the shared interfaces could not be read: %v", err)
	return mergeTargets(found, s.lastTargets)
}

// mergeTargets is now, and those of before on other interfaces.
func mergeTargets(now, before []ShareTarget) []ShareTarget {
	all := append([]ShareTarget(nil), now...)
	for _, was := range before {
		if !slices.ContainsFunc(all, func(t ShareTarget) bool { return t.Interface == was.Interface }) {
			all = append(all, was)
		}
	}
	return sortTargets(all)
}

// notLookedUp is the problem of a search that failed with nothing to guard:
// devices may be connected, and nobody knows of them.
func notLookedUp(targets []ShareTarget, err error) error {
	if err == nil || len(targets) > 0 {
		return nil
	}
	return say.Errorf("the shared networks could not be looked up: %w", err)
}

// disarmShare undoes sharing and keeps the shared devices closed, while the
// device of the tunnel is still there. Caller holds mu.
func (s *Supervisor) disarmShare() {
	if err := s.Guard.Engage(GuardOptions{TUN: "", CoreGID: s.CoreGID, Full: s.status.Guard == GuardFull, Share: true, Targets: s.lastTargets}); err != nil {
		log.Printf("guard: %v", err)
	}
}

// shareHeldPath keeps the shared interfaces the guard holds, so that a helper
// started after one that died keeps them closed too. It is written before the
// rules, with what they held and what they will hold: whenever the helper
// dies, it names no less than the rules.
func (s *Supervisor) shareHeldPath() string { return filepath.Join(s.HomeDir, "share-held.json") }

func (s *Supervisor) dropShareHeld() { _ = os.Remove(s.shareHeldPath()) }

func (s *Supervisor) keepShareHeld(targets []ShareTarget) {
	data, err := json.Marshal(targets)
	if err == nil {
		err = writePrivateFile(s.shareHeldPath(), data)
	}
	if err != nil {
		log.Printf("share: %v", err)
	}
}

func (s *Supervisor) loadShareHeld() ([]ShareTarget, bool) {
	data, err := os.ReadFile(s.shareHeldPath())
	if err != nil {
		return nil, false
	}
	var targets []ShareTarget
	if err := json.Unmarshal(data, &targets); err != nil {
		log.Printf("share: %v", err)
		return nil, false
	}
	return targets, true
}

// engageGuard is engage once the options are known; it returns the error of
// the guard that did not go on. Caller holds mu.
func (s *Supervisor) engageGuard(req Request, opts GuardOptions) error {
	if err := s.Guard.Engage(opts); err != nil {
		log.Printf("guard: %v", err)
		s.status.guardErr = err
		return err
	}
	s.status.Guard = GuardIPv6
	if !req.Protect {
		return nil
	}
	s.status.Guard = GuardFull
	if s.guardProven {
		return nil
	}
	// The full guard refuses everything but the core. If it refused the core
	// as well, the tunnel would be up and dead; ask the core to reach the
	// server and see.
	if _, err := s.measure(req.Server, req.Lang); err == nil {
		s.guardProven = true
		return nil
	}
	loose := opts
	loose.Full = false
	if err := s.Guard.Engage(loose); err != nil {
		// The rules could not be loosened, so whether they are the cause is
		// not known: what was loaded, the full rules, stays, and says so.
		log.Printf("guard: the full rules could not be loosened to test them: %v", err)
		s.status.guardErr = err
		return err
	}
	if _, err := s.measure(req.Server, req.Lang); err != nil {
		// The server does not answer either way: the guard is not the cause.
		if err := s.Guard.Engage(opts); err != nil {
			s.status.Guard, s.status.guardErr = GuardIPv6, err
			return err
		}
		return nil
	}
	log.Printf("guard: the full rules cut the core off from the server; left IPv6 only")
	s.status.Guard = GuardIPv6
	s.status.guardErr = say.New("the firewall rules cut the core off from the server, so traffic past the tunnel is not blocked")
	return nil
}

// shareProblem asks the guard why the shared devices are kept blocked.
// Caller holds mu.
func (s *Supervisor) shareProblem() error {
	if reporter, ok := s.Guard.(ShareReporter); ok {
		return reporter.ShareProblem()
	}
	return nil
}

// blockedOptions are the options of a full guard without the device: the
// host and the shared devices stay closed. Caller holds mu.
func (s *Supervisor) blockedOptions() GuardOptions {
	return GuardOptions{TUN: "", CoreGID: s.CoreGID, Full: true, Share: s.last.Share, Targets: s.lastTargets}
}

// release takes the guard off. Caller holds mu.
func (s *Supervisor) release() {
	if s.Guard == nil {
		return
	}
	if err := s.Guard.Release(); err != nil {
		// The rules may still be there: what they hold is not forgotten.
		log.Printf("guard: %v", err)
		return
	}
	s.lastTargets, s.stale = nil, false
	s.dropShareHeld()
}

// start launches the core: with the rights to make the tunnel device, or as
// the user for a proxy. Caller holds mu.
func (s *Supervisor) start(tunnel bool) error {
	s.started = s.corePath()
	cmd, err := s.coreCommand(tunnel)
	if err != nil {
		return err
	}
	if s.lang != "" {
		cmd.Args = append(cmd.Args, "-lang", s.lang)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	// The core's own log goes to stdout and stderr; its verdicts come on a
	// pipe of their own, which it is told about with -verdicts.
	replies, verdicts, err := os.Pipe()
	if err != nil {
		return err
	}
	if err := passVerdicts(cmd, verdicts); err != nil {
		replies.Close()
		verdicts.Close()
		return err
	}
	cmd.Stdout, cmd.Stderr = io.Writer(os.Stderr), io.Writer(os.Stderr)
	if s.Log != nil {
		cmd.Stdout, cmd.Stderr = s.Log, s.Log
	}
	var tail *crash.Tail
	if s.Died != nil {
		tail = crash.NewTail(64 << 10)
		cmd.Stdout = keepDraining{tail, cmd.Stdout}
		cmd.Stderr = cmd.Stdout
	}
	err = cmd.Start()
	verdicts.Close()
	if s.closeAfterStart != nil {
		s.closeAfterStart()
		s.closeAfterStart = nil
	}
	if err != nil {
		replies.Close()
		return say.Errorf("the core did not start: %w", err)
	}
	exited := make(chan struct{})
	killed := new(atomic.Bool)
	go func() {
		err := cmd.Wait()
		log.Printf("core exited: %v", err)
		replies.Close()
		close(exited)
		s.coreExited(cmd, tail, killed)
	}()
	s.core, s.toCore, s.replies, s.exited, s.killed = cmd, stdin, bufio.NewReader(replies), exited, killed
	return nil
}

// coreExited is told of every end of a core. One that the supervisor ended
// itself is no longer its core by then; what is left is a core that died.
// A core that failed by itself is told to Died even when the supervisor
// has let go of it already, as when it ended before answering its first
// config and the supervisor gave up on it: a core asked to stop ends
// cleanly, or is killed.
func (s *Supervisor) coreExited(cmd *exec.Cmd, tail *crash.Tail, killed *atomic.Bool) {
	var onExit func()
	var died func(*os.ProcessState, []byte)
	defer func() {
		if died != nil {
			died(cmd.ProcessState, tail.Bytes())
		}
		if onExit != nil {
			onExit()
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.core != cmd {
		if tail != nil && !killed.Load() && !cmd.ProcessState.Success() {
			died = s.Died
		}
		return
	}
	if tail != nil {
		died = s.Died
	}
	s.core, s.toCore, s.replies = nil, nil, nil
	if s.status.Mode == ModeTUN || s.last.Mode == ModeTUN {
		s.afterTunnel()
	}
	was := s.status
	guarded := s.Guard != nil && was.Guard == GuardFull
	proxied := s.SystemProxy != nil && was.Mode == ModeSystem && s.last.Protect
	if !guarded && !proxied {
		// Nothing was promised: it is off, and so is what came with it.
		s.release()
		s.clearProxy()
		s.status = Status{}
		onExit = s.OnExit
		return
	}
	blocked := Status{Blocked: true, Mode: was.Mode, Port: was.Port, Server: s.last.Server.Name, Policy: s.last.Policy, Share: was.Share, ShareTargets: was.ShareTargets}
	if guarded {
		// The device is gone and its name may go to someone else: keep the
		// rules without it. Nothing leaves until the core is back or the
		// person says so.
		if err := s.Guard.Engage(s.blockedOptions()); err != nil {
			log.Printf("guard: %v", err)
		}
		blocked.Guard = GuardFull
		log.Printf("the core died under a full guard: blocked, trying to bring it back")
	} else {
		// The system stays pointed at the port: programs that follow the
		// setting stop, instead of going out directly without a word.
		log.Printf("the core died in the system mode: the system proxy stays, trying to bring the core back")
	}
	s.status = blocked
	go s.recover(s.orders)
}

// recover tries to bring the core back with what it ran. It stops at the
// first order from the user: from then on the user decides.
func (s *Supervisor) recover(orders int) {
	waits := s.RecoverAfter
	if waits == nil {
		waits = []time.Duration{time.Second, 3 * time.Second, 10 * time.Second}
	}
	for _, wait := range waits {
		time.Sleep(wait)
		s.mu.Lock()
		if s.orders != orders || !s.status.Blocked || s.core != nil {
			s.mu.Unlock()
			return
		}
		err := s.run(s.last)
		s.mu.Unlock()
		if err == nil {
			log.Printf("the core is back")
			return
		}
		log.Printf("the core did not come back: %v", err)
	}
}

// delay measures a server from inside the running core, where connections
// leave past the tunnel the way the core's own do.
func (s *Supervisor) delay(req Request) (int, error) {
	if err := ingest.Check(req.Server); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.core == nil {
		return 0, say.New("the tunnel is off: there is no core to measure from")
	}
	return s.measure(req.Server, req.Lang)
}

var connectionID = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)

// closeConnection closes one open connection of the core.
func (s *Supervisor) closeConnection(id string) error {
	if !connectionID.MatchString(id) {
		return say.New("that is not the name of a connection")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.core == nil {
		return say.New("nothing runs")
	}
	reply, err := s.send(FrameClose, []byte(id))
	// The core says only that it has no such connection; the helper says it
	// in the language of the request, which the frame does not carry.
	if err != nil && reply.Error != "" {
		return say.New("the connection is gone already")
	}
	return err
}

// exit asks, through the server that runs, what address sites see.
func (s *Supervisor) exit(req Request) (*Exit, error) {
	// A server in the request is asked about instead of the one that runs:
	// the list shows the country of every server it has measured.
	if req.Server.Name != "" {
		if err := ingest.Check(req.Server); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.core == nil {
		return nil, say.New("nothing runs")
	}
	server := s.last.Server
	if req.Server.Name != "" {
		server = req.Server
	}
	body, err := json.Marshal(CoreDelay{
		Proxy:     compile.Proxy(server),
		URL:       ExitURL,
		TimeoutMS: int(DelayTimeout / time.Millisecond),
		Lang:      req.Lang,
	})
	if err != nil {
		return nil, err
	}
	reply, err := s.send(FrameExit, body)
	if err != nil {
		return nil, err
	}
	if reply.Exit == nil {
		return nil, say.New("the core gave no address")
	}
	return reply.Exit, nil
}

// stats reads the traffic of the running core.
func (s *Supervisor) stats() (*Stats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.core == nil {
		return nil, say.New("nothing runs")
	}
	reply, err := s.send(FrameStats, nil)
	if err != nil {
		return nil, err
	}
	if reply.Stats == nil {
		return nil, say.New("the core gave no numbers")
	}
	return reply.Stats, nil
}

// measure asks the core for the delay of a server. Caller holds mu.
func (s *Supervisor) measure(server ingest.Server, lang string) (int, error) {
	body, err := json.Marshal(CoreDelay{
		Proxy:     compile.Proxy(server),
		URL:       DelayURL,
		TimeoutMS: int(DelayTimeout / time.Millisecond),
		Lang:      lang,
	})
	if err != nil {
		return 0, err
	}
	reply, err := s.send(FrameDelay, body)
	return reply.Delay, err
}

// send gives the core a frame and waits for its answer. Caller holds mu.
func (s *Supervisor) send(kind byte, body []byte) (CoreReply, error) {
	var reply CoreReply
	frame := make([]byte, 5, 5+len(body))
	binary.BigEndian.PutUint32(frame, uint32(len(body)+1))
	frame[4] = kind
	if _, err := s.toCore.Write(append(frame, body...)); err != nil {
		return reply, say.Errorf("the core is gone: %w", err)
	}
	type answer struct {
		line string
		err  error
	}
	got := make(chan answer, 1)
	replies := s.replies
	go func() {
		line, err := replies.ReadString('\n')
		got <- answer{line, err}
	}()
	select {
	case v := <-got:
		if v.err != nil {
			return reply, say.Errorf("the core is gone: %w", v.err)
		}
		if err := json.Unmarshal([]byte(v.line), &reply); err != nil {
			return reply, say.Errorf("the core answered nonsense: %w", err)
		}
		if reply.Error != "" {
			return reply, errors.New(reply.Error)
		}
		return reply, nil
	case <-time.After(60 * time.Second):
		return reply, say.New("the core did not answer in a minute")
	}
}

// Stop ends the core; the tunnel and its routes go with the process, and the
// guard comes off last.
func (s *Supervisor) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
}

func (s *Supervisor) stopLocked() {
	s.orders++
	s.dropResume()
	if s.Guard != nil && s.last.Share && s.status.Mode == ModeTUN {
		// Disarm sharing while the tunnel device is still present (e.g. ICS
		// on Windows), keeping the shared clients blocked and the host guard
		// armed until the core exits and Release removes everything.
		s.disarmShare()
	}
	s.halt()
	s.release()
	s.clearProxy()
	s.status = Status{}
}

// Shutdown ends the supervisor as its process exits, refusing any in-flight
// apply that arrived before the listener closed. When leave is true, a full
// guard and resume state stay for the helper started next.
func (s *Supervisor) Shutdown(leave bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopping = true
	if leave {
		s.leaveLocked()
	} else {
		s.stopLocked()
	}
}

// Leave ends the core for a supervisor that is going away while the system
// keeps running, as when a package upgrade restarts the helper or the app.
// With ResumePath, a tunnel that runs is left for the helper started next to
// bring back. A full guard stays, without the device: the helper started
// next finds it and holds the host closed until the tunnel is back or the
// person says otherwise. Removing the helper
// takes it off. So does a system proxy the person protected: it stays pointed
// at the port, and the app started next finds it blocked.
func (s *Supervisor) Leave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leaveLocked()
}

func (s *Supervisor) leaveLocked() {
	s.orders++
	full := s.Guard != nil && s.status.Guard == GuardFull
	// Blocked in the system mode is a promise kept from before, by this
	// supervisor or, through the mark, the one before it.
	proxied := s.SystemProxy != nil && s.status.Mode == ModeSystem && (s.status.Blocked || s.status.Running && s.last.Protect)
	s.leaveResume()
	s.halt()
	if full {
		// Rules that could not be renewed are the old ones, still full: they stay.
		if err := s.Guard.Engage(s.blockedOptions()); err != nil {
			log.Printf("guard: %v", err)
		}
	} else {
		s.release()
	}
	if !proxied {
		s.clearProxy()
	}
	s.status = Status{}
}

// ReassertInterval is how often the helper checks that the firewall rules and
// the shared interfaces of the system still match what runs.
const ReassertInterval = 3 * time.Second

// shareRetry is how long a guard that could not share waits before it is asked
// again: the cause may be gone, such as another connection Windows shared.
const shareRetry = 15 * time.Second

// StartReassert runs Reassert every ReassertInterval in the background until
// the returned stop function is called. stop waits for the loop to finish so
// no tick races against Stop.
func (s *Supervisor) StartReassert() (stop func()) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(ReassertInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				select {
				case <-done:
					return
				default:
				}
				s.Reassert()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			wg.Wait()
		})
	}
}

// Reassert puts the guard back when something else on the host removed its
// rules, as a reload of a firewall that starts from an empty ruleset does.
// Only a guard that can tell its rules are there takes part. While the
// tunnel is shared, it also looks for the shared interfaces, and engages
// the guard again when they changed: the system's sharing is turned on and
// off apart from Flint.
func (s *Supervisor) Reassert() {
	s.mu.Lock()
	if s.Guard == nil || s.stopping {
		s.mu.Unlock()
		return
	}
	present, hasPresent := s.Guard.(interface{ Present() bool })
	watch := s.last.Share && s.status.Mode == ModeTUN && (s.status.Running || s.status.Blocked)
	if !watch {
		defer s.mu.Unlock()
		if !hasPresent || s.status.Guard == "" || present.Present() {
			return
		}
		tun := ""
		if s.status.Running {
			tun = s.TunName()
		}
		if err := s.Guard.Engage(GuardOptions{TUN: tun, CoreGID: s.CoreGID, Full: s.status.Guard == GuardFull}); err != nil {
			log.Printf("guard: the rules were removed and could not be put back: %v", err)
			s.status.guardErr = err
			return
		}
		s.status.guardErr = nil
		log.Printf("guard: the rules were removed by something else and are put back")
		return
	}
	// Looking may take a moment; requests are not held up by it.
	orders, engaged, detect := s.orders, s.engaged, s.DetectShared
	s.mu.Unlock()
	var found []ShareTarget
	var detectErr error
	if detect != nil {
		found, detectErr = detect()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// An order given meanwhile, or a core brought back, decides instead.
	if s.orders != orders || s.engaged != engaged || s.stopping || !s.last.Share || s.status.Mode != ModeTUN {
		return
	}
	targets := s.knownTargets(found, detectErr)
	missing := s.status.Guard == "" || (hasPresent && !present.Present()) || s.stale
	again := s.status.shareErr != nil && time.Since(s.shareTried) >= shareRetry
	if !missing && !again && sameTargets(targets, s.lastTargets) {
		if s.status.shareErr == nil {
			s.status.shareErr = notLookedUp(targets, detectErr)
		}
		return
	}
	s.shareTried = time.Now()
	tun := ""
	if s.status.Running {
		tun = s.TunName()
	}
	s.keepShareHeld(mergeTargets(targets, s.lastTargets))
	full := s.status.Guard == GuardFull || (s.status.Guard == "" && s.last.Protect)
	if err := s.Guard.Engage(GuardOptions{TUN: tun, CoreGID: s.CoreGID, Full: full, Share: true, Targets: targets}); err != nil {
		log.Printf("guard: the rules for the shared interfaces could not be loaded: %v", err)
		s.status.guardErr, s.status.shareErr = err, err
		s.lastTargets, s.stale = mergeTargets(targets, s.lastTargets), true
		return
	}
	log.Printf("share: the guard is engaged for %d shared interfaces", len(targets))
	s.lastTargets, s.stale = targets, false
	s.keepShareHeld(targets)
	s.status.ShareTargets = shareLabels(targets)
	if s.status.Guard == "" {
		s.status.Guard = GuardIPv6
		if full {
			s.status.Guard = GuardFull
		}
	}
	// A full guard asked for and not held stays a problem.
	if s.status.Guard == GuardFull || !s.last.Protect {
		s.status.guardErr = nil
	}
	if s.status.shareErr = s.shareProblem(); s.status.shareErr == nil {
		s.status.shareErr = notLookedUp(targets, detectErr)
	}
}

// halt ends the core process and nothing else. Caller holds mu.
func (s *Supervisor) halt() {
	cmd, toCore, exited, killed := s.core, s.toCore, s.exited, s.killed
	if cmd == nil {
		return
	}
	// From here on its end is expected: see coreExited.
	s.core, s.toCore, s.replies = nil, nil, nil
	// Closing stdin asks the core to shut down in order.
	_ = toCore.Close()
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		killed.Store(true)
		_ = cmd.Process.Kill()
		<-exited
	}
	if s.status.Mode == ModeTUN || s.last.Mode == ModeTUN {
		s.afterTunnel()
	}
}

// afterTunnel cleans up after a core of the tunnel. It runs under mu, so a
// core started next cannot have its own rules taken away. Caller holds mu.
func (s *Supervisor) afterTunnel() {
	if s.AfterTunnel == nil {
		return
	}
	if err := s.AfterTunnel(); err != nil {
		log.Printf("cleaning up after the tunnel: %v", err)
	}
}

// portAnswers reports whether something listens on the loopback port.
func portAnswers(port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// portFree reports whether the loopback port can be listened on.
func portFree(port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

func tunPresent() bool { return tunName() != "" }

func parseResolvers(text string) []string {
	fakeRange := netip.MustParsePrefix("198.18.0.0/15")
	var out []string
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "nameserver" {
			continue
		}
		host, _, _ := strings.Cut(fields[1], "%")
		addr, err := netip.ParseAddr(host)
		// A link-local address is of no use without the interface it was cut from.
		if err != nil || fakeRange.Contains(addr) || addr.IsUnspecified() || addr.IsLinkLocalUnicast() {
			continue
		}
		out = append(out, addr.String())
	}
	return out
}

// keepDraining hands what the core writes to the tail, then to the log. A
// log that fails, as on a full disk, loses its copy and nothing more: the
// pipe is still read, or the core would end on SIGPIPE, and the tail still
// keeps the end for the record of a crash.
type keepDraining struct {
	tail *crash.Tail
	log  io.Writer
}

func (w keepDraining) Write(p []byte) (int, error) {
	w.tail.Write(p)
	_, _ = w.log.Write(p)
	return len(p), nil
}
