package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/oviron/flint/internal/compile"
)

// ClearTunnel removes what the core of the tunnel leaves when it dies before
// it could clean up: the routing rules. The device, its routes and the
// resolver systemd-resolved was given for it go with the process; the rules
// stay and would send traffic to a table that is empty. Only the priorities
// the core was told to use are touched, so the rules of another tunnel stay.
func ClearTunnel() error {
	var failed []error
	for _, family := range []string{"-4", "-6"} {
		out, err := ip("", family, "-j", "rule", "show")
		if err != nil {
			failed = append(failed, err)
			continue
		}
		var batch strings.Builder
		for _, priority := range ourRules(out) {
			fmt.Fprintf(&batch, "rule del priority %d\n", priority)
		}
		if batch.Len() == 0 {
			continue
		}
		if _, err := ip(batch.String(), family, "-force", "-batch", "-"); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// ourRules picks from `ip -j rule show` the priorities of the core's rules,
// once for each rule: several rules may share one.
func ourRules(listing string) []int {
	var rules []struct {
		Priority int `json:"priority"`
	}
	if err := json.Unmarshal([]byte(listing), &rules); err != nil {
		return nil
	}
	var out []int
	for _, rule := range rules {
		if rule.Priority >= compile.LinuxRuleIndex && rule.Priority <= compile.LinuxRuleIndex+10 {
			out = append(out, rule.Priority)
		}
	}
	return out
}

func ip(stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ip", args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("ip %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}
