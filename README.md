<div align="center">

<a href="https://github.com/flint-proxy"><img src="https://raw.githubusercontent.com/flint-proxy/.github/main/brand/banner-flint.jpg" alt="Flint: native proxy client for macOS, Windows and Linux" width="100%"></a>

**Native desktop proxy client for macOS, Windows and Linux, built on the mihomo core.**

**English** · [Русский](README.ru.md)

<p>
  <a href="https://github.com/flint-proxy/flint/releases/latest"><img src="https://img.shields.io/github/v/release/flint-proxy/flint?style=flat-square&color=FF6B00&logo=github" alt="Latest Release"></a>
  <a href="https://github.com/flint-proxy/flint/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/flint-proxy/flint/ci.yml?branch=main&style=flat-square&logo=githubactions&logoColor=white&label=CI" alt="CI Status"></a>
  <a href="https://github.com/flint-proxy/flint/releases/latest"><img src="https://img.shields.io/badge/platforms-macOS%2015%2B%20%7C%20Windows%2010%2B%20%7C%20Linux-162B3D?style=flat-square" alt="Platforms"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/flint-proxy/flint?style=flat-square&color=2B6CB0" alt="GPL-3.0 License"></a>
</p>

<p>
  <a href="#features">Features</a> ·
  <a href="#screenshots">Screenshots</a> ·
  <a href="#install">Install</a> ·
  <a href="#updates--verification">Verification</a> ·
  <a href="#how-it-runs">Architecture</a> ·
  <a href="#building-from-source">Build</a> ·
  <a href="https://github.com/flint-proxy/flint-android">Android App</a>
</p>

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/macos-servers-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/macos-servers-light.png">
  <img src="docs/screenshots/macos-servers-dark.png" alt="Flint — Servers view on macOS" width="840">
</picture>

</div>

---

Flint pairs a single shared Go engine with a genuine native window on each OS: **AppKit** on macOS, **WPF** (.NET Framework 4.8) on Windows, and **GTK 4 with libadwaita** on Linux. No Electron, no embedded browser, no bundled runtime. Closing the window releases its memory while Flint stays in the menu bar, notification area or tray.

Under the hood, Flint runs [flint-proxy/mihomo](https://github.com/flint-proxy/mihomo), mihomo v1.19.36 with current browser fingerprints and fixes for Xray-core servers, the same core as the companion Android app, [flint-proxy/flint-android](https://github.com/flint-proxy/flint-android). A second core, [Concord](https://github.com/flint-proxy/concord), can be chosen instead; see [Core](#core).

## Features

- **Strict, lossless import:** accepts share links (`VLESS`, `Hysteria2`, `TUIC`, `Trojan`, `Shadowsocks`, `VMess`), base64 subscriptions, flat and full Xray JSON configs, Clash YAML, Throne entries, and QR codes. If an entry contains a field Flint does not understand, it refuses that entry and names the field instead of silently connecting with a dropped setting. Legacy or 128-bit ciphers (`aes-128-*`, VMess `auto`, legacy Shadowsocks stream ciphers) import normally with a non-blocking warning recommending `aes-256-gcm`, `2022-blake3-aes-256-gcm`, `chacha20-poly1305`, or `VLESS + TLS/REALITY`.
- **Three connection modes:**
  - **Port Only** *(default)* — local HTTP/SOCKS5 mixed port (`127.0.0.1:7890`), leaving OS settings untouched.
  - **System Proxy** — local port plus OS proxy settings pointed at it, restored automatically on disconnect. On Linux this works in GNOME and KDE Plasma.
  - **TUN** — whole-host tunnel with an optional kill-switch guard (`pf` on macOS, WFP on Windows, nftables on Linux) that blocks leaks including IPv6, even if the core crashes. The tunnel can also carry devices on the computer's hotspot — see [Share the Tunnel](#share-the-tunnel).
- **Routing policies & visual editor:** switch between built-in policies (*Russia direct*, *Local addresses direct*, *Everything through the server*) or write your own using domain lists, GeoSite/GeoIP rule sets, and raw mihomo rules.
- **Real latency & exit inspection:** measures warm-connection response times, detects each server's actual exit country and IP, tracks live upload/download throughput, and lets you inspect or close individual connections.
- **Subscriptions & server groups:** scheduled subscription updates with traffic quota, reset date, announcement and support link of the provider (`Subscription-Userinfo`, `Subscription-Refill-Date`, `Announce`, `Support-Url`), support for Happ-gated subscriptions and `happ://add/` wrapper links (excluding encrypted `happ://crypt*`), collapsible group headers on All Servers, manual server folders (*Move to Group…* and `flintctl group`), plus full JSON backups. A backup holds your server keys and is not encrypted: Flint saves it readable only by your user, so keep it where file permissions are enforced (not, for example, on a FAT or exFAT USB stick or a drive that ignores ownership).
- **Two cores that update on their own:** mihomo is built in, and Concord is downloaded when you choose it. Core releases, apart from the app's, bring newer builds of both for every system. Flint takes only the ones that fit its version and whose Ed25519 and ML-DSA-65 signatures check; see [Core](#core).
- **Optional reports:** crash reports and usage statistics are off until you agree, and are cleaned of your servers, keys and addresses; see [PRIVACY.md](PRIVACY.md).
- **Scripts & AI agents:** everything is in the command line too, with JSON answers, and an MCP server lets an AI agent run Flint here and on your Android phone; see [Command Line & AI Agents](#command-line--ai-agents).
- **Built for daily desktop use:** quick controls in the menu bar or tray, global connect shortcut (macOS and Windows), launch at login, optional LAN sharing with Basic/SOCKS5 authentication, English & Russian UI, and an optional **Captain Flint** pirate icon in Settings.

## Screenshots

<div align="center">
<table>
  <tr>
    <td align="center" width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/macos-routing-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/macos-routing-light.png">
        <img src="docs/screenshots/macos-routing-dark.png" alt="Routing policies" width="420">
      </picture>
      <br><sub><b>Routing policies</b> — built-in & custom split tunneling</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/macos-connections-dark.png" alt="Live connections" width="420">
      <br><sub><b>Live connections</b> — inspect rules, traffic & close sessions</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/linux-servers-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/linux-servers-light.png">
        <img src="docs/screenshots/linux-servers-dark.png" alt="Servers on Linux" width="420">
      </picture>
      <br><sub><b>Linux</b> — the same servers in a GTK 4 window</sub>
    </td>
    <td align="center" width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/linux-settings-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/linux-settings-light.png">
        <img src="docs/screenshots/linux-settings-dark.png" alt="Settings on Linux" width="420">
      </picture>
      <br><sub><b>Settings on Linux</b> — the core, updates & privacy</sub>
    </td>
  </tr>
</table>
</div>

## Install

Download the latest build from [GitHub Releases](https://github.com/flint-proxy/flint/releases/latest).

| Platform | Artifact | Requirements & Notes |
| :--- | :--- | :--- |
| **macOS** *(Apple Silicon)* | `Flint-<version>-macos-arm64.dmg` / `.zip` | macOS 15+. Drag `Flint.app` to Applications. |
| **Windows** *(Installer)* | `Flint-<version>-windows-<x64\|arm64>-setup.exe` | Windows 10 2004+. Per-user install, no admin rights required. |
| **Windows** *(Portable)* | `Flint-<version>-windows-<x64\|arm64>-portable.zip` | Unpack anywhere; keeps state in `data\` next to `Flint.exe`. |
| **Linux** *(Debian, Ubuntu)* | `Flint-<version>-linux-<x64\|arm64>.deb` | Ubuntu 24.04+, Debian 13+. |
| **Linux** *(Fedora)* | `Flint-<version>-linux-<x64\|arm64>.rpm` | Current Fedora releases. |
| **Linux** *(Arch)* | `Flint-<version>-linux-x64.pkg.tar.zst` | x86_64 only. |

Ubuntu 22.04 and Debian 12 are not supported: the Linux window needs GTK 4.14 and libadwaita 1.5 or newer.

<details>
<summary><b>Installing on Linux</b></summary>

The package is called `flint-desktop`. Check the file you downloaded (see the next section), then install it with your package manager, which also pulls in what Flint needs (GTK 4, libadwaita, nftables, polkit). Put in the name of your file:

```sh
sudo apt install ./Flint-X.Y.Z-linux-x64.deb          # Debian, Ubuntu
sudo dnf install ./Flint-X.Y.Z-linux-x64.rpm          # Fedora
sudo pacman -U ./Flint-X.Y.Z-linux-x64.pkg.tar.zst    # Arch
```

Start Flint from the applications menu or with `flint`; `flintctl` is installed too. To remove it, first quit Flint if it is in System Proxy mode and check that your proxy settings are back (a removal cannot show you if putting them back failed), then:

```sh
sudo apt remove flint-desktop     # Debian, Ubuntu
sudo dnf remove flint-desktop     # Fedora
sudo pacman -R flint-desktop      # Arch
```

Removing the package quits a running Flint, which turns its connection off and puts the system proxy back, and removes the TUN helper the package installed. A helper installed from a build of your own stays; remove it with `sudo flintctl helper uninstall` from that build.

Your servers and settings stay in `~/.config/flint`, and if you turned on **Launch at Login**, so does `~/.config/autostart/io.github.oviron.flint.desktop` (with `XDG_CONFIG_HOME` set, both are under it instead of `~/.config`). To remove them too:

```sh
rm -rf ~/.config/flint ~/.config/autostart/io.github.oviron.flint.desktop
```

- **Tray icon:** Flint shows its icon through StatusNotifierItem, which KDE Plasma, Xfce and Cinnamon display, and GNOME only with the AppIndicator extension. Without the icon Flint still runs: opening Flint from the applications menu brings up its window, and the window's main menu has **Disconnect** and **Quit Flint**. On Wayland, the applications menu and the tray icon or its menu bring a window that is already open to the front; running `flint` in a terminal cannot, and the desktop shows a notice instead.
- **TUN:** the first time you pick TUN, Flint asks for an administrator password to install its helper: a systemd service that runs the tunnel.
- **System Proxy:** works in GNOME and KDE Plasma, and in desktops that use GNOME's proxy settings (Cinnamon, Budgie). Elsewhere, use Port Only and point programs at `127.0.0.1:7890`.
- **Leak protection:** the TUN guard covers the computer's own traffic, not what the computer forwards for containers and virtual machines. As on the other systems, the local network stays reachable outside the tunnel.
- **Upgrades:** after the package manager installs a new version, a running Flint restarts as that version by itself and tries to turn the connection back on if it was on; if it is still off a minute later, connect again. A tunnel turned on with `flintctl on`, with no app running, comes back by itself once the helper has restarted. Under TUN with full protection, traffic past the tunnel stays blocked while the helper restarts.
- **Not on Linux:** the global connect shortcut.

</details>

<details>
<summary><b>First launch and unsigned builds</b></summary>

- **macOS:** Flint is not notarized by Apple yet. On first launch, open it once, then go to **System Settings → Privacy & Security → Open Anyway**, or strip the quarantine attribute:
  ```sh
  xattr -dr com.apple.quarantine /Applications/Flint.app
  ```
- **Windows:** SmartScreen may warn on first run because the binaries are not Authenticode-signed yet. Click **More info → Run anyway**.
- **Linux:** the packages carry no package signature, and Flint has no package repository yet. Before installing, check the file against `SHA256SUMS` and its attestation (see [Updates & Verification](#updates--verification)):
  ```sh
  sha256sum -c SHA256SUMS --ignore-missing
  gh attestation verify Flint-X.Y.Z-linux-x64.deb -R flint-proxy/flint
  ```

</details>

<details>
<summary><b>Portable mode & removing the TUN helper</b></summary>

- **Portable (Windows):** A file named `portable` beside `Flint.exe` stores servers and settings in a `data\` folder next to the program so it can live on a USB drive. That folder holds your server keys — keep it private. Only one Flint instance runs at a time.
- **Removing the TUN helper:** If you enabled TUN mode, Flint installed a small privileged helper that remains on the system after removing the app. Before deleting Flint (or leaving a shared computer with a portable copy), disconnect and go to **Settings → System helper → Remove**, or run:
  ```sh
  # macOS
  sudo /Applications/Flint.app/Contents/MacOS/flintctl helper uninstall
  ```
  ```powershell
  # Windows (PowerShell as Administrator, from the app folder)
  .\flintctl.exe helper uninstall
  ```
  On Linux, removing the package removes the helper it installed; `sudo flintctl helper uninstall` removes the helper and keeps the app.

</details>

## Updates & Verification

Flint checks GitHub Releases once a day (configurable in Settings). Installed macOS and Windows copies offer the new version in the menu and in Settings, and download, verify and install it when you choose it; portable copies open the release page. On Linux, Flint offers the new version in the tray menu and in Settings and opens its release page when you choose it; install the new package with your package manager, and a running Flint restarts as the new version by itself.

An update is only offered and installed if:
1. `SHA256SUMS.sig` verifies against the project's **Ed25519** public key compiled into Flint, and `SHA256SUMS.mldsa65.sig`, when the release has it, against its **ML-DSA-65** key.
2. The downloaded archive matches the SHA-256 digest in the signed `SHA256SUMS`.

Every release also publishes GitHub **SLSA build provenance attestations** tying each file to the exact workflow run and tag:

```sh
shasum -a 256 -c SHA256SUMS --ignore-missing    # sha256sum on Linux
gh attestation verify Flint-<version>-macos-arm64.dmg -R flint-proxy/flint
```

Files up to `0.8.0` were built before the repository moved here from `oviron`: for them, give `--owner oviron` in place of `-R flint-proxy/flint`.

## Share the Tunnel

In TUN mode Flint can carry other devices too: a phone, a TV, a console or a car's head unit connected to this computer's own hotspot or connection sharing goes through the tunnel under the same routing policy.

- **Turn it on:** Settings → Network → *Share the tunnel* (next to *DNS in TUN mode*), or `flintctl share on | off`. The setting is kept in every mode but works only in TUN.
- **Sharing itself is the system's:** Flint does not create hotspots. Turn on the system's sharing separately, before or after Flint connects; Flint notices it within a few seconds and shows the shared interface in Settings and in `flintctl status`.
  - **macOS:** Internet Sharing (System Settings → General → Sharing), over Wi-Fi or a cable.
  - **Windows:** Mobile Hotspot (Settings → Network & internet), or Internet Connection Sharing on an adapter. Flint points the sharing at the tunnel; if it already serves another connection, Flint leaves it alone and says so.
  - **Linux:** a Wi-Fi hotspot, or a NetworkManager connection whose IPv4 method is *Shared to other computers* (`shared`).
- **No leaks:** shared devices reach the internet only through the tunnel, never directly or through the uplink's router and DNS. Their IPv6 is dropped, and DNS queries that go into the tunnel are answered by the tunnel's DNS; queries to the hotspot's own address are answered by this computer's resolver. With *Let nothing go past Flint* on, they stay offline while the core is down, until the tunnel is back or Flint is turned off. With Flint off, the system's sharing works as it did before.
- **The first seconds:** Flint looks for the system's sharing every three seconds. A device that connects the moment you turn sharing on may go out directly until Flint notices it; to avoid that, connect the devices once Settings shows the shared interface.
- **Fits over Wi-Fi and mobile links:** while sharing, the tunnel's MTU is 1380, and on macOS and Linux TCP MSS from shared devices is clamped to 1340.
- **Only what the system shares:** bridges of containers and virtual machines (Docker, Podman, libvirt, OrbStack, WSL and Hyper-V) and other VPN interfaces are left untouched.

## How It Runs

- **Least privilege by default:** *Port Only* and *System Proxy* run the core as an unprivileged child process owned by your user. Quitting Flint stops the core immediately.
- **On-demand TUN helper:** Only *TUN* mode requires administrator rights. The first time you select TUN, Flint prompts to install a minimal privileged helper (`launchd` daemon on macOS, Windows Service on Windows, systemd service on Linux). The helper never accepts raw mihomo YAML from the unprivileged UI — it validates typed server and rule structures and compiles the core config itself.
- **Leak protection after a restart:** the rules of the TUN guard do not survive a restart of the computer. From boot until Flint is connected again in TUN, traffic goes out directly. With **Launch at Login** and **Connect when Flint starts** on, Flint connects right after you sign in; on Linux, where Flint may start before its helper answers, it keeps trying for up to two minutes. If that fails, traffic stays direct until you connect.
- **Window on demand:** on Windows and Linux the window is a separate process that starts when you open it and exits when you close it; the engine and the tray icon stay in `Flint.exe` or `flint`.
- **CLI included:** `flintctl` does what the window does; see [Command Line & AI Agents](#command-line--ai-agents).

## Command Line & AI Agents

`flintctl` comes with the app: `/Applications/Flint.app/Contents/MacOS/flintctl` on macOS, `flintctl.exe` beside `Flint.exe` on Windows, `flintctl` in `PATH` on Linux. While Flint is open, its commands go through it and the window follows; `flintctl on` starts Flint without a window when the mode needs it.

```sh
flintctl import servers.txt          # links, or a Clash config
flintctl select "Amsterdam" -policy ru-direct
flintctl mode system && flintctl on
flintctl -json status                # {"ok":true,"result":{"state":"on",…}}
flintctl                             # every command
```

**AI agents.** `flintctl mcp` is an [MCP](https://modelcontextprotocol.io) server over stdio: Claude Code, Codex, Cursor and other agents can turn Flint on and off, switch servers, policies and modes, add servers and subscriptions, and check what works. The agent starts it and stops it; nothing listens on a port or runs in between.

```sh
claude mcp add --scope user flint -- /Applications/Flint.app/Contents/MacOS/flintctl mcp
codex mcp add flint -- /Applications/Flint.app/Contents/MacOS/flintctl mcp
```

Elsewhere, add it to the agent's settings, with the full path of `flintctl` where it is not in `PATH`:

```json
{"mcpServers": {"flint": {"command": "flintctl", "args": ["mcp"]}}}
```

**Your phone.** The same server and `flintctl phone` reach [Flint for Android](https://github.com/flint-proxy/flint-android) 1.2.0 or newer over `adb`, with its screen off and the app closed:

```sh
flintctl phone status
flintctl phone profiles/add name=Home select=1 -input home.yaml
flintctl phone help                  # every command; -device when there are several phones
```

No answer carries keys, configs, or the addresses of servers and subscriptions, and files can be given to an agent's tools by path, so that what is in them stays out of the conversation. An agent does with Flint what you could: how much it asks you first is a setting of the agent.

## Core

Flint carries [mihomo](https://github.com/MetaCubeX/mihomo) with current browser TLS fingerprints (Chrome 155, Firefox 158) and fixes for Xray-core servers: [flint-proxy/mihomo](https://github.com/flint-proxy/mihomo) `v1.19.36-flint.5`. The first part of its version is the one of upstream mihomo, the second the number of our build on it.

In its place Flint can run [Concord](https://github.com/flint-proxy/concord), a core written in Rust that reads the same configs. It is not part of the app: Flint downloads it when you choose it. mihomo stays the default.

- **Choosing:** **Settings › System › Core**, or `flintctl core use concord` and `flintctl core use mihomo`. The choice takes effect at the next connection, in all three modes and for latency checks; servers, policies and settings stay as they are.
- **What differs on Concord:** a server it cannot run exactly as imported is refused with the reason, never run without the setting. Browser fingerprints are the exception, and the core's log says so: outside REALITY those of Firefox and Safari are sent as Chrome's, and those of Chrome 155 and Edge as older ones of Chrome; with REALITY, `360` and `android` are. A server that has to look like Firefox over plain TLS should stay on mihomo.

- **Updating:** once a day, while checking for updates is on, Flint looks for a newer build and offers it in **Settings › System › Core**; `flintctl core update` does it by hand. An update of mihomo runs in place of the built-in core until **Use Built-In** (`flintctl core remove`) or an app update that carries a newer one. It takes effect at the next connection; Flint does not drop a running connection, and with it the leak guard, to switch. In TUN the helper has to be installed again with a new or another core, which Flint asks for before the tunnel starts; until then the tunnel runs the core the helper has.
- **Where the cores come from:** releases tagged `core-<API>.<serial>` of this repository, built by its workflow (`scripts/cores.sh`) with a signed `SHA256SUMS`. The API number says which versions of Flint and cores understand each other: Flint takes a core only of its own API and never one older than it was built with. A build made by hand downloads none: it has the built-in core, and Concord when `scripts/cores.sh beside` built it from a checkout.
- **Checks:** before keeping a download, Flint checks both signatures of `SHA256SUMS` against the keys built into the app, the file's hash, and that the program says it is the core and the release it is named for. For TUN, the helper installer runs as administrator and checks the download again on its own before it copies it where only the system can change it; the helper falls back to the built-in core whenever that copy no longer fits, as may be after an upgrade.

## Building from Source

<details>
<summary><b>Build instructions (macOS, Windows, Linux, releasing)</b></summary>

**macOS** (Go + Xcode Command Line Tools):

```sh
make check   # gofmt, go vet, go test
make app     # builds ad-hoc signed dist/Flint.app
```

**Windows** (Go + .NET SDK):

```powershell
windows\build.ps1   # builds everything into dist\windows\Flint
```

**Linux** (Go from `go.mod`, plus the window's build tools; on Ubuntu 24.04):

```sh
sudo apt install valac meson ninja-build pkg-config libgtk-4-dev libadwaita-1-dev \
  libjson-glib-dev libqrencode-dev libzbar-dev
linux/build.sh             # or make linux: everything into dist/linux/flint
linux/build.sh --package   # also the deb, the rpm and, on x86_64, the Arch package; needs nfpm
```

The script builds for the machine it runs on (x86_64 or aarch64); it does not cross-compile the window.

See [AGENTS.md](AGENTS.md) for repository layout, architecture invariants, and CI checks.

**Releasing:** add the version notes to [CHANGELOG.md](CHANGELOG.md), make sure the core release `core-$(scripts/cores.sh release)` is published, tag `vX.Y.Z`, push the tag and `release.yml` builds, attests, signs and publishes everything:

```sh
git tag -a vX.Y.Z -m vX.Y.Z && git push origin vX.Y.Z
```

</details>

## Flint Ecosystem

Part of [Flint](https://github.com/flint-proxy): apps for macOS, Windows, Linux, Android and routers on two cores, mihomo and Concord. The [organization page](https://github.com/flint-proxy#how-the-repositories-fit-together) shows every repository and what depends on what.

## Contributing & Security

- See [CONTRIBUTING.md](CONTRIBUTING.md) for development setup, DCO sign-off (`git commit -s`), and pull request requirements.
- See [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) for community standards.
- See [SECURITY.md](SECURITY.md) to report vulnerabilities privately via GitHub Security Advisories.

## License & Acknowledgements

Released under the **GNU General Public License v3.0**. See [LICENSE](LICENSE).

- [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo) — proxy core (GPL-3.0).
- [WireGuard for Windows](https://git.zx2c4.com/wireguard-windows) — WFP firewall filter plumbing in `internal/wfp` (MIT).
