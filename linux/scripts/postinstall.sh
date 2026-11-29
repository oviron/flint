#!/bin/sh
# After an install or an upgrade of the package: a helper that runs restarts
# on the programs just put in /usr/lib/flint, with no new password prompt.
# The icon cache and the desktop database are refreshed by the triggers and
# hooks of dpkg, rpm and pacman.
set -e
if [ -d /run/systemd/system ] && [ -f /etc/systemd/system/flint-helper.service ]; then
	systemctl try-restart flint-helper.service || true
fi
