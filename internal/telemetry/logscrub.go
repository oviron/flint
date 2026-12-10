package telemetry

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ScrubLog is Scrub for what a process wrote: the core's log, a child's
// stderr, the log sent with a report. The Android rules are made for the
// app's own texts and keep what reads as code, so a host written as
// Office.example:443 or a name of one label stays; the core puts the
// addresses of servers and destinations in its errors and its connection
// lines. So first every name with a port, the source, the destination and
// the proxy of a connection line, the two ends of a sniffed connection and
// the name after "lookup" are taken out, and then the text goes through
// Scrub.
func ScrubLog(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = scrubAddresses(line)
	}
	return Scrub(strings.Join(lines, "\n"))
}

var (
	// connection: "[TCP] " or "[UDP] " ahead of "source --> destination".
	connection = regexp.MustCompile(`\[(?:TCP|UDP)\] `)
	// sniffed: "[source]-->[destination]" of the sniffer's lines.
	sniffed = regexp.MustCompile(`\[[^\]\s]+\]-->\[[^\]\s]+\]`)
	// lookup: "lookup name" of a failed resolution.
	lookup = regexp.MustCompile(`\blookup [^\s:"]+`)
	// hostPort: a name with a port; what is around it is checked apart.
	hostPort = regexp.MustCompile(`[\p{L}\p{N}_][\p{L}\p{N}_.\-]*:\d{1,5}`)
	// dateHour: the start of a time stamp, 2026-12-10T12:00.
	dateHour = regexp.MustCompile(`^\d[\d\-]*T\d+$`)
	// portOf: the port at the end of an address.
	portOf = regexp.MustCompile(`:\d{1,5}$`)
)

// scrubAddresses takes the addresses and names out of one line.
func scrubAddresses(line string) string {
	line = scrubConnection(line)
	line = sniffed.ReplaceAllLiteralString(line, "[<address>]-->[<address>]")
	line = lookup.ReplaceAllLiteralString(line, "lookup <host>")
	return scrubHostPorts(line)
}

// scrubConnection keeps of a connection line of the core
//
//	[TCP] 127.0.0.1:50000(app) --> host:443 match DomainSuffix(host) using Proxy[name]
//	[TCP] dial name (match DomainSuffix/host) 127.0.0.1:50000 --> host:443 error: …
//
// the shape, the destination's port and the error: the proxy, the source,
// the destination and the rule are the person's.
func scrubConnection(line string) string {
	at := connection.FindStringIndex(line)
	if at == nil {
		return line
	}
	rest := line[at[1]:]
	arrow := strings.Index(rest, " --> ")
	if arrow < 0 {
		return line
	}
	head, tail := rest[:arrow], rest[arrow+len(" --> "):]
	destination, after, _ := strings.Cut(tail, " ")
	out := line[:at[1]]
	if strings.HasPrefix(head, "dial ") {
		out += "dial <proxy> "
	}
	out += "<source> --> <address>" + portOf.FindString(destination)
	if _, err, found := strings.Cut(after, "error: "); found {
		return out + " error: " + err
	}
	if strings.HasSuffix(line, `"`) {
		out += `"`
	}
	return out
}

// codeFiles end the names of source files, which a stack writes as
// file.go:12.
var codeFiles = []string{".go", ".s", ".c", ".h", ".m", ".cs", ".vala", ".swift"}

// scrubHostPorts replaces each name with a port by <host> and the port. Not
// an address of numbers alone, which Scrub's rules judge; not a path's
// file:line; not part of a longer token or of an IPv6 address; not a time.
func scrubHostPorts(line string) string {
	var b strings.Builder
	last := 0
	for _, m := range hostPort.FindAllStringIndex(line, -1) {
		token := line[m[0]:m[1]]
		host := token[:strings.LastIndexByte(token, ':')]
		if before, _ := utf8.DecodeLastRuneInString(line[:m[0]]); before == '/' || before == '\\' || before == ':' {
			continue
		}
		if after, _ := utf8.DecodeRuneInString(line[m[1]:]); after == '_' || unicode.IsLetter(after) || unicode.IsDigit(after) {
			continue
		}
		if !strings.ContainsFunc(host, unicode.IsLetter) || dateHour.MatchString(host) {
			continue
		}
		if code := strings.ToLower(host); hasAnySuffix(code, codeFiles) {
			continue
		}
		b.WriteString(line[last:m[0]])
		b.WriteString("<host>")
		b.WriteString(token[len(host):])
		last = m[1]
	}
	if last == 0 {
		return line
	}
	b.WriteString(line[last:])
	return b.String()
}

func hasAnySuffix(s string, suffixes []string) bool {
	for _, suffix := range suffixes {
		if strings.HasSuffix(s, suffix) {
			return true
		}
	}
	return false
}
