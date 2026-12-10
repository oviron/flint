// Package telemetry sends crash reports and usage statistics to Flint's own
// collectors, and only with the person's consent: crash reports to Bugsink
// (a Sentry-compatible server) and statistics to Aptabase. Nothing is sent
// before the person answers the question, and nothing identifies them or the
// computer. Texts are cleaned by the same rules as on Android (Scrub).
//
// Only the host sends: the app in the menu bar, the notification area or the
// tray. The helper, the core and the windows only leave records of their
// crashes, which the host reads at its next start.
package telemetry

// State is what the windows show and act on, as agent.App.Telemetry.
type State struct {
	// Enabled: this build can send (one of Flint's own channels). When false
	// the windows never ask and say only that this build sends nothing.
	Enabled bool `json:"enabled"`
	// Asked: the person answered the question. Until then the windows ask
	// it once, when the window appears, and nothing is sent.
	Asked bool `json:"asked"`
	// Crashes and Stats are the two switches.
	Crashes bool `json:"crashes"`
	Stats   bool `json:"stats"`
	// Pending are crashes kept on this computer because crash reports were
	// off, newest first, at most MaxPending. The windows offer them: "Send"
	// (once, without changing the switch) or "Don't Send".
	Pending []Crash `json:"pending,omitempty"`
	// Queued is how many reports and events wait for the network.
	Queued int `json:"queued"`
	// Privacy is the address of the public description of what is sent.
	Privacy string `json:"privacy"`
}

// Crash is a crash kept on this computer.
type Crash struct {
	ID string `json:"id"`
	// Process is "app", "core", "helper" or "window".
	Process string `json:"process"`
	// Kind is "go" (a Go panic), "exit" (ended by a signal or a failure
	// code), "ips" (a macOS crash report) or "window" (an unhandled error
	// of the window).
	Kind string `json:"kind"`
	// Time is when it happened, in Unix seconds.
	Time int64 `json:"time"`
	// Summary is one cleaned line, such as the panic's message.
	Summary string `json:"summary"`
}

// MaxPending is how many crashes are kept on this computer.
const MaxPending = 5

// PrivacyURL is the public description of what is sent.
const PrivacyURL = "https://github.com/oviron/flint/blob/main/PRIVACY.md"
