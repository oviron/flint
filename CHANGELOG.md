# Changelog

## [0.3.0] - 2026-12-07

Sharing the tunnel.

- All systems: a new *Share the tunnel* setting under *Settings → Network* (next to *DNS in TUN mode*) and `flintctl share on | off`. In TUN mode, devices connected to the computer's own sharing go through the tunnel under the same routing policy: Internet Sharing on macOS (Wi-Fi or cable), Mobile Hotspot or Internet Connection Sharing on Windows, a Wi-Fi hotspot or a NetworkManager `shared` connection on Linux. Flint does not create the hotspot; it finds the system's sharing within a few seconds, whether turned on before or after connecting, and leaves bridges of containers and virtual machines alone. In the other modes the setting is kept but does nothing.
- Shared devices go out only through the tunnel: never directly or through the uplink's router and DNS, with their IPv6 dropped; DNS queries that go into the tunnel are answered by the tunnel's DNS. With *Let nothing go past Flint* on they stay offline while the core is down. While sharing, the tunnel's MTU is 1380, and on macOS and Linux TCP MSS from shared devices is clamped to 1340, so large packets pass over Wi-Fi and mobile links. The system settings Flint changes for this are put back when sharing stops, also after a crash; on macOS IPv4 forwarding is turned off again only if Flint turned it on and Internet Sharing is no longer active.
- Settings shows which interface is shared, that Flint waits for the system's sharing, or why it could not share; the header shows "shared" while sharing is on in TUN and a shared interface has been found. `flintctl status` says the same, and `flintctl config -tun -share` prints the config with the sharing MTU.
- The helper's protocol is version 14: after the update Flint asks to install the helper again, and the Linux package restarts it.

## [0.2.3] - 2026-12-07

Hybrid post-quantum release signatures and settings concurrency fixes.

- Added hybrid **Ed25519 + ML-DSA-65** (`crypto/mldsa`) release signing (`SHA256SUMS.sig` + `SHA256SUMS.mldsa65.sig`) and dual verification in the updater (`#29`), preserving `SHA256SUMS.sig` for existing installed releases.
- Prevented `flintctl` from silently saving settings that would not apply while the desktop app holds an active local proxy/system-proxy core (`#15`).
- Prevented a concurrent settings change from restarting a connection that was just turned off (`OnlyIfRunning` on `change()`, `#16`).

## [0.2.2] - 2026-12-07

Post-quantum TLS defaults and weak-cipher import warnings.

- Enabled Go hybrid post-quantum TLS (`tlsmlkem`, `tlssecpmlkem`) and disabled legacy TLS SHA-1 / sub-1024-bit RSA defaults in `go.mod` (`#25`).
- Added non-blocking warnings during server and subscription import when a Shadowsocks or VMess profile uses `aes-128-*`, `auto`, or legacy stream ciphers (`#26`), recommending `aes-256-gcm`, `2022-blake3-aes-256-gcm`, `chacha20-poly1305`, or VLESS + TLS/REALITY.
- Added `CONTRIBUTING.md` (with DCO sign-off) and `CODE_OF_CONDUCT.md`.

## [0.2.1] - 2026-12-02

Tabbed Settings across macOS, Windows, and Linux.

- Settings now split into three tabs — **General**, **Network**, and **System** — across all three desktop apps, keeping the selected tab across language/theme changes on Windows and Linux.
- macOS Settings window is now resizable (`minSize` 480×340), scrolls cleanly per tab on smaller screens, remembers its window frame, fixes multiline label wrapping so long descriptions never clip next to wide fields, and adds the **Backup** controls alongside the File menu items.
- Edited text fields (local port, login, DNS) commit automatically when switching tabs or closing Settings on macOS, Windows, and Linux.

## [0.2.0] - 2026-11-29

Flint for Linux.

- Linux app: `flint` runs the engine with an icon in the tray (StatusNotifierItem) and starts a GTK 4 and libadwaita window, `flint-window`, with the servers, routing, connections, log and settings pages. It needs GTK 4.14 and libadwaita 1.5: Ubuntu 24.04+, Debian 13+, current Fedora, Arch.
- The three modes on Linux: the local port, the system proxy of GNOME and KDE Plasma, and TUN through a systemd helper, installed through polkit the first time TUN is picked, with an optional nftables guard for the computer's own traffic.
- Packages named `flint-desktop`: deb and rpm for x64 and arm64, and a package for Arch Linux on x86_64. Upgrading the package restarts the helper it installed with no new password prompt, and a running Flint starts again as the new version and tries to turn back on what was on; removing the package quits a running Flint and removes that helper. A new release is offered in the app and installed with the package manager.
- All systems: a change of what the connection runs with (the chosen server and policy, mode, port, LAN sharing, DNS, protection, or an edit of the routing policy in use from the window or `flintctl policy import`) made while connected is kept only once the core has taken it, and a change that cannot be saved is not applied; changes from the app and `flintctl` take turns so what is kept is what ran last. Update checks offer a release only if it carries a build for this system, policy list errors name the list in the app's language, and on Windows and Linux a window message over 16 MB disconnects instead of growing memory.

## [0.1.0] - 2026-11-28

First release of Flint.

- Native macOS (AppKit) and Windows (WPF on .NET Framework 4.8) apps sharing a single Go engine and `oviron/mihomo` (`compat`) core.
- Three modes: local HTTP/SOCKS port (default), system proxy, and TUN via a privileged helper with optional traffic guard (pf on macOS, WFP on Windows).
- Import from share links (VLESS, Hysteria2, TUIC, Trojan, Shadowsocks, VMess), base64 subscriptions, Xray JSON, Clash configs, Throne entries, and QR codes.
- Built-in and custom routing policies, warm latency tests, exit country/IP lookup, live connections and traffic graph, private JSON backup and restore.
- Signed self-updates from GitHub Releases (Ed25519-verified `SHA256SUMS.sig`) and Windows portable mode.
- Optional Captain Flint pirate icon in Settings and GPL-3.0 license notices.
