package telemetry

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/oviron/flint/internal/build"
)

func TestErrorKind(t *testing.T) {
	for text, want := range map[string]string{
		"the local port 7890 is taken by another program; choose another in the settings": "port",
		"локальный порт 7890 занят другой программой; выберите другой в настройках":       "port",
		"the core started but the tunnel device did not appear; see the helper log":       "tun",
		"помощник не отвечает: dial unix: no such file":                                   "helper",
		"ядро не приняло конфигурацию: yaml: line 3":                                      "config",
		"сервер не выбран": "no_server",
		"something else":   "other",
	} {
		if got := ErrorKind(text); got != want {
			t.Errorf("ErrorKind(%q) = %s, want %s", text, got, want)
		}
	}
}

func TestWindowCrash(t *testing.T) {
	withIdentity(t, `C:\Users\Tester`, "Tester", true)
	text := "some output\r\n" + WindowCrashMark + "\r\nSystem.InvalidOperationException: no server at vpn.example.org\r\n" +
		"   at Flint.Window.Main.Load(String name) in C:\\Users\\Tester\\src\\Main.cs:line 12\r\n" +
		"   at System.Windows.Threading.Dispatcher.Invoke()\r\n"
	rec, ok := windowCrash(strings.ReplaceAll(text, "\r\n", "\n"))
	if !ok {
		t.Fatal("not found")
	}
	if rec.Kind != "window" || rec.Type != "System.InvalidOperationException" || rec.Summary != "no server at <host>" {
		t.Errorf("%+v", rec)
	}
	if len(rec.Frames) != 2 || rec.Frames[1].Function != "Flint.Window.Main.Load" || rec.Frames[1].Line != 12 ||
		rec.Frames[1].AbsPath != `~\src\Main.cs` || !*rec.Frames[1].InApp || *rec.Frames[0].InApp {
		t.Errorf("frames %+v", rec.Frames)
	}
	if _, ok := windowCrash("Gtk-CRITICAL: nothing marked"); ok {
		t.Error("an unmarked text read as a window crash")
	}
}

func TestProcessEnd(t *testing.T) {
	if e := (processEnd{code: int64(int32(-1073741819))}); e.typ() != "exit 0xC0000005" {
		t.Errorf("%s", e.typ())
	}
	if e := (processEnd{signal: "SIGSEGV"}); e.summary() != "ended by SIGSEGV" || e.quiet() {
		t.Errorf("%s", e.summary())
	}
	if !(processEnd{signal: "SIGTERM"}).quiet() || !(processEnd{}).ok() {
		t.Error("quiet ends")
	}
}

const sampleIPS = `{"app_name":"Flint","timestamp":"2026-12-10 17:12:34.00 +0300","bundleID":"io.github.oviron.flint.dev","bug_type":"309","name":"Flint"}
{
  "crashReporterKey": "SHOULD-NOT-LEAVE",
  "procPath": "/Users/tester/Applications/Flint Dev.app/Contents/MacOS/Flint",
  "exception": {"type": "EXC_BAD_ACCESS", "signal": "SIGSEGV", "subtype": "KERN_INVALID_ADDRESS at 0x0000000000000010"},
  "termination": {"indicator": "Segmentation fault: 11"},
  "asi": {"libswiftCore.dylib": ["Fatal error: unexpected nil at /Users/tester/src/View.swift:10"]},
  "faultingThread": 0,
  "threads": [{"frames": [
    {"imageOffset": 4096, "symbol": "Window.load()", "symbolLocation": 20, "imageIndex": 0},
    {"imageOffset": 8192, "imageIndex": 1}
  ]}],
  "usedImages": [
    {"name": "Flint", "path": "/Users/tester/Applications/Flint Dev.app/Contents/MacOS/Flint"},
    {"name": "AppKit", "path": "/System/Library/Frameworks/AppKit.framework/Versions/C/AppKit"}
  ]
}`

func TestParseIPS(t *testing.T) {
	withIdentity(t, "/Users/tester", "tester", false)
	rec, ok := parseIPS([]byte(sampleIPS), "io.github.oviron.flint.dev", time.Now())
	if !ok {
		t.Fatal("not read")
	}
	if rec.Kind != "ips" || rec.Process != "app" || rec.Type != "EXC_BAD_ACCESS" || rec.Tags["signal"] != "SIGSEGV" {
		t.Errorf("%+v", rec)
	}
	if rec.Time != time.Date(2026, 12, 10, 14, 12, 34, 0, time.UTC).Unix() {
		t.Errorf("time %d", rec.Time)
	}
	if strings.Contains(rec.Detail, "/Users/tester") || !strings.Contains(rec.Detail, "Segmentation fault") {
		t.Errorf("detail %q", rec.Detail)
	}
	if len(rec.Frames) != 2 || rec.Frames[1].Function != "Window.load() + 20" || !*rec.Frames[1].InApp ||
		rec.Frames[1].AbsPath != "~/Applications/Flint Dev.app/Contents/MacOS/Flint" || *rec.Frames[0].InApp {
		t.Errorf("frames %+v", rec.Frames)
	}
	if _, ok := parseIPS([]byte(sampleIPS), "io.github.oviron.flint", time.Now()); ok {
		t.Error("the other bundle's report was taken")
	}
}

// A Go crash of the app also leaves a system crash report on macOS: one
// crash, one record.
func TestIPSOfAGoCrashIsLeftOut(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	r := newReporter(t, newCollector(t), "dev")
	// The first time only marks, here five minutes ago.
	r.now = func() time.Time { return time.Now().Add(-5 * time.Minute) }
	r.Collect()
	r.now = time.Now
	crashed := time.Now().Add(-time.Minute)
	host := r.path(HostCrashFile)
	os.WriteFile(host, []byte(samplePanic), 0o600)
	os.Chtimes(host, crashed, crashed)
	header := fmt.Sprintf(`{"timestamp":"%s","bundleID":%q,"bug_type":"309"}`, crashed.Add(time.Second).Format("2006-01-02 15:04:05.00 -0700"), build.AppID())
	ips := filepath.Join(r.ipsDir, "Flint-1.ips")
	os.WriteFile(ips, []byte(header+"\n"+`{"exception":{"type":"EXC_CRASH","signal":"SIGABRT"}}`), 0o600)
	later := time.Now().Add(-30 * time.Second)
	os.Chtimes(ips, later, later)
	r.Collect()
	if p := r.State().Pending; len(p) != 1 || p[0].Kind != "go" {
		t.Fatalf("%+v", p)
	}
	// Another, far from any Go crash, is taken.
	header = fmt.Sprintf(`{"timestamp":"%s","bundleID":%q,"bug_type":"309"}`, crashed.Add(-time.Hour).Format("2006-01-02 15:04:05.00 -0700"), build.AppID())
	ips = filepath.Join(r.ipsDir, "Flint-2.ips")
	os.WriteFile(ips, []byte(header+"\n"+`{"exception":{"type":"EXC_BAD_ACCESS","signal":"SIGSEGV"}}`), 0o600)
	later = time.Now().Add(-10 * time.Second)
	os.Chtimes(ips, later, later)
	r.Collect()
	if p := r.State().Pending; len(p) != 2 {
		t.Fatalf("%+v", p)
	}
}
