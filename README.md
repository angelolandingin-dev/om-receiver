# OM Receiver

A lightweight, customizable **Wails v2 (Go + WebView2)** desktop receiver for **Output Messenger** on Windows. It watches your local `OMLog.db3` and `OM.db3` SQLite databases in read-only snapshot mode while the official Output Messenger client stays logged in and minimized.

## Features
- **Live SQLite Watcher:** Polls file metadata (`OMLog.db3` + `-wal`) every second and safely snapshots before reading so it never locks the official client. Automatically rolls over across monthly tables (`MYYYYMM`).
- **Customizable Frameless UI:** Four themes (Midnight, Slate, Nord, Light), custom accent color, compact/comfortable density, font-size slider, always-on-top mode, sound alerts, and per-type filtering.
- **Automatic GitHub Releases Updater:** Checks `angelolandingin-dev/om-receiver` releases on startup and every 15 minutes, displays the changelog in-app, and performs one-click download + Windows `.exe` swap + restart.
- **Fast CI Builds:** Pure-Go cross-compilation (`CGO_ENABLED=0`) on `ubuntu-latest` produces a standalone `om-receiver-windows-amd64.exe` in ~30–45 seconds.

## Quick Start
1. Download `om-receiver-windows-amd64.exe` from the [Releases](https://github.com/angelolandingin-dev/om-receiver/releases) page.
2. Place it in a writable folder (e.g., `C:\Tools\om-receiver\`) so the built-in auto-updater can swap the binary cleanly.
3. Keep Output Messenger logged in and run `om-receiver-windows-amd64.exe`. It auto-detects your profile under `%APPDATA%\Output Messenger\`.

## Cutting a New Release
1. Bump the version string in `VERSION` (for example, `0.1.0` -> `0.1.1`) and push to `main`.
2. GitHub Actions automatically builds `om-receiver-windows-amd64.exe`, generates release notes, and publishes `v0.1.1`.
3. Running instances detect the update automatically and prompt to **Download & Restart**.
