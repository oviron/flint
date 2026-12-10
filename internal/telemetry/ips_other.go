//go:build !darwin

package telemetry

// collectIPS: crash reports of the system are read on macOS only.
func (r *Reporter) collectIPS() []Record { return nil }
