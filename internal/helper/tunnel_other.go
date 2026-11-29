//go:build !linux

package helper

// ClearTunnel removes what the core of the tunnel leaves when it dies; on this
// system the device takes everything with it.
func ClearTunnel() error { return nil }
