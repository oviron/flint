# Changelog

## [0.1.0] - 2026-11-28

First release of Flint.

- Native macOS (AppKit) and Windows (WPF on .NET Framework 4.8) apps sharing a single Go engine and `oviron/mihomo` (`compat`) core.
- Three modes: local HTTP/SOCKS port (default), system proxy, and TUN via a privileged helper with optional traffic guard (pf on macOS, WFP on Windows).
- Import from share links (VLESS, Hysteria2, TUIC, Trojan, Shadowsocks, VMess), base64 subscriptions, Xray JSON, Clash configs, Throne entries, and QR codes.
- Built-in and custom routing policies, warm latency tests, exit country/IP lookup, live connections and traffic graph, encrypted/private backup and restore.
- Signed self-updates from GitHub Releases (Ed25519-verified `SHA256SUMS.sig`) and Windows portable mode.
- Optional Captain Flint pirate icon in Settings and GPL-3.0 license notices.
