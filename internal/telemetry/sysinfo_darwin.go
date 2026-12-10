package telemetry

import "golang.org/x/sys/unix"

// osVersion is the version of the system, such as 26.1.
func osVersion() string {
	v, _ := unix.Sysctl("kern.osproductversion")
	return v
}
