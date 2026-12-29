# LiteCode — Implementation Tasks

Checklists derived from [PRD.md](./PRD.md) (Phases 1–4 MVP), [PRODUCTION_ROADMAP.md](./PRODUCTION_ROADMAP.md), and [REMEDIATION_PLAN.md](./REMEDIATION_PLAN.md) (Waves 1–5 Execution Plan).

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

---

## Phase 5: Security, Auth & Secret Hardening (P0)

- [ ] Default `-addr` to `127.0.0.1:27480` unless LAN remote access is explicitly enabled; enforce per-boot `HttpOnly; SameSite=Strict` session cookie + CSRF token and `Sec-Fetch-Site` validation on state-mutating loopback endpoints.
- [ ] Enforce `0700` permissions on `~/.litecode` and `0600` on `litecode.db` (`-wal`/`-shm`); encrypt `custom_providers.api_key`, MCP secrets, and remote tokens via OS Keychain or AES-256-GCM.
- [ ] Replace single static `_remote_auth_token` with a `paired_devices` table (hashed per-device tokens, expiry, individual revocation) and add exponential rate limiting on failed Bearer auth attempts.
- [ ] Verify Ed25519 cryptographic signatures (`checksums.txt.sig`) in `internal/api/update.go` before applying self-updates or `pkexec` installs.
- [ ] Add optional OS process sandboxing (`bubblewrap`/`Landlock` on Linux, `sandbox-exec` on macOS), configurable sensitive-path/command guardrails (`.env*`, `~/.ssh`, `git push --force`), and a per-session Permission Audit Log.

## Phase 6: Git Workflow Safety, Checkpoints & Bootstrap (P1)

- [ ] Add pre-merge dirty-tree check and zero-touch conflict detection (`git merge-tree --write-tree`) before modifying the main `repoPath`, plus merge strategy selection (Squash, Rebase/FF, Merge Commit).
- [ ] Add one-click worktree rebase onto target branch and guided agent conflict-resolution flow instead of hard `409 Conflict` aborts.
- [ ] Replace blind `git add -A` on merge with selective per-file and per-hunk staging/discard in `DiffViewer` (with large-binary and secret warnings).
- [ ] Implement lightweight server-side Git turn checkpoints (`git write-tree` -> `refs/litecode/checkpoints/<session-id>/<turn>`) for atomic chat + filesystem rollback.
- [ ] Add an automated Worktree Garbage Collector (detect/prune orphaned `.litecode/worktrees/*` and merged branches) and `.litecode.json` worktree bootstrap hooks (`copyIgnoredFiles`, `symlinkDirs`, `postCreateCommand`).

## Phase 7: Storage Lifecycle, Concurrency & Memory Bounds (P2)

- [ ] Configure SQLite `PRAGMA busy_timeout = 5000`, `PRAGMA synchronous = NORMAL`, and periodic WAL truncation checkpoints.
- [ ] Compact streaming `session_events` deltas into finalized turn records upon turn completion, add cursor pagination (`?after_id=&before_id=&limit=`), and virtualize long transcripts in `AcpChatPanel`.
- [ ] Migrate SQLite schema upgrades to transactional `PRAGMA user_version` migrations with automatic pre-migration `VACUUM INTO` backups, Markdown/JSON thread export, and orphaned attachment cleanup.
- [ ] Add monotonic `seq` IDs + `?since_seq=` WebSocket delta replay on reconnect and enforce concurrency/resource quotas (`maxConcurrentRunningSessions`, `maxSubagentDepth`, per-session token/timeout circuit breakers).

## Phase 8: Observability, CI Quality Gates & Cross-Platform Parity (P3)

- [ ] Adopt stdlib `log/slog` with secret redaction, in-memory log ring buffer, and `GET /api/diagnostics` support bundle export.
- [ ] Persist exact turn/model/sub-agent token and cost telemetry in a `session_usage` SQLite table with workspace cost summaries.
- [ ] Expand `.github/workflows/ci.yml` to a Linux/macOS/Windows matrix, add Playwright E2E smoke tests, and enforce an automated CI Performance Budget Gate (`< 25 MB` binary, `< 40 MB` idle RSS, `< 200 ms` startup).
- [ ] Add macOS (`WKWebView` `.app`/`.dmg` + `launchd`) and Windows (`WebView2` + Task Scheduler/Registry) desktop wrapper, code signing/notarization, and autostart parity.

## Phase 9: Workflow Verification & Mobile Companion Polish (P4)

- [ ] Add per-workspace pre-merge Verification Command runner (e.g., unit tests/linter inside the worktree) and live GitHub/GitLab PR CI status polling with one-click **"Fix Failing CI"** agent prompts.
- [ ] Add reusable prompt templates and cross-provider project rules (`AGENTS.md` / `CLAUDE.md`) inspection + full keyboard/ARIA accessibility polish.
- [ ] Upgrade `mobile/` with `flutter_secure_storage` + biometric lock, actionable background permission approval notifications, offline prompt queue with `since_seq` sync, and automated signed `.apk`/`.aab` release artifacts.
