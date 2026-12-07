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

	"github.com/oviron/flint/internal/say"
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
		g.problem = nil
		g.mu.Unlock()
		if out, err := pfctl(pfRules(opts, connected), "-a", pfAnchor, "-f", "-"); err != nil {
			return fmt.Errorf("the firewall refused the rules: %v: %s", err, strings.TrimSpace(out))
		}
		return ensurePFEnabled()
	}
	// Load fail-closed rules and enable pf before turning on IPv4 forwarding,
	// so shared clients are blocked first and only allowed into TUN once
	// everything sharing needs is in place.
	if out, err := pfctl(pfShareRules(opts, "", connected), "-a", pfAnchor, "-f", "-"); err != nil {
		return fmt.Errorf("the firewall refused the rules: %v: %s", err, strings.TrimSpace(out))
	}
	if err := ensurePFEnabled(); err != nil {
		return err
	}
	if opts.TUN == "" {
		g.mu.Lock()
		g.problem = nil
		g.mu.Unlock()
		return nil
	}
	var problem error
	if err := ensureForwarding(); err != nil {
		problem = say.Errorf("IPv4 forwarding could not be turned on: %w", err)
	} else if nat, err := pfctl("", "-sn"); err != nil || !strings.Contains(nat, `nat-anchor "com.apple/*"`) {
		problem = say.New(`the firewall of this Mac does not apply "com.apple/*" translation rules, so the tunnel cannot be shared`)
	}
	g.mu.Lock()
	g.problem = problem
	g.mu.Unlock()
	if problem == nil {
		if out, err := pfctl(pfRules(opts, connected), "-a", pfAnchor, "-f", "-"); err != nil {
			return fmt.Errorf("the firewall refused the rules: %v: %s", err, strings.TrimSpace(out))
		}
	}
	return nil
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
	g.problem = nil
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
