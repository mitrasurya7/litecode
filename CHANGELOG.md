# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.3.3] - 2027-01-02

### Changed

- Applied `appearance-none` and hidden native WebKit number spin buttons on the shared `Input` component.

## [0.3.2] - 2027-01-02

### Fixed

- Added a backend duplicate guard (`409 Conflict` / MCP error) and concurrency lock (`subagentSpawnMu`) when spawning sub-agents for the same `(parent, repo_subpath, title)`, with explicit `allow_duplicate=true` override and `delete=true` cleanup hint.
- Added active-duplicate warnings and explicit override gating in `SpawnProposalCard`, aligned active-state detection with the backend (`status === 'running' || is_working`), and prevented stale auto-checked items from bypassing `allow_duplicate`.
- Clarified agent instructions so `litecode-spawn` is emitted only for final approved plans and `litecode_get_context` is checked before `litecode_spawn_subagent`.

## [0.3.1] - 2027-01-01

### Added

- Configurable maximum tool steps for OpenAI-compatible providers, including DeepSeek, from Settings (1–200; default 20).

## [0.3.0] - 2027-01-01

### Added

- **Remote SSH hosts** management (`GET/POST/PUT/DELETE /api/remote/hosts`, test, bootstrap, connect/disconnect, reverse proxy, and active host selection) with AES-256-GCM encrypted `remote_token` storage (SQLite migration v7).
- **Remote directory browser** (`GET /api/remote/hosts/{id}/ls`) using a POSIX `sh` listing loop with symlink-to-directory support, `~`/`~/...` expansion, `hidden_count` reporting, stale-response guarding, and a quick **Show hidden** action.
- **SSH MCP tools** (`litecode_ssh_list_hosts`, `litecode_ssh_exec`, `litecode_ssh_read_file`, `litecode_ssh_write_file`) plus active SSH host context injection for local agents.
- Persisted **spawn proposal states** (`spawn_proposal_states` table, SQLite migration v6, `GET/PUT /api/sessions/{id}/spawn-proposals`).
- Native **Save File** dialog for downloads in the Linux desktop wrapper (`cmd/desktop/zoom_linux.go`).
- Session permission status persistence (`UpdateSessionPermissionStatus`).

### Changed

- Removed the `omp` (Oh My Pi) provider integration and its bundled assets.
- Improved **Add project** modal spacing and padding (`px-5 py-4`, `space-y-4`) and switched `useSessionStream` to use the shared `wsUrl` helper.
- Automatically exclude `.litecode/` worktree paths via `.git/info/exclude`.

## [0.2.4] - 2026-12-31

### Added

- Custom **Background image** settings in **Settings → General** (URL or local image upload up to 2 MB, overlay dim, and blur controls).
- **Usage Trend** bar chart (hourly/daily/monthly via `GET /api/usage` `series`) and horizontal proportion bars for **By Workspace** and **By Model** in **Settings → Usage**.
- Session extras menu with PR/CI status, usage overview, prompt templates, and export actions.
- Global `<GlobalTooltipHost />` portal rendering shadcn tooltips for all remaining native `title` attributes across the app.

### Fixed

- Horizontal scroll for the **Color preset** button row in **Settings → General** so presets no longer overlap the label.
- Replaced native browser tooltips with shadcn `<Tooltip>` components in sidebar, header, and extras menu.

## [0.2.3] - 2026-12-31

### Added

- Content and symbol search endpoint (`GET /api/sessions/{id}/grep-files?q=&mode=text|symbols`) powered by `git grep` with symbol metadata extraction (`fn` / `type` / `var`).
- Sidebar **Files** / **Text** / **Symbols** search mode toggle with click-to-jump and line highlight in the file viewer.
- Floating `Ctrl/Cmd+F` in-file search bar (`Enter` / `Shift+Enter` navigation, `Esc` to close) and `Ctrl/Cmd+Shift+F` shortcut to jump straight to **Text** search.
- Lightweight symbol autocomplete in file viewer edit mode combining local draft declarations and repo symbols (`Tab`/`Enter` auto-insert, `Ctrl+Space` manual trigger).

## [0.2.2] - 2026-12-31

### Added

- Read-only **Repos** tab in the inspector panel (`GET /api/workspaces/{id}/repos`) listing detected Git folders and current branches with manual refresh.
- Multi-repo diff and status aggregation in `GET /api/sessions/{id}/diff` for workspaces with sub-repositories, hiding single-repo merge/discard actions when viewing aggregated diffs.
- Scrollable file viewer tabs with wheel-scroll support and a right-click context menu.

### Fixed

- Preserve per-session queued chat messages and pause state when switching threads, and dispatch queued messages automatically after `snapshot_done` if the session is already `ready`.
- Short-circuit `GET /api/workspaces/{id}/repos` for the research workspace without running Git commands.
- Windows PTY pipe fallback, SQLite URI/shell detection, cross-site loopback SPA navigation, and CI `CGO_ENABLED` handling.

## [0.2.1] - 2026-12-29

### Added

- Automatic startup worktree garbage collection (async, multi-repo aware) that prunes orphan worktree folders and clean, merged completed worktrees older than 7 days while protecting dirty/unmerged worktrees.
- Worktree bootstrap execution (`.litecode.json` `symlinkDirs`, `copyIgnoredFiles`, `postCreateCommand`) wired into session and sub-agent worktree creation.
- Worktree storage stats (`GET /api/worktrees/stats`), one-click prune (`POST /api/worktrees/prune`), and **Clean Up Worktrees** controls in **Settings → Worktrees**.

### Fixed

- OpenAI image attachment path resolution on macOS when the working directory resides under a symlinked path (e.g. `/var` → `/private/var`).
- Cross-OS test stability on macOS and Windows for sandbox profiles and worktree GC retention checks.

## [0.2.0] - 2026-12-29

### Added

- Loopback CSRF protection, remote auth rate limiting, and Ed25519 signature verification for self-updates.
- AES-256-GCM secret encryption at rest, versioned SQLite schema migrations, and event log compaction.
- Safe git staging, checkpoints, merge checks, worktree bootstrap, and orphan worktree garbage collection.
- OS sandbox wrapper for agent PTY processes, performance budget gate script (`scripts/check-budgets.sh`), and multi-OS CI matrix.
- Expanded `litecode_browser` MCP actions (`click`, `fill`, `press_key`, `scroll`, `wait_for`, `eval`, `snapshot`, `set_viewport`, `console`, `network`) with serialized CDP execution, viewport clamping, and UTF-8-safe output truncation.
- Support for selecting `agent_command` and `model_id` in sub-agent spawn proposals and CLI availability checks.

### Fixed

- Release workflow now checks the GitHub Release instead of the git tag before skipping publication.
- Ordered list numbering in `MarkdownMessage` when items are interrupted by nested sub-bullets (`<ol start={...}>`).
- Live browser CDP reliability: `Page.navigate` error handling, special key codes, `contenteditable` support, single-WebSocket `wait_for`, visible-element filtering, and clean Chromium shutdown wait.

## [0.1.9] - 2026-12-28

### Added

- Built-in LiteCode MCP endpoint (`POST /api/mcp/litecode`) exposing `litecode_browser` for agent-driven live browser automation and inspection.

### Fixed

- Headless Chromium hangs during `Page.navigate` on Linux by launching with `--password-store=basic` and `--use-mock-keychain`.
- Unbounded CDP WebSocket waits by enforcing read/write deadlines, default timeouts, and context-driven connection cancellation in `callCDP` and `litecode_browser` MCP calls.

## [0.1.8] - 2026-12-28

### Added

- MCP client tool support for OpenAI-compatible (`openai-api`) sessions.
- Workspace `@file` and `@folder` mentions with inline icon chips in the composer, badges in sent messages, and keyboard navigation auto-scroll in the suggestion listbox.
- CLI self-update command hint for `litecode-desktop -update` in **Settings → About**.

### Changed

- Removed unused `hasPathMentions` and `MentionInlineOverlay` helpers from `MentionText.tsx`.

## [0.1.7] - 2026-12-28

### Added

- One-click **Update & Restart** button for system `.deb` / `/usr/local/bin` installations on Linux via graphical Polkit (`pkexec`) authentication.
- **Automatic updates** preference (enabled by default) that silently downloads, verifies SHA-256, and stages updates in the background for user-writable installs with a one-click **Restart** button in the sidebar and Settings.
- Main-branch automated release pipeline (`.github/workflows/release.yml`) that tags and publishes GitHub Releases with curated `CHANGELOG.md` notes whenever a new `VERSION` lands on `main`.

### Fixed

- Failed chat turns now show a **Retry** button that resends the last message.
- External links (`target="_blank"` and `window.open`, including **Changelog** and release notes links) now open in the system default browser inside the Linux WebKit2GTK desktop app.
- Release notes in **Settings → About** now render formatted Markdown and clickable bare URLs instead of raw text.
- Smooth single-instance D-Bus lock handoff when restarting the Linux desktop app after an update.

## [0.1.6] - 2026-12-28

### Added

- Self-updater backend (`GET /api/update/status`, `POST /api/update/apply`, `-update` and `-version` CLI flags) with SHA-256 `checksums.txt` verification, atomic cross-platform binary replacement, and graceful process restart.
- Web UI background update detection with a sidebar **Update** notification badge and a **Settings → About** one-click **Update & Restart** flow.
- GitHub Actions `Release` workflow (`.github/workflows/release.yml`) that builds Linux, macOS, Windows, and `.deb` artifacts with `checksums.txt`.
- GitLab Merge Request creation and status integration via the `glab` CLI.

## [0.1.5] - 2026-12-28

### Added

- Desktop close-confirmation modal (`OnBeforeClose` via `/api/lifecycle` and `POST /api/app/quit`) and browser `beforeunload` guard when sessions are actively working or awaiting approval.
- Inline image reference chips (`imageN`), compact attachment thumbnails, and SHA-256 duplicate pasted-image detection in the composer and sent messages.
- `@folder` mention search in active threads and `@file` / `@folder` search in the New Thread composer.
- Drag-and-drop project reordering in the sidebar and a resizable bottom terminal drawer.
- Markdown blockquote (`> ...`) parsing and rendering in chat messages.
- Windows runtime and cross-build support: process group creation/termination (`taskkill`), `COMSPEC` shell execution, `.exe`/`.cmd`/`.bat` CLI and Whisper binary discovery, case-insensitive `PATH` enrichment, and native PowerShell folder picker dialog.
- `CONTRIBUTING.md`, `CHANGELOG.md`, and GitHub issue/PR templates (`.github/`).
- Application icon and UI preview screenshot in `README.md`.

### Fixed

- Failed chat turns now show a **Retry** button that resends the last message.

- Provider authentication detection now verifies real local credentials and cleanly resets cached state on logout.
- OpenAI-compatible tool call and permission prompt titles now include the command or target file basename.
- Active session model lists now merge with cached `providerModels` instead of overwriting them.
- Splash screen scrollbar flicker and GitHub Markdown issue template extensions (`.md`).

## [0.1.4] - 2026-12-27

### Added

- Remote Bearer-token pairing, Tailscale Serve integration, and Flutter Android companion app (`mobile/`).
- OpenAI-compatible provider runtime with custom provider editor, model cache, vision attachments, and custom question input.
- Embedded live browser preview and MCP UI integration.
- Resizable split panes, wrapped composer toolbar, and Inter / JetBrains Mono typography.
- Desktop single-instance lock, application icon, MIT `LICENSE`, and GitHub Actions CI workflow.

### Fixed

- Failed chat turns now show a **Retry** button that resends the last message.

- Concurrent WebSocket write race on ACP session streams.

## [0.1.3] - 2026-12-26

### Added

- Standalone Research workspace mode (no Git repository required), inline file editing, GFM tables, and Mermaid diagram rendering.
- Multi-shell terminal tabs with shell picker and MCP server configuration for ACP sessions.
- Optional local voice input/output (Whisper STT and Piper TTS) and persisted application settings.
- `-install-autostart` flag to configure a Linux `systemd` user service.

### Fixed

- Failed chat turns now show a **Retry** button that resends the last message.

- Idle ACP process eviction, background polling while idle, duplicate replay notifications, and clipboard copy fallback.

[Unreleased]: https://github.com/mitrasurya7/litecode/compare/v0.3.3...HEAD
[0.3.3]: https://github.com/mitrasurya7/litecode/compare/v0.3.2...v0.3.3
[0.3.2]: https://github.com/mitrasurya7/litecode/compare/v0.3.1...v0.3.2
[0.3.1]: https://github.com/mitrasurya7/litecode/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/mitrasurya7/litecode/compare/v0.2.4...v0.3.0
[0.2.4]: https://github.com/mitrasurya7/litecode/compare/v0.2.3...v0.2.4
[0.2.3]: https://github.com/mitrasurya7/litecode/compare/v0.2.2...v0.2.3
[0.2.2]: https://github.com/mitrasurya7/litecode/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/mitrasurya7/litecode/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/mitrasurya7/litecode/compare/v0.1.9...v0.2.0
[0.1.9]: https://github.com/mitrasurya7/litecode/compare/v0.1.8...v0.1.9
[0.1.8]: https://github.com/mitrasurya7/litecode/compare/v0.1.7...v0.1.8
[0.1.7]: https://github.com/mitrasurya7/litecode/compare/v0.1.6...v0.1.7
[0.1.6]: https://github.com/mitrasurya7/litecode/compare/v0.1.5...v0.1.6
[0.1.5]: https://github.com/mitrasurya7/litecode/compare/v0.1.4...v0.1.5
[0.1.4]: https://github.com/mitrasurya7/litecode/releases/tag/v0.1.4
