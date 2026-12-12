package helper

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/oviron/flint/internal/build"
	"github.com/oviron/flint/internal/cores"
)

// CoreID says which core a supervisor runs, or starts next when none runs.
type CoreID struct {
	// Line is compat, full or mainline; Mihomo the version of mihomo.
	Line   string `json:"line,omitempty"`
	Mihomo string `json:"mihomo,omitempty"`
	// SHA256 is the hash of the program, in hex: what tells two cores apart.
	SHA256 string `json:"sha256,omitempty"`
}

// ChosenCorePath is where the helper keeps the core the person chose in
// place of the built-in one: written by flintctl helper install from a
// download it checked, in a folder only root (on Windows the system and
// administrators) may change.
func ChosenCorePath() string {
	name := "flint-core"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(StateDir(), "core", name)
}

// PickCore is the core the helper runs: the chosen one when there is one of
// this build, else builtIn. A chosen core of another build, as after a
// package upgrade restarted the helper, is passed over, so that the tunnel
// comes back on the built-in core with no download and no prompt.
func PickCore(builtIn string) string {
	chosen := ChosenCorePath()
	if _, err := os.Stat(chosen); err != nil {
		return builtIn
	}
	info, err := cores.Run(chosen)
	if err != nil || info.Build != build.Version || info.Line == "" {
		return builtIn
	}
	return chosen
}

// coreIDs caches what a core is, by path, size and time: hashing and
// asking it take a moment, and a status is asked for every few seconds.
var coreIDs struct {
	mu sync.Mutex
	m  map[string]cachedID
}

type cachedID struct {
	size int64
	mod  time.Time
	id   CoreID
}

// identify says what the core at path is; nil when it cannot be read.
func identify(path string) *CoreID {
	if path == "" {
		return nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	coreIDs.mu.Lock()
	if c, ok := coreIDs.m[path]; ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		coreIDs.mu.Unlock()
		id := c.id
		return &id
	}
	coreIDs.mu.Unlock()
	sum, err := cores.HashFile(path)
	if err != nil {
		return nil
	}
	id := CoreID{SHA256: sum}
	if info, err := cores.Run(path); err == nil {
		id.Line, id.Mihomo = info.Line, info.Mihomo
	}
	coreIDs.mu.Lock()
	if coreIDs.m == nil {
		coreIDs.m = map[string]cachedID{}
	}
	coreIDs.m[path] = cachedID{size: st.Size(), mod: st.ModTime(), id: id}
	coreIDs.mu.Unlock()
	return &id
}
