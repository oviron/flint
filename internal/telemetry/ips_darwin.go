package telemetry

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/oviron/flint/internal/build"
)

// collectIPS takes the system's crash reports of this app newer than the
// last one taken. The first time it only marks where to start: reports from
// before are not the reporter's to take.
func (r *Reporter) collectIPS() []Record {
	dir := r.ipsDir
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		dir = filepath.Join(home, "Library", "Logs", "DiagnosticReports")
	}
	now := r.now()
	var records []Record
	r.updateMarks(func(m *marks) {
		if m.IPS == 0 {
			m.IPS = now.Unix()
			return
		}
		entries, _ := os.ReadDir(dir)
		newest := m.IPS
		for _, e := range entries {
			// The app's executable is Flint in both bundles; the bundle ID
			// tells them apart.
			if !strings.HasPrefix(e.Name(), "Flint") || !strings.HasSuffix(e.Name(), ".ips") {
				continue
			}
			info, err := e.Info()
			if err != nil || info.ModTime().Unix() <= m.IPS {
				continue
			}
			newest = max(newest, info.ModTime().Unix())
			data, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			if rec, ok := parseIPS(data, build.AppID(), info.ModTime()); ok {
				records = append(records, rec)
			}
		}
		m.IPS = newest
	})
	if len(records) > MaxPending {
		records = records[len(records)-MaxPending:]
	}
	return records
}
