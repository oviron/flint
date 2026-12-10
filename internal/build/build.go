// Package build holds what the build stamps into every binary.
package build

// Version is the version of the app, from the git tag: set by the Makefile
// and windows\build.ps1, "dev" in a plain go build.
var Version = "dev"

// Channel is "release" in what the release workflow builds from a tag: such
// a copy looks for the next release and updates itself. "dev" builds a
// side-by-side copy (Flint Dev) with its own data folder, default port, and
// helper slot. Empty in any other build, which has no release to follow.
var Channel = ""

// Released reports whether this copy came from the release workflow.
func Released() bool { return Channel == "release" }

// Dev reports whether this copy was built as the side-by-side dev variant.
func Dev() bool { return Channel == "dev" }

// Official reports whether this copy is one of Flint's own builds, release or
// dev: only those send crash reports and statistics, or keep crash records
// for them. A copy built any other way sends nothing.
func Official() bool { return Released() || Dev() }

// AppName returns the human-facing name of the app ("Flint" or "Flint Dev").
func AppName() string {
	if Dev() {
		return "Flint Dev"
	}
	return "Flint"
}

// AppID returns the reverse-DNS bundle / desktop identifier.
func AppID() string {
	if Dev() {
		return "io.github.oviron.flint.dev"
	}
	return "io.github.oviron.flint"
}

// Slug returns the lowercase file/path slug ("flint" or "flint-dev").
func Slug() string {
	if Dev() {
		return "flint-dev"
	}
	return "flint"
}
