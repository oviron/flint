package helper

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"syscall"
	"time"
)

// leaveResume writes the file for the tunnel that runs, or ran when its core
// died; nothing when no tunnel was on. Caller holds mu.
func (s *Supervisor) leaveResume() {
	if s.ResumePath == "" || s.last.Mode != ModeTUN || !s.status.Running && !s.status.Blocked {
		return
	}
	data, err := json.Marshal(resume{Left: time.Now(), UID: s.UserUID, Request: s.last})
	if err != nil {
		return
	}
	_ = os.Remove(s.ResumePath)
	file, err := os.OpenFile(s.ResumePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		log.Printf("the tunnel will not come back by itself: %v", err)
		return
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(s.ResumePath)
		log.Printf("the tunnel will not come back by itself: %v", err)
		return
	}
	log.Printf("the tunnel is left for the next helper to bring back")
}

// takeResume reads and removes the file a helper stopped a moment ago left.
// Only a file of the helper's, that nobody else may read, is taken.
func (s *Supervisor) takeResume() (Request, bool) {
	if s.ResumePath == "" {
		return Request{}, false
	}
	file, err := os.OpenFile(s.ResumePath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return Request{}, false
	}
	// Whatever it holds, it is read once.
	defer os.Remove(s.ResumePath)
	if err != nil {
		log.Printf("the tunnel left from before is not brought back: %v", err)
		return Request{}, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return Request{}, false
	}
	// The helper's own: root's.
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || int(stat.Uid) != os.Geteuid() || info.Mode().Perm()&0o077 != 0 || !info.Mode().IsRegular() {
		log.Printf("the tunnel left from before is not brought back: %s is not the helper's alone", s.ResumePath)
		return Request{}, false
	}
	var r resume
	// A request takes up to 1 MiB on the socket; the file holds a little more.
	if err := json.NewDecoder(io.LimitReader(file, 2<<20)).Decode(&r); err != nil {
		log.Printf("the tunnel left from before is not brought back: %v", err)
		return Request{}, false
	}
	if age := time.Since(r.Left); age < -time.Minute || age > resumeWithin || r.Request.Mode != ModeTUN {
		log.Printf("the tunnel left at %s is too old to bring back", r.Left.Format(time.RFC3339))
		return Request{}, false
	}
	// A helper installed again for someone else does not run the server
	// of the one before.
	if r.UID != s.UserUID {
		log.Printf("the tunnel left from before was another user's: not brought back")
		return Request{}, false
	}
	return r.Request, true
}

// dropResume removes the file: an order to stop that reaches a helper after
// it left the tunnel is not undone by the next one. Caller holds mu.
func (s *Supervisor) dropResume() {
	if s.ResumePath != "" {
		_ = os.Remove(s.ResumePath)
	}
}

// restoring says a stopped helper left a tunnel that the next helper may
// still bring back. The file is left a moment before the helper is gone,
// and a helper that started reads it after its socket is there: while it is
// there and young enough to be taken, a helper that does not answer is coming
// back.
func restoring() bool {
	if os.Getenv("FLINT_HELPER_SOCK") != "" {
		return false
	}
	info, err := os.Lstat(ResumeFile())
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	age := time.Since(info.ModTime())
	return age >= -time.Minute && age <= resumeWithin
}

// retryDuringRestore reports dial errors expected while the helper restarts:
// socket absent, closed before unlink, or created before chown.
func retryDuringRestore(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.ECONNREFUSED)
}
