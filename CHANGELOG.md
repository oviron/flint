# Changelog

## [Unreleased]

Flint for Linux.

- Linux app: `flint` runs the engine with an icon in the tray (StatusNotifierItem) and starts a GTK 4 and libadwaita window, `flint-window`, with the servers, routing, connections, log and settings pages. It needs GTK 4.14 and libadwaita 1.5: Ubuntu 24.04+, Debian 13+, current Fedora, Arch.
- The three modes on Linux: the local port, the system proxy of GNOME and KDE Plasma, and TUN through a systemd helper, installed through polkit the first time TUN is picked, with an optional nftables guard for the computer's own traffic.
- Packages named `flint-desktop`: deb and rpm for x64 and arm64, and a package for Arch Linux on x86_64. Upgrading the package restarts the helper it installed with no new password prompt, and a running Flint starts again as the new version and tries to turn back on what was on; removing the package quits a running Flint and removes that helper. A new release is offered in the app and installed with the package manager.
- All systems: a change of what the connection runs with (the chosen server and policy, mode, port, LAN sharing, DNS, protection) made while connected is kept only once the core has taken it, so a refused port no longer comes back with the next change of anything. An error in an entry of a policy's list names the list in the language of the app. On Windows and Linux, a window that sends a message over 16 MB is disconnected instead of growing the app's memory.
- All systems: the same goes for an edit of the routing policy in use, from the window or `flintctl policy import`, which now also applies it at once; a policy not in use is saved at once. While connected, a change that cannot be saved is not applied. Changes from the app and from `flintctl` take turns, so what is kept is what the connection took last.

## [0.1.0] - 2026-11-28

First release of Flint.

- Native macOS (AppKit) and Windows (WPF on .NET Framework 4.8) apps sharing a single Go engine and `oviron/mihomo` (`compat`) core.
- Three modes: local HTTP/SOCKS port (default), system proxy, and TUN via a privileged helper with optional traffic guard (pf on macOS, WFP on Windows).
- Import from share links (VLESS, Hysteria2, TUIC, Trojan, Shadowsocks, VMess), base64 subscriptions, Xray JSON, Clash configs, Throne entries, and QR codes.
- Built-in and custom routing policies, warm latency tests, exit country/IP lookup, live connections and traffic graph, encrypted/private backup and restore.
- Signed self-updates from GitHub Releases (Ed25519-verified `SHA256SUMS.sig`) and Windows portable mode.
- Optional Captain Flint pirate icon in Settings and GPL-3.0 license notices.
