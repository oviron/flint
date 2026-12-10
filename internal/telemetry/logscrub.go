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
// lines. So first links go whole, to the next space or quote, brackets in
// their query included (Scrub's link rule stops at a bracket), before a
// name in one is replaced and the rest of it kept; then every name with
// a port, the source, the destination and the proxy of a connection line,
// the two ends of a sniffed connection, the name after "lookup" and the
// text of a certificate error are taken out; and then the text goes
// through Scrub.
func ScrubLog(text string) string {
	text = wholeLink.ReplaceAllLiteralString(text, "<url>")
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = scrubAddresses(line)
	}
	return Scrub(strings.Join(lines, "\n"))
}

var (
	// wholeLink: a link of any scheme, to the next space, quote or angle
	// bracket.
	wholeLink = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9+.\-]*://[^\s"'<>]+`)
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
	// x509Error: the text of a certificate error, to the end of the line;
	// the quote that ends the core's quoted message stays.
	x509Error = regexp.MustCompile(`\bx509: .*?("?)$`)
	// dialName: the name of a dial's error.
	dialName = regexp.MustCompile(`(\bdial (?:tcp|udp)[46]? )[^\s:"]*\p{L}[^\s:"]*`)
	// dottedName: a name of two labels or more, as the error of a
	// connection holds no code.
	dottedName = regexp.MustCompile(`[\p{L}\p{N}_-]+(?:\.[\p{L}\p{N}_-]+)+`)
)

// scrubAddresses takes the addresses and names out of one line.
func scrubAddresses(line string) string {
	line = scrubConnection(line)
	line = sniffed.ReplaceAllLiteralString(line, "[<address>]-->[<address>]")
	line = lookup.ReplaceAllLiteralString(line, "lookup <host>")
	if m := x509Error.FindStringSubmatchIndex(line); m != nil {
		line = line[:m[0]] + x509Category(line[m[0]:m[3]]) + line[m[2]:m[3]]
	}
	line = dialName.ReplaceAllString(line, "${1}<host>")
	return scrubHostPorts(line)
}

// x509Category is what a certificate error says, in a fixed phrase: Go's
// messages hold the names the certificate is for and the one wanted, of
// one label or more, and the names of authorities.
func x509Category(text string) string {
	switch {
	case strings.Contains(text, "valid for") || strings.Contains(text, "none matched") ||
		strings.Contains(text, "IP SANs") || strings.Contains(text, "Common Name"):
		return "x509: certificate name mismatch"
	case strings.Contains(text, "unknown authority"):
		return "x509: unknown authority"
	case strings.Contains(text, "expired or is not yet valid"):
		return "x509: expired"
	}
	return "x509: certificate error"
}

// scrubErrorNames takes every dotted name out of the error of a
// connection, whatever its case: Office.example reads as code to the
// Android rules, and such an error has no code in it. Addresses of numbers
// alone are left to Scrub.
func scrubErrorNames(text string) string {
	return dottedName.ReplaceAllStringFunc(text, func(name string) string {
		if !strings.ContainsFunc(name, unicode.IsLetter) {
			return name
		}
		return "<host>"
	})
}

// scrubConnection keeps of a connection line of the core
//
//	[TCP] 127.0.0.1:50000(app) --> host:443 match DomainSuffix(host) using Proxy[name]
//	[TCP] dial name (match DomainSuffix/host) 127.0.0.1:50000 --> host:443 error: …
//
// the shape, the destination's port and the error without its names: the
// proxy, the source, the destination and the rule are the person's.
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
		return out + " error: " + scrubErrorNames(err)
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
