package telemetry

import (
	"regexp"
	"strconv"
	"strings"
)

// Frame is one frame of a stack, as Sentry reads it; a stack lists them
// oldest call first.
type Frame struct {
	Function string `json:"function"`
	Module   string `json:"module,omitempty"`
	File     string `json:"filename,omitempty"`
	AbsPath  string `json:"abs_path,omitempty"`
	Line     int    `json:"lineno,omitempty"`
	InApp    *bool  `json:"in_app,omitempty"`
}

// GoCrash is a fatal error of a Go program as the runtime writes it to the
// file runtime/debug.SetCrashOutput names.
type GoCrash struct {
	// Type is "panic", "fatal error" or the signal's name ("SIGSEGV").
	Type string
	// Value is the first line of the message, scrubbed.
	Value string
	// Signal is the signal of `[signal SIGSEGV: …]` under a panic, if any.
	Signal string
	// Frames are the crashing goroutine's, oldest call first.
	Frames []Frame
	// Raw is the whole traceback, its message lines scrubbed, cut to maxRaw.
	Raw string
}

// maxRaw is how much of a traceback a report carries.
const maxRaw = 64 << 10

var (
	goHeader    = regexp.MustCompile(`^(panic|fatal error|SIG[A-Z0-9]+): ?(.*)$`)
	goSignal    = regexp.MustCompile(`^\[signal (SIG[A-Z0-9]+)`)
	goGoroutine = regexp.MustCompile(`^goroutine \d+ .*\[.+]:$`)
	// With GOTRACEBACK=crash the line goes on with fp=, sp= and pc=.
	goFileLine  = regexp.MustCompile(`^\t(.+?):(\d+)(?: \+0x[0-9a-f]+)?(?: .*)?$`)
	goCreatedBy = regexp.MustCompile(`^created by (.+?)(?: in goroutine \d+)?$`)
)

// ParseGoCrashes finds every crash in text: the file is appended to, so a
// few may wait in it. cutAtStart: the text is the end of a longer file, so
// what comes before its first header is the end of a crash whose start was
// not read. A port of GoCrashParser.kt of the Android app.
func ParseGoCrashes(text string, cutAtStart bool) []GoCrash {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if cutAtStart {
		from := -1
		for i, line := range lines {
			if goHeader.MatchString(line) {
				from = i
				break
			}
		}
		if from < 0 {
			return nil
		}
		lines = lines[from:]
	}
	var crashes []GoCrash
	for _, part := range splitCrashes(lines) {
		if c, ok := parseGoCrash(part); ok {
			crashes = append(crashes, c)
		}
	}
	return crashes
}

// splitCrashes: a crash begins with a header line; a header seen before any
// goroutine of the current crash still belongs to it (`panic: …` then
// `fatal error: …`), and lines before the first header (`runtime: out of
// memory: …`) go with it.
func splitCrashes(lines []string) [][]string {
	var crashes [][]string
	var current []string
	hasHeader, hasGoroutine := false, false
	for _, line := range lines {
		header := goHeader.MatchString(line)
		if header && hasHeader && hasGoroutine {
			crashes = append(crashes, current)
			current = nil
			hasGoroutine = false
		}
		if header {
			hasHeader = true
		}
		if goGoroutine.MatchString(line) {
			hasGoroutine = true
		}
		current = append(current, line)
	}
	if hasHeader {
		crashes = append(crashes, current)
	}
	return crashes
}

func parseGoCrash(lines []string) (GoCrash, bool) {
	var c GoCrash
	found := false
	for _, line := range lines {
		if m := goHeader.FindStringSubmatch(line); m != nil {
			c.Type, c.Value = m[1], ScrubLog(strings.TrimSpace(m[2]))
			found = true
			break
		}
	}
	if !found {
		return c, false
	}
	for _, line := range lines {
		if m := goSignal.FindStringSubmatch(line); m != nil {
			c.Signal = m[1]
			break
		}
	}
	if c.Signal == "" && strings.HasPrefix(c.Type, "SIG") {
		c.Signal = c.Type
	}
	frames := crashingFrames(lines)
	for i, j := 0, len(frames)-1; i < j; i, j = i+1, j-1 {
		frames[i], frames[j] = frames[j], frames[i]
	}
	c.Frames = frames
	c.Raw = scrubbedRaw(lines)
	if len(c.Raw) > maxRaw {
		c.Raw = c.Raw[:maxRaw]
	}
	return c, true
}

// crashingFrames: the first goroutine printed is the one that crashed;
// newest call first.
func crashingFrames(lines []string) []Frame {
	start := -1
	for i, line := range lines {
		if goGoroutine.MatchString(line) {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	var frames []Frame
	function := ""
	for _, line := range lines[start+1:] {
		if strings.TrimSpace(line) == "" {
			break
		}
		if m := goFileLine.FindStringSubmatch(line); m != nil {
			if function != "" {
				n, _ := strconv.Atoi(m[2])
				path := ScrubPath(m[1])
				module := goModule(function)
				inApp := module != "runtime" && !strings.Contains(path, "/src/runtime/")
				frames = append(frames, Frame{
					Function: function,
					Module:   module,
					File:     path[strings.LastIndexAny(path, `/\`)+1:],
					AbsPath:  path,
					Line:     n,
					InApp:    &inApp,
				})
			}
			function = ""
		} else {
			function = goFunction(line)
		}
	}
	return frames
}

// goFunction: `pkg/path.(*Type).Method(0x1, {0x2, 0x3})` →
// `pkg/path.(*Type).Method`; `created by pkg.fn in goroutine 7` → `pkg.fn`;
// `...additional frames elided...` → "".
func goFunction(line string) string {
	if strings.HasPrefix(line, "...") {
		return ""
	}
	if m := goCreatedBy.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	if open := strings.LastIndex(line, "("); strings.HasSuffix(line, ")") && open > 0 {
		return line[:open]
	}
	return line
}

// goModule is the package: everything up to the first dot after the last slash.
func goModule(function string) string {
	slash := strings.LastIndex(function, "/")
	dot := strings.Index(function[slash+1:], ".")
	if dot < 0 {
		return function
	}
	return function[:slash+1+dot]
}

// scrubbedRaw: message lines can carry what the person dialled; frames and
// goroutine headers carry code locations, which the scrubber would mangle
// (module paths look like hosts), so only lines before the first stack are
// scrubbed, and paths everywhere.
func scrubbedRaw(lines []string) string {
	end := len(lines)
	for i, line := range lines {
		if goGoroutine.MatchString(line) || line == "runtime stack:" {
			end = i
			break
		}
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		if i < end {
			out[i] = ScrubLog(line)
		} else {
			out[i] = ScrubPath(line)
		}
	}
	return strings.TrimRight(strings.Join(out, "\n"), " \t\r\n")
}
