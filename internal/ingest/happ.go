package ingest

import (
	"net/url"
	"strings"

	"github.com/oviron/flint/internal/say"
)

const (
	happAddPrefix   = "happ://add/"
	happCryptPrefix = "happ://crypt"
)

// ResolveSubscriptionURL normalizes Happ wrapper links (happ://add/<url> and
// http(s)://<host>/happ?token|id=... -> /api/sub?...) into a fetchable
// HTTP/HTTPS subscription URL. Encrypted happ://crypt* links are refused.
func ResolveSubscriptionURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n") {
		return "", say.New("a subscription address starts with https://")
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, happCryptPrefix) {
		return "", say.New("encrypted happ://crypt links are not supported")
	}
	if strings.HasPrefix(lower, happAddPrefix) {
		rest := trimmed[len(happAddPrefix):]
		restLower := strings.ToLower(rest)
		if !strings.HasPrefix(restLower, "http://") && !strings.HasPrefix(restLower, "https://") {
			if unescaped, err := url.PathUnescape(rest); err == nil {
				rest = unescaped
			}
		}
		trimmed = strings.TrimSpace(rest)
		if trimmed == "" || strings.ContainsAny(trimmed, "\r\n") {
			return "", say.New("a subscription address starts with https://")
		}
		if strings.HasPrefix(strings.ToLower(trimmed), happCryptPrefix) {
			return "", say.New("encrypted happ://crypt links are not supported")
		}
	}

	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", say.New("a subscription address starts with https://")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", say.New("a subscription address starts with https://")
	}
	if u.Path == "/happ" {
		q := u.Query()
		if q.Has("token") || q.Has("id") {
			u.Path = "/api/sub"
			u.RawPath = ""
			return u.String(), nil
		}
	}
	return trimmed, nil
}
