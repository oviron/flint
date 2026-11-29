#!/bin/sh
# After an install or an upgrade of the package: the helper this package
# installed restarts on the programs just put in /usr/lib/flint, with no new
# password prompt. The icon cache and the desktop database are refreshed by
# the triggers and hooks of dpkg, rpm and pacman.
set -e
unit=/etc/systemd/system/flint-helper.service
if [ -d /run/systemd/system ] && grep -q '^ExecStart=/usr/lib/flint/flint-helper ' "$unit" 2>/dev/null; then
	systemctl try-restart flint-helper.service || true
fi
