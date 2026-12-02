//go:build !darwin && !linux && !windows

package helper

// detectShared finds nothing where sharing is not written yet.
func detectShared() ([]ShareTarget, error) { return nil, nil }
