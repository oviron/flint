package telemetry

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// The cases of the Android app, file for file: both scrubbers must agree.
func TestScrubCases(t *testing.T) {
	data, err := os.ReadFile("testdata/telemetry_scrub_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Input    string `json:"input"`
		Expected string `json:"expected"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	withIdentity(t, "/home/tester", "tester", false)
	for _, c := range cases {
		if got := Scrub(c.Input); got != c.Expected {
			t.Errorf("Scrub(%q)\n got  %q\n want %q", c.Input, got, c.Expected)
		}
	}
}

func withIdentity(t *testing.T, home, name string, windows bool) {
	t.Helper()
	old := identity
	w := newWho(home, name, windows)
	identity = func() who { return w }
	t.Cleanup(func() { identity = old })
}

func TestScrubHomeAndUser(t *testing.T) {
	withIdentity(t, "/Users/tester", "tester", false)
	for in, want := range map[string]string{
		"open /Users/tester/Library/Logs/x.log: denied": "open ~/Library/Logs/x.log: denied",
		"/Users/testers/a":              "/Users/testers/a",
		"user tester is not allowed":    "user <user> is not allowed",
		"io.github.oviron.tester.flint": "io.github.oviron.tester.flint",
		"flint-tester":                  "flint-tester",
	} {
		if got := Scrub(in); got != want {
			t.Errorf("Scrub(%q) = %q, want %q", in, got, want)
		}
	}
	// A module path may hold the same word as the user name.
	if got := ScrubPath("github.com/tester/flint/main.go:3"); got != "github.com/tester/flint/main.go:3" {
		t.Errorf("ScrubPath took a module path: %q", got)
	}
	withIdentity(t, `C:\Users\Tester`, `HOST\Tester`, true)
	for in, want := range map[string]string{
		`open c:\users\tester\AppData\Local\flint\state.json`: `open ~\AppData\Local\flint\state.json`,
		`C:/Users/Tester/AppData`:                             `~/AppData`,
		`account TESTER`:                                      `account <user>`,
	} {
		if got := ScrubPath(in); got != want {
			t.Errorf("ScrubPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScrubLog(t *testing.T) {
	withIdentity(t, "/home/tester", "tester", false)
	lines := []string{
		`time="2026-12-10T12:00:00.123456+03:00" level=info msg="[TCP] 127.0.0.1:50123(Safari, uid=501) --> Office.example:443 match DomainSuffix(office.example) using Work VPN[node-1]"`,
		`time="2026-12-10T12:00:01+03:00" level=warning msg="[TCP] dial Home Server (match Match/) 127.0.0.1:50124 --> workstation:8080 error: dial tcp: lookup workstation: no such host"`,
		`level=warning msg="[UDP] dial node-1 127.0.0.1:5353 --> 203.0.113.9:53 error: connect to Office.example:443 failed"`,
		`level=info msg="[TCP] 127.0.0.1:50125 --> Mailhost:993 doesn't match any rule using DIRECT"`,
		`level=debug msg="[Sniffer] Sniff TCP [127.0.0.1:50000]-->[203.0.113.4:443] success, replace domain [203.0.113.4]-->[Intranet.example]"`,
		`read tcp 127.0.0.1:5000->Gateway.example:443: read: connection reset by peer`,
		`panic: dial tcp Office.example:443: connect: connection refused`,
	}
	got := ScrubLog(strings.Join(lines, "\n"))
	for _, secret := range []string{"Office", "office", "Work VPN", "node-1", "Safari", "Home Server", "workstation", "Mailhost", "Intranet", "Gateway", "50123"} {
		if strings.Contains(got, secret) {
			t.Errorf("%q is left in\n%s", secret, got)
		}
	}
	for _, kept := range []string{
		`time="2026-12-10T12:00:00.123456+03:00" level=info msg="[TCP] <source> --> <address>:443"`,
		`[TCP] dial <proxy> <source> --> <address>:8080 error: dial tcp: lookup <host>: no such host"`,
		`error: connect to <host>:443 failed"`,
		`replace domain [<address>]-->[<address>]`,
		`read tcp 127.0.0.1:5000-><host>:443: read: connection reset by peer`,
	} {
		if !strings.Contains(got, kept) {
			t.Errorf("no %q in\n%s", kept, got)
		}
	}
	// What is not an address stays.
	for _, line := range []string{
		"\t/build/flint/internal/core/core.go:120 +0x1a4",
		"goroutine 1 [running]:",
		`time="2026-12-10T12:00:00+03:00" level=info msg="started"`,
		"2001:0db8:85a3::8a2e:0370:7334",
	} {
		if got := scrubAddresses(line); got != line {
			t.Errorf("scrubAddresses(%q) = %q", line, got)
		}
	}
	// A crash's message and a report's log go through it.
	crashes := ParseGoCrashes("panic: dial tcp Office.example:443: refused\n\ngoroutine 1 [running]:\nmain.main()\n\t/src/main.go:3 +0x1\n", true)
	if len(crashes) != 1 || strings.Contains(crashes[0].Value+crashes[0].Raw, "Office") {
		t.Errorf("%+v", crashes)
	}
	e := release{}.reportEvent("it broke", lines[0], time.Now())
	if strings.Contains(e.Extra["log"], "Office") {
		t.Errorf("log %q", e.Extra["log"])
	}
}

func TestScrubHomeOfAnyScript(t *testing.T) {
	withIdentity(t, "/Users/иван", "иван", false)
	for in, want := range map[string]string{
		"open /Users/иван/Documents/x.log: denied": "open ~/Documents/x.log: denied",
		"/Users/иван":         "~",
		"/Users/иванов/a":     "/Users/иванов/a",
		"user иван is denied": "user <user> is denied",
		"иванов":              "иванов",
	} {
		if got := ScrubPath(in); got != want {
			t.Errorf("ScrubPath(%q) = %q, want %q", in, got, want)
		}
	}
	crashes := ParseGoCrashes("panic: boom\n\ngoroutine 1 [running]:\nmain.main()\n\t/Users/иван/src/flint/main.go:3 +0x1\n", true)
	if len(crashes) != 1 || len(crashes[0].Frames) != 1 || crashes[0].Frames[0].AbsPath != "~/src/flint/main.go" {
		t.Fatalf("%+v", crashes)
	}
	withIdentity(t, `C:\Users\Иван`, `HOST\Иван`, true)
	for in, want := range map[string]string{
		`open c:\users\иван\AppData\x`: `open ~\AppData\x`,
		`C:/Users/ИВАН/AppData`:        `~/AppData`,
		`C:\Users\Иванов\AppData`:      `C:\Users\Иванов\AppData`,
	} {
		if got := ScrubPath(in); got != want {
			t.Errorf("ScrubPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// What reaches the collector, from the core's lines with names of any case.
func TestScrubLogInTheEvent(t *testing.T) {
	withIdentity(t, "/home/tester", "tester", false)
	log := strings.Join([]string{
		`level=warning msg="[TCP] dial Work (match Match/) 127.0.0.1:50000 --> Proxy.example:443 error: tls: failed to verify certificate: x509: certificate is valid for Other.example, Second.example, not Proxy.example"`,
		`level=warning msg="[TCP] dial Work 127.0.0.1:50001 --> Wanted.example:443 error: x509: certificate is not valid for any names, but wanted to match Wanted.example"`,
		`level=warning msg="[UDP] dial Work 127.0.0.1:50002 --> 203.0.113.9:53 error: connect to Edge.example failed"`,
		`x509: certificate is valid for Other.example, not Proxy.example`,
		`dial tcp Gateway: i/o timeout`,
	}, "\n")
	rel := release{Version: "1.2.3", Channel: "dev", OS: "macOS", Arch: "arm64"}
	report, _ := json.Marshal(rel.reportEvent("it broke", log, time.Now()))
	crashes := ParseGoCrashes("panic: x509: certificate is valid for Other.example, not Proxy.example\n\ngoroutine 1 [running]:\nmain.main()\n\t/src/main.go:3 +0x1\n", true)
	if len(crashes) != 1 {
		t.Fatal(crashes)
	}
	crash, _ := json.Marshal(rel.crashEvent(goRecord("core", crashes[0])))
	for _, data := range [][]byte{report, crash} {
		for _, name := range []string{"Proxy", "Other", "Second", "Wanted", "Edge", "Gateway", "Work"} {
			if bytes.Contains(data, []byte(name)) {
				t.Errorf("%q is left in %s", name, data)
			}
		}
	}
	var e event
	json.Unmarshal(report, &e)
	if !strings.Contains(e.Extra["log"], "x509: certificate name mismatch") {
		t.Errorf("the error's shape went: %s", e.Extra["log"])
	}
}

func TestScrubLogTakesLinksWhole(t *testing.T) {
	withIdentity(t, "/home/tester", "tester", false)
	log := `level=warning msg="[TCP] dial Work 127.0.0.1:50000 --> Edge.example:443 error: parse \"wss://Edge.example/private-access-value%ZZ\": invalid URL escape \"%ZZ\""`
	rel := release{Version: "1.2.3", Channel: "dev", OS: "macOS", Arch: "arm64"}
	data, _ := json.Marshal(rel.reportEvent("it broke", log, time.Now()))
	for _, secret := range []string{"Edge", "private-access-value", "wss://"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Errorf("%q is left in %s", secret, data)
		}
	}
	if got := ScrubLog("Get \"https://Edge.example/sub/private-path\": EOF"); got != `Get "<url>": EOF` {
		t.Errorf("%q", got)
	}
	// A value with brackets in a link's query goes with the link.
	got := ScrubLog(`[TCP] 127.0.0.1:50000 --> Edge.example:443 error: Get "https://Edge.example/fetch?token=team(opaque-secret)": EOF`)
	for _, secret := range []string{"Edge", "team", "opaque-secret", "fetch"} {
		if strings.Contains(got, secret) {
			t.Errorf("%q is left in %q", secret, got)
		}
	}
}

func TestX509ErrorsAreCategories(t *testing.T) {
	withIdentity(t, "/home/tester", "tester", false)
	for in, want := range map[string]string{
		"tls: failed to verify certificate: x509: certificate is valid for Other, Second, not Gateway":                                                                   "tls: failed to verify certificate: x509: certificate name mismatch",
		"x509: certificate is valid for 100 names, but none matched Gateway":                                                                                             "x509: certificate name mismatch",
		"x509: certificate is not valid for any names, but wanted to match Gateway":                                                                                      "x509: certificate name mismatch",
		"x509: cannot validate certificate for 203.0.113.9 because it doesn't contain any IP SANs":                                                                       "x509: certificate name mismatch",
		`x509: certificate signed by unknown authority (possibly because of "x509: invalid signature" while trying to verify candidate authority certificate "Home CA")`: "x509: unknown authority",
		"x509: certificate has expired or is not yet valid: current time 2026-12-10T12:00:00Z is after 2026-01-01T00:00:00Z":                                             "x509: expired",
		"x509: certificate is not authorized to sign other certificates (Gateway)":                                                                                       "x509: certificate error",
	} {
		if got := ScrubLog(in); got != want {
			t.Errorf("ScrubLog(%q) = %q, want %q", in, got, want)
		}
	}
	// In the core's quoted message, the quote stays.
	line := `level=warning msg="[TCP] dial Work 127.0.0.1:50000 --> 203.0.113.9:443 error: x509: certificate is valid for 100 names, but none matched Gateway"`
	if got := ScrubLog(line); !strings.HasSuffix(got, `error: x509: certificate name mismatch"`) {
		t.Errorf("%q", got)
	}
}
