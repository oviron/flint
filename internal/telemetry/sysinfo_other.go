//go:build !darwin && !windows

package telemetry

import (
	"bufio"
	"os"
	"strings"
)

// osVersion is the distribution and its version, such as ubuntu 24.04, from
// os-release.
func osVersion() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		f, err = os.Open("/usr/lib/os-release")
		if err != nil {
			return ""
		}
	}
	defer f.Close()
	var id, version string
	s := bufio.NewScanner(f)
	for s.Scan() {
		key, value, ok := strings.Cut(s.Text(), "=")
		if !ok {
			continue
		}
		value = strings.Trim(value, `"'`)
		switch key {
		case "ID":
			id = value
		case "VERSION_ID":
			version = value
		}
	}
	return strings.TrimSpace(id + " " + version)
}
