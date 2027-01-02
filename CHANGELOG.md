# Changelog

## [Unreleased]

Sharing the tunnel.

- All systems: a new *Share the tunnel* setting under *Settings → Network* (next to *DNS in TUN mode*) and `flintctl share on | off`. In TUN mode, devices connected to the computer's own sharing go through the tunnel under the same routing policy: Internet Sharing on macOS (Wi-Fi or cable), Mobile Hotspot or Internet Connection Sharing on Windows, a Wi-Fi hotspot or a NetworkManager `shared` connection on Linux. Flint does not create the hotspot; it finds the system's sharing within a few seconds, whether turned on before or after connecting, and leaves bridges of containers and virtual machines alone. In the other modes the setting is kept but does nothing.
- All systems: shared devices go out only through the tunnel: never directly or through the uplink's router and DNS, with their IPv6 dropped; DNS queries that go into the tunnel are answered by the tunnel's DNS. With *Let nothing go past Flint* on they stay offline while the core is down. While sharing, the tunnel's MTU is 1380, and on macOS and Linux TCP MSS from shared devices is clamped to 1340, so large packets pass over Wi-Fi and mobile links. The system settings Flint changes for this are put back when sharing stops, also after a crash; on macOS IPv4 forwarding is turned off again only if Flint turned it on and Internet Sharing is no longer active.
- All systems: Settings shows which interface is shared, that Flint waits for the system's sharing, or why it could not share; the header shows "shared" while sharing is on in TUN and a shared interface has been found. `flintctl status` says the same, also with `-json`, an AI agent sets it through `flint_settings`, and `flintctl config -tun -share` prints the config with the sharing MTU.
- All systems: the helper is installed again after this update.

## [0.9.1] - 2026-12-31

- All systems: a REALITY server that asks for a recent Xray (`minClientVer`) answered Flint with its cover site, and the connection failed with a certificate error. Both cores now name Xray 26.12.31 to it, for servers added in any way: a link, a subscription, JSON of Xray, a backup. On Concord update the core once, in **Settings › System › Core**.
- All systems: servers of a Clash subscription with `reality-opts.client-version` are imported; they were refused. The version given there is the one the server is told, and it stays in the state file and in backups. A share link has no place for it: a server is refused as a link when its version is older than 26.3.27 or newer than the one the core names.
- All systems: the built-in core is now `v1.19.36-flint.5`.
- All systems: the helper is installed again after this update.

## [0.9.0] - 2026-12-31

For scripts and AI agents.

- All systems: `flintctl mcp` lets an AI agent, such as Claude Code or Codex, run Flint: turn it on and off, switch servers, policies and modes, add servers and subscriptions, and check what works. The agent starts it when it needs it; nothing runs or listens in between. The [README](README.md#command-line--ai-agents) says how to add it.
- All systems: `flintctl phone` and the same server control Flint for Android 1.2.0 over `adb`, with the phone's screen off and the app closed.
- All systems: `flintctl on`, `off` and `status` now cover every mode, not the tunnel alone. When the local port or the system proxy needs the app, `on` starts it without its window.
- All systems: while Flint is open, `flintctl` works through it: the window shows a change at once, and several commands take turns. On macOS the app now listens for them on a socket only you can reach.
- All systems: `-json` makes a command answer with one line of JSON. New commands: `flintctl remove`, `policy show` and `autoconnect`. `flintctl sub add NAME -` reads the address from stdin, so that it stays out of the shell history.

## [0.8.1] - 2026-12-31

- All systems: Flint moved on GitHub to its own organization, [flint-proxy](https://github.com/flint-proxy), and looks for updates and cores there. Earlier versions still find them at the old address.
- All systems: the built-in core is now `v1.19.36-flint.4`, tested against Xray-core 26.12.31. XHTTP servers with the fingerprint of Firefox or Safari get the headers of that browser; they were Chrome's and did not match the TLS handshake.

## [0.8.0] - 2026-12-31

A second core.

- All systems: **Settings › System › Core** offers Concord, a core written in Rust, beside mihomo, which stays the default. Flint downloads it when you choose it and runs it from the next connection, in every mode; in TUN the helper is installed again with it. `flintctl core use concord` and `flintctl core use mihomo` do the same. Servers, policies and settings stay as they are.
- All systems: on Concord, a server the core cannot run exactly as imported is refused with the reason. Browser fingerprints outside REALITY are the exception: those of Firefox and Safari are sent as Chrome's, and the log says so.
- All systems: the built-in core is now `v1.19.36-flint.3`.
- All systems: `flintctl core` says when installing the helper would end a tunnel that is on.
- All systems: the helper is installed again after this update.
- All systems: a downloaded core whose file was damaged, by a full disk or lost power, no longer keeps Flint from connecting: the built-in core runs until the download is repeated.
- All systems: lines of the core's log pasted into **Report a Problem…** are cleaned as the Android app does it. Names of servers and groups, one-word host names and hosts with a port that read like code were left in the text; the attached log was already clean.

## [0.7.0] - 2026-12-30

One core.

- All systems: Flint now has one core, mihomo with current browser fingerprints and our fixes for Xray servers. `mainline` and `full` are no longer offered; a copy that ran one of them goes on with the built-in core. **Settings › System › Core** shows the version and its updates, and `flintctl core` has `list`, `update` and `remove`.
- All systems: the core is now `v1.19.36-flint.1`: the version of upstream mihomo, then the number of our build.
- All systems: the helper is installed again after this update.

## [0.6.2] - 2026-12-27

Remnawave subscriptions.

- All systems: servers whose TLS settings carry `show`, a flag Xray has only for REALITY, or keys left empty now import instead of being refused.
- All systems: subscriptions of panels that limit devices (Remnawave with HWID) no longer import the panel's placeholder server, such as "App not supported", in place of the real ones. When the limit is reached, or a client name of your own keeps the device ID from being sent, Flint says so and keeps the servers it had.
- All systems: a subscription now shows the day its traffic resets and has a **From the Provider** button with the provider's announcement and links to its support and its page, when the panel sends them (as Remnawave does). Links open only when you click them, and only `https` ones are kept. `flintctl sub list` prints the same, without the page, which may carry the token of the account, or a support link on the same host.

## [0.6.1] - 2026-12-27

Import of XHTTP servers with a separate download.

- All systems: servers and subscriptions with a separate XHTTP download server (`downloadSettings`) now import, from Xray and Throne profiles, `vless://` links and Clash configs, instead of being refused. Settings of `extra` that only a server reads, such as `scStreamUpServerSecs`, no longer stop an import.
- All systems: the helper is installed again after this update.

## [0.6.0] - 2026-12-27

Cores that update on their own.

- All systems: Flint now downloads newer builds of mihomo by itself, without a new version of the app. **Settings › System › Core** shows when one is out and has an **Update** button; `flintctl core update` does the same. This covers the built-in `compat` core too: the update runs in its place, and **Use Built-In** goes back. It takes effect at the next connection; for TUN, Flint asks once to install the helper again.
- All systems: cores come from releases of their own (`core-1.1` and so on), signed with the same two keys as Flint. Flint takes only a core that fits its version and is not older than the one it was built with, and the helper installer checks that again as administrator.
- All systems: after an update of Flint, a downloaded core that still fits is kept instead of being downloaded again.
- All systems: `flintctl core remove LINE` deletes a downloaded core.
- All systems: the helper is installed again after this update.

## [0.5.2] - 2026-12-27

mihomo v1.19.36 and interoperability with Xray-core 26.12.22.

- All systems: the built-in core is now mihomo v1.19.36 (`oviron/mihomo` `v1.19.36-compat.2`); the cores to download are upstream v1.19.36 (`mainline`) and `v1.19.36-full.2` (`full`).
- All systems: VLESS encryption with 0-RTT no longer fails its first connection after the computer sleeps: the ticket now expires by the wall clock, as in Xray-core.
- All systems: XTLS Vision no longer switches to direct copy in the middle of an inner TLS record, and its padding no longer carries old buffer data.
- All systems: connections with a browser fingerprint look more like the browser: full-size TLS records from the start, no ALPS extension without `h2`, and current Chrome, Edge and Firefox versions in the XHTTP headers.
- All systems: in TUN, Hysteria2 and TUIC reconnect at once when the network changes, instead of waiting for a 30-second idle timeout.
- All systems: closed gRPC connections cancel their streams, and the SOCKS5 port with a password relays UDP only for clients that signed in.
- All systems: the helper is installed again after this update.

## [0.5.1] - 2026-12-18

YAML integer serialization fix and dedicated Windows TUN adapter.

- All systems: normalize whole-number `float64` values (from `state.json` and helper JSON RPC) to `int64` in `compile.Proxy` and before `adapter.ParseProxy` in `core`, preventing `yaml.v3` from emitting scientific notation (`1e+06`) on large values such as `xhttp-opts.sc-max-each-post-bytes`; also store canonical decimal strings for XHTTP range keys on import.
- Windows: name Flint's TUN adapter `Flint` (`tun.device: Flint`) instead of the default `Meta`, and require both `net.FlagUp` and exact device-name matching on Windows (`Flint`) and Linux (`flint`) in `tunName()` so third-party TUN adapters in `198.18.0.0/16` are never misidentified as Flint's tunnel.

## [0.5.0] - 2026-12-18

Collapsible server groups, manual server folders, and Clash YAML import parity.

- All systems: collapsible group headers on the **All Servers** tab with native disclosure chevrons, click and keyboard (`Enter`/`Space`) toggling, hidden server counts when collapsed, persisted UI preferences, temporary reveal during active search, and always-expanded single-group tabs across macOS, Windows, and Linux.
- All systems: manual server folders via **Move to Group…** (single and multi-selection) in the server context menu and `flintctl group [-to NAME] SERVER...`, preserving server IDs and the active selection, disambiguating name collisions, and refusing subscription-owned servers or subscription group names.
- All systems: expanded Clash YAML import parity tests covering `proxies:`-only YAML, full Clash configs, empty `proxies: []`, and invalid YAML on import and subscription refresh.

## [0.4.0] - 2026-12-18

Happ-gated subscriptions and full Xray JSON configs.

- All systems: subscriptions without a custom client name now fetch concurrently with `User-Agent: Flint/0.1` and `User-Agent: Happ/3.6.0` plus a random per-install `x-hwid` UUID (stored locally in `state.json` and disclosed in [PRIVACY.md](PRIVACY.md)), picking the response with more valid servers and keeping the honest response on a tie.
- All systems: subscription import and editing now resolve `happ://add/<url>` wrapper links and `http(s)://<host>/happ?token|id=...` web launcher URLs (`/api/sub?...`) across macOS, Windows, Linux, and `flintctl`. Encrypted `happ://crypt*` links are explicitly refused.
- All systems: `ParseAll` now imports full Xray JSON config objects and arrays (`{"remarks": "...", "outbounds": [...]}`), including base64-wrapped JSON subscriptions, skipping non-proxy outbounds (`freedom`, `blackhole`, `dns`, `loopback`), deduplicating identical endpoints, and still refusing any unknown field on proxy outbounds.

## [0.3.2] - 2026-12-17

Log scrollbar fix.

- Windows: the Log page now shows a vertical scrollbar when the log overflows, instead of scrolling only with the mouse wheel.
- Linux: the Log page now keeps its vertical scrollbar visible instead of auto-hiding it as an overlay.

## [0.3.1] - 2026-12-13

Fixes of the windows on Linux and Windows.

- Linux: on a Wayland desktop without the settings portal, as sway or a bare compositor, Settings and the sidebar are no longer squeezed to their narrowest width: GTK reported no resolution there, and libadwaita sized its columns from it.
- Linux: the buttons under **Reports and statistics** no longer spill over the Backup group when the window is wide; they share one line, or wrap and make the row taller.
- Windows: the mode buttons and the tips of the status card follow a change of language while the window is open.

## [0.3.0] - 2026-12-13

A choice of core, and mihomo v1.19.35.

- All systems: the built-in core is now mihomo v1.19.35 (`oviron/mihomo` `v1.19.35-compat.2`). Among the upstream changes: PROCESS-NAME and PROCESS-PATH rules no longer miss when a process exits during the lookup, domains are lowercased before rule matching, expired XHTTP connections are no longer reused, ShadowTLS v2 works with X25519MLKEM768, and several IPv6 fixes in TUN.
- All systems: **Settings › System › Core** chooses which mihomo runs: `compat` (built in, recommended), `mainline` (upstream mihomo v1.19.35) or `full` (`compat` plus the fork's Xray client features). `flintctl core [list] | use LINE` does the same. The other cores are downloaded from the release of the same Flint version, only once both release signatures (Ed25519 and ML-DSA-65) and the file's hash check, and again after each update. The choice takes effect at the next connection; for TUN, Flint asks once to install the helper again, which checks the download itself before running it and falls back to the built-in core whenever its copy is not of its version. See [Cores](README.md#cores).
- All systems: `mainline` has no Chrome 155 fingerprint, which Flint writes for servers that ask for `chrome`; that core runs them as `chrome` and says so in its log. `full` runs imported servers as `compat` does: Flint's import does not write the settings of its extra features yet.
- All systems: the helper is installed again after this update, because its protocol changed.

## [0.2.5] - 2026-12-10

Optional crash reports and usage statistics, off until you agree.

- All systems: the first time the window opens, Flint asks whether it may send crash reports and short usage statistics, and sends nothing until you answer. **Settings › System** has a switch for each, **Report a Problem…** and **Delete Unsent**; `flintctl telemetry status | on | off` does the same from the command line. What is sent, where it goes and how long it is kept: [PRIVACY.md](PRIVACY.md).
- All systems: a failure of the app, the core, the helper or the window (and on macOS a crash the system recorded) is sent if you agreed to crash reports; otherwise it is kept on the computer and the window offers to send it once. Texts and logs are cleaned of servers, keys, addresses and home paths before they leave. A build without a release or dev channel sends nothing.

## [0.2.4] - 2026-12-09

XHTTP share links with padding and connection reuse parameters.

- All systems: a VLESS XHTTP link that carries `x_padding_bytes`, `no_grpc_header`, `sc_max_each_post_bytes`, `sc_min_posts_interval_ms` or the connection reuse parameters (`max_concurrency`, `max_connections`, `max_reuse_times`, `max_request_times`, `max_reusable_secs`, `keep_alive_period`) now imports instead of being refused as having unsupported parameters. They are read as the same settings in `extra`; a link where the two disagree is refused and says which one.
- All systems: in an XHTTP link or Throne profile, a zero `xPaddingBytes`, `scMaxEachPostBytes` or `scMinPostsIntervalMs`, and an `xmux` of nothing but zeros, now mean Xray's defaults, as in Xray: before, the core refused such a server or sent no padding. `noGRPCHeader` has to be `true` or `false`, and padding, post size, interval and `xmux` values a number or a range such as `100-1000`: a server where they are not is refused at import instead of failing on connect.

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
