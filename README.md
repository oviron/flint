<div align="center">

<img src="assets/icon-1024.png" alt="Flint" width="128" height="128">

# Flint

**Native desktop proxy client for macOS and Windows, built on the mihomo core.**

**English** · [Русский](README.ru.md)

<p>
  <a href="https://github.com/oviron/flint/releases/latest"><img src="https://img.shields.io/github/v/release/oviron/flint?style=flat-square&color=FF6B00&logo=github" alt="Latest Release"></a>
  <a href="https://github.com/oviron/flint/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/oviron/flint/ci.yml?branch=main&style=flat-square&logo=githubactions&logoColor=white&label=CI" alt="CI Status"></a>
  <a href="https://github.com/oviron/flint/releases/latest"><img src="https://img.shields.io/badge/platforms-macOS%2015%2B%20%7C%20Windows%2010%2B-162B3D?style=flat-square" alt="Platforms"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/oviron/flint?style=flat-square&color=2B6CB0" alt="GPL-3.0 License"></a>
</p>

<p>
  <a href="#features">Features</a> ·
  <a href="#screenshots">Screenshots</a> ·
  <a href="#install">Install</a> ·
  <a href="#updates--verification">Verification</a> ·
  <a href="#how-it-runs">Architecture</a> ·
  <a href="#building-from-source">Build</a> ·
  <a href="https://github.com/oviron/flint-android">Android App</a>
</p>

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/macos-servers-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/macos-servers-light.png">
  <img src="docs/screenshots/macos-servers-dark.png" alt="Flint — Servers view on macOS" width="840">
</picture>

</div>

---

Flint pairs a single shared Go engine with a genuine native window on each OS — **AppKit** on macOS and **WPF** (.NET Framework 4.8) on Windows. No Electron, no embedded browser, no bundled runtime. Closing the window releases its memory while Flint stays quietly in the menu bar or notification area.

Under the hood, Flint runs the `compat` layer of [oviron/mihomo](https://github.com/oviron/mihomo) — the same core available in the companion Android app, [oviron/flint-android](https://github.com/oviron/flint-android). Linux support is planned.

## Features

- **Strict, lossless import:** accepts share links (`VLESS`, `Hysteria2`, `TUIC`, `Trojan`, `Shadowsocks`, `VMess`), base64 subscriptions, Xray JSON, Clash YAML, Throne entries, and QR codes. If an entry contains a field Flint does not understand, it refuses that entry and names the field instead of silently connecting with a dropped setting.
- **Three connection modes:**
  - **Port Only** *(default)* — local HTTP/SOCKS5 mixed port (`127.0.0.1:7890`), leaving OS settings untouched.
  - **System Proxy** — local port plus OS proxy settings pointed at it, restored automatically on disconnect.
  - **TUN** — whole-host tunnel with an optional kill-switch guard (`pf` on macOS, WFP on Windows) that blocks leaks including IPv6, even if the core crashes.
- **Routing policies & visual editor:** switch between built-in policies (*Russia direct*, *Local addresses direct*, *Everything through the server*) or write your own using domain lists, GeoSite/GeoIP rule sets, and raw mihomo rules.
- **Real latency & exit inspection:** measures warm-connection response times, detects each server's actual exit country and IP, tracks live upload/download throughput, and lets you inspect or close individual connections.
- **Subscriptions & backups:** scheduled subscription updates with traffic quota display (`Subscription-Userinfo`), plus encrypted-permission (`0600`) full JSON backups.
- **Built for daily desktop use:** menu bar / tray popover, global connect shortcut, launch at login, optional LAN sharing with Basic/SOCKS5 authentication, English & Russian UI, and an optional **Captain Flint** pirate icon in Settings.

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
</table>
</div>

## Install

Download the latest build from [GitHub Releases](https://github.com/oviron/flint/releases/latest).

| Platform | Artifact | Requirements & Notes |
| :--- | :--- | :--- |
| **macOS** *(Apple Silicon)* | `Flint-<version>-macos-arm64.dmg` / `.zip` | macOS 15+. Drag `Flint.app` to Applications. |
| **Windows** *(Installer)* | `Flint-<version>-windows-<x64\|arm64>-setup.exe` | Windows 10 2004+. Per-user install, no admin rights required. |
| **Windows** *(Portable)* | `Flint-<version>-windows-<x64\|arm64>-portable.zip` | Unpack anywhere; keeps state in `data\` next to `Flint.exe`. |

<details>
<summary><b>First launch on macOS & Windows (unsigned builds)</b></summary>

- **macOS:** Flint is not notarized by Apple yet. On first launch, open it once, then go to **System Settings → Privacy & Security → Open Anyway**, or strip the quarantine attribute:
  ```sh
  xattr -dr com.apple.quarantine /Applications/Flint.app
  ```
- **Windows:** SmartScreen may warn on first run because the binaries are not Authenticode-signed yet. Click **More info → Run anyway**.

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

</details>

## Updates & Verification

Flint checks GitHub Releases once a day (configurable in Settings). Installed macOS and Windows copies download, verify, and apply updates automatically; portable copies open the release page.

An update is only offered and installed if:
1. `SHA256SUMS.sig` verifies against the project's **Ed25519** public key compiled into Flint.
2. The downloaded archive matches the SHA-256 digest in the signed `SHA256SUMS`.

Every release also publishes GitHub **SLSA build provenance attestations** tying each file to the exact workflow run and tag:

```sh
shasum -a 256 -c SHA256SUMS --ignore-missing
gh attestation verify Flint-<version>-macos-arm64.dmg -R oviron/flint
```

When `SHA256SUMS.asc` is present, it is signed with GPG key `1139 C91B 6525 883E 6783 DCF0 4A94 DA48 8A4C 5033`:

```sh
gpg --verify SHA256SUMS.asc SHA256SUMS
```

## How It Runs

- **Least privilege by default:** *Port Only* and *System Proxy* run the mihomo core as an unprivileged child process owned by your user. Quitting Flint stops the core immediately.
- **On-demand TUN helper:** Only *TUN* mode requires administrator rights. The first time you select TUN, Flint prompts to install a minimal privileged helper (`launchd` daemon on macOS, Windows Service on Windows). The helper never accepts raw mihomo YAML from the unprivileged UI — it validates typed server and rule structures and compiles the core config itself.
- **CLI included:** `flintctl` drives server import, listing, selection, policies, latency checks, and TUN control from the terminal. Run `flintctl` with no arguments for usage.

## Building from Source

<details>
<summary><b>Build instructions (macOS, Windows, releasing)</b></summary>

**macOS** (Go + Xcode Command Line Tools):

```sh
make check   # gofmt, go vet, go test
make app     # builds ad-hoc signed dist/Flint.app
```

**Windows** (Go + .NET SDK):

```powershell
windows\build.ps1   # builds everything into dist\windows\Flint
```

See [AGENTS.md](AGENTS.md) for repository layout, architecture invariants, and CI checks.

**Releasing:** add the version notes to [CHANGELOG.md](CHANGELOG.md), tag `vX.Y.Z`, push the tag so `release.yml` builds and attests all artifacts, then verify provenance and sign `SHA256SUMS` from the maintainer's Mac:

```sh
git tag -a v0.1.0 -m v0.1.0 && git push origin v0.1.0
make sign-release TAG=v0.1.0
```

</details>

## Flint Ecosystem

Flint is a small set of focused repositories. The apps and Android JNI bridge are standalone projects; the `mihomo` and `utls` forks are **temporary patchsets** maintained only while upstream catches up on specific features (current browser TLS fingerprints and Xray-core 26.11.9 interoperability), and their patches are dropped as upstream merges them.

```mermaid
flowchart LR
  FD["<b>oviron/flint</b><br/>macOS · Windows"] --> MH
  FA["<b>oviron/flint-android</b><br/>Android app"] --> LM["<b>oviron/libmihomo-android</b><br/>Android JNI .aar"]
  LM -. "stable: upstream" .-> UP["MetaCubeX/mihomo"]
  LM -. "compat/full builds" .-> MH["<b>oviron/mihomo</b><br/>temporary patchset"]
  MH --> UT["<b>oviron/utls</b><br/>temporary patchset"]
  MH -. "rebased onto" .-> UP
```

| Repository | Role | Lifecycle |
| :--- | :--- | :--- |
| **[oviron/flint](https://github.com/oviron/flint)** | Native desktop client (macOS AppKit, Windows WPF) | Standalone app |
| **[oviron/flint-android](https://github.com/oviron/flint-android)** | Android client (Flutter + Kotlin Material 3) | Standalone app |
| **[oviron/libmihomo-android](https://github.com/oviron/libmihomo-android)** | Standalone Android JNI `.aar` library wrapping mihomo | Standalone library |
| **[oviron/mihomo](https://github.com/oviron/mihomo)** | Layered patchset on `MetaCubeX/mihomo` (`utls` / `compat` / `full`) | Temporary upstream bridge |
| **[oviron/utls](https://github.com/oviron/utls)** | Firefox 158, Chrome 155, P-256 key-share & zstd CVE fixes | Temporary upstream bridge |

## License & Acknowledgements

Released under the **GNU General Public License v3.0**. See [LICENSE](LICENSE).

- [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo) — proxy core (GPL-3.0).
- [WireGuard for Windows](https://git.zx2c4.com/wireguard-windows) — WFP firewall filter plumbing in `internal/wfp` (MIT).
