//go:build !windows

package telemetry

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func exitOf(state *os.ProcessState) processEnd {
	if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		name := unix.SignalName(ws.Signal())
		if name == "" {
			name = "signal " + ws.Signal().String()
		}
		return processEnd{signal: name}
	}
	return processEnd{code: int64(state.ExitCode())}
}
