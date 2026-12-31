# LiteCode — Production-Grade Roadmap & Feature Specification

| Field | Value |
| --- | --- |
| **Baseline Version** | `v0.1.9` (Post-MVP) |
| **Status** | Proposed Production Hardening & Feature Roadmap |
| **Core Budgets** | `< 40 MB` idle RAM (`< 150 MB` active), `< 200 ms` startup, `< 25 MB` single CGO-free server binary |

## 1. Current State Summary (`v0.1.9`)

LiteCode has already moved well beyond the initial 4-week MVP defined in [PRD.md](./PRD.md):

- **Multi-Provider Runtime:** Streaming ACP (`agy`, `opencode`, `omp`), Claude Code, Codex, and OpenAI-compatible custom providers (`internal/pty/`).
- **Isolation & Orchestration:** Local mode, isolated `git worktree` sessions, multi-repo subfolder discovery, sub-agent spawning (`litecode` MCP), `/btw` sidechat, and standalone Research mode.
- **Workspace Tooling:** Split/unified diff viewer, `gh`/`glab` PR/MR creation, inline file viewer/editor, image preview, live CDP browser preview (`litecode_browser`), multi-tab PTY drawer, and local Whisper/Piper voice.
- **Distribution & Companion:** Remote Bearer auth + Tailscale Serve, Flutter Android companion app (`mobile/`), Wails WebKit2GTK Linux desktop wrapper (`cmd/desktop`), and GitHub Releases SHA-256 self-updater.

To elevate LiteCode from a fast local power-user tool to a **production-grade** daily driver suitable for sensitive codebases, long-running multi-agent workloads, and reliable remote/mobile operation, the gaps below must be addressed without violating the `< 40 MB` RAM and `< 25 MB` binary budgets.

---

## 2. Production Gap Analysis & Feature Specs

### P0 — Security, Auth & Secret Hardening (Critical)

#### 2.1 Loopback Auth, Default Bind & CSRF Protection
- **Current Gap:** `cmd/server/main.go` defaults `-addr` to `:27480` (all interfaces), and `allowLocalOrigin` (`internal/api/server.go`) permits requests when the `Origin` header is empty. Any local process on a shared host—or cross-site form/navigation request without a validated CSRF token—can invoke loopback endpoints (`POST /api/sessions`, `PUT /api/sessions/{id}/file`, `POST /api/sessions/{id}/shell`) without authentication.
- **Production Feature:**
  - Default `-addr` to `127.0.0.1:27480` and bind `0.0.0.0` only when LAN Remote Pairing is explicitly enabled.
  - Issue a per-boot cryptographic session cookie (`HttpOnly; SameSite=Strict`) + `X-LiteCode-CSRF` header check on all state-mutating (`/api/*` non-`GET` and WebSocket upgrade) loopback requests.
  - Reject cross-site browser requests via `Sec-Fetch-Site` validation (`same-origin` / `none` only).

#### 2.2 Secrets Encryption at Rest & Strict File Permissions
- **Current Gap:** `~/.litecode/` (`0755`) and `litecode.db` store `custom_providers.api_key`, `mcp_servers.env_json` / `headers_json`, and `_remote_auth_token` in plaintext SQLite columns (`internal/db/db.go`, `internal/api/remote.go`).
- **Production Feature:**
  - Enforce `0700` on `~/.litecode` (and attachments/accounts directories) and `0600` on `litecode.db`, `-wal`, and `-shm` files at startup.
  - Encrypt sensitive fields (`api_key`, MCP env/header secrets, remote tokens) using OS keychain integration (Linux Secret Service, macOS Keychain, Windows DPAPI) with an AES-256-GCM master-key fallback.
  - Mask secret environment variables in tool-call logs, error payloads, and diagnostics exports.

#### 2.3 Scoped Multi-Device Remote Auth & Rate Limiting
- **Current Gap:** Remote access shares a single static `_remote_auth_token` across all paired devices with no expiry, no per-device revocation, and no brute-force rate limiting (`internal/api/remote.go`).
- **Production Feature:**
  - Replace the single token with a `paired_devices` table (`id`, `device_name`, `token_hash` via SHA-256, `scopes`, `last_seen_at`, `expires_at`) so tokens are never stored raw and individual phones/tablets can be revoked from **Settings → Remote**.
  - Add per-IP exponential backoff / token-bucket rate limiting on `401 Unauthorized` responses and audit log entries for remote pairings.

#### 2.4 Optional OS Process Sandboxing & Path Guardrails for Agents
- **Current Gap:** Agent child processes in Local Mode or auto-approve mode execute with full user privileges (able to read `~/.ssh`, `~/.aws`, or mutate files outside the active worktree).
- **Production Feature:**
  - Optional lightweight OS sandbox wrapper for agent CLIs (`Landlock` / `bubblewrap` on Linux, `sandbox-exec` on macOS) restricting filesystem writes to `worktree_path` and `/tmp`.
  - Configurable workspace path & command guardrails (e.g., always prompt before touching `.env*`, CI workflows, `git push --force`, or `rm -rf`) plus an immutable **Permission Audit Log** per session.

---

### P1 — Git Workflow Safety, Conflict Resolution & Checkpoints

#### 2.5 Pre-Merge Conflict Check (`git merge-tree`) & Guided Conflict Resolution
- **Current Gap:** `git.CommitAndMerge` (`internal/git/git.go`) runs `git add -A` in the worktree and `git merge --no-edit` directly inside the user's main `repoPath`, aborting with `409 Conflict` if `main` has diverged or has dirty uncommitted files.
- **Production Feature:**
  - **Pre-flight Validation:** Check target `repoPath` cleanliness and run zero-touch conflict detection (`git merge-tree --write-tree`) before modifying the main working tree.
  - **One-Click Rebase & Agent Conflict Assist:** Allow rebasing the session branch onto the latest target branch inside the isolated worktree—and optionally send conflict hunks directly to the session agent to resolve and verify before merging.
  - **Merge Strategy Selector:** Support **Squash & Merge**, **Rebase & Fast-Forward**, or **Merge Commit** per workspace/merge dialog.

#### 2.6 Selective File & Hunk Staging / Discard
- **Current Gap:** `CommitAndMerge` stages everything via `git add -A`, risking accidental commits of scratch scripts, debug logs, or untracked artifacts.
- **Production Feature:**
  - Interactive per-file and per-hunk stage/unstage/discard controls in `DiffViewer` backed by `git apply --cached` / `git checkout --`.
  - Respect a built-in safety warning when staging large binaries (`> 5 MB`) or suspected secrets/dotenv files.

#### 2.7 Server-Side Git Turn Checkpoints & Orphan Worktree Garbage Collector
- **Current Gap:** Rewinding a conversation turn does not atomically restore filesystem edits using lightweight server-side Git objects, and interrupted sessions or moved repos can leave orphaned `.litecode/worktrees/<id>` directories and stale `litecode/*` branches.
- **Production Feature:**
  - Snapshot the worktree before every user turn via `git write-tree` + `refs/litecode/checkpoints/<session-id>/<turn>` (`< 5 ms`, zero working-tree pollution) enabling one-click **Rewind Chat & Restore Files to Turn N**.
  - Background **Worktree Garbage Collector** & UI health panel to detect and prune orphaned worktrees, broken `.git` links, and already-merged session branches.

#### 2.8 Worktree Environment Bootstrap Hooks (`.litecode.json`)
- **Current Gap:** New `git worktree` directories miss gitignored files (`.env.local`) and local dependency caches (`node_modules`), requiring manual terminal setup per thread.
- **Production Feature:**
  - Per-workspace `.litecode.json` (or Workspace Settings UI) supporting `copyIgnoredFiles` (e.g., `[".env", ".env.local"]`), `symlinkDirs`, and `postCreateCommand` (e.g., `pnpm install --prefer-offline`) with live setup status in the thread header.

---

### P2 — Database Lifecycle, Scalability & Resource Budgets

#### 2.9 Event Compaction, Cursor Pagination & SQLite Tuning
- **Current Gap:** `AppendSessionEvent` (`internal/db/db.go`) persists every streaming chunk as a separate row in `session_events`, and `ListSessionEvents` loads all rows into memory at once without pagination. SQLite is also opened without `PRAGMA busy_timeout`.
- **Production Feature:**
  - Configure `PRAGMA busy_timeout = 5000`, `PRAGMA synchronous = NORMAL`, and periodic `PRAGMA wal_checkpoint(TRUNCATE)`.
  - **Turn Event Compaction:** Coalesce streaming text/thinking deltas into single finalized turn records upon turn completion (cutting `session_events` row count and DB size by > 90%).
  - **Cursor Pagination:** Add `?before_id=&after_id=&limit=` to `GET /api/sessions/{id}/events` and virtualize long chat transcripts in `AcpChatPanel` to keep backend + browser memory flat on 500+ turn threads.

#### 2.10 Versioned DB Migrations, Backup/Restore & Thread Export
- **Current Gap:** Schema upgrades use ad-hoc `PRAGMA table_info` checks (`internal/db/db.go`) without version tracking, rollback safety, or user-facing backup/export tools.
- **Production Feature:**
  - Transactional migration runner keyed on `PRAGMA user_version` that automatically creates a timestamped backup (`litecode.db.bak-v<N>`) via SQLite `VACUUM INTO` before applying schema changes.
  - Thread export to Markdown / JSON (`GET /api/sessions/{id}/export`) and full workspace/settings backup & restore from CLI (`litecode -backup`) and Settings UI.
  - Automatic cleanup of unreferenced uploaded files in `~/.litecode/attachments` when sessions are deleted.

#### 2.11 WebSocket Delta Reconnect & Sub-Agent Concurrency Quotas
- **Current Gap:** Dropping a Wi-Fi/Tailscale connection forces full history reload instead of delta replay, and recursive `litecode_spawn_subagent` calls have no concurrency or depth ceiling.
- **Production Feature:**
  - Monotonic `seq` event IDs on `/api/sessions/{id}/stream` supporting `?since_seq=<N>` delta catch-up on reconnect + server ping/pong heartbeats.
  - Configurable guardrails: `maxConcurrentRunningSessions` (default `5`), `maxSubagentDepth` (default `2`), and per-session timeout / token budget circuit-breakers so runaway loops never exceed the `< 150 MB` active RAM target.

---

### P3 — Observability, Quality Gates, Signed Updates & Cross-Platform Parity

#### 2.12 Structured Logging (`log/slog`), Deep Health Check & Usage Ledger
- **Current Gap:** Server logs use plain `log.Printf`, `/api/health` returns static JSON without checking SQLite or child processes, and token/cost usage is not persisted across sessions.
- **Production Feature:**
  - Stdlib `log/slog` structured logger with an in-memory bounded ring buffer (`256 KB`) and one-click **Download Diagnostics Bundle** (`GET /api/diagnostics` — redacted config, Go memstats/RSS, SQLite integrity & WAL size, active PTY/ACP process tree, detected Git/agent CLI versions).
  - Persistent `session_usage` SQLite table recording exact prompt/completion/cached tokens, execution duration, and estimated cost per turn, model, sub-agent, and workspace.

#### 2.13 Cryptographically Signed Self-Updates & Release Provenance
- **Current Gap:** `internal/api/update.go` verifies SHA-256 against `checksums.txt` fetched from the same GitHub Release origin (including before elevated `pkexec` installs on Linux) without verifying a cryptographic signature pinned in the binary.
- **Production Feature:**
  - Embed a public **Ed25519** release signing key (`crypto/ed25519` in Go stdlib — zero external dependencies) in the binary and verify `checksums.txt.sig` before applying any self-update or `pkexec` elevation.
  - Add GitHub Artifact Attestations / Cosign provenance, macOS code signing + notarization, and Windows Authenticode signing to `.github/workflows/release.yml`.

#### 2.14 CI Performance Budget Gate & Automated E2E Suite
- **Current Gap:** `.github/workflows/ci.yml` runs unit tests and `vite build` on Ubuntu only; there are no frontend tests, Playwright E2E flows, or automated checks enforcing the `< 25 MB` binary / `< 40 MB` idle RSS / `< 200 ms` startup budgets.
- **Production Feature:**
  - Multi-OS CI test matrix (`ubuntu-latest`, `macos-latest`, `windows-latest`).
  - Automated **Performance Budget Gate** script in CI measuring stripped binary size (`< 25 MB`), cold startup to `/api/health` (`< 200 ms`), and idle RSS (`< 40 MB`), failing PRs on regression.
  - Playwright E2E smoke suite covering workspace registration, isolated worktree creation, mock ACP chat turn + approval prompt, diff review, merge, and cleanup.

#### 2.15 macOS & Windows Desktop Wrapper + Autostart Parity
- **Current Gap:** Native desktop packaging (`cmd/desktop`) and `-install-autostart` (`cmd/server/autostart.go`) currently target Linux (`WebKit2GTK` / `.deb` / `systemd`).
- **Production Feature:**
  - macOS native `WKWebView` `.app` bundle / `.dmg` + Homebrew tap and `launchd` (`~/Library/LaunchAgents`) autostart support.
  - Windows native `WebView2` desktop executable / Winget manifest and Task Scheduler / Registry autostart support.

---

### P4 — Developer Workflow & Mobile Companion Polish

#### 2.16 Pre-Merge Verification Gate & CI Check Feedback Loop
- **Production Feature:**
  - Per-workspace **Verification Command** (e.g., `go test ./... && npm --prefix web run build`) runnable in one click—or automatically inside the session worktree—before unlocking **Merge**.
  - Live GitHub Actions / GitLab CI check status polling on threads with open PRs/MRs, with a one-click **"Fix Failing CI Logs"** action that pipes failed job logs directly into the agent session.

#### 2.17 Prompt Templates, Shared Project Rules & Keyboard-First UX
- **Production Feature:**
  - Reusable workspace/global prompt templates (saved slash commands) and unified `AGENTS.md` / `.cursorrules` / `CLAUDE.md` rule inspector so all configured providers follow consistent project rules.
  - Full keyboard accessibility audit (ARIA roles, focus traps in modals, customizable keybindings for Approve/Deny/Diff/Merge/Terminal toggle).

#### 2.18 Mobile Companion Production Readiness (`mobile/`)
- **Production Feature:**
  - Real-time background notifications (via WebSocket foreground service or optional push relay) with actionable **Allow / Deny** buttons when an agent requests tool permission.
  - Biometric / OS secure-enclave storage (`flutter_secure_storage`) for paired server tokens, offline prompt queue with `?since_seq` delta sync, mobile side-by-side/unified diff approval, and automated signed Android `.apk` / `.aab` artifacts in `.github/workflows/release.yml`.

---

## 3. Recommended Rollout Order

| Phase | Focus | Key Deliverables | Budget Impact |
| --- | --- | --- | --- |
| **Phase 5** | **Security & Secret Hardening (P0)** | Loopback `127.0.0.1` default + CSRF cookie, `0600` perms + encrypted secrets, scoped multi-device tokens + rate limit, Ed25519 signed updates | `+0 MB` (Go stdlib `crypto/*`) |
| **Phase 6** | **Git Safety & Checkpoints (P1)** | `git merge-tree` pre-check, rebase/conflict-assist, file/hunk staging, Git `write-tree` turn checkpoints, worktree GC & `.litecode.json` hooks | `+0 MB` (`git` plumbing) |
| **Phase 7** | **Storage & Resource Scaling (P2)** | SQLite `busy_timeout` + event delta compaction + cursor pagination, `user_version` migrations + `VACUUM INTO` backup, WS `since_seq` + sub-agent quotas | **Reduces** active RAM & DB size |
| **Phase 8** | **Observability, CI Budgets & Cross-OS (P3)** | `log/slog` + diagnostics bundle, `session_usage` cost ledger, CI perf-budget gate + Playwright E2E, macOS/Windows desktop & autostart parity | `< +0.5 MB` binary |
| **Phase 9** | **Workflow Automation & Mobile Polish (P4)** | Pre-merge test verification gate, PR CI failure auto-fix loop, mobile secure storage + actionable approval notifications + CI APK release | Server unchanged |
