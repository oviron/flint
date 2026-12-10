package telemetry

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Usage statistics for Aptabase, through its /api/v0/events ingest, as the
// Android app sends them. Events wait in stats.jsonl, one JSON event per
// line, and leave in batches.
const (
	statsBatch     = 25
	maxEvents      = 500
	maxStatsBytes  = 512 << 10
	maxEventAge    = 23 * time.Hour // Aptabase refuses events older than a day
	sessionIdle    = time.Hour
	maxEventName   = 60
	maxPropKey     = 40
	maxPropValue   = 180
	sessionRandom  = 100_000_000
	maxLocaleChars = 10
)

// statsEvent is one event as Aptabase takes it.
type statsEvent struct {
	Timestamp   string         `json:"timestamp"`
	SessionID   string         `json:"sessionId"`
	EventName   string         `json:"eventName"`
	SystemProps map[string]any `json:"systemProps"`
	Props       map[string]any `json:"props"`
}

// Track queues an event when statistics are on; props are fixed labels and
// numbers, never names, hosts or addresses.
func (r *Reporter) Track(name string, props map[string]any) {
	if !r.enabled() {
		return
	}
	r.mu.Lock()
	r.reloadLocked()
	if !r.consent.StatsOn() {
		os.Remove(r.path(statsFile))
		r.mu.Unlock()
		return
	}
	r.trackLocked(name, props)
	r.mu.Unlock()
	r.changed()
	r.poke()
}

// trackLocked queues the event; caller holds mu.
func (r *Reporter) trackLocked(name string, props map[string]any) {
	now := r.now()
	if r.sessionID == "" || now.Sub(r.sessionTouched) > sessionIdle {
		r.sessionID = fmt.Sprintf("%d%08d", now.Unix(), rand.IntN(sessionRandom))
	}
	r.sessionTouched = now
	if len(name) > maxEventName {
		name = name[:maxEventName]
	}
	clean := map[string]any{}
	for k, v := range props {
		if len(k) > maxPropKey {
			k = k[:maxPropKey]
		}
		switch v := v.(type) {
		case nil:
		case bool, int, int64, float64:
			clean[k] = v
		default:
			s := fmt.Sprint(v)
			if len(s) > maxPropValue {
				s = s[:maxPropValue]
			}
			clean[k] = s
		}
	}
	line, err := json.Marshal(statsEvent{
		Timestamp:   now.UTC().Format(time.RFC3339Nano),
		SessionID:   r.sessionID,
		EventName:   name,
		SystemProps: r.systemProps(),
		Props:       clean,
	})
	if err != nil {
		return
	}
	lines := append(r.statsLines(), string(line))
	// At most maxEvents and maxStatsBytes; the oldest go.
	size := 0
	keep := len(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		size += len(lines[i]) + 1
		if size > maxStatsBytes || len(lines)-i > maxEvents {
			break
		}
		keep = i
	}
	// A full disk loses this event, nothing more.
	if r.writeStats(lines[keep:]) == nil {
		r.statsCount = len(lines) - keep
	}
}

func (r *Reporter) systemProps() map[string]any {
	locale := r.Lang
	if locale == "" {
		locale = "en"
	}
	if len(locale) > maxLocaleChars {
		locale = locale[:maxLocaleChars]
	}
	return map[string]any{
		"isDebug":    r.rel.Channel == "dev",
		"osName":     r.rel.OS,
		"osVersion":  r.rel.OSVersion,
		"locale":     locale,
		"appVersion": r.rel.Version,
		"sdkVersion": r.rel.client(),
	}
}

// statsLines reads the queue; caller holds mu.
func (r *Reporter) statsLines() []string {
	f, err := os.Open(r.path(statsFile))
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines []string
	s := bufio.NewScanner(io.LimitReader(f, 2*maxStatsBytes))
	s.Buffer(make([]byte, 64<<10), maxStatsBytes)
	for s.Scan() {
		if line := strings.TrimSpace(s.Text()); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// writeStats replaces the queue; caller holds mu.
func (r *Reporter) writeStats(lines []string) error {
	if len(lines) == 0 {
		err := os.Remove(r.path(statsFile))
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return writeFile(r.path(statsFile), []byte(strings.Join(lines, "\n")+"\n"))
}

// flushStats sends the queue a batch at a time; false when it should be
// tried again later.
func (r *Reporter) flushStats(ctx context.Context) bool {
	ends := r.endpoints()
	for range maxEvents/statsBatch + 1 {
		r.mu.Lock()
		r.reloadLocked()
		if !r.consent.StatsOn() {
			os.Remove(r.path(statsFile))
			r.mu.Unlock()
			return true
		}
		if ctx.Err() != nil {
			r.mu.Unlock()
			return true
		}
		all := r.statsLines()
		cutoff := r.now().Add(-maxEventAge)
		var fresh []string
		for _, line := range all {
			var e struct {
				Timestamp time.Time `json:"timestamp"`
			}
			// A torn line goes with the expired ones, and so does one
			// queued under a consent taken back since.
			if json.Unmarshal([]byte(line), &e) == nil && !e.Timestamp.Before(cutoff) && queuedIn(r.consent.StatsSince, e.Timestamp) {
				fresh = append(fresh, line)
			}
		}
		if len(fresh) != len(all) {
			_ = r.writeStats(fresh)
		}
		r.mu.Unlock()
		if len(fresh) == 0 {
			return true
		}
		if !ends.statsOn() {
			// Kept within the queue's bounds until there is somewhere to go.
			return true
		}
		batch := fresh[:min(statsBatch, len(fresh))]
		status, err := r.postStats(ctx, ends, "["+strings.Join(batch, ",")+"]")
		if err != nil {
			return false
		}
		// 400, 413 and 422 will never be taken: the batch goes as if sent.
		if status/100 != 2 && status != 400 && status != 413 && status != 422 {
			return false
		}
		r.mu.Lock()
		sent := map[string]int{}
		for _, line := range batch {
			sent[line]++
		}
		var rest []string
		for _, line := range r.statsLines() {
			if sent[line] > 0 {
				sent[line]--
				continue
			}
			rest = append(rest, line)
		}
		_ = r.writeStats(rest)
		r.mu.Unlock()
	}
	return true
}

func (r *Reporter) postStats(ctx context.Context, ends Endpoints, body string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ends.eventsURL(), bytes.NewReader([]byte(body)))
	if err != nil {
		return 0, err
	}
	req.Header.Set("App-Key", ends.StatsKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", r.rel.client())
	resp, err := r.http().Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, nil
}

// statsQueued counts the events waiting; caller holds mu.
func (r *Reporter) statsQueued() int { return len(r.statsLines()) }

func (r *Reporter) path(name string) string { return filepath.Join(r.Dir, name) }
