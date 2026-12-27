# Contributing to LiteCode

Thanks for wanting to contribute! 🚀 This project is a lightweight, single-binary
local orchestrator for AI coding agents. Before you start, please read the
[README](README.md) and [AGENTS.md](AGENTS.md) — they describe the architecture,
performance budgets, and conventions we care about.

---

## Getting Started

### Prerequisites

- **Go** 1.26+
- **Node.js** 18+ & **npm**
- **Git**
- Optional: agent CLIs (`agy`, `claude`, `codex`) and the `gh` CLI for PR features.

### First-time setup

```bash
git clone <your-fork-url>
cd litecode

# Build the frontend once (required before `make run`)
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
3. **Make your change** — follow the [conventions](#conventions-and-guidelines) below.
4. **Test** — run the checks in [Testing](#testing-and-verification).
5. **Commit with a clear message**, then open a pull request against `main`.

### Pull Request Checklist

- [ ] Branch is based on the latest `main`.
- [ ] Change matches an open issue or is clearly motivated in the PR description.
- [ ] Backend + frontend changes keep the JSON API aligned (see [API alignment](#api-and-types)).
- [ ] Performance budgets (RAM / startup / binary size) are not regressed.
- [ ] Tests pass locally (`make test`) and the frontend builds (`npm --prefix web run build`).
- [ ] CHANGELOG / docs updated if the change is user-visible.

---

## Testing & Verification

```bash
# Run all Go tests with the race detector
make test

# Build the frontend (type-check + bundle)
npm --prefix web run build

# Build a native single binary
make build
```

CI (see `.github/workflows/ci.yml`) runs on every PR against `main` and mirrors
these steps, so what passes locally should pass there.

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
the same PR.

### Performance Budgets

LiteCode's whole point is being lightweight. Please keep these in mind:

- Idle RAM: `< 40 MB` (`< 150 MB` with 3–5 concurrent sessions).
- Startup time: `< 200 ms` until the HTTP UI is ready.
- Binary size: `< 25 MB` including embedded frontend assets.

Avoid heavy dependencies, unbounded memory growth, and anything that pulls in a
webview runtime.

### Process & Resource Cleanup

Every session runs in its own `git worktree`
(`.litecode/worktrees/<session-id>`). Always terminate child PTY processes and
clean up temporary worktrees/branches when sessions are deleted or closed to
avoid process and memory leaks.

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

## Code of Conduct

Be kind and constructive. Harassment, trolling, and personal attacks are not
welcome in any form. Project maintainers may remove or block anyone violating
this standard.

---

## License

By contributing, you agree that your contributions are licensed under the
[MIT License](LICENSE).