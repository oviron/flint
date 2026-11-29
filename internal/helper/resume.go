package helper

import (
	"log"
	"time"
)

// ResumeFile is where a helper of Linux that is stopped while the tunnel runs
// leaves what it ran, for the helper started next to bring the tunnel back:
// a package upgrade restarts the helper, and with no app running to turn the
// tunnel on again, the host would stay blocked. It holds the server with its
// credentials, as the state of the app does: it is root's alone, on /run,
// which is empty at every boot, and the next helper removes it as soon as it
// has read it.
const ResumeFile = "/run/flint-helper.resume"

// resumeWithin is how soon after it was left a tunnel is brought back: the
// package restarts the helper at once. A helper stopped and started later, by
// hand, stays blocked, as it did before there was a file. Requests wait for
// the helper as long (restoring), so it is short.
const resumeWithin = 30 * time.Second

// resume is what the file holds. It is written and read on Linux alone
// (resume_linux.go): ResumePath does nothing elsewhere.
type resume struct {
	Left time.Time `json:"left"`
	// UID is the user the helper served: the tunnel is theirs.
	UID     int     `json:"uid"`
	Request Request `json:"request"`
}

// bringBack runs the tunnel a stopped helper left, unless the person orders
// something first. It fails as a recovery does: a full guard that holds,
// holds on.
func (s *Supervisor) bringBack(req Request, orders int) {
	if err := s.check(req); err != nil {
		log.Printf("the tunnel left from before is not brought back: %v", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.orders != orders || s.core != nil {
		return
	}
	s.lang = req.Lang
	if s.status.Blocked {
		// Named while it comes back, and if it does not.
		s.status.Server, s.status.Policy = req.Server.Name, req.Policy
	}
	if err := s.run(req); err != nil {
		log.Printf("the tunnel left from before did not come back: %v", err)
		return
	}
	log.Printf("the tunnel left from before is back")
}
