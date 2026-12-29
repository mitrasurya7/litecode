package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"litecode/internal/db"
	"litecode/internal/git"
	"litecode/internal/pty"
)

func TestWorktreeBootstrapAndStatsPrune(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	apiSrv := New(store, ptyMgr, nil)
	defer apiSrv.Close()
	srv := httptest.NewServer(apiSrv)
	defer srv.Close()

	repoDir := initRepo(t)
	// Add a fake node_modules directory + .litecode.json symlinkDirs config.
	nmDir := filepath.Join(repoDir, "node_modules")
	if err := os.MkdirAll(nmDir, 0o755); err != nil {
		t.Fatalf("mkdir node_modules: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nmDir, "big.bin"), bytes.Repeat([]byte("x"), 4096), 0o644); err != nil {
		t.Fatalf("write node_modules/big.bin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".litecode.json"), []byte(`{"symlinkDirs":["node_modules"]}`), 0o644); err != nil {
		t.Fatalf("write .litecode.json: %v", err)
	}

	ws, err := store.CreateWorkspace(context.Background(), db.Workspace{
		ID:       "ws-demo",
		Name:     "demo",
		RepoPath: repoDir,
	})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	// 1. Create active session via API -> RunWorktreeBootstrap should symlink node_modules.
	sessReq, _ := json.Marshal(map[string]any{
		"workspace_id":  ws.ID,
		"title":         "active thread",
		"agent_command": testSleepCmd(30),
		"use_worktree":  true,
	})
	resp, err := http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(sessReq))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions: status=%v err=%v", resp.StatusCode, err)
	}
	var activeSess db.Session
	if err := json.NewDecoder(resp.Body).Decode(&activeSess); err != nil {
		t.Fatalf("decode active session: %v", err)
	}
	resp.Body.Close()

	linkInfo, err := os.Lstat(filepath.Join(activeSess.WorktreePath, "node_modules"))
	if err != nil {
		t.Fatalf("expected symlinked node_modules in worktree: %v", err)
	}
	if linkInfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected node_modules to be a symlink, mode=%v", linkInfo.Mode())
	}

	// 2. Create a completed (clean & merged) session with an isolated worktree.
	// Note: payload.bin is committed and merged into main, or we place an untracked file in orphan only.
	completedWT := filepath.Join(repoDir, ".litecode", "worktrees", "done-1")
	if err := git.WorktreeAdd(context.Background(), repoDir, completedWT, "litecode/done-1"); err != nil {
		t.Fatalf("WorktreeAdd completed: %v", err)
	}
	if _, err := store.CreateSession(context.Background(), db.Session{
		ID:           "done-1",
		WorkspaceID:  ws.ID,
		Title:        "done",
		BranchName:   "litecode/done-1",
		WorktreePath: completedWT,
		AgentCommand: "echo done",
		Status:       "completed",
	}); err != nil {
		t.Fatalf("CreateSession completed: %v", err)
	}

	// 2b. Create a completed session that still has uncommitted changes -> must be protected as active!
	dirtyCompletedWT := filepath.Join(repoDir, ".litecode", "worktrees", "done-dirty")
	if err := git.WorktreeAdd(context.Background(), repoDir, dirtyCompletedWT, "litecode/done-dirty"); err != nil {
		t.Fatalf("WorktreeAdd dirty completed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dirtyCompletedWT, "uncommitted.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatalf("write uncommitted.txt: %v", err)
	}
	if _, err := store.CreateSession(context.Background(), db.Session{
		ID:           "done-dirty",
		WorkspaceID:  ws.ID,
		Title:        "done dirty",
		BranchName:   "litecode/done-dirty",
		WorktreePath: dirtyCompletedWT,
		AgentCommand: "echo done",
		Status:       "completed",
	}); err != nil {
		t.Fatalf("CreateSession dirty completed: %v", err)
	}

	// 3. Create an orphan worktree (no DB row).
	orphanWT := filepath.Join(repoDir, ".litecode", "worktrees", "orphan-1")
	if err := git.WorktreeAdd(context.Background(), repoDir, orphanWT, "litecode/orphan-1"); err != nil {
		t.Fatalf("WorktreeAdd orphan: %v", err)
	}
	if err := os.WriteFile(filepath.Join(orphanWT, "orphan.bin"), bytes.Repeat([]byte("b"), 1024), 0o644); err != nil {
		t.Fatalf("write orphan payload: %v", err)
	}

	// 4. Verify GET /api/worktrees/stats.
	statsResp, err := http.Get(srv.URL + "/api/worktrees/stats")
	if err != nil || statsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/worktrees/stats: status=%v err=%v", statsResp.StatusCode, err)
	}
	var stats WorktreeStatsResponse
	if err := json.NewDecoder(statsResp.Body).Decode(&stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	statsResp.Body.Close()

	if stats.TotalCount != 4 || stats.ActiveCount != 2 || stats.CompletedCount != 1 || stats.OrphanCount != 1 {
		t.Fatalf("unexpected stats counts: %+v", stats)
	}
	if stats.ReclaimableBytes < 1024 {
		t.Fatalf("expected reclaimable_bytes >= 1024, got %d", stats.ReclaimableBytes)
	}
	// Active worktree's symlinked node_modules (4096 bytes) must NOT be counted as worktree disk usage.
	if stats.TotalBytes-stats.ReclaimableBytes >= 4096 {
		t.Fatalf("expected symlinked node_modules not counted in active worktree bytes, total=%d reclaimable=%d", stats.TotalBytes, stats.ReclaimableBytes)
	}

	// 5. Verify POST /api/worktrees/prune removes orphan + clean completed and keeps active + dirty completed.
	pruneResp, err := http.Post(srv.URL+"/api/worktrees/prune", "application/json", nil)
	if err != nil || pruneResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/worktrees/prune: status=%v err=%v", pruneResp.StatusCode, err)
	}
	var prune WorktreePruneResponse
	if err := json.NewDecoder(pruneResp.Body).Decode(&prune); err != nil {
		t.Fatalf("decode prune: %v", err)
	}
	pruneResp.Body.Close()

	if prune.PrunedOrphans != 1 || prune.PrunedCompleted != 1 || prune.FreedBytes < 1024 {
		t.Fatalf("unexpected prune result: %+v", prune)
	}
	if _, err := os.Stat(orphanWT); !os.IsNotExist(err) {
		t.Fatalf("expected orphan worktree removed, err=%v", err)
	}
	if _, err := os.Stat(completedWT); !os.IsNotExist(err) {
		t.Fatalf("expected completed worktree removed, err=%v", err)
	}
	if _, err := os.Stat(dirtyCompletedWT); err != nil {
		t.Fatalf("expected dirty completed worktree preserved, err=%v", err)
	}
	if _, err := os.Stat(activeSess.WorktreePath); err != nil {
		t.Fatalf("expected active worktree preserved, err=%v", err)
	}
}

func TestPruneOrphanWorktreesAllSupportsMultiRepoSubfolder(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	apiSrv := New(store, ptyMgr, nil)
	defer apiSrv.Close()

	// Parent folder is NOT a git repo, but contains a sub-repo "backend".
	parentDir := t.TempDir()
	subRepo := filepath.Join(parentDir, "backend")
	if err := os.MkdirAll(subRepo, 0o755); err != nil {
		t.Fatalf("mkdir subRepo: %v", err)
	}
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = subRepo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@litecode.local")
	runGit("config", "user.name", "LiteCode Test")
	if err := os.WriteFile(filepath.Join(subRepo, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "init")

	if _, err := store.CreateWorkspace(context.Background(), db.Workspace{
		ID:       "ws-multi",
		Name:     "multi",
		RepoPath: parentDir,
	}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	orphanWT := filepath.Join(parentDir, ".litecode", "worktrees", "orphan-sub")
	if err := git.WorktreeAdd(context.Background(), subRepo, orphanWT, "litecode/orphan-sub"); err != nil {
		t.Fatalf("WorktreeAdd subRepo: %v", err)
	}

	pruned, err := apiSrv.PruneOrphanWorktreesAll(context.Background())
	if err != nil {
		t.Fatalf("PruneOrphanWorktreesAll: %v", err)
	}
	if pruned != 1 {
		t.Fatalf("expected 1 pruned orphan, got %d", pruned)
	}
	if _, err := os.Stat(orphanWT); !os.IsNotExist(err) {
		t.Fatalf("expected sub-repo orphan worktree removed, err=%v", err)
	}
	// Branch should also be deleted from subRepo.
	out, _ := exec.Command("git", "-C", subRepo, "branch", "--list", "litecode/orphan-sub").CombinedOutput()
	if len(bytes.TrimSpace(out)) != 0 {
		t.Fatalf("expected litecode/orphan-sub branch deleted, got %q", string(out))
	}
}

func TestStartupWorktreeGCRetentionPolicy(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	apiSrv := New(store, ptyMgr, nil)
	defer apiSrv.Close()

	repoDir := initRepo(t)
	ws, err := store.CreateWorkspace(context.Background(), db.Workspace{
		ID:       "ws-ret",
		Name:     "ret",
		RepoPath: repoDir,
	})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	oldTime := time.Now().Add(-10 * 24 * time.Hour)

	// 1. Old clean completed session (> 7 days) -> should be pruned.
	oldCleanWT := filepath.Join(repoDir, ".litecode", "worktrees", "old-clean")
	if err := git.WorktreeAdd(context.Background(), repoDir, oldCleanWT, "litecode/old-clean"); err != nil {
		t.Fatalf("WorktreeAdd old-clean: %v", err)
	}
	if err := os.Chtimes(oldCleanWT, oldTime, oldTime); err != nil {
		t.Fatalf("Chtimes old-clean: %v", err)
	}
	if _, err := store.CreateSession(context.Background(), db.Session{
		ID:           "old-clean",
		WorkspaceID:  ws.ID,
		Title:        "old clean",
		BranchName:   "litecode/old-clean",
		WorktreePath: oldCleanWT,
		AgentCommand: "echo done",
		Status:       "completed",
		CreatedAt:    oldTime,
	}); err != nil {
		t.Fatalf("CreateSession old-clean: %v", err)
	}

	// 2. Old dirty completed session (> 7 days) -> must NOT be pruned (uncommitted changes).
	oldDirtyWT := filepath.Join(repoDir, ".litecode", "worktrees", "old-dirty")
	if err := git.WorktreeAdd(context.Background(), repoDir, oldDirtyWT, "litecode/old-dirty"); err != nil {
		t.Fatalf("WorktreeAdd old-dirty: %v", err)
	}
	if err := os.WriteFile(filepath.Join(oldDirtyWT, "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatalf("write wip.txt: %v", err)
	}
	if err := os.Chtimes(oldDirtyWT, oldTime, oldTime); err != nil {
		t.Fatalf("Chtimes old-dirty: %v", err)
	}
	if _, err := store.CreateSession(context.Background(), db.Session{
		ID:           "old-dirty",
		WorkspaceID:  ws.ID,
		Title:        "old dirty",
		BranchName:   "litecode/old-dirty",
		WorktreePath: oldDirtyWT,
		AgentCommand: "echo done",
		Status:       "completed",
		CreatedAt:    oldTime,
	}); err != nil {
		t.Fatalf("CreateSession old-dirty: %v", err)
	}

	// 3. Fresh clean completed session -> must NOT be pruned yet.
	freshCleanWT := filepath.Join(repoDir, ".litecode", "worktrees", "fresh-clean")
	if err := git.WorktreeAdd(context.Background(), repoDir, freshCleanWT, "litecode/fresh-clean"); err != nil {
		t.Fatalf("WorktreeAdd fresh-clean: %v", err)
	}
	if _, err := store.CreateSession(context.Background(), db.Session{
		ID:           "fresh-clean",
		WorkspaceID:  ws.ID,
		Title:        "fresh clean",
		BranchName:   "litecode/fresh-clean",
		WorktreePath: freshCleanWT,
		AgentCommand: "echo done",
		Status:       "completed",
	}); err != nil {
		t.Fatalf("CreateSession fresh-clean: %v", err)
	}

	// 4. Orphan worktree -> always pruned regardless of age.
	orphanWT := filepath.Join(repoDir, ".litecode", "worktrees", "orphan-ret")
	if err := git.WorktreeAdd(context.Background(), repoDir, orphanWT, "litecode/orphan-ret"); err != nil {
		t.Fatalf("WorktreeAdd orphan-ret: %v", err)
	}

	orphans, completed, err := apiSrv.RunStartupWorktreeGC(context.Background(), DefaultCompletedWorktreeRetention)
	if err != nil {
		t.Fatalf("RunStartupWorktreeGC: %v", err)
	}
	if orphans != 1 || completed != 1 {
		t.Fatalf("expected orphans=1 completed=1, got orphans=%d completed=%d", orphans, completed)
	}
	if _, err := os.Stat(oldCleanWT); !os.IsNotExist(err) {
		t.Fatalf("expected old-clean pruned, err=%v", err)
	}
	if _, err := os.Stat(orphanWT); !os.IsNotExist(err) {
		t.Fatalf("expected orphan-ret pruned, err=%v", err)
	}
	if _, err := os.Stat(oldDirtyWT); err != nil {
		t.Fatalf("expected old-dirty preserved, err=%v", err)
	}
	if _, err := os.Stat(freshCleanWT); err != nil {
		t.Fatalf("expected fresh-clean preserved, err=%v", err)
	}
}
