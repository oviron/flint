package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flint-proxy/flint/internal/compile"
	"github.com/flint-proxy/flint/internal/say"
)

// Sharing the tunnel on Linux. The system shares its connection by itself:
// NetworkManager's "shared" method or a Wi-Fi access point (hostapd) gives
// the devices addresses and names. The helper only takes what they send
// into the tunnel: nftables lets it through to the device of the tunnel and
// nowhere else, a routing rule sends it to the table of the tunnel, and two
// settings of the kernel let it pass.

// notShared are the names, or the starts of names, of interfaces that are
// never a shared network: containers, virtual machines, VPNs and tunnels have
// forwarding of their own, which is left as it is.
var notShared = []string{"docker", "br-", "virbr", "cni-", "cni", "podman", "lxdbr", "veth", "tun", "tap", "wg", "tailscale"}

// sharable says whether an interface may be a shared network by its name.
func sharable(name string) bool {
	if name == "lo" || name == compile.LinuxDevice {
		return false
	}
	// The name goes into the rules of nftables and ip: only plain ones.
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-_.@", c)) {
			return false
		}
	}
	for _, prefix := range notShared {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	return true
}

// detectShared finds the interfaces the system shares its connection on: an
// interface that is up, has an IPv4 network, and is either a Wi-Fi access
// point or shared by NetworkManager.
func detectShared() ([]ShareTarget, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var candidates []ShareTarget
	var unread []error
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || !sharable(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			unread = append(unread, fmt.Errorf("the addresses of %s: %w", iface.Name, err))
			continue
		}
		if prefix, ok := firstIPv4(addrs, false); ok {
			candidates = append(candidates, ShareTarget{Interface: iface.Name, Prefix: prefix, Index: iface.Index})
		}
	}
	if len(candidates) == 0 {
		// Nothing to ask the tools about.
		return nil, errors.Join(unread...)
	}
	found, err := finder.find(candidates)
	return found, errors.Join(append(unread, err)...)
}

// shareFinder asks iw and nmcli which candidates are shared. A test whose
// tool is not there is skipped. A tool that fails or does not answer in time
// gives the answer it gave last, and the error: a moment of trouble must not
// take the rules away from devices that are still shared.
type shareFinder struct {
	run func(name string, args ...string) (string, error)

	mu     sync.Mutex
	access map[string]bool // interfaces in the AP mode, by iw
	shared map[string]bool // interfaces NetworkManager shares
}

var finder = &shareFinder{run: tool}

func (f *shareFinder) find(candidates []ShareTarget) ([]ShareTarget, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var failed []error
	if access, err := f.accessPoints(); err != nil {
		failed = append(failed, err)
	} else {
		f.access = access
	}
	if shared, err := f.sharedByNetworkManager(candidates); err != nil {
		failed = append(failed, err)
	} else {
		f.shared = shared
	}
	var found []ShareTarget
	for _, t := range candidates {
		if f.access[t.Interface] || f.shared[t.Interface] {
			found = append(found, t)
		}
	}
	return sortTargets(found), errors.Join(failed...)
}

func (f *shareFinder) accessPoints() (map[string]bool, error) {
	access := map[string]bool{}
	out, err := f.run("iw", "dev")
	if errors.Is(err, errToolAbsent) {
		return access, nil
	}
	if err != nil {
		return nil, fmt.Errorf("iw dev: %w", err)
	}
	for _, name := range parseIwAccessPoints(out) {
		access[name] = true
	}
	return access, nil
}

func (f *shareFinder) sharedByNetworkManager(candidates []ShareTarget) (map[string]bool, error) {
	shared := map[string]bool{}
	out, err := f.run("nmcli", "-t", "-f", "DEVICE,CON-UUID", "device", "status")
	if errors.Is(err, errToolAbsent) {
		return shared, nil
	}
	if err != nil {
		return nil, fmt.Errorf("nmcli device status: %w", err)
	}
	// By UUID: several connections may have one name.
	connections := parseNmcliDevices(out)
	for _, t := range candidates {
		conn, ok := connections[t.Interface]
		if !ok {
			continue
		}
		method, err := f.run("nmcli", "-g", "ipv4.method", "connection", "show", "uuid", conn)
		if err != nil {
			return nil, fmt.Errorf("nmcli connection show: %w", err)
		}
		shared[t.Interface] = strings.TrimSpace(method) == "shared"
	}
	return shared, nil
}

// errToolAbsent is a tool that is not installed, or has nothing to ask: no
// Wi-Fi in the kernel for iw, NetworkManager not running for nmcli.
var errToolAbsent = errors.New("the tool is not there")

// tool runs a program of the system that only reports, with a short limit:
// sharing is looked for every few seconds.
func tool(name string, args ...string) (string, error) {
	path, err := lookSbin(name)
	if err != nil {
		return "", errToolAbsent
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, args...).Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && ctx.Err() == nil {
		// nmcli says 8 when NetworkManager does not run; iw says so when the
		// kernel has no Wi-Fi.
		if name == "nmcli" && exit.ExitCode() == 8 || name == "iw" && strings.Contains(string(exit.Stderr), "nl80211 not found") {
			return "", errToolAbsent
		}
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(exit.Stderr)))
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("no answer in time: %w", ctx.Err())
	}
	return string(out), err
}

// parseIwAccessPoints picks from `iw dev` the interfaces in the AP mode.
func parseIwAccessPoints(text string) []string {
	var out []string
	current := ""
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "Interface "):
			current = strings.TrimSpace(strings.TrimPrefix(line, "Interface "))
		case strings.HasPrefix(line, "phy#"), strings.HasPrefix(line, "Unnamed"):
			current = ""
		case line == "type AP" && current != "":
			out = append(out, current)
			current = ""
		}
	}
	return out
}

// parseNmcliDevices reads `nmcli -t -f DEVICE,CON-UUID device status`: the
// connection active on each device. Terse output escapes ':' and '\' in the
// values with '\'.
func parseNmcliDevices(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		fields := splitTerse(strings.TrimRight(line, "\r"))
		if len(fields) != 2 || fields[0] == "" || fields[1] == "" || fields[1] == "--" {
			continue
		}
		out[fields[0]] = fields[1]
	}
	return out
}

// splitTerse splits one line of nmcli's terse output at the colons that are
// not escaped.
func splitTerse(line string) []string {
	var fields []string
	var field strings.Builder
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\\' && i+1 < len(line):
			i++
			field.WriteByte(line[i])
		case c == ':':
			fields = append(fields, field.String())
			field.Reset()
		default:
			field.WriteByte(c)
		}
	}
	return append(fields, field.String())
}

// procSys is where the settings of the kernel are; replaced in tests.
var procSys = "/proc/sys"

// sysctlFile keeps the values the helper changed, as they were before, so
// that they are put back after the helper itself died.
// It is replaced in tests.
var sysctlFile = func() string { return filepath.Join(StateDir(), "share-sysctl.json") }

// confPath is a setting of IPv4 on one interface. Forwarding is turned on
// for the interfaces of sharing alone, not for all: the global switch would
// also change it for the bridges of containers and virtual machines.
func confPath(iface, name string) (string, error) {
	if iface == "" || iface == "." || iface == ".." || strings.ContainsAny(iface, "/\x00") {
		return "", fmt.Errorf("%q is not a name of an interface", iface)
	}
	return filepath.Join(procSys, "net", "ipv4", "conf", iface, name), nil
}

// sysctls are the settings of the kernel sharing changed, kept in a file.
type sysctls struct {
	file  string
	saved map[string]string // path → the value before
}

func loadSysctls(file string) (*sysctls, error) {
	s := &sysctls{file: file, saved: map[string]string{}}
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s.saved); err != nil {
		// A file that cannot be read back holds nothing to put back.
		s.saved = map[string]string{}
	}
	return s, nil
}

func (s *sysctls) write() error {
	if len(s.saved) == 0 {
		if err := os.Remove(s.file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.Marshal(s.saved)
	if err != nil {
		return err
	}
	return writePrivateFile(s.file, data)
}

// set gives a setting a value. The value it had is written down first, once:
// what the system had before the helper is what goes back.
func (s *sysctls) set(path, value string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	was := strings.TrimSpace(string(data))
	if was == value {
		return nil
	}
	if _, ok := s.saved[path]; !ok {
		s.saved[path] = was
		if err := s.write(); err != nil {
			delete(s.saved, path)
			return err
		}
	}
	return os.WriteFile(path, []byte(value+"\n"), 0o644)
}

// restore puts back every saved setting that keep does not name. A setting
// of an interface that is gone needs nothing put back.
func (s *sysctls) restore(keep map[string]bool) error {
	var failed []error
	paths := make([]string, 0, len(s.saved))
	for path := range s.saved {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		if keep[path] {
			continue
		}
		err := os.WriteFile(path, []byte(s.saved[path]+"\n"), 0o644)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, err)
			continue
		}
		delete(s.saved, path)
	}
	if err := s.write(); err != nil {
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// setUpSharing turns on what the kernel needs to pass the shared devices
// into the tunnel, and puts back what it no longer needs. It returns why the
// shared devices cannot go into the tunnel, or nil.
func setUpSharing(opts GuardOptions) error {
	saved, err := loadSysctls(sysctlFile())
	if err != nil {
		return say.Errorf("IPv4 forwarding could not be turned on: %w", err)
	}
	// Forwarding is decided by the interface a packet comes in on: the
	// shared one on the way out, the tunnel on the way back. A strict check
	// of the reverse path drops what the rule below sends to another table:
	// the way back to a shared device is not through the device of the
	// tunnel.
	ifaces := make([]string, 0, len(opts.Targets)+1)
	for _, t := range opts.Targets {
		ifaces = append(ifaces, t.Interface)
	}
	if opts.TUN != "" {
		ifaces = append(ifaces, opts.TUN)
	}
	want := map[string]bool{}
	var forwarding, reverse error
	for _, iface := range ifaces {
		path, err := confPath(iface, "forwarding")
		if err == nil {
			want[path] = true
			err = saved.set(path, "1")
		}
		if err != nil && forwarding == nil {
			forwarding = say.Errorf("IPv4 forwarding could not be turned on: %w", err)
		}
		path, err = confPath(iface, "rp_filter")
		if err == nil {
			want[path] = true
			err = saved.set(path, "2")
		}
		if err != nil && reverse == nil {
			reverse = say.Errorf("the reverse path check on %s could not be relaxed: %w", iface, err)
		}
	}
	if err := saved.restore(want); err != nil {
		log.Printf("share: %v", err)
	}
	problem := forwarding
	if problem == nil {
		problem = reverse
	}
	if problem != nil || opts.TUN == "" {
		if err := setShareRules(nil); err != nil {
			log.Printf("share: %v", err)
		}
		return problem
	}
	names := make([]string, 0, len(opts.Targets))
	for _, t := range opts.Targets {
		names = append(names, t.Interface)
	}
	if err := setShareRules(names); err != nil {
		return say.Errorf("the routing rule for the shared network could not be added: %w", err)
	}
	return nil
}

// tearDownSharing takes back what sharing changed: the routing rules first,
// then the settings of the kernel, as they were before.
func tearDownSharing() error {
	var failed []error
	if err := setShareRules(nil); err != nil {
		failed = append(failed, err)
	}
	saved, err := loadSysctls(sysctlFile())
	if err != nil {
		failed = append(failed, err)
	} else if err := saved.restore(nil); err != nil {
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// setShareRules makes the routing rules at LinuxShareRuleIndex send what
// comes in on each named interface to the table of the tunnel, and no others
// of Flint's: rules that are there already stay, so the traffic does not
// stop for a moment.
func setShareRules(ifaces []string) error {
	// -N: tables by number, whatever rt_tables calls them.
	out, err := ip("", "-4", "-N", "-j", "rule", "show")
	if err != nil {
		if len(ifaces) == 0 && errors.Is(err, exec.ErrNotFound) {
			// Without ip the helper added none.
			return nil
		}
		return err
	}
	have, poisoned := parseShareRules(out)
	if batch := shareRuleBatch(have, ifaces, poisoned); batch != "" {
		if _, err := ip(batch, "-4", "-batch", "-"); err != nil {
			return err
		}
	}
	for _, iface := range ifaces {
		if poisoned[iface] && !slices.Contains(have, iface) {
			return fmt.Errorf("another rule for %s is at priority %d", iface, LinuxShareRuleIndex)
		}
	}
	return nil
}

// shareRuleIfaces picks from `ip -4 -N -j rule show` the interfaces the
// share rules are for (shareRuleIif).
func shareRuleIfaces(listing string) []string {
	have, _ := parseShareRules(listing)
	return have
}

// parseShareRules splits rules at LinuxShareRuleIndex into Flint's own rules
// (have, matching shareRuleIif) and poisoned interfaces that also appear on a
// foreign rule at the same priority and route table: `ip rule del` ignores
// omitted selectors, so deleting by (priority, iif, table) could remove a
// foreign rule first.
func parseShareRules(listing string) (have []string, poisoned map[string]bool) {
	var rules []map[string]json.RawMessage
	if json.Unmarshal([]byte(listing), &rules) != nil {
		return nil, nil
	}
	table := strconv.Itoa(compile.LinuxRouteTable)
	for _, rule := range rules {
		var priority int
		if json.Unmarshal(rule["priority"], &priority) != nil || priority != LinuxShareRuleIndex {
			continue
		}
		if iif, ok := shareRuleIif(rule); ok {
			have = append(have, iif)
			continue
		}
		var iif, tbl string
		if json.Unmarshal(rule["iif"], &iif) == nil && iif != "" &&
			json.Unmarshal(rule["table"], &tbl) == nil && tbl == table {
			if poisoned == nil {
				poisoned = map[string]bool{}
			}
			poisoned[iif] = true
		}
	}
	return have, poisoned
}

// shareRuleKeys are all the keys `ip -j rule show` gives a rule for a shared
// device: a rule with any other, whatever a later ip calls it, is someone
// else's.
var shareRuleKeys = []string{"priority", "src", "iif", "iif_detached", "table", "protocol"}

// shareRuleIif is the interface of a rule in the shape setShareRules makes,
// "iif <interface> lookup 49251" and nothing else; ok is false for any other
// shape. The table is read as a number (ip -N).
func shareRuleIif(rule map[string]json.RawMessage) (iif string, ok bool) {
	for key := range rule {
		if !slices.Contains(shareRuleKeys, key) {
			return "", false
		}
	}
	if raw, has := rule["src"]; has {
		var src string
		if json.Unmarshal(raw, &src) != nil || src != "all" {
			return "", false
		}
	}
	var table string
	if json.Unmarshal(rule["table"], &table) != nil || table != strconv.Itoa(compile.LinuxRouteTable) {
		return "", false
	}
	if json.Unmarshal(rule["iif"], &iif) != nil || iif == "" {
		return "", false
	}
	return iif, true
}

// shareRuleBatch is the `ip -batch` script that turns the rules for have into
// the rules for want: each rule is removed by its whole shape, never by its
// priority alone, and poisoned interfaces sharing (priority, iif, table) with a
// foreign rule are left untouched: a rule added there could not be told from
// the foreign one when it is time to remove it.
func shareRuleBatch(have, want []string, poisoned map[string]bool) string {
	wanted, had := map[string]bool{}, map[string]bool{}
	for _, iface := range want {
		wanted[iface] = true
	}
	var b strings.Builder
	for _, iface := range have {
		if (!wanted[iface] || had[iface]) && !poisoned[iface] {
			fmt.Fprintf(&b, "rule del priority %d iif %s lookup %d\n", LinuxShareRuleIndex, iface, compile.LinuxRouteTable)
		}
		had[iface] = true
	}
	added := map[string]bool{}
	for _, iface := range want {
		if had[iface] || added[iface] || poisoned[iface] {
			continue
		}
		added[iface] = true
		fmt.Fprintf(&b, "rule add priority %d iif %s lookup %d\n", LinuxShareRuleIndex, iface, compile.LinuxRouteTable)
	}
	return b.String()
}
