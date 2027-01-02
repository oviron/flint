//go:build !windows

// flint-helper is the privileged supervisor. The system starts it as root;
// it listens on a socket only the given user can reach and runs the core.
//
//	flint-helper -uid UID -core /path/to/flint-core
package main

import (
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/flint-proxy/flint/internal/helper"
	"github.com/flint-proxy/flint/internal/telemetry/crash"
)

func main() {
	uid := flag.Int("uid", -1, "the user allowed to give orders")
	corePath := flag.String("core", "", "path to flint-core")
	flag.Parse()
	if *uid < 0 || *corePath == "" {
		log.Fatal("usage: flint-helper -uid UID -core PATH")
	}
	if err := os.MkdirAll(helper.StateDir(), 0o700); err != nil {
		log.Fatal(err)
	}
	// The core of the proxy modes runs as the user and keeps its files in a
	// directory of its own under this one, so the user has to be able to pass
	// through. Passing through shows nothing: the files here stay root's.
	if err := os.Chmod(helper.StateDir(), 0o711); err != nil {
		log.Fatal(err)
	}
	// A fatal error of the helper, or of the tunnel's core, goes to a file
	// of the user it serves, which the app reads and sends; the helper itself
	// sends nothing. No one else can read them.
	for _, path := range []string{helper.HelperCrashLog(), helper.CoreCrashLog(helper.StateDir())} {
		if err := crash.Own(path, *uid); err != nil {
			log.Printf("crash file: %v", err)
		}
	}
	crash.Output(helper.HelperCrashLog())
	// The log is one file that only grows; a helper that starts finds it
	// large and starts it anew. The system keeps the file open for appending,
	// so cutting it here is safe.
	if info, err := os.Stat(helper.LogPath()); err == nil && info.Size() > 8<<20 {
		_ = os.Truncate(helper.LogPath(), 0)
	}
	path := helper.SocketPath()
	// On Linux systemd makes the directory for the service; a helper started
	// by hand makes it itself.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Fatal(err)
	}
	_ = os.Remove(path) // a socket left by a previous run
	// Nobody may connect between the socket appearing and its owner being set.
	old := syscall.Umask(0o177)
	listener, err := net.Listen("unix", path)
	syscall.Umask(old)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.Chown(path, *uid, -1); err != nil {
		log.Fatal(err)
	}

	// The core chosen in place of the built-in one, when it is of this build.
	core := helper.PickCore(*corePath)
	log.Printf("core: %s", core)
	helper.LearnCore(core)
	sup := &helper.Supervisor{CorePath: core, TunnelOnly: true, Guard: helper.NewGuard(), SystemProxy: helper.NewSystemProxy(), UserUID: *uid, AfterTunnel: helper.ClearTunnel}
	if sup.Guard != nil {
		// The guard tells the core from everyone else by its group.
		sup.CoreGID = helper.CoreGID
	}
	if runtime.GOOS == "linux" && os.Getenv("FLINT_HELPER_SOCK") == "" {
		// A stop is most often a restart, as a package upgrade does: the
		// tunnel that runs comes back with the helper.
		sup.ResumePath = helper.ResumeFile()
	}
	// Initialize before arming signal handlers or Reassert so a SIGTERM right
	// after start cannot drop a full guard left from before.
	sup.Init()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	// Closed once a stop is under way: the listener closing then is the end
	// asked for, not a failure.
	stopping := make(chan struct{})
	// A reload of nftables may drop every table, this one too; and the
	// system's sharing is turned on and off apart from Flint, so a shared
	// tunnel follows it.
	stopReassert := sup.StartReassert()
	go func() {
		<-stop
		close(stopping)
		stopReassert()
		listener.Close()
		_ = os.Remove(path)
		// On Linux systemd stops the helper to restart it, as an upgrade does:
		// a full guard outlives it and the tunnel comes back with the next
		// helper. Uninstalling removes both.
		sup.Shutdown(runtime.GOOS == "linux")
		os.Exit(0)
	}()
	log.Printf("listening on %s for uid %d", path, *uid)
	err = sup.Serve(helper.OnlyFor(listener, *uid))
	select {
	case <-stopping:
		// The stop exits with success once it has cleaned up.
		select {}
	default:
		log.Fatal(err)
	}
}
