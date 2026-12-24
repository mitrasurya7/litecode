package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()

	if _, err := run(ctx, dir, "init"); err != nil {
		t.Fatalf("git init: %v", err)
	}
	if _, err := run(ctx, dir, "config", "user.email", "test@litecode.local"); err != nil {
		t.Fatalf("git config email: %v", err)
	}
	if _, err := run(ctx, dir, "config", "user.name", "LiteCode Test"); err != nil {
		t.Fatalf("git config name: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	if _, err := run(ctx, dir, "add", "."); err != nil {
		t.Fatalf("git add: %v", err)
	}
	if _, err := run(ctx, dir, "commit", "-m", "initial"); err != nil {
		t.Fatalf("git commit: %v", err)
	}
	return dir
}

func TestWorktreeLifecycleDiffAndMerge(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)

	if err := ValidateRepo(ctx, repo); err != nil {
		t.Fatalf("ValidateRepo: %v", err)
	}
	if err := ValidateRepo(ctx, t.TempDir()); err == nil {
		t.Fatal("expected ValidateRepo to fail on non-git dir")
	}

	wtPath := filepath.Join(repo, ".litecode", "worktrees", "s1")
	branch := "litecode/s1"

	if err := WorktreeAdd(ctx, repo, wtPath, branch); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}

	// Modify a tracked file inside the worktree.
	if err := os.WriteFile(filepath.Join(wtPath, "README.md"), []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatalf("modify file: %v", err)
	}

	status, err := Status(ctx, wtPath)
	if err != nil || !strings.Contains(status, "README.md") {
		t.Fatalf("Status: got %q, err=%v", status, err)
	}

	diff, err := Diff(ctx, wtPath)
	if err != nil || !strings.Contains(diff, "+world") {
		t.Fatalf("Diff: got %q, err=%v", diff, err)
	}

	// Main working tree must remain untouched before merge.
	mainContent, err := os.ReadFile(filepath.Join(repo, "README.md"))
	if err != nil || string(mainContent) != "hello\n" {
		t.Fatalf("main repo unexpectedly modified: %q, err=%v", string(mainContent), err)
	}

	if err := CommitAndMerge(ctx, repo, wtPath, branch, "add world"); err != nil {
		t.Fatalf("CommitAndMerge: %v", err)
	}

	merged, err := os.ReadFile(filepath.Join(repo, "README.md"))
	if err != nil || string(merged) != "hello\nworld\n" {
		t.Fatalf("merged content mismatch: %q, err=%v", string(merged), err)
	}

	if err := WorktreeRemove(ctx, repo, wtPath, branch); err != nil {
		t.Fatalf("WorktreeRemove: %v", err)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree dir removed, stat err=%v", err)
	}
}
