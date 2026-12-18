package ingest

import (
	"strings"
	"testing"
)

func TestResolveSubscriptionURL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain https",
			in:   "  https://sub.example.com/api/sub?token=abc  ",
			want: "https://sub.example.com/api/sub?token=abc",
		},
		{
			name: "plain http",
			in:   "http://sub.example.com:8080/feed",
			want: "http://sub.example.com:8080/feed",
		},
		{
			name: "happ add raw",
			in:   "happ://add/https://sub.example.com/sub?id=123",
			want: "https://sub.example.com/sub?id=123",
		},
		{
			name: "happ add raw preserves percent encoding",
			in:   "happ://add/https://sub.example.com/sub?token=a%2Bb",
			want: "https://sub.example.com/sub?token=a%2Bb",
		},
		{
			name: "happ add percent encoded",
			in:   "happ://add/https%3A%2F%2Fsub.example.com%2Fsub%3Ftoken%3Da%2Bb",
			want: "https://sub.example.com/sub?token=a+b",
		},
		{
			name: "web launcher token",
			in:   "https://panel.example.com/happ?token=tok-1",
			want: "https://panel.example.com/api/sub?token=tok-1",
		},
		{
			name: "web launcher id",
			in:   "https://panel.example.com/happ?id=42&fmt=xray",
			want: "https://panel.example.com/api/sub?id=42&fmt=xray",
		},
		{
			name: "happ add wrapping web launcher",
			in:   "happ://add/https%3A%2F%2Fpanel.example.com%2Fhapp%3Ftoken%3Dxyz",
			want: "https://panel.example.com/api/sub?token=xyz",
		},
		{
			name: "happ path without token or id stays untouched",
			in:   "https://panel.example.com/happ?other=1",
			want: "https://panel.example.com/happ?other=1",
		},
		{
			name: "nested path stays untouched",
			in:   "https://panel.example.com/v1/happ?token=xyz",
			want: "https://panel.example.com/v1/happ?token=xyz",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveSubscriptionURL(tc.in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("ResolveSubscriptionURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestResolveSubscriptionURLRejectsInvalidAndCrypt(t *testing.T) {
	if _, err := ResolveSubscriptionURL("happ://crypt3/abcdef"); err == nil || !strings.Contains(err.Error(), "happ://crypt") {
		t.Fatalf("expected encrypted happ://crypt error, got %v", err)
	}
	if _, err := ResolveSubscriptionURL("happ://add/happ://crypt/xyz"); err == nil || !strings.Contains(err.Error(), "happ://crypt") {
		t.Fatalf("expected encrypted happ://crypt error, got %v", err)
	}
	for _, bad := range []string{"", "ftp://example.com/sub", "file:///etc/passwd", "happ://add/", "https://example.com/a\nb"} {
		if _, err := ResolveSubscriptionURL(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
	if _, err := Parse("happ://crypt3/abcdef"); err == nil || !strings.Contains(err.Error(), "happ://crypt") {
		t.Fatalf("Parse(happ://crypt...) = %v, want explicit error", err)
	}
}
