//go:build !linux

// Flint for Linux: the process that stays while the person is signed in. It
// holds the engine and the model and starts the window when it is asked for.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "this is the Linux app; on macOS run Flint.app, on Windows Flint.exe")
	os.Exit(1)
}
