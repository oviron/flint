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
	mu   sync.Mutex
	m    map[string]cachedID
	busy map[string]bool
}

type cachedID struct {
	size int64
	mod  time.Time
	id   CoreID
}

// identify says what the core at path is, as far as is known: the first
// time it starts finding out in the background, where hashing and asking the
// core take a moment, and answers nil; a status never waits for it.
func identify(path string) *CoreID {
	if path == "" {
		return nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	coreIDs.mu.Lock()
	defer coreIDs.mu.Unlock()
	if c, ok := coreIDs.m[path]; ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		id := c.id
		return &id
	}
	if coreIDs.busy == nil {
		coreIDs.busy = map[string]bool{}
	}
	if !coreIDs.busy[path] {
		coreIDs.busy[path] = true
		go learn(path, st)
	}
	return nil
}

// LearnCore finds out what the core at path is now, so that the first
// status already says it: the helper calls it at start.
func LearnCore(path string) {
	if st, err := os.Stat(path); err == nil {
		learn(path, st)
	}
}

func learn(path string, st os.FileInfo) {
	id := CoreID{}
	sum, err := cores.HashFile(path)
	if err == nil {
		id.SHA256 = sum
		if info, err := cores.Run(path); err == nil {
			id.Line, id.Mihomo = info.Line, info.Mihomo
		}
	}
	coreIDs.mu.Lock()
	defer coreIDs.mu.Unlock()
	delete(coreIDs.busy, path)
	if err != nil {
		return
	}
	if coreIDs.m == nil {
		coreIDs.m = map[string]cachedID{}
	}
	coreIDs.m[path] = cachedID{size: st.Size(), mod: st.ModTime(), id: id}
}
