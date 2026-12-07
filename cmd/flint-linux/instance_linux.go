package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/oviron/flint/internal/agent"
	"github.com/oviron/flint/internal/build"
	"github.com/oviron/flint/internal/say"
)

// runningError: another Flint of this person holds the lock.
type runningError struct{}

func (runningError) Error() string { return "Flint is running" }

// lock is held for the life of the process; the system lets go of it when the
// process ends, however it ends. A Flint that starts again as a new version
// hands it over: lockEnv names the descriptor.
var lock *os.File

const lockEnv = "FLINT_LOCK_FD"

// keepLock leaves the lock open across exec and says its descriptor.
func keepLock() (string, error) {
	if lock == nil {
		return "", errors.New("no lock")
	}
	fd := lock.Fd()
	if _, err := unix.FcntlInt(fd, unix.F_SETFD, 0); err != nil {
		return "", err
	}
	return strconv.Itoa(int(fd)), nil
}

// takenLock is the lock a Flint that started again in this process handed
// over; nil when there is none.
func takenLock(path string) *os.File {
	s := os.Getenv(lockEnv)
	os.Unsetenv(lockEnv)
	fd, err := strconv.Atoi(s)
	if s == "" || err != nil || fd < 3 {
		return nil
	}
	// Verify the inherited descriptor is actually the lock file before
	// taking ownership of it: an unrelated inherited fd is ignored.
	var fst, pst unix.Stat_t
	if unix.Fstat(fd, &fst) != nil || unix.Stat(path, &pst) != nil || fst.Dev != pst.Dev || fst.Ino != pst.Ino {
		return nil
	}
	f := os.NewFile(uintptr(fd), path)
	// Still locked by this process, it locks again at once; anything else
	// is not the lock.
	if unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		f.Close()
		return nil
	}
	unix.CloseOnExec(fd)
	return f
}

// socketDir is the folder of the socket: in the session's runtime folder,
// which only this person can enter, and closed to others itself.
func socketDir() (string, error) {
	dir := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), build.Slug())
	if os.Getenv("XDG_RUNTIME_DIR") == "" {
		dir = filepath.Join(os.TempDir(), build.Slug()+"-"+strconv.Itoa(os.Getuid()))
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	// A folder someone else made, or a link, is not trusted with the socket.
	var st unix.Stat_t
	if err := unix.Lstat(dir, &st); err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || int(st.Uid) != os.Getuid() {
		return "", say.New("another program holds the address Flint listens on")
	}
	if st.Mode&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// claim makes this process the one Flint of the person: it takes the lock
// and listens on the socket. With another holding the lock, it returns a
// runningError and the socket to reach that one at.
func claim() (net.Listener, string, error) {
	dir, err := socketDir()
	if err != nil {
		return nil, "", err
	}
	socket := filepath.Join(dir, "app.sock")
	path := filepath.Join(dir, "app.lock")
	f := takenLock(path)
	if f == nil {
		if f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600); err != nil {
			return nil, "", err
		}
		if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			f.Close()
			if errors.Is(err, unix.EWOULDBLOCK) {
				return nil, socket, &runningError{}
			}
			return nil, "", err
		}
	}
	// A socket left by a Flint that was killed is gone with it: only the
	// holder of the lock removes it.
	if err := os.Remove(socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
		f.Close()
		return nil, "", err
	}
	// Readable and writable by this person alone from the moment it exists.
	old := unix.Umask(0o177)
	l, err := net.Listen("unix", socket)
	unix.Umask(old)
	if err != nil {
		f.Close()
		return nil, "", err
	}
	lock = f
	return l, socket, nil
}

// errNotListening: the Flint holding the lock is starting or quitting.
var errNotListening = errors.New("Flint is starting or quitting")

// passOn hands an action to the Flint that runs: a second start brings up
// the first, as on Windows.
func passOn(socket, dir string, m agent.Message) error {
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return fmt.Errorf("%w: %v", errNotListening, err)
	}
	// Verify the peer belongs to this user and folder before handing over an action.
	other, ok := peerDir(conn)
	if !ok {
		conn.Close()
		return say.New("another program holds the address Flint listens on")
	}
	if other != "" && other != dir {
		conn.Close()
		return say.Errorf("Flint is already running from %s; quit it first", other)
	}
	// Taken only once the Flint says so: one that is quitting refuses, or
	// is gone before it answers, and this start takes its place.
	if err := agent.Ask(conn, m, 3*time.Second); err != nil {
		return fmt.Errorf("%w: %v", errNotListening, err)
	}
	return nil
}

// peerDir verifies the peer belongs to this user and returns the folder of
// the program at the other end of a socket ("" if unreadable).
func peerDir(conn net.Conn) (string, bool) {
	raw, err := conn.(*net.UnixConn).SyscallConn()
	if err != nil {
		return "", false
	}
	var cred *unix.Ucred
	var ctlErr error
	if err := raw.Control(func(fd uintptr) {
		cred, ctlErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil || ctlErr != nil || cred == nil || int(cred.Uid) != os.Getuid() {
		return "", false
	}
	exe, err := os.Readlink("/proc/" + strconv.Itoa(int(cred.Pid)) + "/exe")
	if err != nil {
		return "", true
	}
	// A package update replaces the program under a running Flint.
	return filepath.Dir(strings.TrimSuffix(exe, " (deleted)")), true
}
