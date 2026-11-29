//go:build !linux

package helper

// Only the helper of Linux leaves its tunnel for the next one.
func (s *Supervisor) leaveResume() {}

func (s *Supervisor) takeResume() (Request, bool) { return Request{}, false }

func (s *Supervisor) dropResume() {}

func restoring() bool { return false }

func retryDuringRestore(error) bool { return false }
