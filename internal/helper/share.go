package helper

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
)

// firstIPv4 returns the masked network of the first IPv4 address in addrs.
// With privateOnly, public and link-local addresses are skipped.
func firstIPv4(addrs []net.Addr, privateOnly bool) (netip.Prefix, bool) {
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		prefix, err := netip.ParsePrefix(ipnet.String())
		if err != nil || !prefix.Addr().Is4() || (privateOnly && !prefix.Addr().IsPrivate()) {
			continue
		}
		return prefix.Masked(), true
	}
	return netip.Prefix{}, false
}

// writePrivateFile replaces path atomically with mode 0600 inside a 0700
// directory, so a crash leaves the old file or the new one, never half of one.
func writePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = f.Chmod(0o600)
	if err == nil {
		_, err = f.Write(data)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
