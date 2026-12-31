# LiteCode — Production Remediation & Implementation Plan

| Field | Value |
| --- | --- |
| **Target Baseline** | `v0.1.9` → `v0.2.0` (Production-Grade Hardening) |
| **Reference Specs** | [PRODUCTION_ROADMAP.md](./PRODUCTION_ROADMAP.md) · [TASKS.md](./TASKS.md) |
| **Engineering Constraints** | **Zero new heavy dependencies** (`go.mod` CGO-free), `< 40 MB` idle RAM, `< 200 ms` startup, `< 25 MB` single binary |

---

## 1. Guiding Principles & Risk Mitigations

1. **Stdlib-First Minimalism:** All cryptography (`crypto/aes`, `crypto/cipher`, `crypto/ed25519`, `crypto/sha256`, `crypto/hmac`), structured logging (`log/slog`), and rate-limiting use the Go standard library (`+0 MB` dependency bloat).
2. **Backwards-Compatible Data Upgrades:**
   - Encrypted SQLite values use a versioned prefix (`enc:v1:<base64>`) so existing plaintext keys migrate seamlessly on startup without breaking active setups.
   - Loopback CSRF hardening pairs browser cookie/header checks with a `0600` local runtime token (`~/.litecode/runtime.token`) so local CLI invocations (`litecode -pair`) continue talking to a running server instance without `403` regressions.
   - Turn checkpoints use a temporary `GIT_INDEX_FILE` before `git write-tree` so snapshotting untracked/modified files never corrupts the user's real staging index in the worktree.
3. **Disjoint Workstreams:** Work is sliced into **5 sequential waves** (with parallelizable sub-tracks inside each wave that touch non-overlapping files).

---

## 2. Wave-by-Wave Implementation Plan

### Wave 1 — P0 Security, Secret Encryption & Signed Updates (Phase 5)

**Goal:** Eliminate unauthenticated loopback CSRF/cross-user access, plaintext secret storage, shared unrevocable remote tokens, and unsigned binary self-updates.

#### 1.1 Loopback Bind, CSRF & Runtime CLI Token
- **Files:** `cmd/server/main.go`, `internal/api/server.go`, `internal/api/remote.go`, `internal/api/csrf.go` *(new)*, `web/src/api.ts`
- **Changes:**
  - Change `-addr` default in `cmd/server/main.go` from `:27480` to `127.0.0.1:27480` (Tailscale Serve proxies to `127.0.0.1` natively; LAN Wi-Fi binds `0.0.0.0` only when explicitly requested via `-addr :27480` or `-lan`).
  - At boot, generate a 32-byte per-boot secret:
    - Set `HttpOnly; SameSite=Strict` cookie `__lc_boot` on SPA document loads + expose CSRF token via `GET /api/auth/csrf` (or meta tag injection).
    - Write `~/.litecode/runtime.token` (`0600`) for local CLI subcommands (`runPairingCLI` sends `X-LiteCode-Local-Token`).
  - Enforce `X-LiteCode-CSRF` + `Sec-Fetch-Site` (`same-origin` / `none`) on all non-`GET`/`HEAD`/`OPTIONS` loopback `/api/*` requests and WebSocket upgrades (`CheckOrigin` rejects empty `Origin` from browser contexts unless valid Bearer or local runtime token is present).
- **Verification:** Unit tests in `internal/api/csrf_test.go` covering cross-site `POST` rejection (`Sec-Fetch-Site: cross-site`), missing CSRF header (`403`), valid browser CSRF flow (`200`), and `runPairingCLI` local token flow (`200`).

#### 1.2 File Permissions (`0700`/`0600`) & At-Rest Secret Encryption
- **Files:** `internal/db/db.go`, `internal/db/crypto.go` *(new)*
- **Changes:**
  - Tighten directory creation in `db.Open` (and attachments/runtime dirs) to `0o700`, and `os.Chmod` `litecode.db`, `litecode.db-wal`, and `litecode.db-shm` to `0o600` on open.
  - Implement `SecretBox` in `internal/db/crypto.go` using AES-256-GCM keyed by `~/.litecode/master.key` (`0o600`, 32 random bytes, optionally wrapped by OS keychain CLI if unlocked).
  - Transparently encrypt on write (`enc:v1:...`) and decrypt on read for `custom_providers.api_key`, `mcp_servers.env_json`, `mcp_servers.headers_json`, and `_remote_auth_token`, plus run a one-time migration pass re-encrypting any legacy plaintext rows.
- **Verification:** `internal/db/crypto_test.go` verifying round-trip encryption, raw SQLite inspection confirming no plaintext `sk-...` strings on disk, legacy plaintext auto-upgrade, and `0600` file mode checks on Unix.

#### 1.3 Scoped Multi-Device Remote Pairing & Auth Rate Limiting
- **Files:** `internal/db/db.go`, `internal/api/remote.go`, `web/src/types/api.ts`, `web/src/features/` (Settings Remote tab)
- **Changes:**
  - Add `paired_devices` table (`id`, `name`, `token_sha256`, `created_at`, `last_seen_at`, `expires_at`).
  - Issue one-time raw tokens during QR/CLI pairing (`POST /api/remote/devices`), store only `SHA-256(token)` in SQLite, update `last_seen_at` (debounced to once per 5 min to avoid write amplification), and allow per-device revocation (`DELETE /api/remote/devices/{id}`). Keep `-remote-token` CLI flag override working as an in-memory static hash.
  - Add a bounded in-memory per-IP token-bucket limiter on failed Bearer auth (`401` → `429 Too Many Requests` with `Retry-After` after 5 failures/min; max 256 IP slots with LRU eviction to cap RAM).
- **Verification:** `internal/api/remote_test.go` testing device pairing, individual revocation, expired token rejection, and brute-force `429` throttling.

#### 1.4 Ed25519 Signed Self-Updates & Agent Guardrails
- **Files:** `internal/api/update.go`, `internal/pty/sandbox.go` *(new)*, `.github/workflows/release.yml`
- **Changes:**
  - Pin an embedded 32-byte Ed25519 public key in `internal/api/update.go` and verify `checksums.txt.sig` (`ed25519.Verify`) before trusting `checksums.txt` or invoking `pkexec`.
  - Add optional agent CLI sandbox wrapper (`bwrap` on Linux / `sandbox-exec` on macOS when available and enabled in workspace settings) restricting writes to `worktree_path` + `/tmp`, and persist tool approval decisions to an append-only session audit event.
- **Verification:** `internal/api/update_test.go` testing valid signature, tampered `checksums.txt`, and missing `.sig` rejection.

---

### Wave 2 — P2 SQLite Tuning, Event Compaction & Resource Bounds (Phase 7)

> **Why Wave 2 before Wave 3?** Adding `PRAGMA user_version` migrations and SQLite `busy_timeout` first gives every subsequent schema addition (`checkpoints`, `session_usage`, workspace verify settings) a clean, backed-up migration framework while immediately cutting DB bloat.

#### 2.1 SQLite PRAGMAs, Versioned Migrations & Auto-Backup
- **Files:** `internal/db/db.go`, `internal/db/migrations.go` *(new)*
- **Changes:**
  - Apply `PRAGMA busy_timeout = 5000;` and `PRAGMA synchronous = NORMAL;` on connection init, plus periodic `PRAGMA wal_checkpoint(TRUNCATE)` when all sessions go idle.
  - Replace ad-hoc column probing with an ordered slice of migrations keyed by `PRAGMA user_version`. Before advancing `user_version` on a non-empty file DB, create `litecode.db.bak-v<N>` via `VACUUM INTO` (retaining last 2 backups).
  - Delete unreferenced attachment files when `DeleteSession` / `DeleteWorkspace` executes, and expose `GET /api/sessions/{id}/export?format=md|json`.
- **Verification:** Migration upgrade tests from v0 (`v0.1.9` schema) → latest, verifying backup creation and zero data loss.

#### 2.2 Turn Event Compaction & Cursor Pagination
- **Files:** `internal/db/db.go`, `internal/api/server.go`, `web/src/types/api.ts`, `web/src/features/AcpChatPanel.tsx`
- **Changes:**
  - On turn end (`prompt_done` / `error` / `stop`), run `Store.CompactSessionTurnEvents(ctx, sessionID)` inside a single transaction: merge contiguous `agent_message_chunk` and `agent_thought_chunk` rows from the latest turn into single coalesced chunk rows and delete the micro-chunks (>90% row reduction, 100% payload-compatible with existing replay parser).
  - Add cursor pagination `GET /api/sessions/{id}/events?before_id=<id>&after_id=<id>&limit=200` returning `{ events, next_before_id, last_id }` (keeping legacy array format when no query params are passed for mobile backwards compatibility, or gated via `?paged=1`).
  - Render older turns on demand ("Load earlier messages" / windowed rendering in `AcpChatPanel`) so DOM node count stays bounded.
- **Verification:** Benchmark & unit test inserting 2,000 streaming chunks, asserting post-turn row count drops to `< 10` with identical reconstructed transcript text.

#### 2.3 WebSocket `?since_seq=` Delta Replay & Sub-Agent Quotas
- **Files:** `internal/pty/acp.go`, `internal/api/server.go`
- **Changes:**
  - Attach monotonic `seq` (`session_events.id`) to live & persisted `ACPEvent` envelopes; support `?since_seq=<id>` on `/api/sessions/{id}/stream` to replay only missed DB events before subscribing to live broadcast + 25s WebSocket ping/pong heartbeat.
  - Enforce `maxConcurrentRunningSessions` (default `5`) and `maxSubagentDepth` (default `2`) in `handleCreateSession` / `litecode_spawn_subagent`, returning clear `429` / MCP tool error messages instead of spawning unbounded child processes.
- **Verification:** Reconnect integration test verifying gapless event replay after simulated socket drop, and depth-limit rejection test at depth 3.

---

### Wave 3 — P1 Git Worktree Safety, Selective Staging & Checkpoints (Phase 6)

**Goal:** Guarantee the user's main working tree is never touched on conflict, never polluted by `git add -A`, and every agent turn can be rolled back atomically.

#### 3.1 Pre-Merge Conflict Check (`git merge-tree`), Strategy Selector & Rebase Assist
- **Files:** `internal/git/git.go`, `internal/api/server.go`, `web/src/types/api.ts`, `web/src/features/DiffViewer.tsx`
- **Changes:**
  - Add `git.CheckMerge(ctx, targetPath, branchName)` checking:
    1. Whether `targetPath` has uncommitted conflicting changes (`git status --porcelain`).
    2. Zero-touch conflict simulation via `git merge-tree --write-tree HEAD <branchName>` (parsing conflicting file paths without mutating `targetPath`).
  - Expose `GET /api/sessions/{id}/merge-check` and extend `POST /api/sessions/{id}/merge` with `strategy: "merge" | "squash" | "rebase-ff"`.
  - Add `POST /api/sessions/{id}/rebase` to rebase `sess.BranchName` onto the target branch *inside* `sess.WorktreePath`; if conflicts arise inside the isolated worktree, surface a **"Resolve Conflicts with Agent"** button in `DiffViewer` that feeds `git diff --diff-filter=U` to the session agent.
- **Verification:** `internal/git/git_test.go` covering clean merge, squash merge, fast-forward rebase, and diverged conflicting branches (asserting `repoPath` `git status` remains untouched on conflict).

#### 3.2 Selective File & Hunk Staging / Discard
- **Files:** `internal/git/stage.go` *(new)*, `internal/api/server.go`, `web/src/features/DiffViewer.tsx`
- **Changes:**
  - Add `POST /api/sessions/{id}/stage` and `POST /api/sessions/{id}/discard` accepting selected file paths or unified diff hunk patches (`git apply --cached` / `git apply -R` / `git checkout --`).
  - Update `CommitAndMerge` so when explicit `files` are selected (or staged), it commits only selected paths instead of blind `git add -A`.
  - Flag files `> 5 MB` or matching secret patterns (`.env*`, `*.pem`, `*credentials*`, `id_rsa*`) with a warning badge and unchecked-by-default selection in `DiffViewer`.
- **Verification:** Unit tests staging 1 of 2 hunks in a modified file and discarding an untracked scratch file.

#### 3.3 Git Turn Checkpoints, Worktree GC & `.litecode.json` Bootstrap
- **Files:** `internal/git/checkpoint.go` *(new)*, `internal/git/bootstrap.go` *(new)*, `internal/api/server.go`, `web/src/features/AcpChatPanel.tsx`
- **Changes:**
  - Before dispatching each user prompt in an isolated worktree, snapshot current worktree state using a temporary `GIT_INDEX_FILE` (`git add -A` → `git write-tree` → `git update-ref refs/litecode/checkpoints/<session-id>/<event-id> <tree-sha>`).
  - Add `POST /api/sessions/{id}/rewind` (`{ event_id }`) that restores the worktree files to that tree (`git read-tree --reset -u <tree-sha>` + clean untracked files not in tree) and truncates `session_events` after `event_id`.
  - Add `git.PruneOrphanWorktrees` (runs on startup + `POST /api/workspaces/{id}/gc`) removing `.litecode/worktrees/<id>` directories and `refs/litecode/checkpoints/<id>/*` whose session IDs no longer exist in SQLite.
  - Support `.litecode.json` in repo root (`copyIgnoredFiles`, `symlinkDirs`, `postCreateCommand`) executed asynchronously on `WorktreeAddFrom` with path-traversal validation (`filepath.Rel` inside `repoPath` only).
- **Verification:** Checkpoint create → agent modifies/deletes/creates files → rewind → assert byte-for-byte workspace restoration and path-traversal rejection on malicious `.litecode.json`.

---

### Wave 4 — P3 Observability, CI Budget Gate & Cross-Platform Parity (Phase 8)

#### 4.1 Structured Logging (`log/slog`), Diagnostics & Cost Ledger
- **Files:** `internal/api/logger.go` *(new)*, `internal/api/diagnostics.go` *(new)*, `internal/db/usage.go` *(new)*
- **Changes:**
  - Wrap `log/slog` with a secret-redacting handler writing to `stderr` + a fixed `256 KB` ring buffer.
  - Upgrade `GET /api/health` (SQLite ping + uptime) and add `localOnly` `GET /api/diagnostics` returning a `.zip` / JSON bundle (redacted logs, `runtime.MemStats`, RSS, WAL size, active session/PTY counts, `git` & agent CLI versions).
  - Persist per-turn token/duration metrics in `session_usage` and expose workspace/session usage summaries.

#### 4.2 Multi-OS CI Matrix, Performance Budget Gate & Playwright Smoke E2E
- **Files:** `.github/workflows/ci.yml`, `scripts/check-budgets.sh` *(new)*, `web/e2e/smoke.spec.ts` *(new)*
- **Changes:**
  - Expand `ci.yml` Go test matrix across `ubuntu-latest`, `macos-latest`, and `windows-latest`.
  - Add `scripts/check-budgets.sh` in CI that builds the release binary (`-trimpath -ldflags="-s -w"`), asserts size `< 25 MB`, measures cold boot to `200 OK` on `/api/health` (`< 200 ms`), and checks idle VmRSS (`< 40 MB`), failing the PR on violation.
  - Add a deterministic Playwright smoke suite using a mock ACP script (no external LLM keys required) testing workspace add → isolated session → tool approval → diff view → merge → cleanup.

#### 4.3 macOS & Windows Autostart / Desktop Packaging Parity
- **Files:** `cmd/server/autostart_darwin.go` *(new)*, `cmd/server/autostart_windows.go` *(new)*, `.github/workflows/release.yml`
- **Changes:**
  - Implement `-install-autostart` / `-uninstall-autostart` for macOS (`~/Library/LaunchAgents/com.litecode.server.plist`) and Windows (`schtasks` / `HKCU\...\Run`), plus cross-OS Wails packaging targets.

---

### Wave 5 — P4 Developer Workflow Verification & Mobile Companion (Phase 9)

#### 5.1 Pre-Merge Verification Command & PR CI Auto-Fix
- **Files:** `internal/api/verify.go` *(new)*, `web/src/features/DiffViewer.tsx`
- **Changes:**
  - Allow configuring a per-workspace `verify_command` (e.g., `go test ./...`) runnable inside the session worktree via `POST /api/sessions/{id}/verify` with streaming output in `DiffViewer` before merging.
  - Poll `gh pr checks` / `glab ci status` on sessions with open PRs and add a **"Fix Failing CI"** button that fetches `gh run view --log-failed` (truncated to last 12 KB) into a session prompt.

#### 5.2 Prompt Templates, Rules Inspector & Mobile Companion Hardening
- **Files:** `web/src/features/`, `mobile/lib/`, `.github/workflows/release.yml`
- **Changes:**
  - Add saved slash-prompt templates + active rule file badges (`AGENTS.md`, `CLAUDE.md`, `.cursorrules`) and keyboard shortcut bindings (`Alt+A` approve, `Alt+D` diff, `Alt+M` merge).
  - Upgrade `mobile/` token storage to `flutter_secure_storage`, wire `?since_seq=` reconnect + offline prompt queue, add actionable local/foreground notifications for pending tool approvals, and build signed Android `.apk` artifacts in `release.yml`.

---

## 3. Execution Dependency Order & Effort Summary

| Wave | Scope | Touches Core Shared Files | Prerequisite | Est. Effort |
| --- | --- | --- | --- | --- |
| **Wave 1** | **P0 Security & Secrets** | `main.go`, `server.go`, `remote.go`, `db.go`, `update.go` | None (**Start Here**) | 2–3 days |
| **Wave 2** | **P2 SQLite, Compaction & Quotas** | `db.go`, `server.go`, `acp.go`, `AcpChatPanel.tsx` | Wave 1 (`db.Open` perms/crypto) | 2 days |
| **Wave 3** | **P1 Git Safety, Staging & Checkpoints** | `git.go`, `server.go`, `DiffViewer.tsx` | Wave 2 (`user_version` migrations) | 2–3 days |
| **Wave 4** | **P3 Observability, CI Gate & Cross-OS** | `ci.yml`, `release.yml`, `internal/api/diagnostics.go`, `autostart_*` | Wave 1–3 stable | 2 days |
| **Wave 5** | **P4 Verify Gate & Mobile Polish** | `verify.go`, `DiffViewer.tsx`, `mobile/` | Wave 1 (`paired_devices`) & Wave 2 (`since_seq`) | 2–3 days |

## 4. Definition of Done (Per Wave)

Every PR / wave merge must pass:
1. `go test -race ./...` (zero data races, all new failure/edge paths covered).
2. `npm --prefix web run build` (strict TypeScript alignment between `internal/api` and `web/src/types/api.ts`).
3. Budget verification: stripped `bin/litecode` `< 25 MB`, startup `< 200 ms`, idle RSS `< 40 MB`.
