package helper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/flint-proxy/flint/internal/say"
)

// pfAnchor is where the rules live. The stock /etc/pf.conf evaluates every
// anchor under "com.apple", so the main ruleset is left as the system has it.
const pfAnchor = "com.apple/flint"

// NewGuard returns the guard of this system: an anchor of the pf firewall.
func NewGuard() Guard { return &pfGuard{} }

type pfGuard struct {
	mu sync.Mutex
	// problem is why the shared devices are kept blocked; see ShareProblem.
	problem error
	// targets are the shared networks the rules hold already.
	targets map[string]bool
}

func pfctl(stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/sbin/pfctl", args...)
	cmd.Stdin = strings.NewReader(stdin)
	// pfctl says what it did on stderr, and its warnings too.
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func tokenPath() string { return filepath.Join(StateDir(), "pf-token") }

var pfToken = regexp.MustCompile(`Token : (\d+)`)

func (g *pfGuard) Engage(opts GuardOptions) error {
	main, err := pfctl("", "-sr")
	if err != nil {
		return fmt.Errorf("the firewall does not answer: %v: %s", err, strings.TrimSpace(main))
	}
	if !strings.Contains(main, `anchor "com.apple/*"`) {
		return errors.New(`the firewall config of this Mac does not load "com.apple/*" anchors, so the rules would not apply`)
	}
	connected := connectedNetworks()
	if !opts.sharing() {
		if err := restoreForwarding(); err != nil {
			log.Printf("guard: forwarding was not put back: %v", err)
		}
		g.mu.Lock()
		g.problem, g.targets = nil, nil
		g.mu.Unlock()
		if out, err := pfctl(pfRules(opts, connected), "-a", pfAnchor, "-f", "-"); err != nil {
			return fmt.Errorf("the firewall refused the rules: %v: %s", err, strings.TrimSpace(out))
		}
		return ensurePFEnabled()
	}
	// Load fail-closed rules and enable pf before turning on IPv4 forwarding,
	// so shared clients are blocked first and only allowed into TUN once
	// everything sharing needs is in place.
	var refused error
	if out, err := pfctl(pfShareRules(opts, "", connected), "-a", pfAnchor, "-f", "-"); err != nil {
		refused = fmt.Errorf("the firewall refused the rules: %v: %s", err, strings.TrimSpace(out))
		// The rules of sharing must not cost the host its own: the devices
		// are only dropped then.
		if _, err := pfctl(pfDropShared(opts, connected), "-a", pfAnchor, "-f", "-"); err != nil {
			return refused
		}
	}
	if err := ensurePFEnabled(); err != nil {
		return err
	}
	unended := g.dropOldStates(opts.Targets)
	if refused != nil {
		g.mu.Lock()
		g.problem = refused
		g.mu.Unlock()
		return nil
	}
	if opts.TUN == "" {
		g.mu.Lock()
		g.problem = unended
		g.mu.Unlock()
		return nil
	}
	problem := unended
	if problem != nil {
		// Told below; the devices stay blocked.
	} else if err := ensureForwarding(); err != nil {
		problem = say.Errorf("IPv4 forwarding could not be turned on: %w", err)
	} else if nat, err := pfctl("", "-sn"); err != nil || !strings.Contains(nat, `nat-anchor "com.apple/*"`) {
		problem = say.New(`the firewall of this Mac does not apply "com.apple/*" translation rules, so the tunnel cannot be shared`)
	}
	if problem == nil {
		// The host rules are in place already: a refusal now is a problem of
		// sharing alone, and the devices stay blocked.
		if out, err := pfctl(pfRules(opts, connected), "-a", pfAnchor, "-f", "-"); err != nil {
			problem = fmt.Errorf("the firewall refused the rules: %v: %s", err, strings.TrimSpace(out))
		}
	}
	g.mu.Lock()
	g.problem = problem
	g.mu.Unlock()
	return nil
}

// dropOldStates ends the connections devices opened before their network was
// guarded: pf asks a state before the rules, and theirs would go on past the
// tunnel. A network is done once it worked.
func (g *pfGuard) dropOldStates(targets []ShareTarget) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	done := map[string]bool{}
	var failed error
	for _, t := range targets {
		if !g.targets[shareLabel(t)] {
			if out, err := pfctl("", "-k", t.Prefix.Masked().String()); err != nil {
				failed = fmt.Errorf("the old connections of %s were not ended: %v: %s", t.Interface, err, strings.TrimSpace(out))
				continue
			}
		}
		done[shareLabel(t)] = true
	}
	g.targets = done
	return failed
}

// ensurePFEnabled enables pf if not already enabled by Flint and stores its
// reference token so Release turns off only Flint's enablement.
func ensurePFEnabled() error {
	if _, err := os.Stat(tokenPath()); err == nil {
		return nil
	}
	out, err := pfctl("", "-E")
	token := pfToken.FindStringSubmatch(out)
	if err != nil || token == nil {
		_, _ = pfctl("", "-a", pfAnchor, "-F", "all")
		return fmt.Errorf("the firewall did not turn on: %v: %s", err, strings.TrimSpace(out))
	}
	return os.WriteFile(tokenPath(), []byte(token[1]), 0o600)
}

func (g *pfGuard) Release() error {
	out, err := pfctl("", "-a", pfAnchor, "-F", "all")
	if token, readErr := os.ReadFile(tokenPath()); readErr == nil {
		// A token from before a restart of the system is of no use; that is fine.
		_, _ = pfctl("", "-X", strings.TrimSpace(string(token)))
		_ = os.Remove(tokenPath())
	}
	// Forwarding a helper that died turned on is put back too.
	if err := restoreForwarding(); err != nil {
		log.Printf("guard: forwarding was not put back: %v", err)
	}
	g.mu.Lock()
	g.problem, g.targets = nil, nil
	g.mu.Unlock()
	if err != nil {
		return fmt.Errorf("the firewall kept the rules: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

// ShareProblem says why the shared devices are kept blocked; nil when they
// are not.
func (g *pfGuard) ShareProblem() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.problem
}

func (g *pfGuard) Holding() bool {
	out, err := pfctl("", "-a", pfAnchor, "-sr")
	return err == nil && strings.Contains(out, guardLabel)
}
