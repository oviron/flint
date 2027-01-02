package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/flint-proxy/flint/internal/compile"
)

// LinuxShareRuleIndex is the priority of the routing rules that send what
// the shared devices send to the table of the tunnel: just before the rules
// of the core, outside their range, so the core never takes them away.
const LinuxShareRuleIndex = compile.LinuxRuleIndex - 1

// ClearTunnel removes what the core of the tunnel leaves when it dies before
// it could clean up: the routing rules. The device, its routes and the
// resolver systemd-resolved was given for it go with the process; the rules
// stay and would send traffic to a table that is empty. Only rules of the
// shapes the core makes, at the priorities it was told to use, are touched,
// and the rules for the shared devices, which the guard makes again.
func ClearTunnel() error {
	families := []string{"-4"}
	if _, err := os.Stat("/proc/sys/net/ipv6"); err == nil {
		families = append(families, "-6")
	}
	var failed []error
	for _, family := range families {
		// -N: tables by number, whatever rt_tables calls them.
		out, err := ip("", family, "-N", "-j", "rule", "show")
		if err != nil {
			failed = append(failed, err)
			continue
		}
		var batch strings.Builder
		for _, priority := range ourRules(out, family == "-4") {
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

// ourRules picks from `ip -N -j rule show` the priorities of the core's
// rules, once for each rule: several rules may share one. A rule is removed
// by its priority alone, so a priority that also holds a rule of someone else
// is left as it is. A rule counts as the core's only in its range and only in
// a shape the core makes: it looks up the table of the tunnel, comes in on
// its device, jumps within the range, does nothing, or sends all but names to
// the main table. At LinuxShareRuleIndex, in IPv4 alone, only a rule for a
// shared device counts (shareRuleIif). Tables are numbers (-N).
func ourRules(listing string, ipv4 bool) []int {
	var raw []map[string]json.RawMessage
	if json.Unmarshal([]byte(listing), &raw) != nil {
		return nil
	}
	first, last := compile.LinuxRuleIndex, compile.LinuxRuleIndex+10
	table := strconv.Itoa(compile.LinuxRouteTable)
	var out []int
	foreign := map[int]bool{}
	for _, fields := range raw {
		var rule struct {
			Priority int             `json:"priority"`
			Table    string          `json:"table"`
			Iif      string          `json:"iif"`
			Goto     *int            `json:"goto"`
			Dport    int             `json:"dport"`
			Suppress *int            `json:"suppress_prefixlen"`
			Nop      json.RawMessage `json:"nop"`
		}
		data, _ := json.Marshal(fields)
		if json.Unmarshal(data, &rule) != nil {
			continue
		}
		if rule.Priority == LinuxShareRuleIndex && ipv4 {
			if _, ok := shareRuleIif(fields); ok {
				out = append(out, rule.Priority)
			} else {
				foreign[rule.Priority] = true
			}
			continue
		}
		if rule.Priority < first || rule.Priority > last {
			continue
		}
		nop := len(rule.Nop) > 0
		jump := rule.Goto != nil && *rule.Goto >= first && *rule.Goto <= last
		mainTable := rule.Table == "main" || rule.Table == "254"
		names := mainTable && rule.Suppress != nil && *rule.Suppress == 0 && rule.Dport == 53
		if rule.Table == table || rule.Iif == compile.LinuxDevice || jump || nop || names {
			out = append(out, rule.Priority)
		} else {
			foreign[rule.Priority] = true
		}
	}
	mine := out[:0]
	for _, priority := range out {
		if !foreign[priority] {
			mine = append(mine, priority)
		}
	}
	return mine
}

func ip(stdin string, args ...string) (string, error) {
	path, err := lookSbin("ip")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("ip %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}
