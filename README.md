# LiteCode

A lightweight local orchestrator for running AI coding agents (such as **Google Antigravity `agy`**, other CLI agents, or a shell) **isolated per `git worktree`** inside a **single native binary**—no Electron or Chromium required.

- **Stack:** Go (`chi`, `creack/pty`, CGO-free `modernc.org/sqlite`) + React 19 + Vite + TypeScript + Tailwind CSS (embedded via `//go:embed`).
- **Lightweight targets:** `< 40 MB` idle RAM, `< 200 ms` startup, `< 25 MB` single binary.

## Key Features

- **Isolated Git Worktrees** — Every thread runs on its own branch and worktree (`.litecode/worktrees/<session-id>`). Supports auto `git init` via an in-app modal for non-git folders.
- **ACP Chat + Auto-Resume** — Streaming chat, tool call logs, permission approvals (`Allow`/`Deny`/`Cancel`), collapsible thinking blocks, and automatic resume for existing threads (including after server restarts).
- **Slash Commands (`/`) & Mentions (`@`)** — Autocomplete for `/plan`, `/usage`, `/review`, `/compact`, `/goal`, etc., plus live worktree file search (`@src/...`).
- **Terminal Drawer & PTY** — Embedded `sh` terminal directly beneath the ACP chat, plus a full terminal thread mode.
- **Files Tree, Code Highlighting & Image Preview** — Lazy-loaded worktree file explorer, lightweight syntax highlighting, and image preview (`.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.ico`, `.svg` with CSP sandboxing).
- **Diff Viewer & PR** — Unified & side-by-side split diffs, commit & merge back to the main repository, automatic worktree cleanup, and **Create PR** integration (via the `gh` CLI).
- **Open in IDE** — Detect and open a worktree or repository directly in Zed, Cursor, VS Code, Windsurf, Antigravity IDE, JetBrains, Sublime Text, or your File Manager.
- **Thread Management & Settings** — Pin, archive, search (`Ctrl/⌘+K`), per-turn checkpoints, usage estimates, and Dark / Light / System themes.

## Prerequisites

- **Go** 1.23+
- **Node.js** 18+ & **npm**
- **Git**
- Optional:
  - **`agy`** CLI on `PATH` (for Antigravity ACP sessions).
  - Authenticated **`gh`** CLI (for the **Create PR** button).
  - IDE CLIs (`code`, `cursor`, `zed`, `windsurf`, `antigravity`, etc.) on `PATH` (for the **Open** button).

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
| `-addr` | `:27480` | HTTP server address and port (e.g., `127.0.0.1:9090`). |
| `-db` | `~/.litecode/litecode.db` | Path to the SQLite database file. |
| `-open` | `false` | Open LiteCode in a maximized standalone browser window and auto-exit when all windows close. |
| `-fullscreen` | `false` | Launch in fullscreen mode (`--start-fullscreen`), implies `-open`. |
| `-keep-alive` | `false` | Keep the server running in the background after GUI windows close (overrides auto-exit). |
| `-auto-exit` | `false` | Automatically exit when all connected browser windows close (even without `-open`). |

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
├── cmd/server/       # HTTP server entry point & startup
├── internal/
│   ├── api/          # HTTP/WS handlers (workspaces, sessions, files, IDE, PR)
│   ├── db/           # SQLite schema & queries
│   ├── git/          # Wrapper for git worktree, status, diff, merge
│   └── pty/          # PTY & ACP (stdio JSON-RPC) process management
├── web/              # React + Vite + TypeScript + Tailwind CSS frontend
├── docs/             # PRD & task checklist
└── Makefile          # Build, run, test, and cross-compile targets
```
