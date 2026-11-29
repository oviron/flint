package helper

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestTheResolversOfTheNetworkAreTheRealOnes(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	stub := write("stub", "# systemd-resolved\nnameserver 127.0.0.53\noptions edns0 trust-ad\nsearch .\n")
	uplink := write("uplink", "nameserver 192.168.1.1\nnameserver 198.18.0.2\nnameserver 2001:db8::53\n")
	plain := write("plain", "nameserver 192.168.1.1\nnameserver 1.1.1.1\n")
	cache := write("cache", "nameserver 127.0.0.1\n")
	for name, c := range map[string]struct {
		resolv, resolved string
		want             []string
	}{
		// The stub of systemd-resolved stands for the servers it asks.
		"resolved":            {stub, uplink, []string{"192.168.1.1", "2001:db8::53"}},
		"resolved, no file":   {stub, filepath.Join(dir, "none"), nil},
		"plain":               {plain, uplink, []string{"192.168.1.1", "1.1.1.1"}},
		"another local cache": {cache, filepath.Join(dir, "none"), nil},
	} {
		if got := linuxResolvers(c.resolv, c.resolved); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}
