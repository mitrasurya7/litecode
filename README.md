<p align="center">
  <img src="web/src/assets/litecode-app-icon.png" alt="LiteCode" width="84" />
</p>

<h1 align="center">LiteCode</h1>

<p align="center">
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-green.svg"></a>
  <a href="CONTRIBUTING.md"><img alt="Contributing" src="https://img.shields.io/badge/contributing-guide-blue.svg"></a>
</p>

A lightweight local orchestrator for running AI coding agents (**Google Antigravity `agy`**, **Claude Code**, **Codex**, or a local shell) in **local mode** or **isolated `git worktree`s** inside a **single native binary**—no Electron or Chromium required.

- **Stack:** Go (`chi`, `creack/pty`, CGO-free `modernc.org/sqlite`) + React 19 + Vite + TypeScript + Tailwind CSS (embedded via `//go:embed`).
- **Lightweight targets:** `< 40 MB` idle RAM, `< 200 ms` startup, `< 25 MB` single binary.

<p align="center">
  <img src="docs/screenshot.png" alt="LiteCode UI Screenshot" width="100%" />
</p>

## Key Features

- **Local Mode & Isolated Git Worktrees** — Defaults to local mode (including non-git folders, with optional in-app `git init`). Switch to isolated worktrees (`.litecode/worktrees/<session-id>`) per thread, including multi-repo subfolder worktrees and spawn approval cards.
- **Multi-Provider Streaming Chat + Auto-Resume** — Streaming ACP chat (`agy`) and native streaming for Claude Code / Codex, with built-in provider installer, tool call logs, permission approvals (`Allow`/`Deny`/`Cancel`), collapsible thinking blocks, auto-resume across restarts, and idle ACP session eviction.
- **Subagents, `/btw` Sidechat & Research Mode** — Spawn subagents, ask quick side questions via `/btw`, or run standalone research mode.
- **Rich Markdown & Comments** — GFM tables, Mermaid diagrams, chat selection comments, and diff comments.
- **Slash Commands (`/`) & Mentions (`@`)** — Autocomplete for `/plan`, `/usage`, `/review`, `/compact`, `/goal`, etc., plus `@model` switching/sub-agent delegation, `@skill`, and live file search (`@src/...`).
- **MCP Servers & Skills Management** — Configure MCP servers for ACP sessions and manage skills directly from the UI.
- **Terminal Drawer & PTY** — Multi-shell tabs and a terminal/shell picker directly beneath the chat, plus a full terminal thread mode.
- **Files Tree, Inline Editing & Image Preview** — Lazy-loaded file explorer, syntax highlighting, inline file editing, and image preview (`.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.ico`, `.svg` with CSP sandboxing).
- **Diff Viewer & PR** — Unified & side-by-side split diffs, live branch resolution, commit & merge back to the main repository, automatic worktree cleanup, and **Create PR** integration (via the `gh` CLI).
- **Open in IDE** — Detect and open a worktree or repository directly in Zed, Cursor, VS Code, Windsurf, Antigravity IDE, JetBrains, Sublime Text, or your File Manager.
- **Thread Management & Settings** — Pin, archive, search (`Ctrl/⌘+K`), per-turn checkpoints, usage estimates, and Dark / Light / System themes.

## Prerequisites

- **Go** 1.26+
- **Node.js** 18+ & **npm**
- **Git**
- Optional:
  - Agent CLIs on `PATH` (**`agy`**, **`claude`**, **`codex`**). Some providers can also be installed via the in-app provider installer.
  - Authenticated **`gh`** CLI (for the **Create PR** button).
  - IDE CLIs (`code`, `cursor`, `zed`, `windsurf`, `antigravity`, etc.) on `PATH` (for the **Open** button).
  - For the Wails desktop build (`make build-desktop` / `make build-deb` on Linux): `CGO_ENABLED=1`, `libgtk-3-0`, and `libwebkit2gtk-4.1-0` development headers (`dpkg-deb` for `.deb`).

## Running in Development Mode

1. **Build the frontend once (required when using `make run`):**
   ```bash
   make web
   ```
2. **Start the Go server:**
   ```bash
   make run
   ```
   Open `http://localhost:27480`.

For frontend hot-reload, run Vite in a separate terminal (it automatically proxies `/api` and WebSocket requests to `:27480`):
```bash
npm --prefix web run dev
```
Open `http://localhost:5173`.

## Building a Native Single Binary

LiteCode uses `modernc.org/sqlite` (pure Go, **CGO-free**), producing a self-contained native binary that embeds all frontend assets (`web/dist`).

### Build for your current OS
```bash
make build
./bin/litecode
```

### Build the Wails desktop app (Linux)
Uses the system WebKitGTK webview (no bundled Chromium):
```bash
make build-desktop   # bin/litecode-desktop (CGO_ENABLED=1, webkit2_41)
make build-deb       # bin/litecode-desktop_<VERSION>_amd64.deb
```

### Cross-compile for other platforms
```bash
make build-linux     # bin/litecode-linux-amd64
make build-darwin    # bin/litecode-darwin-arm64
make build-windows   # bin/litecode-windows-amd64.exe
make build-all       # build all three platforms
```

### Manual build (without `make`)
```bash
npm --prefix web run build
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/litecode ./cmd/server
```

### Install globally (`PATH`)
**Linux / macOS:**
```bash
install -m 755 bin/litecode ~/.local/bin/litecode
litecode
```

*(Make sure `~/.local/bin` is on your `PATH`.)*

### Start automatically on login (Linux, binary only)
```bash
litecode -install-autostart     # writes ~/.config/systemd/user/litecode.service and starts it
litecode -uninstall-autostart   # stops and removes it
```
The service runs headless on `http://127.0.0.1:27480` and restarts on failure. Your current shell `PATH` is captured so agent CLIs (nvm, `npm -g`) are found; re-run `-install-autostart` if it changes. `-addr` / `-db` passed alongside are forwarded. After replacing the binary, run `systemctl --user restart litecode`. To start at boot before login: `loginctl enable-linger $USER`.

### Run as a lightweight desktop app (optional)
Since LiteCode is a local single binary without Electron, you can launch it directly in a maximized or fullscreen standalone browser window (`--app` mode) using the `-open` / `-fullscreen` flags:
```bash
litecode -open              # maximized standalone GUI window (auto-exits when closed)
litecode -open -fullscreen  # true fullscreen GUI window (auto-exits when closed)
litecode -open -keep-alive  # open GUI window but keep backend running after close
```
In GUI mode (`-open` / `-fullscreen`):
- **Auto-exit on close:** LiteCode tracks open UI windows over a lightweight WebSocket (`/api/lifecycle`) and cleanly shuts down the server and all child agent/PTY processes ~2.5s after the last window is closed (page reloads reconnect within the grace period without killing the app).
- **Single-instance launch:** Running `litecode -open` while an instance is already running on the same port opens a window to the existing instance instead of failing with a port conflict.

Or run it in plain server mode (stays alive until `Ctrl+C` / `SIGTERM`):
```bash
litecode
```

## CLI Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `-addr` | `:27480` | HTTP listen address (non-loopback requests require Bearer token; use `127.0.0.1:27480` for loopback-only). |
| `-db` | `~/.litecode/litecode.db` | Path to the SQLite database file. |
| `-open` | `false` | Open LiteCode in a maximized standalone browser window and auto-exit when all windows close. |
| `-fullscreen` | `false` | Launch in fullscreen mode (`--start-fullscreen`), implies `-open`. |
| `-keep-alive` | `false` | Keep the server running in the background after GUI windows close (overrides auto-exit). |
| `-auto-exit` | `false` | Automatically exit when all connected browser windows close (even without `-open`). |
| `-install-autostart` | `false` | Linux: install and start a `systemd` user service for LiteCode, then exit. |
| `-uninstall-autostart` | `false` | Linux: stop and remove the `systemd` user service, then exit. |
| `-remote-token` | `""` | Bearer token for remote access (e.g. via Tailscale Serve); overrides stored token (or set `LITECODE_REMOTE_TOKEN`). |
| `-pair` | `false` | Ensure a remote pairing token exists, print pairing JSON for mobile setup, and exit. |
| `-remote-url` | `""` | Optional public URL (e.g. `https://<host>.<tailnet>.ts.net`) saved with `-pair`. |
| `-update` | `false` | Check GitHub Releases, verify SHA-256 checksum, self-update the LiteCode binary in-place, and exit. |
| `-version` | `false` | Print the installed LiteCode version and exit. |

Example:
```bash
./bin/litecode -addr 127.0.0.1:9090 -db ./data/litecode.db
```

## Testing & Verification

```bash
go test -race ./...
npm --prefix web run build
```

Clean build artifacts:
```bash
make clean
```

## Project Structure

```text
LiteCode/
├── cmd/
│   ├── server/       # HTTP server entry point & startup
│   └── desktop/      # Wails desktop wrapper (system WebKitGTK)
├── internal/
│   ├── api/          # HTTP/WS handlers (workspaces, sessions, files, IDE, PR)
│   ├── db/           # SQLite schema & queries
│   ├── git/          # Wrapper for git worktree, status, diff, merge
│   └── pty/          # PTY & ACP (stdio JSON-RPC) process management
├── web/              # React + Vite + TypeScript + Tailwind CSS frontend
├── mobile/           # Flutter Android companion app (remote Bearer auth)
├── docs/             # PRD & task checklist
└── Makefile          # Build, run, test, and cross-compile targets
```

## License

MIT — see [LICENSE](LICENSE).

## Contributing

Contributions are welcome! Please read the [CONTRIBUTING](CONTRIBUTING.md)
guide first. It covers setup, conventions, testing, and our pull request
checklist. See the [CHANGELOG](CHANGELOG.md) for release history.
