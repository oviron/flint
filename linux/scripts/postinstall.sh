#!/bin/sh
# After an install or an upgrade of the package: the helper this package
# installed restarts on the programs just put in /usr/lib/flint, with no new
# password prompt. Then every Flint running from here is told: one whose
# program was replaced starts again as the new version and puts back what was
# on. The icon cache and the desktop database are refreshed by the triggers
# and hooks of dpkg, rpm and pacman.
set -e
case ${1:-} in
abort-upgrade | abort-remove | abort-deconfigure) exit 0 ;;
esac
unit=/etc/systemd/system/flint-helper.service
if [ -d /run/systemd/system ] && grep -q '^ExecStart=/usr/lib/flint/flint-helper ' "$unit" 2>/dev/null; then
	systemctl try-restart flint-helper.service || true
fi
for exe in /proc/[0-9]*/exe; do
	target=$(readlink "$exe" 2>/dev/null) || continue
	case $target in
	"/usr/lib/flint/flint (deleted)")
		pid=${exe#/proc/}
		kill -USR1 "${pid%/exe}" 2>/dev/null || true
		;;
	esac
done
