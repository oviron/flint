package telemetry

import (
	"encoding/json"
	"os"
	"testing"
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
