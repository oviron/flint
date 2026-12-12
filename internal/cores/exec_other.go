//go:build !windows

package cores

import "os/exec"

func hide(*exec.Cmd) {}
