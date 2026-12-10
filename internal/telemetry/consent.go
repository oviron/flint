package telemetry

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Consent is what the person agreed to send: crash reports and usage
// statistics, each true, false or nil (not asked yet). Nothing leaves the
// computer unless the switch is true. CrashesSince is when crash reports
// were last turned on: a crash from before it happened without consent and
// is never sent unasked.
type Consent struct {
	Crashes      *bool `json:"crashes"`
	Stats        *bool `json:"stats"`
	CrashesSince int64 `json:"crashesSince,omitempty"`
}

// CrashesOn and StatsOn are the two switches.
func (c Consent) CrashesOn() bool { return c.Crashes != nil && *c.Crashes }
func (c Consent) StatsOn() bool   { return c.Stats != nil && *c.Stats }

// Asked reports whether the person answered the question.
func (c Consent) Asked() bool { return c.Crashes != nil || c.Stats != nil }

// covers reports whether a crash at t, in Unix seconds, may be reported
// without asking.
func (c Consent) covers(t int64) bool {
	return c.CrashesOn() && c.CrashesSince != 0 && t >= c.CrashesSince
}

// The files of <data>/telemetry. Consent is written by the app and by the
// command line; everything else by the app alone.
const (
	consentFile   = "telemetry.json"
	marksFile     = "marks.json"
	endpointsFile = "endpoints.json"
	statsFile     = "stats.jsonl"
	pendingDir    = "pending"
	outboxDir     = "outbox"
	// HostCrashFile is where the app's own Go runtime writes a fatal error.
	HostCrashFile = "crash-app.log"
)

// ReadConsent reads the consent kept in dir; a missing, torn or foreign file
// is no consent.
func ReadConsent(dir string) Consent {
	var c Consent
	data, err := os.ReadFile(filepath.Join(dir, consentFile))
	if err != nil || json.Unmarshal(data, &c) != nil {
		return Consent{}
	}
	return c
}

// WriteConsent sets the switches given, keeping the other as it is, and
// returns the consent now kept. Turning statistics off drops the events
// waiting to be sent; turning crash reports off drops the reports waiting to
// be sent. The crashes kept on this computer stay for the person to decide.
func WriteConsent(dir string, crashes, stats *bool) (Consent, error) {
	if crashes == nil && stats == nil {
		return ReadConsent(dir), errors.New("no switch to set")
	}
	return writeConsent(dir, crashes, stats, time.Now())
}

func writeConsent(dir string, crashes, stats *bool, now time.Time) (Consent, error) {
	c := ReadConsent(dir)
	wasOn := c.CrashesOn()
	if crashes != nil {
		c.Crashes = boolPtr(*crashes)
	}
	if stats != nil {
		c.Stats = boolPtr(*stats)
	}
	switch {
	case !c.CrashesOn():
		c.CrashesSince = 0
	case !wasOn || c.CrashesSince == 0:
		c.CrashesSince = now.Unix()
	}
	data, err := json.MarshalIndent(struct {
		Version int `json:"version"`
		Consent
	}{1, c}, "", "  ")
	if err != nil {
		return c, err
	}
	if err := writeFile(filepath.Join(dir, consentFile), data); err != nil {
		return c, err
	}
	if !c.StatsOn() {
		os.Remove(filepath.Join(dir, statsFile))
	}
	if !c.CrashesOn() {
		clearDir(filepath.Join(dir, outboxDir))
	}
	return c, nil
}

func boolPtr(b bool) *bool { return &b }

// writeFile writes data aside and moves it in place, readable by its owner
// alone: a write cut short leaves the old file, not half of one.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// clearDir removes the files of a directory of records.
func clearDir(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		os.Remove(filepath.Join(dir, e.Name()))
	}
}
