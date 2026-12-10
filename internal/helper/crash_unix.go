//go:build !windows

package helper

import "path/filepath"

// rootCrashLog is where a program of root's that keeps its files in home
// writes its crash file, "" for a core of the user's. Root's folder lets
// anyone pass and no one look: the app reads a file there by its name, as it
// reads the helper's log.
func rootCrashLog(home, name string) string {
	if filepath.Clean(home) != StateDir() {
		return ""
	}
	if name == "crash-core.log" {
		name = coreCrashFile
	}
	return filepath.Join(home, name)
}
