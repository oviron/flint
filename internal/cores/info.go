package cores

import (
	"runtime/debug"
	"strings"

	"github.com/oviron/flint/internal/build"
)

// Info is what a core says of itself with -version.
type Info struct {
	// Build is the version of Flint the core was built with; a core speaks
	// the frames of its own build only.
	Build string `json:"build"`
	// Line is the line of mihomo it links: compat, full or mainline.
	Line string `json:"line"`
	// Mihomo is the version of mihomo it links, as its module names it.
	Mihomo string `json:"mihomo"`
}

const mihomoModule = "github.com/metacubex/mihomo"

// Self is the Info of the running program, read from what the linker
// recorded: the line is the replace of mihomo, so the module files are the
// one place it is written.
func Self() Info {
	info := Info{Build: build.Version}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return info
	}
	for _, dep := range bi.Deps {
		if dep.Path != mihomoModule {
			continue
		}
		if dep.Replace != nil {
			info.Line, info.Mihomo = lineOf(dep.Replace.Version), dep.Replace.Version
		} else {
			info.Line, info.Mihomo = Mainline, dep.Version
		}
	}
	return info
}

// lineOf names the line of a fork release: v1.19.35-compat.2 is compat.
func lineOf(version string) string {
	for _, line := range []string{Compat, Full} {
		if strings.Contains(version, "-"+line+".") {
			return line
		}
	}
	return "fork"
}
