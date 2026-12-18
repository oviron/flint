package ingest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/oviron/flint/internal/say"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Parse reads one server in any form this package knows: a Throne profile or
// link, or a share link of the kind panels and subscriptions hand out.
func Parse(text string) (Server, error) {
	text = strings.TrimSpace(text)
	scheme, _, isLink := strings.Cut(text, "://")
	if !isLink {
		return FromThrone(text)
	}
	switch strings.ToLower(scheme) {
	case "throne":
		return FromThrone(text)
	case "happ":
		if strings.HasPrefix(strings.ToLower(text), happCryptPrefix) {
			return Server{}, say.New("encrypted happ://crypt links are not supported")
		}
		return Server{}, say.Errorf("links of the kind %s:// are not supported", scheme)
	case "vless":
		return fromURL(text, vlessLink)
	case "trojan":
		return fromURL(text, trojanLink)
	case "hysteria2", "hy2":
		return fromURL(text, hysteria2Link)
	case "tuic":
		return fromURL(text, tuicLink)
	case "ss":
		return shadowsocksLink(text)
	case "vmess":
		return vmessLink(text)
	}
	return Server{}, say.Errorf("links of the kind %s:// are not supported", scheme)
}

// IsSubscriptionBody reports whether text is what a subscription serves: one
// base64 blob holding a link per line or a JSON document. It returns the
// decoded payload when it is.
func IsSubscriptionBody(text string) (string, bool) {
	compact := strings.Join(strings.Fields(text), "")
	if compact == "" || strings.Contains(compact, "://") || strings.HasPrefix(compact, "{") || strings.HasPrefix(compact, "[") {
		return "", false
	}
	decoded, err := decodeBase64(compact)
	if err != nil {
		return "", false
	}
	trimmed := strings.TrimSpace(decoded)
	if strings.Contains(decoded, "://") {
		return decoded, true
	}
	if (strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{")) && json.Valid([]byte(trimmed)) {
		return trimmed, true
	}
	return "", false
}

func decodeBase64(text string) (string, error) {
	text = strings.TrimRight(text, "=")
	for _, encoding := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
		if raw, err := encoding.DecodeString(text); err == nil {
			return string(raw), nil
		}
	}
	return "", say.New("not base64")
}

// link is a parsed share link. Like object, it remembers which parameters
// were read: one nobody asked for refuses the import.
type link struct {
	url   *url.URL
	query url.Values
	read  map[string]bool
	errs  []error
}

func (l *link) get(key string) string {
	l.read[key] = true
	return l.query.Get(key)
}

// either reads a parameter that panels spell in more than one way.
func (l *link) either(keys ...string) string {
	value := ""
	for _, key := range keys {
		if v := l.get(key); v != "" && value == "" {
			value = v
		}
	}
	return value
}

func (l *link) flag(keys ...string) bool {
	switch v := l.either(keys...); v {
	case "", "0", "false":
		return false
	case "1", "true":
		return true
	default:
		l.fail(keys[0], say.Errorf("expected 0 or 1, got %q", v))
		return false
	}
}

func (l *link) list(key string) []string {
	value := l.get(key)
	if value == "" {
		return nil
	}
	return strings.Split(value, ",")
}

func (l *link) fail(key string, message error) {
	l.errs = append(l.errs, say.Errorf("%s: %w", key, message))
}

func (l *link) finish() error {
	var unread []string
	for key := range l.query {
		// Panels list parameters they leave empty; an empty one says nothing.
		if !l.read[key] && l.query.Get(key) != "" {
			unread = append(unread, key)
		}
	}
	sort.Strings(unread)
	problems := append([]error{}, l.errs...)
	if len(unread) > 0 {
		problems = append(problems, say.Errorf("unsupported parameters: %s", strings.Join(unread, ", ")))
	}
	return say.Join(problems)
}

// endpoint reads the host and the port every link has.
func (l *link) endpoint(p map[string]any) {
	host := l.url.Hostname()
	port, err := strconv.Atoi(l.url.Port())
	if host == "" || err != nil || port < 1 || port > 65535 {
		l.fail("address", say.New("the link has no host and port"))
	}
	p["server"], p["port"] = host, port
}

func fromURL(text string, build func(*link) map[string]any) (Server, error) {
	u, err := url.Parse(text)
	if err != nil {
		return Server{}, say.Errorf("the link does not read: %w", err)
	}
	l := &link{url: u, query: u.Query(), read: map[string]bool{}}
	proxy := build(l)
	if err := l.finish(); err != nil {
		return Server{}, err
	}
	return Server{Name: linkName(u.Fragment, proxy), Proxy: proxy}, nil
}

// linkName is the name after # in a link, or the address when there is none.
func linkName(fragment string, proxy map[string]any) string {
	if name := strings.TrimSpace(fragment); name != "" {
		return name
	}
	return net.JoinHostPort(fmt.Sprint(proxy["server"]), fmt.Sprint(proxy["port"]))
}

// linkFingerprints are the uTLS names a link or Xray profile may carry that
// mean the same in the core; the ones in fingerprints are renamed.
var linkFingerprints = map[string]bool{
	"safari": true, "ios": true, "android": true, "edge": true,
	"qq": true, "360": true, "random": true, "randomized": true,
}

func mapFingerprint(name string) (string, bool) {
	if mapped, ok := fingerprints[name]; ok {
		return mapped, true
	}
	if linkFingerprints[name] {
		return name, true
	}
	return "", false
}

func (l *link) fingerprint() string {
	name := l.get("fp")
	if name == "" {
		return ""
	}
	if mapped, ok := mapFingerprint(name); ok {
		return mapped
	}
	l.fail("fp", say.Errorf("fingerprint %q has no known counterpart in the core", name))
	return ""
}

// tls reads the TLS side of a link into a proxy whose server name key is sniKey.
func (l *link) tls(p map[string]any, sniKey string) {
	if sni := l.either("sni", "peer"); sni != "" {
		p[sniKey] = sni
	}
	if alpn := l.list("alpn"); len(alpn) > 0 {
		p["alpn"] = alpn
	}
	if fp := l.fingerprint(); fp != "" {
		p["client-fingerprint"] = fp
	}
	if l.flag("allowInsecure", "insecure", "allow_insecure") {
		p["skip-cert-verify"] = true
	}
}

// transport reads how the stream is carried: plain, WebSocket, gRPC or XHTTP.
func (l *link) transport(p map[string]any, xhttp bool) {
	if header := l.get("headerType"); header != "" && header != "none" {
		l.fail("headerType", say.Errorf("header type %q is not supported", header))
	}
	switch network := l.get("type"); network {
	case "", "tcp", "raw":
		p["network"] = "tcp"
	case "ws":
		p["network"] = "ws"
		opts := map[string]any{}
		path := l.get("path")
		// Xray writes the early data size into the path.
		if before, ed, found := strings.Cut(path, "?ed="); found {
			size, err := strconv.Atoi(ed)
			if err != nil {
				l.fail("path", say.New("the early data size after ?ed= is not a number"))
			}
			path = before
			opts["max-early-data"] = size
			opts["early-data-header-name"] = "Sec-WebSocket-Protocol"
		}
		if path == "" {
			path = "/"
		}
		opts["path"] = path
		if host := l.get("host"); host != "" {
			opts["headers"] = map[string]any{"Host": host}
		}
		p["ws-opts"] = opts
	case "grpc":
		p["network"] = "grpc"
		if mode := l.get("mode"); mode != "" && mode != "gun" {
			l.fail("mode", say.Errorf("gRPC mode %q is not supported", mode))
		}
		p["grpc-opts"] = map[string]any{"grpc-service-name": l.get("serviceName")}
	case "xhttp":
		if !xhttp {
			l.fail("type", say.New("XHTTP is supported for VLESS only"))
			return
		}
		p["network"] = "xhttp"
		fields := map[string]any{}
		for _, key := range []string{"path", "host", "mode"} {
			if value := l.get(key); value != "" {
				fields[key] = value
			}
		}
		var parsed map[string]any
		if extra := l.get("extra"); extra != "" {
			if err := json.Unmarshal([]byte(extra), &parsed); err != nil {
				l.fail("extra", say.New("is not a JSON object"))
				parsed = nil
			}
		}
		if parsed = l.xhttpAliases(parsed); parsed != nil {
			fields["extra"] = parsed
		}
		// The same reading as for a Throne profile, with the same strictness.
		x := newObject("xhttp", fields)
		p["xhttp-opts"] = xhttpOpts(x)
		if err := x.finish(); err != nil {
			l.errs = append(l.errs, err)
		}
	default:
		l.fail("type", say.Errorf("transport %q is not supported", network))
	}
}

// xhttpAliases are the parameters Throne reads from a link besides extra,
// each one key of Xray's extra; the ones under xmux are marked.
var xhttpAliases = []struct {
	param, key string
	xmux       bool
}{
	{"x_padding_bytes", "xPaddingBytes", false},
	{"no_grpc_header", "noGRPCHeader", false},
	{"sc_max_each_post_bytes", "scMaxEachPostBytes", false},
	{"sc_min_posts_interval_ms", "scMinPostsIntervalMs", false},
	{"max_concurrency", "maxConcurrency", true},
	{"max_connections", "maxConnections", true},
	{"max_reuse_times", "cMaxReuseTimes", true},
	{"max_request_times", "hMaxRequestTimes", true},
	{"max_reusable_secs", "hMaxReusableSecs", true},
	{"keep_alive_period", "hKeepAlivePeriod", true},
}

// xhttpAliases puts the aliases into extra, as Throne does. An alias that
// says otherwise than extra refuses the link. It returns extra, nil when
// there is nothing in it.
func (l *link) xhttpAliases(extra map[string]any) map[string]any {
	for _, a := range xhttpAliases {
		l.get(a.param)
		raw := ""
		for _, v := range l.query[a.param] {
			switch {
			case v == "" || v == raw:
			case raw == "":
				raw = v
			default:
				l.fail(a.param, say.Errorf("%q contradicts %q", v, raw))
			}
		}
		if raw == "" {
			continue
		}
		var value any = raw
		switch a.key {
		case "noGRPCHeader":
			switch raw {
			case "0", "1", "false", "true":
				value = l.flag(a.param)
			default:
				l.flag(a.param) // says what is wrong
				continue
			}
		case "hKeepAlivePeriod":
			n, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil {
				l.fail(a.param, say.Errorf("expected a whole number, got %q", raw))
				continue
			}
			value = float64(n)
		}
		if extra == nil {
			extra = map[string]any{}
		}
		into, where := extra, "extra."+a.key
		if a.xmux {
			if _, ok := extra["xmux"]; !ok {
				extra["xmux"] = map[string]any{}
			}
			m, ok := extra["xmux"].(map[string]any)
			if !ok {
				// The reading of extra says what is wrong with it.
				continue
			}
			into, where = m, "extra.xmux."+a.key
		}
		if old, ok := into[a.key]; ok {
			if plain(old) != plain(value) && !(isZero(old) && isZero(value)) {
				l.fail(a.param, say.Errorf("%q contradicts %s %v", raw, where, old))
			}
			continue
		}
		into[a.key] = value
	}
	return extra
}

// plain writes a value of extra as a link would: JSON's 1e+06 as 1000000.
func plain(v any) string {
	if f, ok := v.(float64); ok && f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}
	return fmt.Sprint(v)
}

func vlessLink(l *link) map[string]any {
	p := map[string]any{"type": "vless", "udp": true, "packet-encoding": "xudp", "uuid": l.url.User.Username()}
	l.endpoint(p)
	if p["uuid"] == "" {
		l.fail("user", say.New("the link has no UUID"))
	}
	if flow := l.get("flow"); flow != "" {
		p["flow"] = flow
	}
	if enc := l.get("encryption"); enc != "" && enc != "none" {
		p["encryption"] = enc
	}
	switch encoding := l.get("packetEncoding"); encoding {
	case "", "xudp":
	case "packetaddr":
		p["packet-encoding"] = encoding
	case "none":
		delete(p, "packet-encoding")
	default:
		l.fail("packetEncoding", say.Errorf("packet encoding %q is not supported", encoding))
	}
	switch security := l.get("security"); security {
	case "reality":
		p["tls"] = true
		if sni := l.either("sni", "peer"); sni != "" {
			p["servername"] = sni
		}
		// Xray speaks as Chrome when a REALITY link names nobody.
		fp := l.fingerprint()
		if fp == "" {
			fp = fingerprints["chrome"]
		}
		p["client-fingerprint"] = fp
		opts := map[string]any{"public-key": l.get("pbk")}
		if opts["public-key"] == "" {
			l.fail("pbk", say.New("a REALITY link needs the public key"))
		}
		if sid := l.get("sid"); sid != "" {
			opts["short-id"] = sid
		}
		if carriesMLKEM[fp] {
			opts["support-x25519mlkem768"] = true
		}
		p["reality-opts"] = opts
		// The path of the first request to the cover site; the core picks its own.
		l.get("spx")
		// REALITY checks the server by its key, whatever a link says about certificates.
		l.flag("allowInsecure", "insecure", "allow_insecure")
	case "tls":
		p["tls"] = true
		l.tls(p, "servername")
	case "", "none":
	default:
		l.fail("security", say.Errorf("security %q is not supported", security))
	}
	l.transport(p, true)
	return p
}

func trojanLink(l *link) map[string]any {
	p := map[string]any{"type": "trojan", "udp": true, "password": l.url.User.Username()}
	l.endpoint(p)
	if p["password"] == "" {
		l.fail("user", say.New("the link has no password"))
	}
	if security := l.get("security"); security != "" && security != "tls" {
		l.fail("security", say.Errorf("security %q is not supported for Trojan", security))
	}
	l.tls(p, "sni")
	l.transport(p, false)
	return p
}

func hysteria2Link(l *link) map[string]any {
	// The password may be written as user:password; the server sees it whole.
	password := l.url.User.Username()
	if second, has := l.url.User.Password(); has {
		password += ":" + second
	}
	p := map[string]any{"type": "hysteria2", "password": password}
	l.endpoint(p)
	if password == "" {
		l.fail("user", say.New("the link has no password"))
	}
	l.tls(p, "sni")
	if obfs := l.get("obfs"); obfs != "" && obfs != "none" {
		if obfs != "salamander" {
			l.fail("obfs", say.Errorf("obfuscation %q is not supported", obfs))
		}
		p["obfs"] = obfs
		p["obfs-password"] = l.get("obfs-password")
	}
	return p
}

func tuicLink(l *link) map[string]any {
	password, _ := l.url.User.Password()
	p := map[string]any{"type": "tuic", "uuid": l.url.User.Username(), "password": password}
	l.endpoint(p)
	if p["uuid"] == "" {
		l.fail("user", say.New("the link has no UUID"))
	}
	if cc := l.either("congestion_control", "congestion-control"); cc != "" {
		p["congestion-controller"] = cc
	}
	if mode := l.either("udp_relay_mode", "udp-relay-mode"); mode != "" {
		p["udp-relay-mode"] = mode
	}
	l.tls(p, "sni")
	return p
}

// shadowsocksLink reads ss://, in the form with the method and password in
// base64 before the address (SIP002) and in the older one with everything in
// base64.
func shadowsocksLink(text string) (Server, error) {
	body := text[len("ss://"):]
	body, fragment, _ := strings.Cut(body, "#")
	name, err := url.PathUnescape(fragment)
	if err != nil {
		name = fragment
	}
	body, query, _ := strings.Cut(body, "?")
	if query != "" {
		values, _ := url.ParseQuery(query)
		if values.Get("plugin") != "" {
			return Server{}, say.New("plugin: Shadowsocks plugins are not supported")
		}
		if len(values) > 0 {
			keys := make([]string, 0, len(values))
			for key := range values {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			return Server{}, say.Errorf("unsupported parameters: %s", strings.Join(keys, ", "))
		}
	}
	credentials, address, split := cutLast(body, "@")
	if !split {
		// Everything is in base64: method:password@host:port.
		decoded, err := decodeBase64(body)
		if err != nil {
			return Server{}, say.New("the link is neither SIP002 nor base64")
		}
		credentials, address, split = cutLast(decoded, "@")
		if !split {
			return Server{}, say.New("the link has no address")
		}
	} else if decoded, err := decodeBase64(credentials); err == nil && strings.Contains(decoded, ":") {
		credentials = decoded
	} else if unescaped, err := url.PathUnescape(credentials); err == nil {
		credentials = unescaped
	}
	method, password, ok := strings.Cut(credentials, ":")
	if !ok || method == "" || password == "" {
		return Server{}, say.New("the link has no method and password")
	}
	host, portText, err := net.SplitHostPort(strings.TrimSuffix(address, "/"))
	port, portErr := strconv.Atoi(portText)
	if err != nil || portErr != nil || host == "" {
		return Server{}, say.New("the link has no host and port")
	}
	proxy := map[string]any{"type": "ss", "server": host, "port": port, "cipher": method, "password": password, "udp": true}
	return Server{Name: linkName(name, proxy), Proxy: proxy}, nil
}

func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// vmessLink reads vmess://, a base64 JSON object in the form V2RayN set.
func vmessLink(text string) (Server, error) {
	decoded, err := decodeBase64(strings.TrimSpace(text[len("vmess://"):]))
	if err != nil {
		return Server{}, say.New("the link payload is not base64")
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(decoded), &fields); err != nil {
		return Server{}, say.Errorf("the link payload is not JSON: %w", err)
	}
	o := newObject("", fields)
	// Panels write numbers as strings and as numbers alike.
	text2 := func(key string) string {
		v, ok := o.get(key)
		if !ok {
			return ""
		}
		switch t := v.(type) {
		case string:
			return t
		case float64:
			return strconv.FormatFloat(t, 'f', -1, 64)
		}
		o.fail(key, say.New("expected a plain value"))
		return ""
	}
	number := func(key string) int {
		value := text2(key)
		if value == "" {
			return 0
		}
		n, err := strconv.Atoi(value)
		if err != nil {
			o.fail(key, say.New("expected a whole number"))
		}
		return n
	}
	text2("v")
	cipher := text2("scy")
	if cipher == "" {
		cipher = "auto"
	}
	p := map[string]any{
		"type": "vmess", "udp": true,
		"server": text2("add"), "port": number("port"),
		"uuid": text2("id"), "alterId": number("aid"), "cipher": cipher,
	}
	if header := text2("type"); header != "" && header != "none" {
		o.fail("type", say.Errorf("header type %q is not supported", header))
	}
	host, path := text2("host"), text2("path")
	switch network := text2("net"); network {
	case "", "tcp", "raw":
		p["network"] = "tcp"
	case "ws":
		p["network"] = "ws"
		if path == "" {
			path = "/"
		}
		opts := map[string]any{"path": path}
		if host != "" {
			opts["headers"] = map[string]any{"Host": host}
		}
		p["ws-opts"] = opts
	case "grpc":
		p["network"] = "grpc"
		p["grpc-opts"] = map[string]any{"grpc-service-name": path}
	default:
		o.fail("net", say.Errorf("transport %q is not supported", network))
	}
	switch security := text2("tls"); security {
	case "", "none":
	case "tls":
		p["tls"] = true
		sni := text2("sni")
		if sni == "" {
			sni = host
		}
		if sni != "" {
			p["servername"] = sni
		}
		if alpn := text2("alpn"); alpn != "" {
			p["alpn"] = strings.Split(alpn, ",")
		}
		if fp := text2("fp"); fp != "" {
			mapped, known := mapFingerprint(fp)
			if !known {
				o.fail("fp", say.Errorf("fingerprint %q has no known counterpart in the core", fp))
			}
			p["client-fingerprint"] = mapped
		}
	default:
		o.fail("tls", say.Errorf("security %q is not supported", security))
	}
	name := text2("ps")
	if err := o.finish(); err != nil {
		return Server{}, err
	}
	if p["server"] == "" || p["uuid"] == "" {
		return Server{}, say.New("the link has no address or no UUID")
	}
	return Server{Name: linkName(name, p), Proxy: p}, nil
}

// CipherWarning returns a non-blocking warning when a proxy uses AES-128,
// VMess "auto", or a legacy stream cipher, and "" otherwise.
func CipherWarning(proxy map[string]any) string {
	kind, _ := proxy["type"].(string)
	cipher, _ := proxy["cipher"].(string)
	c := strings.ToLower(strings.TrimSpace(cipher))
	if c == "" && kind != "vmess" {
		return ""
	}
	switch kind {
	case "ss":
		if isWeakShadowsocksCipher(c) {
			return fmt.Sprintf("weak cipher %q; prefer aes-256-gcm, 2022-blake3-aes-256-gcm, chacha20-ietf-poly1305, or VLESS + TLS/REALITY", cipher)
		}
	case "vmess":
		if c == "" {
			cipher = "auto"
			c = "auto"
		}
		if c == "auto" || strings.HasPrefix(c, "aes-128-") || c == "none" || c == "zero" {
			return fmt.Sprintf("weak VMess cipher %q; prefer chacha20-poly1305 or VLESS + TLS/REALITY", cipher)
		}
	}
	return ""
}

func isWeakShadowsocksCipher(c string) bool {
	if strings.Contains(c, "aes-128-") || c == "none" || c == "plain" {
		return true
	}
	if strings.HasSuffix(c, "-cfb") || strings.HasSuffix(c, "-ctr") || strings.HasSuffix(c, "-ofb") || strings.HasPrefix(c, "rc4") {
		return true
	}
	switch c {
	case "salsa20", "chacha20", "chacha20-ietf", "xchacha20":
		return true
	}
	return false
}
