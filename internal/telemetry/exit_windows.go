package telemetry

import (
	"os"
	"syscall"
)

func exitOf(state *os.ProcessState) processEnd {
	if ws, ok := state.Sys().(syscall.WaitStatus); ok {
		return processEnd{code: int64(int32(ws.ExitCode))}
	}
	return processEnd{code: int64(state.ExitCode())}
}
