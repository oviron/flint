package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/flint-proxy/flint/internal/app"
	"github.com/flint-proxy/flint/internal/helper"
)

// takeJSON takes -json out of the arguments, wherever it stands.
func takeJSON(args []string) (rest []string, asJSON bool) {
	for i, arg := range args {
		if arg == "--" {
			return append(rest, args[i:]...), asJSON
		}
		if arg == "-json" || arg == "--json" {
			asJSON = true
			continue
		}
		rest = append(rest, arg)
	}
	return rest, asJSON
}

// outcome is what a program reads: one line, whether it went well first.
type outcome struct {
	OK     bool   `json:"ok"`
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

func writeJSON(w io.Writer, result any, err error) {
	out := outcome{OK: err == nil, Result: result}
	if err != nil {
		out.Error = err.Error()
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(out)
}

func localAddress(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }

func coreName(line string) string {
	if name := coreNames[line]; name != "" {
		return name
	}
	return line
}

type version string

func (v version) text(w, _ io.Writer) { fmt.Fprintln(w, string(v)) }

func (s Setup) text(w, _ io.Writer) {
	mark := func(on bool) string {
		if on {
			return "*"
		}
		return " "
	}
	fmt.Fprintln(w, "servers:")
	for _, e := range s.Servers {
		fmt.Fprintf(w, " %s %s  %-10s %-22s %s\n", mark(e.ID == s.Selected), e.ID, e.Group, e.Protocol, e.Name)
	}
	fmt.Fprintln(w, "policies:")
	for _, p := range s.Policies {
		fmt.Fprintf(w, " %s %s\n", mark(p.Name == s.Policy), p.Name)
	}
}

func (s Status) text(w, _ io.Writer) {
	fmt.Fprintln(w, s.sentence())
	if s.Core != "" {
		fmt.Fprintln(w, "core:", s.Core)
	}
}

func (s Status) sentence() string {
	if s.Helper == "outdated" && s.State == "off" {
		return "off; for the tunnel, the installed helper is from another version of the app: sudo flintctl helper install"
	}
	guard := map[string]string{
		"":               "no guard: traffic can leave past the tunnel",
		helper.GuardIPv6: "IPv6 closed",
		helper.GuardFull: "nothing leaves past the tunnel",
	}[s.Guard]
	if s.GuardProblem != "" {
		guard += " (" + s.GuardProblem + ")"
	}
	// A helper that started blocked, after a restart, knows no server.
	through := ""
	if s.Server != "" {
		through = " through " + s.Server
	}
	switch s.State {
	case "blocked":
		if s.Mode == helper.ModeSystem {
			return "BLOCKED: the core that ran" + through + " is gone and the system proxy stays set; turn it on again or off"
		}
		return "BLOCKED: the tunnel" + through + " is gone and the guard holds; turn it on again or off"
	case "off":
		return "off"
	case "broken":
		return fmt.Sprintf("NOT WORKING: the core runs with %s, policy %s, but the tunnel device or the local port is missing", s.Server, s.Policy)
	}
	// Open to the network, the port is reached by this host's addresses there too.
	lan := ""
	if s.LAN {
		lan = "; the port is open to the local network too"
	}
	how := guard
	switch s.Mode {
	case helper.ModeSystem:
		how = "system proxy on " + s.Proxy + lan
	case helper.ModeProxy:
		how = "proxy on " + s.Proxy + ", the system is not told" + lan
	default:
		if s.Proxy != "" {
			how += "; proxy on " + s.Proxy + lan
		}
		if s.Share {
			how += "; " + s.sharing()
		}
	}
	return fmt.Sprintf("on: %s, policy %s, since %s; %s", s.Server, s.Policy, time.Unix(s.Since, 0).Format("15:04:05"), how)
}

// sharing says how the tunnel is shared right now.
func (s Status) sharing() string {
	switch {
	case s.ShareProblem != "":
		return "not shared (" + s.ShareProblem + ")"
	case len(s.ShareTargets) > 0:
		return "shared with " + strings.Join(s.ShareTargets, ", ")
	}
	return "sharing waits for a hotspot of the system"
}

type importResult app.ImportResult

// text keeps the notes apart, so that the list of servers can be read by a
// script.
func (r importResult) text(w, notes io.Writer) {
	for _, server := range r.Imported {
		fmt.Fprintf(w, "%s  %s\n", server.ID, server.Name)
	}
	for _, failure := range r.Failed {
		// The line itself is not echoed: it holds credentials.
		fmt.Fprintf(notes, "entry %d: not imported: %s\n", failure.Entry, failure.Reason)
	}
	for _, warning := range r.Warnings {
		fmt.Fprintf(notes, "warning: %s: %s\n", warning.Name, warning.Reason)
	}
}

type subscriptionResult app.ImportResult

func (r subscriptionResult) text(w, _ io.Writer) {
	fmt.Fprintf(w, "servers read: %d, entries not read: %d\n", len(r.Imported), len(r.Failed))
	for _, f := range r.Failed {
		fmt.Fprintf(w, "  entry %d: %s\n", f.Entry, f.Reason)
	}
	for _, warning := range r.Warnings {
		fmt.Fprintf(w, "  warning: %s: %s\n", warning.Name, warning.Reason)
	}
}

type subscriptionList []app.Subscription

func (l subscriptionList) text(w, _ io.Writer) { listSubscriptions(w, l) }

func (d Delay) text(w io.Writer) {
	if d.Error != "" {
		fmt.Fprintf(w, "%-22s failed: %s\n", d.Name, d.Error)
		return
	}
	fmt.Fprintf(w, "%-22s %d ms\n", d.Name, d.MS)
}

type exit helper.Exit

func (e exit) text(w, _ io.Writer) { fmt.Fprintln(w, e.IP, e.Country) }

type traffic helper.Stats

func (t traffic) text(w, _ io.Writer) {
	for _, c := range t.Connections {
		fmt.Fprintf(w, "%s\t%s\t%s:%d\t%s\n", c.ID, c.Network, c.Host, c.Port, c.Via)
	}
}

type policyText app.PolicyDoc

func (p policyText) text(w, _ io.Writer) { fmt.Fprintln(w, p.Text) }
