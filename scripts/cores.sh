#!/usr/bin/env bash
# The cores a release offers besides the built-in one.
#
# The built-in core is the line go.mod pins (compat). Each other line is the
# same module with other replace lines, kept as an alternate module file in
# internal/cores/lines/<line>.mod (and .sum), which `go build -modfile` uses.
# The app embeds those files to show each line's mihomo version before it is
# downloaded.
#
#   scripts/cores.sh tidy
#       writes the alternate module files again from go.mod; CI fails when
#       they differ from what is committed, so run it after every change of
#       go.mod (a dependency bump included).
#   scripts/cores.sh build GOOS GOARCH OUTDIR VERSION CHANNEL
#       builds every line for one system into
#       OUTDIR/Flint-VERSION-core-LINE-OS-ARCH.gz, with the flags the
#       built-in core is built with.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
lines_dir="$root/internal/cores/lines"

# One line per core: its name, then the go mod edit flags that turn go.mod
# into it. A new fork release is a change of the version here.
lines=(
	"mainline -dropreplace=github.com/metacubex/mihomo -dropreplace=github.com/metacubex/utls"
	"full -replace=github.com/metacubex/mihomo=github.com/oviron/mihomo@v1.19.35-full.1"
)

# The same tags as CORE_TAGS in the Makefile.
core_tags=no_easytier,no_zerotier

tidy() {
	mkdir -p "$lines_dir"
	cd "$root"
	for entry in "${lines[@]}"; do
		read -r name edits <<<"$entry"
		mod="$lines_dir/$name.mod"
		cp go.mod "$mod"
		cp go.sum "$lines_dir/$name.sum"
		# shellcheck disable=SC2086 # the edits are separate flags
		go mod edit -modfile="$mod" $edits
		go mod tidy -modfile="$mod"
	done
}

build() {
	[ $# -eq 5 ] || { echo "usage: $0 build GOOS GOARCH OUTDIR VERSION CHANNEL" >&2; exit 2; }
	local goos=$1 goarch=$2 out=$3 version=$4 channel=$5 os arch ext=
	case $goos in
	darwin) os=macos ;;
	windows) os=windows ext=.exe ;;
	linux) os=linux ;;
	*) echo "no cores for $goos" >&2; exit 2 ;;
	esac
	case $goarch in
	amd64) arch=x64 ;;
	arm64) arch=arm64 ;;
	*) echo "no cores for $goarch" >&2; exit 2 ;;
	esac
	mkdir -p "$out"
	out=$(cd "$out" && pwd)
	cd "$root"
	local ldflags="-s -w -X github.com/oviron/flint/internal/build.Version=$version -X github.com/oviron/flint/internal/build.Channel=$channel"
	# Linux and Windows cores are built without cgo, as the built-in ones are;
	# on macOS the toolchain's default, as make builds it.
	local cgo=0
	[ "$goos" = darwin ] && cgo=$(go env CGO_ENABLED)
	local work
	work=$(mktemp -d)
	trap 'rm -rf "$work"' RETURN
	for entry in "${lines[@]}"; do
		read -r name _ <<<"$entry"
		CGO_ENABLED=$cgo GOOS=$goos GOARCH=$goarch go build -modfile="$lines_dir/$name.mod" -tags "$core_tags" \
			-trimpath -ldflags "$ldflags" -o "$work/flint-core$ext" ./cmd/flint-core
		gzip -9 -n -c "$work/flint-core$ext" >"$out/Flint-$version-core-$name-$os-$arch.gz"
		rm "$work/flint-core$ext"
	done
}

case ${1:-} in
tidy) tidy ;;
build) shift; build "$@" ;;
*) echo "usage: $0 tidy | build GOOS GOARCH OUTDIR VERSION CHANNEL" >&2; exit 2 ;;
esac
