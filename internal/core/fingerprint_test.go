package core

import (
	"testing"

	"github.com/oviron/flint/internal/cores"
)

func TestAdaptFingerprint(t *testing.T) {
	for name, want := range map[string]string{
		"chrome":    "chrome",    // known everywhere
		"chrome999": "chrome",    // no such fingerprint: the one it was made from
		"nonsense1": "nonsense1", // no counterpart: left for the core to refuse
		"none":      "none",
		"":          "",
	} {
		proxy := map[string]any{"name": "a", "client-fingerprint": name}
		adaptFingerprint(proxy)
		if got, _ := proxy["client-fingerprint"].(string); got != want {
			t.Errorf("adaptFingerprint(%q) = %q, want %q", name, got, want)
		}
	}
	// The fork's lines know chrome155, which the import writes; upstream
	// mihomo runs it as chrome.
	want := "chrome155"
	if cores.Self().Line == cores.Mainline {
		want = "chrome"
	}
	proxy := map[string]any{"client-fingerprint": "chrome155"}
	adaptFingerprint(proxy)
	if proxy["client-fingerprint"] != want {
		t.Errorf("the %s core runs chrome155 as %v, want %s", cores.Self().Line, proxy["client-fingerprint"], want)
	}
}
