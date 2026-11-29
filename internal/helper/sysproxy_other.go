//go:build !darwin && !windows && !linux

package helper

// NewSystemProxy returns nil where setting the system proxy is not written yet.
func NewSystemProxy() SystemProxy { return nil }

func userSystemProxy(home string) SystemProxy { return nil }
