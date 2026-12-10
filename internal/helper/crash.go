package helper

import "path/filepath"

// coreCrashFile is the file in a core's home where its Go runtime writes a
// fatal error, for the app to read at its next start.
const coreCrashFile = "crash.log"

// CoreCrashLog is the crash file of a core that keeps its files in home.
func CoreCrashLog(home string) string {
	if path := rootCrashLog(home, "crash-core.log"); path != "" {
		return path
	}
	return filepath.Join(home, coreCrashFile)
}

// HelperCrashLog is where the helper's Go runtime writes a fatal error. The
// helper only writes it: the app reads it and sends what it finds.
func HelperCrashLog() string { return rootCrashLog(StateDir(), "crash-helper.log") }
