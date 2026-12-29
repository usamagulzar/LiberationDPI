# LiberationDPI

> **Shielding my right to roam the digital world. 🚀**

[![CI](https://github.com/usamagulzar/LiberationDPI/actions/workflows/ci.yml/badge.svg)](https://github.com/usamagulzar/LiberationDPI/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/usamagulzar/LiberationDPI)](https://github.com/usamagulzar/LiberationDPI/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
![Platform](https://img.shields.io/badge/platform-Windows%2010%2F11-blue)

LiberationDPI is a small Windows tray app that unblocks censored websites. For each blocked site it uses the **cheapest, most private path that works**, and only falls back to a less private path when it has to:

```mermaid
flowchart LR
    A[Your apps] --> B{Site in your<br/>blocked list?}
    B -- no --> D1[1 · Direct<br/>normal connection]
    B -- yes, desync works --> D2[2 · DPI desync<br/>reshaped packets, no server]
    B -- yes, needs tunnel --> D3[3 · Cloudflare WARP]
    D3 -. WARP unreachable .-> D4[4 · Community nodes<br/>last resort]
```

| Tier | What it does | Who can see where you go |
| --- | --- | --- |
| **1 · Direct** | Sites that aren't blocked use your normal connection at full speed. | Your ISP, as usual |
| **2 · DPI desync** | [GoodbyeDPI](https://github.com/ValdikSS/GoodbyeDPI) splits and disguises your own TLS handshake so the ISP's filter can't read the site name. | Your ISP sees the IP address only. **No third-party server is involved.** |
| **3 · Cloudflare WARP** | Free encrypted WireGuard tunnel to Cloudflare, with obfuscated endpoints for networks that block plain WireGuard. | Cloudflare: one known, accountable operator |
| **4 · Community nodes** | Free volunteer servers (VLESS/Trojan/VMess/Hysteria2), used only when WARP fails. | The volunteer operator can see site names and IPs (not HTTPS content). The app warns you when this tier is active. |

## Install

**Download** `LiberationDPI-windows-amd64.exe` from the [latest release](https://github.com/usamagulzar/LiberationDPI/releases/latest) and run it. Use `windows-arm64` for ARM PCs. Windows asks for administrator permission once, because whole-device mode and DPI desync need it. After that the app starts quietly at logon.

Or use one of these:

```powershell
# Scoop
scoop install https://github.com/usamagulzar/LiberationDPI/releases/latest/download/liberationdpi.json

# One-line installer (no admin; verifies the download's SHA-256 against GitHub's published digest)
irm https://raw.githubusercontent.com/usamagulzar/LiberationDPI/main/install.ps1 | iex
```

Every release ships a `SHA256SUMS` file. Every file the app downloads itself (the Mihomo engine, GoodbyeDPI and its own updates) is checked against GitHub's published SHA-256 digest before it is used.

**Upgrading from the 1.x PowerShell script?** The app detects the old `C:\mihomo` install and offers to remove it with one click.

## Using it

Click the tray icon to open the app. Right-click it for quick controls.

- **Modes**
  - **Smart** (default): only sites in your list are unblocked. Everything else stays direct.
  - **Global**: all traffic goes through the exit.
  - **Off**: nothing is changed.
- **Sites → Diagnose & add**: type a domain and the app tests it **directly**, then **with desync** (trying each strategy), then **through the tunnel**. It saves the first method that works. A shared, community-maintained list ([`lists/blocked.txt`](lists/blocked.txt)) is merged in automatically. You can turn that off or remove individual entries.
- **Desync auto-tune**: tries every GoodbyeDPI strategy against your desync sites and keeps the one that unblocks the most.
- **Exits**
  - **Automatic** means WARP first, then the fastest community node.
  - **Find fastest** ping-tests every exit, then runs a real download test through the five quickest and pins the winner.
- **Node sources**: turn the community subscriptions on and off, add your own, test them, and skip nodes by name or region (mainland-China nodes are skipped by default).
- **Whole-device mode** (on by default) covers every app through a TUN adapter. Turn it off to use the app only as a browser proxy on `127.0.0.1:40000` (SOCKS5/HTTP), for example with ZeroOmega.

**Use good judgement with tier 4.** Don't log in to banking or your primary email while the app shows that community nodes are in use, and use Smart mode rather than Global. For sensitive work, use a reputable paid VPN.

- **My servers** (Settings): paste a `vless`, `hysteria2`, `trojan`, `ss`, `vmess` or `socks5` link, or a WireGuard config. Your servers are tried before WARP and are stored encrypted.
- **Instant changes**: changing a site updates the running engine. Nothing reconnects, and only connections to the changed site are renewed.

## Browser extension

Install it from **Settings → Browser extension**, then paste the pairing code. The app writes a Chrome/Edge/Brave copy to `extension` and a Firefox copy to `extension-firefox` in its data folder (in Firefox use `about:debugging` → Load Temporary Add-on).

- **Heal page**: tests the hosts that failed, routes the blocked ones, reloads and checks again, tries WARP where that wasn't enough, and undoes any change that didn't help. Sites you set to Off are left alone.
- Hosts are grouped as **Failed**, **Site errors**, **Set in app** and **Passed**, each with Off / DPI / WARP.
- **Fix automatically** (off by default) tests blocked hosts as you browse.
- It keeps host names only, and talks only to the app on your computer.

## How it stays healthy

- **Watchdog**: if the engine or GoodbyeDPI dies, it restarts with exponential back-off (5 s up to 10 min) and you get a notification.
- **Health checks** run every 2 minutes. If no exit answers three times in a row, the app re-downloads and re-tests the node sources.
- **Safe config changes**: every config is validated with `mihomo -t` before it replaces the running one, so a bad setting can't take the tunnel down.
- **No orphaned processes**: child processes run inside a Windows job object, so they die with the app, even if it crashes.
- **Updates**: the app checks GitHub daily and installs updates only when you click. The engine can be updated from Settings.

## Security model

- Everything is stored per user in `%LOCALAPPDATA%\LiberationDPI`.
- The WARP private key is generated locally and encrypted with Windows DPAPI.
- The Mihomo controller listens on a random loopback port with a random secret on each start. The proxy port is bound to `127.0.0.1` (`allow-lan: false`).
- The app window is served from `127.0.0.1` on a random port and needs a per-launch token. It rejects foreign `Host`/`Origin` headers (DNS-rebinding and CSRF protection) and sends a strict Content-Security-Policy.
- The config is generated as JSON with an encoder. User-entered names, URLs and domains are validated and cannot inject YAML or rules.
- Autostart uses a Task Scheduler logon task rather than a script in the Startup folder, so there's no `-ExecutionPolicy Bypass`.
- WARP registration uses the same public client API as `wgcf` (no extra binary is downloaded). Cloudflare could change that API at any time. If it does, only the WARP tier is affected.

## Building

You need Go 1.24 or later. No third-party Go modules are used.

```sh
go test ./...
GOOS=windows GOARCH=amd64 go build -ldflags "-H windowsgui -X main.version=v3.0.0" -o LiberationDPI.exe .
```

The app icon and manifest are linked in from the committed `rsrc_windows_*.syso` files. If you change the icon, regenerate them with `go run ./tools/genres`. Push a `v*` tag to run the release workflow. It builds Windows, Linux and macOS binaries and publishes `SHA256SUMS` and the Scoop manifest. Linux and macOS builds run the engine and the web UI (open the printed URL). The tray icon, desync and autostart are Windows-only.

```
main.go                 app entry: elevation, single instance, tray, window
internal/engine         tier orchestration, watchdog, health checks, diagnose, auto-tune
internal/core           Mihomo install, config generation, process + REST controller
internal/desync         GoodbyeDPI install, strategies, runner
internal/warp           native WARP registration, encrypted profile
internal/nodes          your own servers: link parsing, encrypted store
internal/extension      companion browser extension (Chrome and Firefox)
internal/probe          reachability tests, DNS-over-HTTPS, speed test
internal/fetch          GitHub releases, digest verification, safe extraction
internal/server         loopback API + embedded web UI (web/)
internal/tray, sysx     Win32 tray icon, job objects, Task Scheduler, DPAPI, UAC
```

## Credits

[Mihomo](https://github.com/MetaCubeX/mihomo) · [GoodbyeDPI](https://github.com/ValdikSS/GoodbyeDPI) · [wgcf](https://github.com/ViRb3/wgcf) (WARP API reference) · the community subscription maintainers listed in the app.

MIT © Usama Gulzar
