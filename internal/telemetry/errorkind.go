package telemetry

import "github.com/oviron/flint/internal/say"

// errorKinds sort the engine's errors on turning on into fixed labels, in
// order: the first that matches. A message is matched in any language the
// app speaks, by the words of its format.
var errorKinds = []struct {
	kind    string
	formats []string
}{
	{"port", []string{
		"the local port %d is taken by another program; choose another in the settings",
		"the local port did not open",
	}},
	{"tun", []string{"the tunnel device did not appear"}},
	{"helper", []string{
		"the helper is not installed: sudo flintctl helper install",
		"the helper is not installed: run flintctl helper install as administrator",
		"the helper does not answer: %w",
		"the helper does not answer, so a tunnel may still run: %w",
		"the helper gave no answer: %w",
		"the helper was installed for another user",
		"the user the helper serves is not signed in",
		"the helper is stopping",
	}},
	{"system_proxy", []string{
		"the system proxy was not set: %w",
		"setting the system proxy is not supported on this system yet",
		"the system proxy could not be read: %w",
		"the system proxy could not be read",
	}},
	{"guard", []string{"the firewall rules cut the core off from the server, so traffic past the tunnel is not blocked"}},
	{"config", []string{
		"the core refused the config: %w",
		"the core refused the server: %w",
		"the routing policy was refused: %w",
	}},
	{"core", []string{
		"the core did not start: %w",
		"the core did not run: %w",
		"the core is gone: %w",
		"the core answered nonsense: %w",
		"the core did not answer in a minute",
		"the core started but %w; see the helper log",
	}},
	{"no_server", []string{"no server is selected"}},
}

// ErrorKind is the fixed label of an error the engine gave when turning on,
// for the statistics; never the error's text.
func ErrorKind(text string) string {
	for _, k := range errorKinds {
		for _, format := range k.formats {
			if say.Contains(text, format) {
				return k.kind
			}
		}
	}
	return "other"
}
