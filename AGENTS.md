# AGENTS.md — LiteCode

You are working on **LiteCode**, a lightweight, single-binary local AI coding orchestrator built with **Go** and **React + Vite**. The primary goal is extreme memory efficiency (**< 40 MB idle RAM**) without Electron or Chromium overhead.

## 1. Project Structure

Strictly follow this folder layout. Do not create top-level directories outside this structure without explicit approval.

```text
LiteCode/
├── AGENTS.md               # Agent rules & constraints (this file)
├── docs/
│   ├── PRD.md              # Feature specifications & MVP scope
│   └── TASKS.md            # Granular implementation checklist
├── Makefile                # Unified build/test commands
├── go.mod                  # Go dependencies
├── cmd/
│   └── server/
│       └── main.go         # Entry point, HTTP server startup, //go:embed for web/dist
├── internal/
│   ├── api/                # HTTP handlers, router (chi), WebSocket/SSE endpoints
│   ├── git/                # os/exec wrappers for git worktree, status, diff, merge
│   ├── pty/                # Agent process lifecycle & PTY streaming (creack/pty)
│   └── db/                 # SQLite connection, migrations, and repository queries
├── web/                    # Frontend SPA (React + Vite + TypeScript + Tailwind CSS)
│   ├── index.html
│   ├── package.json
│   ├── vite.config.ts
│   └── src/
│       ├── components/     # Reusable UI components
│       ├── features/       # Workspace, Session, Terminal, DiffViewer modules
│       ├── hooks/          # Custom hooks (e.g., WebSocket stream)
│       └── types/          # Shared TypeScript interfaces matching Go API payloads
└── mobile/                 # Flutter Android companion app (connects via remote Bearer auth)
```

## 2. Tech Stack & Constraints

- **Backend:** Go + `chi` router, `creack/pty` for agent CLI sessions, `os/exec` for Git operations.
- **Database:** SQLite via pure-Go `modernc.org/sqlite` (CGO-free for clean cross-platform single-binary builds).
- **Frontend:** React + Vite + TypeScript + Tailwind CSS, compiled to `web/dist` and embedded via `//go:embed`.
- **Performance Budgets:**
  - Idle RAM: `< 40 MB` (`< 150 MB` with 3–5 concurrent sessions).
  - Startup time: `< 200 ms` until HTTP UI is ready.
  - Binary size: `< 25 MB` including embedded frontend assets.
- **MVP Non-Goals:**
  - No Electron, Chromium, or webview runtime bundling.
  - No full-featured code editor (users edit manually in their own IDE).
  - No built-in LLM API key or billing management (delegates to system-installed agent CLIs).

## 3. Core Conventions

- **Isolation:** Every session runs in its own `git worktree` (`.litecode/worktrees/<session-id>`) on a dedicated branch; never mutate the user's main working tree directly until explicit merge approval.
- **Process Cleanup:** Always terminate child PTY processes and clean up temporary worktrees/branches when sessions are deleted or closed to prevent memory/process leaks.
- **API & Types:** Keep Go JSON payloads in `internal/api` strictly aligned with TypeScript interfaces in `web/src/types`.
- **Reference Docs:** Consult `docs/PRD.md` for architecture, schema, and endpoints, and track progress in `docs/TASKS.md`.
