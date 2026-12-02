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
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/oviron/flint/internal/compile"
	"github.com/oviron/flint/internal/say"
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
// point or shared by NetworkManager. Without iw or nmcli that test is
// skipped.
func detectShared() ([]ShareTarget, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var candidates []ShareTarget
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || !sharable(iface.Name) {
			continue
		}
		addrs, _ := iface.Addrs()
		if prefix, ok := firstIPv4(addrs); ok {
			candidates = append(candidates, ShareTarget{Interface: iface.Name, Prefix: prefix, Index: iface.Index})
		}
	}
	if len(candidates) == 0 {
		// Nothing to ask the tools about.
		return nil, nil
	}
	access := map[string]bool{}
	if out, err := tool("iw", "dev"); err == nil {
		for _, name := range parseIwAccessPoints(out) {
			access[name] = true
		}
	}
	var connections map[string]string
	if out, err := tool("nmcli", "-t", "-f", "DEVICE,CONNECTION", "device", "status"); err == nil {
		connections = parseNmcliDevices(out)
	}
	var found []ShareTarget
	for _, t := range candidates {
		if access[t.Interface] {
			found = append(found, t)
			continue
		}
		conn, ok := connections[t.Interface]
		if !ok {
			continue
		}
		if out, err := tool("nmcli", "-g", "ipv4.method", "connection", "show", conn); err == nil && strings.TrimSpace(out) == "shared" {
			found = append(found, t)
		}
	}
	return sortTargets(found), nil
}

// firstIPv4 is the masked network of the first IPv4 address of a list.
func firstIPv4(addrs []net.Addr) (netip.Prefix, bool) {
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		prefix, err := netip.ParsePrefix(ipnet.String())
		if err != nil || !prefix.Addr().Is4() {
			continue
		}
		return prefix.Masked(), true
	}
	return netip.Prefix{}, false
}

// tool runs a program of the system that only reports, with a short limit:
// sharing is looked for every few seconds.
func tool(name string, args ...string) (string, error) {
	path, err := lookSbin(name)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, args...).Output()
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

// parseNmcliDevices reads `nmcli -t -f DEVICE,CONNECTION device status`: the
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
func sysctlFile() string { return filepath.Join(StateDir(), "share-sysctl.json") }

// forwardingPath is the setting that lets IPv4 pass between interfaces.
func forwardingPath() string { return filepath.Join(procSys, "net", "ipv4", "ip_forward") }

// rpFilterPath is the check of the reverse path on one interface.
func rpFilterPath(iface string) (string, error) {
	if iface == "" || iface == "." || iface == ".." || strings.ContainsAny(iface, "/\x00") {
		return "", fmt.Errorf("%q is not a name of an interface", iface)
	}
	return filepath.Join(procSys, "net", "ipv4", "conf", iface, "rp_filter"), nil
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
	if err := os.MkdirAll(filepath.Dir(s.file), 0o700); err != nil {
		return err
	}
	tmp := s.file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.file)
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
	want := map[string]bool{forwardingPath(): true}
	var problem error
	if err := saved.set(forwardingPath(), "1"); err != nil {
		problem = say.Errorf("IPv4 forwarding could not be turned on: %w", err)
	}
	// A strict check drops what the rule below sends to another table: the
	// way back to a shared device is not through the device of the tunnel.
	ifaces := make([]string, 0, len(opts.Targets)+1)
	for _, t := range opts.Targets {
		ifaces = append(ifaces, t.Interface)
	}
	if opts.TUN != "" {
		ifaces = append(ifaces, opts.TUN)
	}
	for _, iface := range ifaces {
		path, err := rpFilterPath(iface)
		if err == nil {
			want[path] = true
			err = saved.set(path, "2")
		}
		if err != nil && problem == nil {
			problem = say.Errorf("the reverse path check on %s could not be relaxed: %w", iface, err)
		}
	}
	if err := saved.restore(want); err != nil {
		log.Printf("share: %v", err)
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
	out, err := ip("", "-4", "-j", "rule", "show")
	if err != nil {
		if len(ifaces) == 0 && errors.Is(err, exec.ErrNotFound) {
			// Without ip the helper added none.
			return nil
		}
		return err
	}
	batch := shareRuleBatch(shareRuleIfaces(out), ifaces)
	if batch == "" {
		return nil
	}
	_, err = ip(batch, "-4", "-batch", "-")
	return err
}

// shareRuleIfaces picks from `ip -j rule show` the interfaces the share rules
// are for: at LinuxShareRuleIndex, coming in on an interface, looking up the
// table of the tunnel.
func shareRuleIfaces(listing string) []string {
	var rules []struct {
		Priority int    `json:"priority"`
		Table    string `json:"table"`
		Iif      string `json:"iif"`
	}
	if json.Unmarshal([]byte(listing), &rules) != nil {
		return nil
	}
	var out []string
	for _, rule := range rules {
		if rule.Priority == LinuxShareRuleIndex && rule.Table == strconv.Itoa(compile.LinuxRouteTable) && rule.Iif != "" {
			out = append(out, rule.Iif)
		}
	}
	return out
}

// shareRuleBatch is the `ip -batch` script that turns the rules for have into
// the rules for want: each rule is removed by its whole shape, never by its
// priority alone.
func shareRuleBatch(have, want []string) string {
	wanted, had := map[string]bool{}, map[string]bool{}
	for _, iface := range want {
		wanted[iface] = true
	}
	var b strings.Builder
	for _, iface := range have {
		if !wanted[iface] || had[iface] {
			fmt.Fprintf(&b, "rule del priority %d iif %s lookup %d\n", LinuxShareRuleIndex, iface, compile.LinuxRouteTable)
		}
		had[iface] = true
	}
	added := map[string]bool{}
	for _, iface := range want {
		if had[iface] || added[iface] {
			continue
		}
		added[iface] = true
		fmt.Fprintf(&b, "rule add priority %d iif %s lookup %d\n", LinuxShareRuleIndex, iface, compile.LinuxRouteTable)
	}
	return b.String()
}
