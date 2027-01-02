package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Internet Sharing serves the devices it shares with on a bridge of its own:
// with ap1 in it for Wi-Fi, with the shared ports (NAT.SharingDevices of
// natPlist) for a cable. Virtual machines and containers have bridges too,
// and those are none of Flint's business.
const (
	natPlist   = "/Library/Preferences/SystemConfiguration/com.apple.nat.plist"
	wifiShared = "ap1"
)

// detectShared finds the bridges Internet Sharing serves, with their IPv4
// networks, sorted by name. A bridge it cannot look into is an error, not
// "nothing shared": the caller keeps what it found before.
func detectShared() ([]ShareTarget, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var nat *natSharing
	var out []ShareTarget
	// One that cannot be read does not hide the others.
	var unread []error
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || !strings.HasPrefix(iface.Name, "bridge") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			unread = append(unread, fmt.Errorf("the addresses of %s: %w", iface.Name, err))
			continue
		}
		prefix, ok := firstIPv4(addrs, true)
		if !ok {
			continue
		}
		text, err := run("/sbin/ifconfig", iface.Name)
		if err != nil {
			unread = append(unread, fmt.Errorf("reading the members of %s: %w", iface.Name, err))
			continue
		}
		members := parseBridgeMembers(text)
		if !contains(members, wifiShared) {
			// Read once, and only when a bridge is not the Wi-Fi one.
			if nat == nil {
				var err error
				if nat, err = readNAT(natPlist); err != nil {
					unread = append(unread, err)
					nat = nil
					continue
				}
			}
			if !nat.shares(members) {
				continue
			}
		}
		out = append(out, ShareTarget{Interface: iface.Name, Prefix: prefix, Index: iface.Index})
	}
	return sortTargets(out), errors.Join(unread...)
}

// parseBridgeMembers reads the members of a bridge from what ifconfig says
// of it: "member: en5 flags=…".
func parseBridgeMembers(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "member:" {
			out = append(out, fields[1])
		}
	}
	return out
}

// natSharing is what the settings of Internet Sharing say.
type natSharing struct {
	enabled bool
	devices []string
}

// shares says whether Internet Sharing is on and serves one of members.
func (n *natSharing) shares(members []string) bool {
	if n == nil || !n.enabled {
		return false
	}
	for _, m := range members {
		if contains(n.devices, m) {
			return true
		}
	}
	return false
}

// readNAT reads the settings of Internet Sharing; nil, nil when there are none.
// The file holds data that JSON cannot carry, so the two keys are taken one
// by one: the switch as it is written, the list as JSON.
func readNAT(path string) (*natSharing, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat %s: %w", path, err)
	}
	enabled, err := run("/usr/bin/plutil", "-extract", "NAT.Enabled", "raw", "-o", "-", path)
	if err != nil {
		if isMissingNATKey(enabled, err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading NAT.Enabled: %w", err)
	}
	devices, err := run("/usr/bin/plutil", "-extract", "NAT.SharingDevices", "json", "-o", "-", path)
	if err != nil {
		if !isMissingNATKey(devices, err) {
			return nil, fmt.Errorf("reading NAT.SharingDevices: %w", err)
		}
		devices = ""
	}
	on, list := parseNATPlist(enabled, []byte(devices))
	return &natSharing{enabled: on, devices: list}, nil
}

// isMissingNATKey: plutil says so, on whichever of its outputs.
func isMissingNATKey(out string, err error) bool {
	return err != nil && strings.Contains(out+err.Error(), "No value at that key path")
}

// parseNATPlist reads the two settings of Internet Sharing: NAT.Enabled as
// plutil writes a value raw ("1", "true"), and NAT.SharingDevices, the
// ports it shares on, as JSON.
func parseNATPlist(enabled string, devices []byte) (bool, []string) {
	on := false
	switch value := strings.TrimSpace(enabled); value {
	case "true":
		on = true
	case "false", "":
	default:
		n, err := strconv.Atoi(value)
		on = err == nil && n != 0
	}
	var list []string
	if err := json.Unmarshal(devices, &list); err != nil {
		list = nil
	}
	return on, list
}

// run starts a program of the system and returns what it printed.
func run(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("%w: %s", err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}

// Shared devices reach the tunnel only if the host forwards packets. Internet
// Sharing turns forwarding on itself; when it is off anyway, the guard turns
// it on and keeps what it was in forwardingFile, to put back once nothing
// is shared. The file outlives a helper that died.
var (
	forwardingFile = func() string { return filepath.Join(StateDir(), "share-forwarding") }
	readForwarding = func() (string, error) {
		out, err := run("/usr/sbin/sysctl", "-n", "net.inet.ip.forwarding")
		return strings.TrimSpace(out), err
	}
	writeForwarding = func(value string) error {
		_, err := run("/usr/sbin/sysctl", "-w", "net.inet.ip.forwarding="+value)
		return err
	}
	// findShared is detectShared; replaced in tests.
	findShared = detectShared
)

// ensureForwarding turns IPv4 forwarding on. The first value it changed is
// the one kept: a second change must not take "on" for what to restore.
func ensureForwarding() error {
	value, err := readForwarding()
	if err != nil {
		return err
	}
	if value != "0" {
		return nil
	}
	path := forwardingFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	switch {
	case err == nil:
		_, err = f.WriteString(value)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(path)
			return err
		}
	case !errors.Is(err, os.ErrExist):
		return err
	}
	return writeForwarding("1")
}

// restoreForwarding puts forwarding back as it was before the guard turned
// it on, unless Internet Sharing, which needs it, is on now.
func restoreForwarding() error {
	saved, err := os.ReadFile(forwardingFile())
	if err != nil {
		return nil
	}
	// Not knowing whether the system shares is not knowing whether it needs
	// forwarding: the file stays for the next time.
	targets, err := findShared()
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		if value := strings.TrimSpace(string(saved)); value == "0" {
			if err := writeForwarding(value); err != nil {
				return err
			}
		}
	}
	return os.Remove(forwardingFile())
}
