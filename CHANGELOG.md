# Changelog

## [Unreleased]

Flint for Linux.

- Linux app: `flint` runs the engine with an icon in the tray (StatusNotifierItem) and starts a GTK 4 and libadwaita window, `flint-window`, with the servers, routing and settings pages. It needs GTK 4.14 and libadwaita 1.5: Ubuntu 24.04+, Debian 13+, current Fedora, Arch.
- The three modes on Linux: the local port, the system proxy of GNOME and KDE Plasma, and TUN through a systemd helper, installed through polkit the first time TUN is picked, with an optional nftables guard for the computer's own traffic.
- Packages named `flint-desktop`: deb and rpm for x64 and arm64, and a package for Arch Linux on x86_64. Upgrading the package restarts the helper it installed with no new password prompt; removing the package removes that helper. A new release is offered in the app and installed with the package manager.
- All systems: an error in an entry of a policy's list names the list in the language of the app. On Windows and Linux, a window that sends a message over 16 MB is disconnected instead of growing the app's memory.
- All systems: while Flint is connected, a change of the settings or of the routing policy in use is kept only once the connection takes it. One it refuses, such as a local port another program holds, is reported and no longer stays in the settings to be applied unasked by the next change or connection. A change that cannot be saved is not applied either. Changes from the app and from `flintctl` go one at a time, and turning Flint off waits for a change under way. `flintctl policy import` of the policy in use applies it at once.

## [0.1.0] - 2026-11-28

First release of Flint.

- Native macOS (AppKit) and Windows (WPF on .NET Framework 4.8) apps sharing a single Go engine and `oviron/mihomo` (`compat`) core.
- Three modes: local HTTP/SOCKS port (default), system proxy, and TUN via a privileged helper with optional traffic guard (pf on macOS, WFP on Windows).
- Import from share links (VLESS, Hysteria2, TUIC, Trojan, Shadowsocks, VMess), base64 subscriptions, Xray JSON, Clash configs, Throne entries, and QR codes.
- Built-in and custom routing policies, warm latency tests, exit country/IP lookup, live connections and traffic graph, encrypted/private backup and restore.
- Signed self-updates from GitHub Releases (Ed25519-verified `SHA256SUMS.sig`) and Windows portable mode.
- Optional Captain Flint pirate icon in Settings and GPL-3.0 license notices.
