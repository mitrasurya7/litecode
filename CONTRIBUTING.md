# Contributing to LiteCode

Thanks for wanting to contribute! 🚀 This project is a lightweight, single-binary
local orchestrator for AI coding agents. Before you start, please read the
[README](README.md) and [AGENTS.md](AGENTS.md) — they describe the architecture,
performance budgets, and conventions we care about.

---

## Getting Started

### Prerequisites

- **Go** 1.26+ (plus a C compiler like `gcc` or `clang` to run `make test` with `-race`)
- **Node.js** 20.19+ or 22+ & **npm** (CI runs on Node 22)
- **Git**
- Optional:
  - Agent CLIs (`agy`, `claude`, `codex`) and the `gh` CLI for PR features.
  - **Flutter** SDK if working on `mobile/`.
  - `libgtk-3-0` & `libwebkit2gtk-4.1-0` dev headers on Linux if building the optional `cmd/desktop` Wails wrapper.

### First-time setup

```bash
git clone <your-fork-url>
cd LiteCode

# Install frontend dependencies and build web/dist (required before `go run` / `go test`)
npm --prefix web ci
make web

# Start the Go server
make run
```

Open `http://localhost:27480`. For frontend hot-reload, run Vite in a separate
terminal (it proxies `/api` and WebSocket requests to `:27480`):

```bash
npm --prefix web run dev   # http://localhost:5173
```

> **Mobile app:** the Flutter companion lives in `mobile/`. See
> [mobile/README.md](mobile/README.md) for setup.

---

## How to Contribute

1. **Pick or open an issue** — let's agree on the direction before writing a lot of code.
2. **Fork & branch** from `main`:
   ```bash
   git checkout -b feat/your-feature
   ```
3. **Make your change** — follow the [conventions](#conventions--guidelines) below.
4. **Test** — run the checks in [Testing](#testing--verification).
5. **Commit with a clear message**, then open a pull request against `main`.

### Pull Request Checklist

- [ ] Branch is based on the latest `main`.
- [ ] Change matches an open issue or is clearly motivated in the PR description.
- [ ] Backend, frontend, and mobile changes keep JSON payloads aligned (see [API alignment](#api--types)).
- [ ] Performance budgets (RAM / startup / binary size) are not regressed.
- [ ] Frontend builds (`make web`) and Go tests pass (`make test`).
- [ ] CHANGELOG / docs updated if the change is user-visible.

---

## Testing & Verification

Because `web/embed.go` embeds `web/dist` at compile time (`//go:embed all:dist`),
always build the frontend before running Go tests on a clean checkout:

```bash
# 1. Install deps (first time / lockfile changes) & build the frontend (tsc + vite)
npm --prefix web ci
make web

# 2. Run all Go tests with the race detector (requires CGO / C compiler)
make test

# 3. Build a native CGO-free single binary
make build
```

If your change touches `mobile/` or remote API payloads used by the companion app,
also verify the Flutter project (`cd mobile && flutter analyze && flutter test`).

CI (see `.github/workflows/ci.yml`) runs on every PR against `main` and mirrors
steps 1–3, so what passes locally should pass there.

---

## Conventions & Guidelines

### Project Structure

Strictly follow the layout in [AGENTS.md](AGENTS.md). Do not create new
top-level directories outside that structure without discussing it first.

### Tech Stack

- **Backend:** Go + `chi` router, `creack/pty` for agent CLI sessions, `os/exec` for Git.
- **Database:** SQLite via pure-Go `modernc.org/sqlite` (CGO-free). **Never** introduce CGO-dependent SQLite drivers.
- **Frontend:** React + Vite + TypeScript + Tailwind CSS.
- **Mobile:** Flutter (Android companion app).

### API & Types

Keep Go JSON payloads in `internal/api` strictly aligned with the TypeScript
interfaces in `web/src/types`. If you change an API shape, update both sides in
the same PR and ensure backwards compatibility (or matching updates in `mobile/`)
for endpoints consumed by the Flutter companion app.

### Performance Budgets

LiteCode's whole point is being lightweight. Please keep these in mind:

- Idle RAM: `< 40 MB` (`< 150 MB` with 3–5 concurrent sessions).
- Startup time: `< 200 ms` until the HTTP UI is ready.
- Binary size: `< 25 MB` including embedded frontend assets.

Keep `cmd/server` pure-Go (`CGO_ENABLED=0`), avoid heavy dependencies or
unbounded memory growth, and never bundle Electron/Chromium (the optional
`cmd/desktop` wrapper relies solely on the OS system WebKitGTK webview).

### Session Modes & Resource Cleanup

Sessions can run in **Local Mode** (directly in the workspace, including non-git
folders) or **Worktree Mode** (isolated in `.litecode/worktrees/<session-id>` on
a dedicated branch). Do not assume every session has a git worktree. Always
terminate child PTY/agent processes on session close or deletion, and clean up
temporary worktrees/branches for worktree-backed sessions to prevent leaks.

### Code Style

- **Go:** run `gofmt` / `go vet ./...` before committing.
- **TypeScript/React:** keep types tight and follow the existing component patterns.
- Keep diffs focused — one logical change per PR.

### Commits

Use clear, conventional commit messages (e.g. `feat:`, `fix:`, `refactor:`,
`docs:`). Reference the issue number where applicable.

---

## Reporting Bugs & Feature Requests

Please open an issue with:

- A clear title and description.
- Steps to reproduce (for bugs) and the expected vs. actual behavior.
- Environment info: OS, Go/Node versions, and which agent CLIs are installed.

---

## Reporting Security Issues

**Do not open a public GitHub issue for security vulnerabilities** (e.g. command
injection, path traversal, or remote Bearer auth bypass). Please report them
privately via GitHub's **Report a vulnerability** tab (Private Vulnerability
Reporting) on the repository's **Security** page so we can coordinate a fix
before disclosure.

---

## Code of Conduct

Be kind and constructive. Harassment, trolling, and personal attacks are not
welcome in any form. Project maintainers may remove or block anyone violating
this standard.

---

## License

By contributing, you agree that your contributions are licensed under the
[MIT License](LICENSE).
