#!/bin/sh
# Before the package goes, and not when it is upgraded, the helper it
# installed goes with it: the service, its firewall table and rules, its state
# and its log. A helper installed from a build elsewhere runs its own copies
# and stays. Should the helper not come off, the package stays too: its
# flintctl is what takes the guard down, and without it a full guard would
# leave the computer offline.
#
# dpkg passes "upgrade" (or another word) unless it removes, rpm passes the
# number of copies left, pacman runs this on removal only.
set -e
case ${1:-} in
upgrade | failed-upgrade | deconfigure | [1-9]) exit 0 ;;
esac
unit=/etc/systemd/system/flint-helper.service
if grep -q '^ExecStart=/usr/lib/flint/flint-helper ' "$unit" 2>/dev/null; then
	if ! /usr/lib/flint/flintctl helper uninstall; then
		echo "flint-desktop: the helper did not come off; run sudo flintctl helper uninstall, then remove the package again" >&2
		exit 1
	fi
fi
