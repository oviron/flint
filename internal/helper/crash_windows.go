package helper

import (
	"path/filepath"
	"strings"
)

// rootCrashLog is where a program of the system's that keeps its files in
// home writes its crash file, "" for a core of the user's. The user may not
// read the state folder, which holds configs; the crash files go beside the
// log, which the user may read.
func rootCrashLog(home, name string) string {
	if !strings.EqualFold(filepath.Clean(home), StateDir()) {
		return ""
	}
	return filepath.Join(BaseDir(), name)
}
