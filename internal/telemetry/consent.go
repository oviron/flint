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
// computer unless the switch is true. CrashesSince and StatsSince are when
// each was last turned on: a crash from before it happened without consent
// and is never sent unasked, and what was queued before it belongs to a
// consent taken back since and never leaves.
type Consent struct {
	Crashes      *bool      `json:"crashes"`
	Stats        *bool      `json:"stats"`
	CrashesSince *time.Time `json:"crashesSince,omitempty"`
	StatsSince   *time.Time `json:"statsSince,omitempty"`
}

// CrashesOn and StatsOn are the two switches.
func (c Consent) CrashesOn() bool { return c.Crashes != nil && *c.Crashes }
func (c Consent) StatsOn() bool   { return c.Stats != nil && *c.Stats }

// Asked reports whether the person answered the question.
func (c Consent) Asked() bool { return c.Crashes != nil || c.Stats != nil }

// queuedIn reports whether something queued at t for the switch whose last
// turning on was since belongs to the consent in force.
func queuedIn(since *time.Time, t time.Time) bool {
	return since != nil && !t.Before(*since)
}

// covers reports whether a crash that happened no earlier than after may be
// reported without asking; a crash of unknown time (zero) never is.
func (c Consent) covers(after time.Time) bool {
	return c.CrashesOn() && c.CrashesSince != nil && !after.IsZero() && !after.Before(*c.CrashesSince)
}

// The files of <data>/telemetry. Consent is written by the app and by the
// command line; everything else by the app alone.
const (
	consentFile   = "telemetry.json"
	lockName      = "telemetry.lock"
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
// The app and the command line take turns on the folder's lock, so neither
// writes back a consent it read before the other changed it.
func WriteConsent(dir string, crashes, stats *bool) (Consent, error) {
	if crashes == nil && stats == nil {
		return ReadConsent(dir), errors.New("no switch to set")
	}
	unlock, err := lockDir(dir)
	if err != nil {
		return ReadConsent(dir), err
	}
	defer unlock()
	return writeConsent(dir, crashes, stats, time.Now())
}

// lockDir waits until the folder's lock is this caller's alone. Each call
// opens the file anew, so callers of one program wait for each other too;
// the system lets go of it when the program ends.
func lockDir(dir string) (unlock func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

// writeConsent changes the consent; the caller holds the folder's lock.
func writeConsent(dir string, crashes, stats *bool, now time.Time) (Consent, error) {
	// As it reads back from the file.
	now = now.Round(0)
	c := ReadConsent(dir)
	wasOn, wasStats := c.CrashesOn(), c.StatsOn()
	if crashes != nil {
		c.Crashes = boolPtr(*crashes)
	}
	if stats != nil {
		c.Stats = boolPtr(*stats)
	}
	switch {
	case !c.CrashesOn():
		c.CrashesSince = nil
	case !wasOn || c.CrashesSince == nil:
		c.CrashesSince = &now
	}
	switch {
	case !c.StatsOn():
		c.StatsSince = nil
	case !wasStats || c.StatsSince == nil:
		c.StatsSince = &now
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
// alone: a write cut short leaves the old file, not half of one. Each write
// has a file aside of its own, so two writers never mix theirs.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, 0o600)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// clearDir removes the files of a directory of records.
func clearDir(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		os.Remove(filepath.Join(dir, e.Name()))
	}
}
