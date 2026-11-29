#!/bin/sh
# Before the package goes, and not when it is upgraded, the helper goes with
# it: the service, its firewall table and rules, its state and its log.
# dpkg passes "upgrade" (or another word) unless it removes, rpm passes the
# number of copies left, pacman runs this on removal only.
set -e
case ${1:-} in
upgrade | failed-upgrade | deconfigure | [1-9]) exit 0 ;;
esac
if [ -f /etc/systemd/system/flint-helper.service ]; then
	/usr/lib/flint/flintctl helper uninstall || true
fi
