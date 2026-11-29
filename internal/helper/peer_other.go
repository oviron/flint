//go:build !linux

package helper

import "net"

// OnlyFor leaves the listener as it is: the rights of the socket file decide
// who may connect.
func OnlyFor(l net.Listener, uid int) net.Listener { return l }
