# LiteCode

Orchestrator lokal ringan untuk menjalankan AI coding agent (seperti **Google Antigravity `agy`**, CLI agent lain, atau shell) secara **terisolasi per `git worktree`** dalam satu **single native binary** tanpa Electron atau Chromium.

- **Stack:** Go (`chi`, `creack/pty`, `modernc.org/sqlite` CGO-free) + React 19 + Vite + TypeScript + Tailwind CSS (di-embed via `//go:embed`).
- **Target ringan:** `< 40 MB` idle RAM, startup `< 200 ms`, single binary `< 25 MB`.

## Fitur Utama

- **Isolated Git Worktree** — Setiap thread berjalan di branch dan worktree tersendiri (`.litecode/worktrees/<session-id>`). Mendukung auto `git init` via modal in-app untuk folder non-git.
- **ACP Chat + Auto-Resume** — Streaming chat, tool call log, approval izin (`Allow`/`Deny`/`Cancel`), collapsible thinking, serta resume otomatis pada thread lama (termasuk pasca server restart).
- **Slash Commands (`/`) & Mentions (`@`)** — Autocomplete `/plan`, `/usage`, `/review`, `/compact`, `/goal`, dll. serta pencarian file worktree live (`@src/...`).
- **Terminal Drawer & PTY** — Terminal `sh` tersemat langsung di bawah chat ACP dan mode thread terminal penuh.
- **Files Tree, Code Highlight & Image Preview** — Penjelajah file worktree lazy-load, syntax highlighting ringan, dan preview gambar (`.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.ico`, `.svg` dengan sandbox CSP).
- **Diff Viewer & PR** — Unified & side-by-side split diff, commit & merge balik ke repo utama, cleanup worktree otomatis, dan integrasi **Create PR** (via `gh` CLI).
- **Open in IDE** — Deteksi & buka worktree/repo langsung di Zed, Cursor, VS Code, Windsurf, Antigravity IDE, JetBrains, Sublime Text, atau File Manager.
- **Manajemen Thread & Pengaturan** — Pin, archive, search (`Ctrl/⌘+K`), checkpoints per turn, estimasi usage, dan tema Dark / Light / System.

## Prasyarat

- **Go** 1.23+
- **Node.js** 18+ & **npm**
- **Git**
- Opsional:
  - **`agy`** CLI di `PATH` (untuk sesi ACP Antigravity).
  - **`gh`** CLI terautentikasi (untuk tombol **Create PR**).
  - CLI IDE (`code`, `cursor`, `zed`, `windsurf`, `antigravity`, dll.) di `PATH` (untuk tombol **Open**).

## Menjalankan di Mode Development

1. **Build frontend sekali (wajib jika menggunakan `make run`):**
   ```bash
   make web
   ```
2. **Jalankan server Go:**
   ```bash
   make run
   ```
   Buka `http://localhost:8080`.

Untuk hot-reload frontend, jalankan Vite di terminal terpisah (otomatis proxy `/api` dan WebSocket ke `:8080`):
```bash
npm --prefix web run dev
```
Buka `http://localhost:5173`.

## Build Menjadi Native Single Binary

LiteCode memakai `modernc.org/sqlite` (pure Go, **CGO-free**), sehingga menghasilkan binary native mandiri yang sudah menyertakan seluruh aset frontend (`web/dist`).

### Build untuk OS saat ini
```bash
make build
./bin/litecode
```

### Cross-compile ke platform lain
```bash
make build-linux     # bin/litecode-linux-amd64
make build-darwin    # bin/litecode-darwin-arm64
make build-windows   # bin/litecode-windows-amd64.exe
make build-all       # build ketiga platform sekaligus
```

### Build manual (tanpa `make`)
```bash
npm --prefix web run build
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/litecode ./cmd/server
```

### Memasang agar bisa dipanggil dari mana saja (`PATH`)
**Linux / macOS:**
```bash
install -m 755 bin/litecode ~/.local/bin/litecode
litecode
```

*(Pastikan `~/.local/bin` sudah ada di `PATH` Anda.)*

### Menjalankan sebagai Desktop App ringan (opsional)
Karena LiteCode adalah single binary lokal tanpa Electron, Anda bisa membukanya sebagai jendela aplikasi terpisah lewat mode `--app` browser Chromium/Chrome:
```bash
litecode &
google-chrome --app=http://localhost:8080
```

## Flag CLI

| Flag | Default | Keterangan |
| :--- | :--- | :--- |
| `-addr` | `:8080` | Alamat & port HTTP server (contoh: `127.0.0.1:9090`). |
| `-db` | `~/.litecode/litecode.db` | Lokasi file database SQLite. |

Contoh:
```bash
./bin/litecode -addr 127.0.0.1:9090 -db ./data/litecode.db
```

## Testing & Verifikasi

```bash
go test -race ./...
npm --prefix web run build
```

Membersihkan hasil build:
```bash
make clean
```

## Struktur Proyek

```text
LiteCode/
├── cmd/server/       # Entry point HTTP server & startup
├── internal/
│   ├── api/          # HTTP/WS handlers (workspaces, sessions, files, IDE, PR)
│   ├── db/           # SQLite schema & queries
│   ├── git/          # Wrapper git worktree, status, diff, merge
│   └── pty/          # Manajemen proses PTY & ACP (stdio JSON-RPC)
├── web/              # Frontend React + Vite + TypeScript + Tailwind CSS
├── docs/             # PRD & checklist task
└── Makefile          # Perintah build, run, test, cross-compile
```
