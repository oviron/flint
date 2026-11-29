#!/bin/sh
# Before the package goes, and not when it is upgraded, every Flint running
# from it quits, turning its connection off, and the helper the package
# installed goes too: the service, its firewall table and rules, its state
# and its log. A helper installed from a build elsewhere runs its own copies
# and stays. Should the helper not come off, the package stays too: its
# flintctl is what takes the guard down, and without it a full guard would
# leave the computer offline.
#
# dpkg passes "upgrade" (or another word) unless it removes, rpm passes the
# number of copies left, pacman runs this on removal only.
set -e
# Skip upgrades: dpkg passes upgrade/failed-upgrade/deconfigure; rpm passes a
# positive integer count of packages remaining (0 on removal); pacman passes
# the package version (contains non-digits) on removal only.
case ${1:-} in
upgrade | failed-upgrade | deconfigure) exit 0 ;;
'' | *[!0-9]* | 0) ;;
*) exit 0 ;;
esac

# The Flints running from this package, of everyone signed in.
running() {
	for exe in /proc/[0-9]*/exe; do
		target=$(readlink "$exe" 2>/dev/null) || continue
		case $target in
		/usr/lib/flint/flint | "/usr/lib/flint/flint (deleted)")
			pid=${exe#/proc/}
			echo "${pid%/exe}"
			;;
		esac
	done
}
# A Flint turns its connection off before it goes, which may take up to a
# minute; one started meanwhile is told as well. One still there after that
# runs on from memory and puts back what it set when it does go.
i=0
while [ $i -lt 65 ]; do
	pids=$(running)
	[ -n "$pids" ] || break
	# shellcheck disable=SC2086 # one word per process
	kill -TERM $pids 2>/dev/null || true
	sleep 1
	i=$((i + 1))
done

unit=/etc/systemd/system/flint-helper.service
if grep -q '^ExecStart=/usr/lib/flint/flint-helper ' "$unit" 2>/dev/null; then
	if ! /usr/lib/flint/flintctl helper uninstall; then
		echo "flint-desktop: the helper did not come off; run sudo flintctl helper uninstall, then remove the package again" >&2
		exit 1
	fi
fi
