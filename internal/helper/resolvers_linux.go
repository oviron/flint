package helper

import (
	"net/netip"
	"os"
)

// systemResolvers reads the resolvers the system uses while no tunnel is up.
//
// A resolver on the loopback is a local cache that asks the network in turn:
// systemd-resolved at 127.0.0.53, or a dnsmasq. With the tunnel up its own
// questions go into the tunnel, so the core asking it would be asking itself.
// systemd-resolved writes the servers it asks to a file of its own, and they
// are what the core takes; any other cache on the loopback is left out, and
// the core falls back on a public resolver.
func systemResolvers() []string {
	return linuxResolvers("/etc/resolv.conf", "/run/systemd/resolve/resolv.conf")
}

func linuxResolvers(resolvConf, resolvedConf string) []string {
	read := func(path string) (all, outside []string) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, nil
		}
		all = parseResolvers(string(raw))
		for _, server := range all {
			if !netip.MustParseAddr(server).IsLoopback() {
				outside = append(outside, server)
			}
		}
		return all, outside
	}
	all, outside := read(resolvConf)
	for _, server := range all {
		if server == "127.0.0.53" || server == "127.0.0.54" {
			if _, upstream := read(resolvedConf); len(upstream) > 0 {
				return upstream
			}
			break
		}
	}
	return outside
}
