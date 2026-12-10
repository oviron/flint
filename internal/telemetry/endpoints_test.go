package telemetry

import (
	"testing"
	"time"

	builtin "github.com/oviron/flint/telemetry"
)

func TestBuiltInEndpointsRead(t *testing.T) {
	enabled, e, ok := parseEndpoints(builtin.Endpoints)
	if !ok || !enabled || !e.crashesOn() || !e.statsOn() {
		t.Fatalf("telemetry/endpoints.json does not read: %v %v %+v", ok, enabled, e)
	}
	if e.sentryKey() == "" || e.envelopeURL() == "" {
		t.Fatal("the DSN has no key or project")
	}
}

func TestParseEndpoints(t *testing.T) {
	for text, want := range map[string]bool{
		`{"version":1,"enabled":true,"crashes":{"dsn":"https://k@c.example/2"},"stats":{"url":"https://s.example","appKey":"A-1"}}`: true,
		`{"version":2,"enabled":true}`: false,
		`not json`:                     false,
	} {
		if _, _, ok := parseEndpoints([]byte(text)); ok != want {
			t.Errorf("%s: %v", text, ok)
		}
	}
	// A part that does not check is off; the rest stays.
	_, e, _ := parseEndpoints([]byte(`{"version":1,"enabled":true,"crashes":{"dsn":"http://k@c.example/2"},"stats":{"url":"https://s.example","appKey":"A 1"}}`))
	if e.crashesOn() || e.statsOn() {
		t.Errorf("%+v", e)
	}
}

func TestResolve(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	builtIn := Endpoints{DSN: "https://k@built.example/2"}
	moved := Endpoints{DSN: "https://k@moved.example/2"}
	fresh := &remote{Enabled: true, Endpoints: moved, FetchedAt: now.Add(-29 * day)}
	stale := &remote{Enabled: true, Endpoints: moved, FetchedAt: now.Add(-31 * day)}
	killed := &remote{Enabled: false, Endpoints: moved, FetchedAt: now.Add(-time.Hour)}
	young, old := now.Add(-179*day), now.Add(-181*day)
	for _, c := range []struct {
		name   string
		remote *remote
		built  time.Time
		want   Endpoints
	}{
		{"a fresh remote file wins", fresh, young, moved},
		{"a stale one does not", stale, young, builtIn},
		{"off is off", killed, young, Endpoints{}},
		{"the built-in ones while the build is young", nil, young, builtIn},
		{"not after 180 days", nil, old, Endpoints{}},
		{"a fresh remote file outlives the build's age", fresh, old, moved},
		{"a build of no known time has none", nil, time.Time{}, Endpoints{}},
	} {
		if got := resolve(c.remote, builtIn, c.built, now); got != c.want {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

func TestStoredRemote(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	if storeRemote(dir, []byte(`{"version":3}`), now) {
		t.Fatal("kept a file that does not read")
	}
	if !storeRemote(dir, []byte(`{"version":1,"enabled":false}`), now) {
		t.Fatal("not kept")
	}
	r := readRemote(dir)
	if r == nil || r.Enabled || r.FetchedAt.Unix() != now.Unix() {
		t.Fatalf("%+v", r)
	}
}
