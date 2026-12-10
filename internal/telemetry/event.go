package telemetry

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/oviron/flint/internal/say"
)

// release is which build runs, as reports and statistics name it.
type release struct {
	Version string
	// Channel is "release" or "dev".
	Channel string
	// OS is "macOS", "Windows" or "Linux"; OSVersion its version.
	OS        string
	OSVersion string
	Arch      string
}

// client names the app to the collectors: sentry_client, the User-Agent and
// the statistics' sdkVersion.
func (r release) client() string { return "flint-desktop/" + r.Version }

// event is a Sentry event, as Bugsink reads it. It carries no user, no
// device ID, no host name and no server_name.
type event struct {
	EventID     string            `json:"event_id"`
	Timestamp   string            `json:"timestamp"`
	Platform    string            `json:"platform"`
	Level       string            `json:"level"`
	Release     string            `json:"release"`
	Environment string            `json:"environment"`
	SDK         map[string]string `json:"sdk"`
	Contexts    map[string]any    `json:"contexts"`
	Tags        map[string]string `json:"tags"`
	Message     *eventMessage     `json:"message,omitempty"`
	Exception   *eventExceptions  `json:"exception,omitempty"`
	Extra       map[string]string `json:"extra,omitempty"`
}

type eventMessage struct {
	Formatted string `json:"formatted"`
}

type eventExceptions struct {
	Values []eventException `json:"values"`
}

type eventException struct {
	Type       string           `json:"type"`
	Value      string           `json:"value"`
	Mechanism  map[string]any   `json:"mechanism"`
	Stacktrace *eventStacktrace `json:"stacktrace,omitempty"`
}

type eventStacktrace struct {
	Frames []Frame `json:"frames"`
}

// maxLog is how much of the log a problem report carries: Bugsink takes an
// event of up to 1 MiB, and the log is its only big part.
const maxLog = 200 << 10

func (r release) base(id string, at time.Time, level string) event {
	name, version, _ := strings.Cut(r.client(), "/")
	return event{
		EventID:     id,
		Timestamp:   at.UTC().Format(time.RFC3339),
		Platform:    "go",
		Level:       level,
		Release:     "flint-desktop@" + r.Version,
		Environment: r.Channel,
		SDK:         map[string]string{"name": name, "version": version},
		// Only what tells builds and systems apart.
		Contexts: map[string]any{
			"os":     map[string]string{"name": r.OS, "version": r.OSVersion},
			"device": map[string]string{"arch": r.Arch},
			"app":    map[string]string{"app_name": "Flint", "app_version": r.Version, "build_type": r.Channel},
		},
		Tags: map[string]string{"os": r.OS, "arch": r.Arch},
	}
}

// crashEvent is the report of a crash. Its ID comes from the record's: a
// record sent twice (a retry after a lost answer) is one event to Bugsink.
func (r release) crashEvent(c Record) event {
	e := r.base(stableEventID(c.ID), time.Unix(c.Time, 0), "fatal")
	e.Tags["process"] = c.Process
	e.Tags["crash_source"] = c.Kind
	for k, v := range c.Tags {
		e.Tags[k] = v
	}
	ex := eventException{
		Type:      c.Type,
		Value:     c.Summary,
		Mechanism: map[string]any{"type": "flint_" + c.Kind, "handled": false},
	}
	if len(c.Frames) > 0 {
		ex.Stacktrace = &eventStacktrace{Frames: c.Frames}
	}
	e.Exception = &eventExceptions{Values: []eventException{ex}}
	if c.Detail != "" {
		e.Extra = map[string]string{"detail": c.Detail}
	}
	e.fit()
	return e
}

// reportEvent is a message from the person, with the end of the log if they
// chose to add it.
func (r release) reportEvent(text, log string, now time.Time) event {
	e := r.base(newID(), now, "info")
	e.Message = &eventMessage{Formatted: Scrub(text)}
	e.Tags["report"] = "user"
	if log != "" {
		e.Extra = map[string]string{"log": tailBytes(ScrubLog(log), maxLog)}
	}
	e.fit()
	return e
}

// stableEventID is a UUID made from the record's ID, as Java's
// UUID.nameUUIDFromBytes makes one: the Android app names its records' events
// the same way.
func stableEventID(recordID string) string {
	sum := md5.Sum([]byte("flint-pending:" + recordID))
	sum[6] = sum[6]&0x0f | 0x30
	sum[8] = sum[8]&0x3f | 0x80
	return hex.EncodeToString(sum[:])
}

// envelope wraps one event for the envelope endpoint.
func envelope(e event, dsn string, now time.Time) ([]byte, error) {
	payload, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	header, _ := json.Marshal(map[string]string{
		"event_id": e.EventID,
		"sent_at":  now.UTC().Format(time.RFC3339Nano),
		"dsn":      dsn,
	})
	item, _ := json.Marshal(map[string]any{"type": "event", "length": len(payload), "content_type": "application/json"})
	var b bytes.Buffer
	b.Write(header)
	b.WriteByte('\n')
	b.Write(item)
	b.WriteByte('\n')
	b.Write(payload)
	b.WriteByte('\n')
	return b.Bytes(), nil
}

// errNowhere: this copy has no collector to send to.
var errNowhere = say.New("there is nowhere to send reports from this copy")

// post sends one event; an error when the collector did not take it.
func (r *Reporter) post(ctx context.Context, e event) error {
	ends := r.endpoints()
	if !ends.crashesOn() {
		return errNowhere
	}
	body, err := envelope(e, ends.DSN, r.now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ends.envelopeURL(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	client := r.rel.client()
	req.Header.Set("Content-Type", "application/x-sentry-envelope")
	req.Header.Set("User-Agent", client)
	req.Header.Set("X-Sentry-Auth", fmt.Sprintf("Sentry sentry_version=7, sentry_key=%s, sentry_client=%s", ends.sentryKey(), client))
	resp, err := r.http().Do(req)
	if err != nil {
		return say.Errorf("the collector did not answer: %w", err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return say.Errorf("the collector answered %s", answer{resp.StatusCode, resp.Status})
	}
	return nil
}

// answer is the status the collector answered a report with.
type answer struct {
	code int
	text string
}

func (a answer) Error() string { return a.text }

// refused reports whether the collector answered that it will never take
// the report: a status of 4xx other than a timeout or too many requests.
func refused(err error) bool {
	var a answer
	if !errors.As(err, &a) {
		return false
	}
	return a.code/100 == 4 && a.code != http.StatusRequestTimeout && a.code != http.StatusTooManyRequests
}

// maxEvent is how large a report may be, well below what the collector
// takes (Bugsink: 1 MiB).
const maxEvent = 512 << 10

// fit cuts an event until it is at most maxEvent: the longest extra text
// first, then the oldest frames, then the message.
func (e *event) fit() {
	for range 64 {
		data, err := json.Marshal(e)
		if err != nil || len(data) <= maxEvent {
			return
		}
		over := len(data) - maxEvent
		if k := longestExtra(e.Extra); k != "" && len(e.Extra[k]) > 1024 {
			e.Extra[k] = tailBytes(e.Extra[k], max(len(e.Extra[k])-over, len(e.Extra[k])/2))
			continue
		}
		if e.Exception != nil && len(e.Exception.Values) > 0 {
			ex := &e.Exception.Values[0]
			if ex.Stacktrace != nil && len(ex.Stacktrace.Frames) > 1 {
				// The frames nearest the crash are the last.
				frames := ex.Stacktrace.Frames
				ex.Stacktrace.Frames = frames[len(frames)/2:]
				continue
			}
			if len(ex.Value) > 1024 {
				ex.Value = cut(ex.Value, len(ex.Value)/2)
				continue
			}
		}
		if e.Message != nil && len(e.Message.Formatted) > 1024 {
			e.Message.Formatted = cut(e.Message.Formatted, len(e.Message.Formatted)/2)
			continue
		}
		return
	}
}

func longestExtra(extra map[string]string) string {
	longest := ""
	for k, v := range extra {
		if longest == "" || len(v) > len(extra[longest]) {
			longest = k
		}
	}
	return longest
}

// cut is the first n bytes of text, not in the middle of a character.
func cut(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && text[n]&0xc0 == 0x80 {
		n--
	}
	return text[:n]
}

// tailBytes is the last max bytes of text, cut at a line where it can.
func tailBytes(text string, max int) string {
	if len(text) <= max {
		return text
	}
	tail := text[len(text)-max:]
	if i := strings.IndexByte(tail, '\n'); i >= 0 && i < len(tail)-1 {
		return tail[i+1:]
	}
	// Not in the middle of a character.
	for len(tail) > 0 && tail[0]&0xc0 == 0x80 {
		tail = tail[1:]
	}
	return tail
}

// osName is the system as reports name it.
func osName() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	}
	return runtime.GOOS
}
