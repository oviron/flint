package build

import "testing"

func TestChannelIdentity(t *testing.T) {
	prev := Channel
	t.Cleanup(func() { Channel = prev })

	for _, ch := range []string{"", "release"} {
		Channel = ch
		if Dev() {
			t.Fatalf("Channel=%q: Dev() = true", ch)
		}
		if got := AppName(); got != "Flint" {
			t.Fatalf("Channel=%q: AppName() = %q", ch, got)
		}
		if got := AppID(); got != "io.github.oviron.flint" {
			t.Fatalf("Channel=%q: AppID() = %q", ch, got)
		}
		if got := Slug(); got != "flint" {
			t.Fatalf("Channel=%q: Slug() = %q", ch, got)
		}
	}

	Channel = "dev"
	if !Dev() || Released() {
		t.Fatalf("Channel=dev: Dev=%v Released=%v", Dev(), Released())
	}
	if got := AppName(); got != "Flint Dev" {
		t.Fatalf("AppName() = %q", got)
	}
	if got := AppID(); got != "io.github.oviron.flint.dev" {
		t.Fatalf("AppID() = %q", got)
	}
	if got := Slug(); got != "flint-dev" {
		t.Fatalf("Slug() = %q", got)
	}
}
