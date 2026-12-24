# LiteCode — MVP Implementation Tasks

Checklist derived from [PRD.md](./PRD.md).

## Phase 1: Foundation & Process Manager

- [x] Initialize `go.mod`, `Makefile`, and base directory layout (`cmd/server`, `internal/{api,git,pty,db}`).
- [x] Set up SQLite connection and schema migrations (`workspaces`, `sessions`) using `modernc.org/sqlite`.
- [x] Implement `internal/git` wrappers (`worktree add/remove`, `status`, `diff`, `merge`).
- [x] Implement `internal/pty` manager with `creack/pty` for spawning, reading/writing, and terminating agent CLIs.
- [x] Implement `internal/api` with `chi` router: workspace CRUD, session lifecycle, and WebSocket/SSE PTY stream.

## Phase 2: Lightweight Frontend & Embed

- [x] Scaffold React + Vite + TypeScript + Tailwind CSS in `web/`.
- [x] Define shared API TypeScript interfaces in `web/src/types`.
- [x] Build workspace list and repository registration UI.
- [x] Build session creation and real-time terminal/chat panel (`xterm.js` or markdown renderer) with WebSocket hook.
- [x] Embed `web/dist` into `cmd/server/main.go` using `//go:embed` and verify single-binary serving.

## Phase 3: Visual Diff & Approval Gate

- [x] Expose `GET /api/sessions/:id/diff` and `POST /api/sessions/:id/merge` with proper error handling.
- [x] Integrate diff viewer component (`@git-diff-view/react` or `react-diff-viewer`) in `web/src/features`.
- [x] Wire up **Review -> Apply/Merge** and **Discard** actions with worktree/branch cleanup.

## Phase 4: Polish & Multi-Session

- [x] Verify parallel multi-session execution across multiple repositories without blocking.
- [x] Add browser tab status indicators / desktop notifications on agent completion or error.
- [x] Profile RAM usage (< 40 MB idle, < 150 MB active), startup time (< 200 ms), and binary size (< 25 MB).
- [x] Add cross-platform build targets (Linux, macOS, Windows) in `Makefile`.
