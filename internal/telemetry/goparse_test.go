package telemetry

import (
	"strings"
	"testing"
)

const samplePanic = `panic: runtime error: index out of range [5] with length 3

goroutine 1 [running]:
github.com/oviron/flint/internal/core.Apply({0x0, 0x0}, {0xc000012345, 0x10, 0x10})
	github.com/oviron/flint/internal/core/core.go:42 +0x1c
main.main()
	github.com/oviron/flint/cmd/flint-core/main.go:70 +0x2a8
runtime.main()
	runtime/proc.go:283 +0x28b
exit status 2
`

func TestParseGoCrash(t *testing.T) {
	crashes := ParseGoCrashes(samplePanic, false)
	if len(crashes) != 1 {
		t.Fatalf("%d crashes", len(crashes))
	}
	c := crashes[0]
	if c.Type != "panic" || c.Value != "runtime error: index out of range [5] with length 3" || c.Signal != "" {
		t.Errorf("%+v", c)
	}
	if len(c.Frames) != 3 {
		t.Fatalf("frames %+v", c.Frames)
	}
	// Oldest call first, as Sentry wants it.
	if c.Frames[0].Function != "runtime.main" || *c.Frames[0].InApp {
		t.Errorf("first %+v", c.Frames[0])
	}
	last := c.Frames[2]
	if last.Function != "github.com/oviron/flint/internal/core.Apply" || last.Module != "github.com/oviron/flint/internal/core" ||
		last.File != "core.go" || last.Line != 42 || !*last.InApp {
		t.Errorf("last %+v", last)
	}
}

func TestParseGoCrashSignalAndSecrets(t *testing.T) {
	text := `panic: dial tcp 203.0.113.7:443: password=hunter2 refused
[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x1]

goroutine 7 [running]:
main.f(...)
	/home/tester/src/main.go:9 +0x1
created by main.main in goroutine 1
	/home/tester/src/main.go:3 +0x2
`
	withIdentity(t, "/home/tester", "tester", false)
	c := ParseGoCrashes(text, false)[0]
	if c.Signal != "SIGSEGV" || c.Value != "dial tcp <ip>:443: password=<secret> refused" {
		t.Errorf("%+v", c)
	}
	if strings.Contains(c.Raw, "203.0.113.7") || strings.Contains(c.Raw, "hunter2") || strings.Contains(c.Raw, "/home/tester") {
		t.Errorf("raw not scrubbed: %s", c.Raw)
	}
	if c.Frames[0].Function != "main.main" || c.Frames[0].AbsPath != "~/src/main.go" {
		t.Errorf("frames %+v", c.Frames)
	}
}

func TestParseSeveralAndCut(t *testing.T) {
	text := samplePanic + "fatal error: concurrent map writes\n\ngoroutine 9 [running]:\nmain.g()\n\tmain.go:1 +0x1\n"
	if n := len(ParseGoCrashes(text, false)); n != 2 {
		t.Fatalf("%d crashes", n)
	}
	// The end of a crash whose start was not read is left out.
	cut := text[strings.Index(text, "main.main()"):]
	crashes := ParseGoCrashes(cut, true)
	if len(crashes) != 1 || crashes[0].Type != "fatal error" {
		t.Fatalf("%+v", crashes)
	}
	if ParseGoCrashes("just a log line\n", true) != nil {
		t.Fatal("a crash in a log line")
	}
}
