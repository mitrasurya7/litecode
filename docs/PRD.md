# PRD: LiteCode (Lightweight AI Coding Orchestrator)

| Field | Value |
| --- | --- |
| **Version** | 1.0 (MVP) |
| **Target Platforms** | Linux (Pop!_OS / Ubuntu), macOS, Windows (single binary) |
| **Core Tech Stack** | Go (Backend & Server), React + Vite + TypeScript (Frontend), SQLite (Pure Go via `modernc.org/sqlite`) |

## 1. Product Vision & Goals

Build a local AI coding agent orchestrator that offers core functionality similar to T3 Code (multi-session management, `git worktree` isolation, and visual diff review), while **drastically reducing RAM usage** by replacing the Node.js + Electron runtime with a single Go binary serving a local web UI.

### Performance Targets

- **RAM Usage (Go Backend):** < 40 MB at idle, < 150 MB when running 3–5 parallel agent sessions.
- **Startup Time:** < 200 ms from execution until the UI is ready in the browser.
- **Binary Size:** < 25 MB (including embedded React frontend assets).

## 2. System Architecture

The application runs as a local HTTP/WebSocket server (single binary) with no bundled Chromium overhead:

1. **Core Backend (Go)**
   - Serves REST and WebSocket/SSE APIs to the browser.
   - Manages child processes / AI agent CLIs (e.g., Claude Code, OpenCode, or other ACP binaries) using `creack/pty` for real-time terminal interaction.
   - Executes Git commands via `os/exec` for branch and worktree isolation.
2. **Frontend (React + Vite)**
   - Built into static assets (`web/dist/`) and embedded directly into the Go binary using `//go:embed`.
   - Accessed in the user's browser at `http://localhost:8080` (or a custom port).
3. **Local Storage (SQLite)**
   - Uses `modernc.org/sqlite` (CGO-free) to store workspaces, prompt/session history, and agent runner configurations.

## 3. Core Features (MVP Scope)

### 3.1 Workspace & Git Worktree Management

- **Repository Registration:** Add local Git repository folder paths.
- **Automatic Session Isolation:** Starting a new task/session creates a new `git worktree` in a separate directory (`.litecode/worktrees/<session-id>`) on a new branch, keeping the user's main working directory clean.
- **Worktree Cleanup:** One-click removal of temporary worktrees and branches after a task is completed or merged.

### 3.2 Multi-Agent Orchestration & PTY Streaming

- **Runner Configuration:** Register system-installed agent CLI commands (e.g., `opencode`, `agy`, or custom commands).
- **Real-time Terminal / Chat Stream:** Stream agent I/O in real time over WebSocket/SSE with ANSI color or markdown rendering.
- **Parallel Execution:** Run multiple agent sessions across different repositories/features concurrently using goroutines without blocking one another.

### 3.3 Visual Diff Review & Approval Gate

- **Side-by-Side / Unified Diff Viewer:** Visually display file changes made inside the session's worktree (`git diff`).
- **Selective Accept / Reject:** Review changes before clicking **Apply/Merge** to the target branch or **Discard** to revert.

## 4. API Design & Data Contract

### 4.1 Database Schema (SQLite)

```sql
CREATE TABLE workspaces (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    repo_path TEXT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE sessions (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    title TEXT,
    branch_name TEXT NOT NULL,
    worktree_path TEXT NOT NULL,
    agent_command TEXT NOT NULL,
    status TEXT CHECK(status IN ('running', 'idle', 'completed', 'error')),
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY(workspace_id) REFERENCES workspaces(id)
);
```

### 4.2 Core Endpoints

| Method | Endpoint | Description |
| --- | --- | --- |
| `GET` | `/api/workspaces` | List registered repositories. |
| `POST` | `/api/workspaces` | Register a new local Git repository. |
| `POST` | `/api/sessions` | Create a `git worktree` and launch the agent process. |
| `GET` | `/api/sessions/:id/stream` | Stream agent PTY input/output via WebSocket/SSE. |
| `GET` | `/api/sessions/:id/diff` | Retrieve the latest `git diff` from the session's worktree. |
| `POST` | `/api/sessions/:id/merge` | Commit and merge worktree changes into the target branch. |
| `DELETE` | `/api/sessions/:id` | Terminate the agent process and remove the worktree. |

## 5. Development Roadmap

- **Phase 1: Foundation & Process Manager (Week 1)**
  - Set up Go project, `chi` router, and `modernc.org/sqlite`.
  - Implement `os/exec` wrappers for Git (`worktree add/remove`, `status`, `diff`).
  - Run a single agent CLI via `creack/pty` and stream output over WebSocket.
- **Phase 2: Lightweight Frontend & Embed (Week 2)**
  - Set up React + Vite + TypeScript + Tailwind CSS in `web/`.
  - Build workspace list page, integrated terminal/chat panel (`xterm.js` or markdown renderer), and `//go:embed` integration.
- **Phase 3: Visual Diff & Approval (Week 3)**
  - Integrate frontend diff viewer (`@git-diff-view/react` or `react-diff-viewer`).
  - Implement the **Review -> Merge / Discard** workflow.
- **Phase 4: Polish & Multi-Session (Week 4)**
  - Add desktop notifications or browser tab status indicators when an agent finishes.
  - Optimize memory/process cleanup on session close and build cross-platform single binaries.

## 6. Constraints (Non-Goals for MVP)

- **No** bundled Chromium/Electron runtime.
- **Not** replacing manual code editors (users continue using Zed, VS Code, etc. for manual edits).
- **No** built-in LLM API key or billing management (uses CLIs/routers already configured in the user's environment).
