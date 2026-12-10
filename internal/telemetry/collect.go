package telemetry

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// maxRead is how much of a crash file is read at once: the newest crashes
// are the ones kept.
const maxRead = 1 << 20

// settle: a file written to this recently may hold a traceback still being
// written; it is read the next time.
const settle = 2 * time.Second

// Collect reads what the crash files gained since they were last read: the
// app's own, those of Sources and, on macOS, the system's crash reports of
// the app. The files of root's programs cannot be cut, so how far each was
// read is remembered. It returns the crashes it found.
func (r *Reporter) Collect() []Record {
	if !r.enabled() {
		return nil
	}
	r.collecting.Lock()
	defer r.collecting.Unlock()
	sources := append([]Source{{Process: "app", Path: r.path(HostCrashFile)}}, r.Sources...)
	var appCrashes []int64
	var found []Record
	for _, s := range sources {
		for _, rec := range r.readCrashFile(s) {
			if rec.Process == "app" {
				appCrashes = append(appCrashes, rec.Time)
			}
			r.Record(rec)
			found = append(found, rec)
		}
	}
	for _, rec := range r.collectIPS() {
		// A Go crash of the app ends in abort(), and the system reports it
		// too: the Go report says more.
		if slices.ContainsFunc(appCrashes, func(t int64) bool { return rec.Time >= t-ipsNearGo && rec.Time <= t+ipsNearGo }) {
			continue
		}
		r.Record(rec)
		found = append(found, rec)
	}
	return found
}

// exitSettle is how long after a Go crash of a process the app ran its
// crash file is read.
var exitSettle = settle + time.Second

// ipsNearGo is how close, in seconds, a system crash report of the app is
// to a Go crash of the app to be the same crash.
const ipsNearGo = 60

func (r *Reporter) readCrashFile(s Source) []Record {
	info, err := os.Stat(s.Path)
	if err != nil || r.now().Sub(info.ModTime()) < settle {
		return nil
	}
	size := info.Size()
	var from int64
	r.marksMu.Lock()
	from = r.readMarks().Offsets[s.Path]
	r.marksMu.Unlock()
	// Started anew since: read from its start.
	if size < from {
		from = 0
	}
	if size == from {
		return nil
	}
	start := max(from, size-maxRead)
	f, err := os.Open(s.Path)
	if err != nil {
		return nil
	}
	data := make([]byte, size-start)
	_, err = f.ReadAt(data, start)
	f.Close()
	if err != nil && err != io.EOF {
		return nil
	}
	r.updateMarks(func(m *marks) { m.Offsets[s.Path] = size })
	crashes := ParseGoCrashes(string(data), start > from)
	if len(crashes) > MaxPending {
		crashes = crashes[len(crashes)-MaxPending:]
	}
	records := make([]Record, 0, len(crashes))
	for i, c := range crashes {
		rec := goRecord(s.Process, c)
		// The file says nothing of when each crash happened, only when it
		// was last written: by the last of them. The others may be from
		// before consent and stay for the person to decide.
		rec.Time = info.ModTime().Unix()
		if i == len(crashes)-1 {
			rec.At = info.ModTime()
		}
		records = append(records, rec)
	}
	return records
}

func goRecord(process string, c GoCrash) Record {
	rec := Record{Process: process, Kind: "go", Type: c.Type, Summary: c.Value, Frames: c.Frames, Detail: c.Raw}
	if c.Signal != "" {
		rec.Tags = map[string]string{"signal": c.Signal}
	}
	return rec
}

// Exited is told that a process the app ran ended by itself: the core of
// the local port and the system proxy, or the window. output is the end of
// what it wrote to stderr. A failure is kept as a crash, and counted in the
// statistics. A Go crash is in the process's crash file, which is read
// now; the window marks an error it did not handle with WindowCrashMark.
func (r *Reporter) Exited(process string, state *os.ProcessState, output []byte) {
	if !r.enabled() || state == nil {
		return
	}
	end := exitOf(state)
	if end.ok() {
		return
	}
	text := strings.ReplaceAll(string(output), "\r\n", "\n")
	if crashes := ParseGoCrashes(text, true); len(crashes) > 0 {
		r.Track("process_exit", map[string]any{"process": process, "reason": "panic"})
		// The crash file has the whole report: read once it has settled.
		// If it was not written, the end of stderr is the report.
		fallback := goRecord(process, crashes[len(crashes)-1])
		fallback.At = r.now()
		time.AfterFunc(exitSettle, func() {
			for _, rec := range r.Collect() {
				if rec.Process == process && rec.Kind == "go" {
					return
				}
			}
			r.Record(fallback)
		})
		return
	}
	reason := "code"
	if end.signal != "" {
		reason = end.signal
	}
	rec, isWindow := windowCrash(text)
	if isWindow {
		reason = "exception"
		rec.Process = process
	} else {
		if end.quiet() {
			// Ended from outside, as by signing out or the system running
			// out of memory: counted, not a crash of Flint's.
			r.Track("process_exit", map[string]any{"process": process, "reason": reason})
			return
		}
		rec = Record{Process: process, Kind: "exit", Type: end.typ(), Summary: end.summary(), Detail: scrubLines(text)}
		if end.signal != "" {
			rec.Tags = map[string]string{"signal": end.signal}
		} else {
			rec.Tags = map[string]string{"exit_code": end.codeText()}
		}
	}
	r.Track("process_exit", map[string]any{"process": process, "reason": reason})
	r.Record(rec)
}

// processEnd is how a process ended: a signal's name, or a code.
type processEnd struct {
	signal string
	code   int64
}

func (e processEnd) ok() bool { return e.signal == "" && e.code == 0 }

// quiet: an end that comes from outside the program, not from a fault in it.
func (e processEnd) quiet() bool {
	switch e.signal {
	case "SIGTERM", "SIGINT", "SIGHUP", "SIGPIPE", "SIGKILL":
		return true
	}
	return false
}

func (e processEnd) codeText() string {
	// NTSTATUS codes, such as 0xC0000005, read better in hex.
	if e.code > 0xffff || e.code < 0 {
		return fmt.Sprintf("0x%08X", uint32(e.code))
	}
	return fmt.Sprint(e.code)
}

func (e processEnd) typ() string {
	if e.signal != "" {
		return e.signal
	}
	return "exit " + e.codeText()
}

func (e processEnd) summary() string {
	if e.signal != "" {
		return "ended by " + e.signal
	}
	return "exited with code " + e.codeText()
}

// WindowCrashMark is the line the Windows window writes to stderr before an
// error it did not handle, ahead of the error's text; it then exits with 70.
const WindowCrashMark = "FLINT-WINDOW-CRASH"

// netFrame is a frame of a .NET stack: `   at Ns.Type.Method(args) in path:line 12`.
var netFrame = regexp.MustCompile(`^\s+at (.+?)\((.*?)\)(?: in (.+):line (\d+))?\s*$`)

// windowCrash reads the error the window marked, if any.
func windowCrash(text string) (Record, bool) {
	i := strings.LastIndex(text, WindowCrashMark)
	if i < 0 {
		return Record{}, false
	}
	body := strings.TrimSpace(text[i+len(WindowCrashMark):])
	lines := strings.Split(body, "\n")
	first := strings.TrimSpace(lines[0])
	typ, message, found := strings.Cut(first, ": ")
	if !found {
		typ, message = first, ""
	}
	rec := Record{Kind: "window", Type: typ, Summary: ScrubLog(message), Detail: scrubLines(body)}
	var frames []Frame
	for _, line := range lines[1:] {
		m := netFrame.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		f := Frame{Function: m[1]}
		if dot := strings.LastIndex(m[1], "."); dot > 0 {
			f.Module = m[1][:dot]
		}
		if m[3] != "" {
			path := ScrubPath(m[3])
			f.AbsPath = path
			f.File = path[strings.LastIndexAny(path, `/\`)+1:]
			fmt.Sscan(m[4], &f.Line)
		}
		inApp := strings.HasPrefix(m[1], "Flint")
		f.InApp = &inApp
		frames = append(frames, f)
	}
	slices.Reverse(frames)
	rec.Frames = frames
	return rec, true
}

// scrubLines cleans a text line by line, cut to what a record keeps.
func scrubLines(text string) string {
	text = tailBytes(strings.TrimRight(text, "\n"), maxDetail)
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = ScrubLog(line)
	}
	return strings.Join(lines, "\n")
}
