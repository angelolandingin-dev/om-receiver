# Outpost

**Outpost** is a standalone, customizable Windows desktop client for **Output Messenger**, built with Go and Wails v2 (native Windows WebView2). It connects directly to your Output Messenger server over XMPP—you do not need the official Output Messenger client running in the background—while staying compatible with its local chat history, received files, and profile photo cache if you also have the official client installed.

## Features

### Messaging & Collaboration
- **Direct Messages & Chat Rooms:** Full two-way messaging with typing indicators, read receipts ("Seen"), quote replies, message editing (XEP-0308), message unsend/delete, starring, and message forwarding.
- **Acknowledgements & Reactions:** Send messages that require explicit acknowledgement, acknowledge received messages from hover quick-actions or right-click, and react with customizable emoji sets.
- **Files, Images & Markdown:** Drag-and-drop or paste (`Ctrl+V`) files and screenshots, send images with captions, preview images inline (PNG, JPEG, GIF, WebP, BMP, AVIF, SVG) with a lightbox modal, and render Markdown messages and `.md` file previews with selectable text.
- **Buzz Alerts:** Send and receive urgent Buzz alerts with 6 synthesized sound effects (Classic, Thunder, Klaxon, Sonar, Doorbell, Retro) and toggleable screen animations (Thunder flash, Shake, Pulse).
- **Recent Chats & People Directory:** Dedicated **Recent Chats** view (mixing DMs and rooms like Output Messenger), filterable People directory by department and online status, live presence sync, personal status messages, and clickable user profile cards.
- **Profile Editing:** Edit your job title, email, phone number, personal status message, and profile photo directly from Settings.

### Customization & Interface
- **Modern Settings & Themes:** 14 built-in dark and light theme presets (Obsidian, Midnight, Warm Slate, Nord, Rose Pine, Catppuccin, Tokyo Night, Dracula, Gruvbox, Everforest, Daylight, Latte, Solarized, Sakura).
- **Independent Color Controls:** Pick any custom Accent color, Background color, and Outgoing bubble tint independently of your theme preset.
- **Wallpaper & Auto-Theme (Opt-In):** Set any local image as your chat background with adjustable dim overlay, and optionally enable Opera GX-style automatic background + accent color matching extracted directly from your chosen wallpaper.
- **Layout & Typography:** Switch between Bubble and Thread layouts, adjust density, text size, UI scale, bubble corner radius, sidebar width, message max width, chat canvas patterns, or inject your own **Custom CSS** (including local fonts).
- **Unified Notifications:** Compact bottom-right notification popups when Outpost is unfocused or you are viewing another chat, Do Not Disturb mode, per-conversation mute/pin, and optional system tray + Start with Windows support.

### Built-In Updater
- Checks [GitHub Releases](https://github.com/angelolandingin-dev/outpost/releases) on startup and every 15 minutes, renders formatted release notes in-app, and supports one-click download and restart.

## Quick Start

1. Go to the [Releases](https://github.com/angelolandingin-dev/outpost/releases) page and download either:
   - **`Outpost-Setup-vX.Y.Z.exe`** — Standard Windows installer (adds Start Menu shortcut and clean upgrades).
   - **`Outpost-windows-amd64.exe`** — Portable single-file executable (place it in a writable folder so the built-in auto-updater can swap the binary).
2. Launch Outpost and enter your Output Messenger **Server Host**, **Port** (default `14121`), **Username**, and **Password**.
3. If you already have Output Messenger on the same machine, Outpost automatically detects your existing local history (`OMLog.db3`) and avatar cache so your previous messages and profile pictures show up right away.

## Keyboard Shortcuts

| Action | Shortcut |
| :--- | :--- |
| Quick jump / Global search | `Ctrl + K` |
| Search inside current chat | `Ctrl + F` |
| Previous / Next conversation | `Alt + ↑` / `Alt + ↓` |
| Paste screenshot or file anywhere | `Ctrl + V` |
| Insert line break in composer | `Shift + Enter` |
| Close modals & popovers | `Esc` |

## How It Works Under the Hood

For anyone curious about how Outpost talks to an Output Messenger server without relying on the official `.NET` client:

- **Direct XMPP Connection:** Output Messenger's server speaks a customized dialect of XMPP (XML streaming over TCP, upgraded via `STARTTLS` and authenticated with `SASL PLAIN`). Outpost implements a pure-Go XMPP client in [xmpp.go](xmpp.go) that handles login, roster sync (`OM_6`), live online presence snapshots (`cmd='46'`), receipts, typing states, reactions, edits, deletes, and vCard profile updates.
- **File & Profile Photo Transfers (SOCKS5 Relay):** File transfers use XEP-0096 (Stream Initiation) + XEP-0065 (SOCKS5 Bytestreams) through the server's file relay (typically port `14127`). Profile photos are downloaded on demand via Output Messenger's offline profile ZIP transfer (`cmd='102'`) and uploaded via `uploadprofile='1'`.
- **Shared Local Cache (Zero Duplication):** When Output Messenger is installed, Outpost reads `OMLog.db3` and `OM.db3` via safe SQLite snapshots (so it never locks the official client) and stores/reads profile photos in Output Messenger's native `C:\ProgramData\Output Messenger\Profile\` cache. On machines without Output Messenger, Outpost transparently creates and maintains its own local SQLite database and profile folder under `%APPDATA%\om-receiver\`.
- **WebView2 Frontend + Go Backend:** Wails v2 binds Go methods in [app.go](app.go) directly to a vanilla HTML/CSS/JS frontend in `frontend/dist/` (no heavy Electron bundle, small memory footprint, and fast startup).
- **CI/CD Builds:** GitHub Actions (`.github/workflows/release.yml`) cross-compiles the Windows binary in pure Go (`CGO_ENABLED=0`, no C toolchain required) and packages the NSIS installer automatically whenever a `v*` tag is pushed.

## Cutting a New Release

1. Update the version string in [VERSION](VERSION) (for example, `0.11.5` -> `0.12.0`).
2. Commit and push to `main`, then create and push the matching tag (`git tag v0.12.0 && git push origin v0.12.0`).
3. GitHub Actions runs `go vet`, builds `Outpost-windows-amd64.exe` and `Outpost-Setup-v0.12.0.exe` with `SHA256SUMS.txt`, and publishes the GitHub Release.
4. Running Outpost instances automatically detect the new release and prompt to update.
