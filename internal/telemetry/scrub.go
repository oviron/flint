package telemetry

import (
	"os"
	"os/user"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/dlclark/regexp2"
)

// Scrub takes what can name the person, their servers or their keys out of
// a text bound for a report: the home folder and the user name, links of any
// scheme (share links included), values of credential keys (password: …,
// "uuid":"…"), e-mails, UUIDs, IP addresses, host names and long key-like
// tokens. Stack frames do not go through it; their paths go through
// ScrubPath alone.
//
// The rules after the home folder and the user name are TelemetryScrubber.kt
// of the Android app, one to one, in the same order and with the same
// patterns; testdata/telemetry_scrub_cases.json is that app's file of cases,
// which both must pass. The patterns need lookbehind, which Go's own regexp
// does not have; regexp2 in its RE2 mode reads them as Java does, with ASCII
// \w and \d.
//
// Kept on purpose: loopback and unspecified addresses (127.x, 0.0.0.0, ::1, ::),
// ports and other numbers, absolute paths, and dotted names that read as code
// (see the host rule). A host written as Type.member (Example.com) is kept too.
func Scrub(text string) string {
	return scrubRules(ScrubPath(text))
}

// ScrubPath replaces the person's home folder with ~ and their user name
// with <user>.
func ScrubPath(text string) string {
	return identity().scrub(text)
}

const (
	scrubHex = `[0-9A-Fa-f]{1,4}`
	scrubV4  = `(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(?:\.(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}`

	// Package roots of the code that runs on Android: dotted lowercase names
	// under them are code (io.github.oviron.flint.dev), not hosts.
	scrubCodeRoots = `java|javax|kotlin|kotlinx|android|androidx|dalvik|libcore|sun|jdk|` +
		`io\.flutter|io\.sentry|io\.github\.oviron|com\.android|com\.google\.android|org\.json`

	// File extensions that are not top-level domains in practice; .so stays a
	// file (libclash.so) although it is also a country's domain.
	scrubFileExtensions = `kt|kts|java|class|dart|go|so|apk|aar|jar|dex|json|yaml|yml|txt|log|dat|mmdb|metadb|db|` +
		`xml|html|js|png|jpg|webp|svg|proto|aidl|conf|ini|toml|lock|tmp|bin|gz|tar|pem|crt`

	// Keys whose value is a credential, alone or after a word and a - or _
	// (obfs-password, api_key, access-token).
	scrubSecretKeys = `password|passwd|pass|pwd|secret|token|auth|authorization|key|private-key|public-key|` +
		`psk|uuid|short-id|sid|obfs-password`
)

// scrubTimeout bounds one rule on one text: a text that takes longer is not
// sent at all rather than sent unscrubbed.
const scrubTimeout = 5 * time.Second

func scrubRegex(pattern string, options regexp2.RegexOptions) *regexp2.Regexp {
	re := regexp2.MustCompile(pattern, regexp2.RE2|options)
	re.MatchTimeout = scrubTimeout
	return re
}

type scrubRule struct {
	re          *regexp2.Regexp
	placeholder string
	evaluate    regexp2.MatchEvaluator
}

// urlRule: scheme://anything up to a space, quote or bracket; trailing
// punctuation stays outside. ScrubLog runs it first as well.
var urlRule = sync.OnceValue(func() *regexp2.Regexp {
	return scrubRegex(`(?<![\w+.-])[A-Za-z][A-Za-z0-9+.-]*://[^ \t\r\n"'`+"`"+`<>(){}]*[^ \t\r\n"'`+"`"+`<>(){}.,;:!?]`, 0)
})

var scrubRuleList = sync.OnceValue(func() []scrubRule {
	// `key: value`, `key=value`, `"key":"value"`; case-insensitive. The key,
	// the separator and the quotes stay, the value goes.
	keyValue := scrubRegex(`(?<![\w-])((?:[A-Za-z0-9]+[_-])*(?:`+scrubSecretKeys+`))("?[ \t]*[:=][ \t]*)`+
		`("[^"\r\n]*"|'[^'\r\n]*'|[^ \t\r\n"',&;}\]]+)`, regexp2.IgnoreCase)
	maskValue := func(m regexp2.Match) string {
		groups := m.Groups()
		key, separator, value := groups[1].String(), groups[2].String(), groups[3].String()
		quote := ""
		if value != "" && (value[0] == '"' || value[0] == '\'') {
			quote = value[:1]
		}
		return key + separator + quote + "<secret>" + quote
	}
	return []scrubRule{
		{re: urlRule(), placeholder: "<url>"},
		{re: keyValue, evaluate: maskValue},
		{re: scrubRegex(`(?<![\w.+-])[A-Za-z0-9._%+-]+@(?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,}(?![\w-])`, 0), placeholder: "<email>"},
		{re: scrubRegex(`(?<![\w-])[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}(?![\w-])`, 0), placeholder: "<uuid>"},
		// IPv6: with an IPv4 tail, in full, or shortened with ::; an optional zone.
		{re: scrubRegex(`(?<![\w:.])(?!::1?(?![\w:.%]))`+
			`(?:(?:`+scrubHex+`(?::`+scrubHex+`){0,5})?::(?:`+scrubHex+`:){0,4}`+scrubV4+
			`|(?:`+scrubHex+`:){7}`+scrubHex+
			`|(?:`+scrubHex+`(?::`+scrubHex+`){0,6})?::(?:`+scrubHex+`(?::`+scrubHex+`){0,6})?)`+
			`(?:%[0-9A-Za-z_.-]+)?(?![\w:]|\.\d)`, 0), placeholder: "<ip>"},
		{re: scrubRegex(`(?<![\w.])(?!127\.)(?!0\.0\.0\.0(?![\w.]))`+scrubV4+`(?![\w-]|\.\d)`, 0), placeholder: "<ip>"},
		// Dotted names. Not hosts: names under a code root, names with a
		// lower-then-upper letter anywhere (MainActivity, getName), Type.member
		// (a capitalised first label, then lowercase ones: Clash.load,
		// String.format), names ending in a file extension, and calls (`name(`).
		{re: scrubRegex(`(?<![\w.@/\\$-])(?!(?:`+scrubCodeRoots+`)\.)`+
			`(?![A-Za-z0-9.-]*[a-z][A-Z])`+
			`(?![A-Z][a-z0-9-]*(?:\.[a-z0-9-]+)+(?![A-Za-z0-9$-]|\.[A-Za-z0-9-]))`+
			`(?:[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z]{2,63}`+
			`(?<!\.(?:`+scrubFileExtensions+`))(?![\w$(-]|\.[\w-])`, 0), placeholder: "<host>"},
		// 32+ characters of base64/hex/url-safe text with a digit and a letter in it.
		// It cannot start at a slash, so absolute paths are left alone.
		{re: scrubRegex(`(?<![\w+/-])(?=[A-Za-z0-9+/_=-]*\d)(?=[A-Za-z0-9+/_=-]*[A-Za-z])`+
			`[A-Za-z0-9+_-][A-Za-z0-9+/_-]{31,}={0,2}(?![\w+/=-])`, 0), placeholder: "<secret>"},
	}
})

// scrubRules runs the Android rules alone.
func scrubRules(text string) string {
	for _, rule := range scrubRuleList() {
		var (
			out string
			err error
		)
		if rule.evaluate != nil {
			out, err = rule.re.ReplaceFunc(text, rule.evaluate, -1, -1)
		} else {
			out, err = rule.re.Replace(text, rule.placeholder, -1, -1)
		}
		if err != nil {
			// Only a timeout fails here: what could not be read is not sent.
			return "<text removed: it took too long to clean>"
		}
		text = out
	}
	return text
}

// who is the person the app runs for, as texts may name them.
type who struct {
	home *regexp.Regexp
	user *regexp2.Regexp
}

var identityOnce = sync.OnceValue(func() who {
	home, _ := os.UserHomeDir()
	name := ""
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	return newWho(home, name, runtime.GOOS == "windows")
})

// identity is the person the app runs for; tests replace it.
var identity = identityOnce

func newWho(home, name string, windows bool) who {
	var w who
	// DOMAIN\name on Windows.
	if i := strings.LastIndexAny(name, `\/`); i >= 0 {
		name = name[i+1:]
	}
	flags := ""
	if windows {
		flags = "(?i)"
	}
	if home = strings.TrimRight(home, `\/`); len(home) > 3 {
		pattern := regexp.QuoteMeta(home)
		if windows {
			// C:\Users\name and C:/Users/name alike.
			pattern = strings.ReplaceAll(pattern, `\\`, `[\\/]`)
		}
		// The folder ends where its name ends: at a separator, the end of
		// the text or a character no name has. Go's \b knows only ASCII, and
		// would keep /Users/иван.
		w.home = regexp.MustCompile(flags + `(` + pattern + `)([^\p{L}\p{N}_.\-]|$)`)
	}
	// A name of one or two letters would take parts of every word. Not in
	// paths: those in the home folder are cut above, and a module path may
	// hold the same word (github.com/name/...).
	if len(name) >= 3 {
		options := regexp2.RegexOptions(regexp2.RE2)
		if windows {
			options |= regexp2.IgnoreCase
		}
		// Letters of any script: RE2's \w is ASCII alone.
		re, err := regexp2.Compile(`(?<![\p{L}\p{N}_./\\-])`+regexp2.Escape(name)+`(?![\p{L}\p{N}_./\\-])`, options)
		if err == nil {
			re.MatchTimeout = scrubTimeout
			w.user = re
		}
	}
	return w
}

func (w who) scrub(text string) string {
	if w.home != nil {
		text = w.home.ReplaceAllString(text, "~${2}")
	}
	if w.user != nil {
		out, err := w.user.Replace(text, "<user>", -1, -1)
		if err != nil {
			return "<text removed: it took too long to clean>"
		}
		text = out
	}
	return text
}
