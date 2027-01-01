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
	if _, err := run(ctx, dir, "config", "core.autocrlf", "false"); err != nil {
		t.Fatalf("git config autocrlf: %v", err)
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

func TestCheckMergeCleanAndConflict(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wtPath := filepath.Join(repo, ".litecode", "worktrees", "s-check")
	branch := "litecode/s-check"

	if err := WorktreeAdd(ctx, repo, wtPath, branch); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}

	// Branch modifies README.md and commits.
	if err := os.WriteFile(filepath.Join(wtPath, "README.md"), []byte("branch change\n"), 0o644); err != nil {
		t.Fatalf("write wt README: %v", err)
	}
	if _, err := run(ctx, wtPath, "add", "README.md"); err != nil {
		t.Fatalf("wt add: %v", err)
	}
	if _, err := run(ctx, wtPath, "commit", "-m", "branch edit"); err != nil {
		t.Fatalf("wt commit: %v", err)
	}

	// Clean check before main diverges.
	res, err := CheckMerge(ctx, repo, branch)
	if err != nil {
		t.Fatalf("CheckMerge clean: %v", err)
	}
	if !res.Clean || res.TargetDirty || len(res.Conflicts) != 0 {
		t.Fatalf("expected clean merge check, got %+v", res)
	}

	// Diverge main on README.md to trigger a conflict.
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("main conflicting change\n"), 0o644); err != nil {
		t.Fatalf("write main README: %v", err)
	}
	if _, err := run(ctx, repo, "add", "README.md"); err != nil {
		t.Fatalf("main add: %v", err)
	}
	if _, err := run(ctx, repo, "commit", "-m", "main edit"); err != nil {
		t.Fatalf("main commit: %v", err)
	}

	res, err = CheckMerge(ctx, repo, branch)
	if err != nil {
		t.Fatalf("CheckMerge conflict: %v", err)
	}
	if res.Clean || res.TargetDirty || len(res.Conflicts) == 0 || res.Conflicts[0] != "README.md" {
		t.Fatalf("expected README.md conflict, got %+v", res)
	}

	// Main working tree must remain completely clean after zero-touch check.
	st, err := Status(ctx, repo)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if cleaned := strings.TrimSpace(strings.ReplaceAll(st, "?? .litecode/", "")); cleaned != "" {
		t.Fatalf("expected clean repo after CheckMerge, got %q", st)
	}

	// Dirty target check.
	if err := os.WriteFile(filepath.Join(repo, "dirty.txt"), []byte("uncommitted"), 0o644); err != nil {
		t.Fatalf("write dirty.txt: %v", err)
	}
	res, err = CheckMerge(ctx, repo, branch)
	if err != nil {
		t.Fatalf("CheckMerge dirty: %v", err)
	}
	if !res.TargetDirty {
		t.Fatalf("expected TargetDirty=true, got %+v", res)
	}
}

func TestCommitAndMergeWithOptionsStrategiesAndSelective(t *testing.T) {
	ctx := context.Background()

	// 1. Selective files + Squash
	repo := initTestRepo(t)
	wt1 := filepath.Join(repo, ".litecode", "worktrees", "s-squash")
	b1 := "litecode/s-squash"
	if err := WorktreeAdd(ctx, repo, wt1, b1); err != nil {
		t.Fatalf("WorktreeAdd wt1: %v", err)
	}
	// Create three files in wt1: keep.txt (selected), skip.txt (untracked), prestaged.txt (pre-staged but unselected).
	if err := os.WriteFile(filepath.Join(wt1, "keep.txt"), []byte("keep\n"), 0o644); err != nil {
		t.Fatalf("write keep.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wt1, "skip.txt"), []byte("skip\n"), 0o644); err != nil {
		t.Fatalf("write skip.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wt1, "prestaged.txt"), []byte("prestaged\n"), 0o644); err != nil {
		t.Fatalf("write prestaged.txt: %v", err)
	}
	if _, err := run(ctx, wt1, "add", "prestaged.txt"); err != nil {
		t.Fatalf("pre-stage prestaged.txt: %v", err)
	}
	if err := CommitAndMergeWithOptions(ctx, repo, wt1, b1, "squash selective", MergeStrategySquash, []string{"keep.txt"}); err != nil {
		t.Fatalf("CommitAndMergeWithOptions squash: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "keep.txt")); err != nil {
		t.Fatalf("expected keep.txt in main repo: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "skip.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected skip.txt NOT merged, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "prestaged.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected pre-staged unselected prestaged.txt NOT merged, stat err=%v", err)
	}
	// skip.txt and prestaged.txt should still remain in wt1.
	st, err := Status(ctx, wt1)
	if err != nil || !strings.Contains(st, "skip.txt") || !strings.Contains(st, "prestaged.txt") {
		t.Fatalf("expected skip.txt and prestaged.txt remaining in wt1 status, got %q", st)
	}

	// 2. Rebase-FF
	repo2 := initTestRepo(t)
	wt2 := filepath.Join(repo2, ".litecode", "worktrees", "s-rebase")
	b2 := "litecode/s-rebase"
	if err := WorktreeAdd(ctx, repo2, wt2, b2); err != nil {
		t.Fatalf("WorktreeAdd wt2: %v", err)
	}
	// Advance main on a non-conflicting file.
	if err := os.WriteFile(filepath.Join(repo2, "main.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatalf("write main.txt: %v", err)
	}
	if _, err := run(ctx, repo2, "add", "main.txt"); err != nil {
		t.Fatalf("add main.txt: %v", err)
	}
	if _, err := run(ctx, repo2, "commit", "-m", "advance main"); err != nil {
		t.Fatalf("commit main.txt: %v", err)
	}
	// Modify another file in wt2.
	if err := os.WriteFile(filepath.Join(wt2, "feature.txt"), []byte("feat\n"), 0o644); err != nil {
		t.Fatalf("write feature.txt: %v", err)
	}
	if err := CommitAndMergeWithOptions(ctx, repo2, wt2, b2, "rebase feature", MergeStrategyRebaseFF, nil); err != nil {
		t.Fatalf("CommitAndMergeWithOptions rebase-ff: %v", err)
	}
	// Verify linear history (no merge commit, 3 commits total).
	logOut, err := run(ctx, repo2, "rev-list", "--count", "HEAD")
	if err != nil || strings.TrimSpace(logOut) != "3" {
		t.Fatalf("expected 3 linear commits after rebase-ff, got %q (err=%v)", strings.TrimSpace(logOut), err)
	}
}

func TestStagePatchDiscardAndPathTraversal(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wt := filepath.Join(repo, ".litecode", "worktrees", "s-stage")
	if err := WorktreeAdd(ctx, repo, wt, "litecode/s-stage"); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}

	// Prepare multi-hunk tracked file.
	initial := "line1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\nline9\nline10\n"
	if err := os.WriteFile(filepath.Join(wt, "multi.txt"), []byte(initial), 0o644); err != nil {
		t.Fatalf("write multi.txt: %v", err)
	}
	if _, err := run(ctx, wt, "add", "multi.txt"); err != nil {
		t.Fatalf("add multi: %v", err)
	}
	if _, err := run(ctx, wt, "commit", "-m", "add multi"); err != nil {
		t.Fatalf("commit multi: %v", err)
	}

	// Modify line1 and line10.
	modified := "LINE1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\nline9\nLINE10\n"
	if err := os.WriteFile(filepath.Join(wt, "multi.txt"), []byte(modified), 0o644); err != nil {
		t.Fatalf("modify multi: %v", err)
	}

	// Stage only first hunk via ApplyPatchCached.
	patch := `diff --git a/multi.txt b/multi.txt
--- a/multi.txt
+++ b/multi.txt
@@ -1,3 +1,3 @@
-line1
+LINE1
 line2
 line3
`
	if err := ApplyPatchCached(ctx, wt, patch, false); err != nil {
		t.Fatalf("ApplyPatchCached stage: %v", err)
	}
	cachedDiff, err := run(ctx, wt, "diff", "--cached")
	if err != nil {
		t.Fatalf("diff --cached: %v", err)
	}
	if !strings.Contains(cachedDiff, "+LINE1") || strings.Contains(cachedDiff, "+LINE10") {
		t.Fatalf("expected only first hunk staged, got:\n%s", cachedDiff)
	}

	// Unstage via reverse patch.
	if err := ApplyPatchCached(ctx, wt, patch, true); err != nil {
		t.Fatalf("ApplyPatchCached reverse: %v", err)
	}
	cachedNames, _ := run(ctx, wt, "diff", "--cached", "--name-only")
	if strings.TrimSpace(cachedNames) != "" {
		t.Fatalf("expected empty staging area, got %q", cachedNames)
	}

	// Test DiscardFiles on tracked + untracked files.
	if err := os.WriteFile(filepath.Join(wt, "untracked.txt"), []byte("temp"), 0o644); err != nil {
		t.Fatalf("write untracked: %v", err)
	}
	if err := DiscardFiles(ctx, wt, []string{"multi.txt", "untracked.txt"}); err != nil {
		t.Fatalf("DiscardFiles: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wt, "untracked.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected untracked.txt deleted, err=%v", err)
	}
	restored, _ := os.ReadFile(filepath.Join(wt, "multi.txt"))
	if string(restored) != initial {
		t.Fatalf("expected multi.txt restored, got %q", string(restored))
	}

	// Path traversal and .git rejection.
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outsideFile, []byte("x"), 0o644)
	_ = os.Symlink(outsideFile, filepath.Join(wt, "escape-link"))

	badPaths := []string{"", ".", "../outside", "a/../../outside", "/etc/passwd", ".git/config", "escape-link"}
	for _, bp := range badPaths {
		if err := DiscardFiles(ctx, wt, []string{bp}); err == nil {
			t.Fatalf("expected DiscardFiles to reject %q", bp)
		}
		if err := StageFiles(ctx, wt, []string{bp}); err == nil {
			t.Fatalf("expected StageFiles to reject %q", bp)
		}
	}
}

func TestInspectRiskyFiles(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)

	_ = os.WriteFile(filepath.Join(repo, ".env.local"), []byte("SECRET=1"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "server.pem"), []byte("PEM"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "big.bin"), make([]byte, 200), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "normal.txt"), []byte("ok"), 0o644)

	warnings, err := InspectRiskyFiles(ctx, repo, 100)
	if err != nil {
		t.Fatalf("InspectRiskyFiles: %v", err)
	}
	found := make(map[string]string)
	for _, w := range warnings {
		found[w.Path] = w.Reason
	}
	if _, ok := found[".env.local"]; !ok {
		t.Fatalf("expected .env.local warning, got %+v", warnings)
	}
	if _, ok := found["server.pem"]; !ok {
		t.Fatalf("expected server.pem warning, got %+v", warnings)
	}
	if _, ok := found["big.bin"]; !ok {
		t.Fatalf("expected big.bin size warning, got %+v", warnings)
	}
	if _, ok := found["normal.txt"]; ok {
		t.Fatalf("did not expect warning for normal.txt, got %+v", warnings)
	}
}

func TestCheckpointsCreateRestoreAndDelete(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wt := filepath.Join(repo, ".litecode", "worktrees", "s-cp")
	if err := WorktreeAdd(ctx, repo, wt, "litecode/s-cp"); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}

	// Modify tracked file and create untracked file (do NOT stage them).
	if err := os.WriteFile(filepath.Join(wt, "README.md"), []byte("turn1\n"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wt, "turn1-new.txt"), []byte("new1\n"), 0o644); err != nil {
		t.Fatalf("write turn1-new: %v", err)
	}

	sha, err := CreateCheckpoint(ctx, wt, "s-cp", "turn-1")
	if err != nil || sha == "" {
		t.Fatalf("CreateCheckpoint: sha=%q, err=%v", sha, err)
	}

	// Critical invariant: real staging index must remain unstaged!
	cached, err := run(ctx, wt, "diff", "--cached", "--name-only")
	if err != nil || strings.TrimSpace(cached) != "" {
		t.Fatalf("expected real index to remain unstaged, got %q (err=%v)", cached, err)
	}

	// Mutate further: delete README.md, modify turn1-new.txt, add extra.txt.
	_ = os.Remove(filepath.Join(wt, "README.md"))
	_ = os.WriteFile(filepath.Join(wt, "turn1-new.txt"), []byte("corrupted\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wt, "extra.txt"), []byte("extra\n"), 0o644)

	if err := RestoreCheckpoint(ctx, wt, "s-cp", "turn-1"); err != nil {
		t.Fatalf("RestoreCheckpoint: %v", err)
	}

	// Real staging index must remain clean after RestoreCheckpoint.
	cachedAfterRestore, err := run(ctx, wt, "diff", "--cached", "--name-only")
	if err != nil || strings.TrimSpace(cachedAfterRestore) != "" {
		t.Fatalf("expected real index to remain unstaged after RestoreCheckpoint, got %q (err=%v)", cachedAfterRestore, err)
	}

	readmeBytes, err := os.ReadFile(filepath.Join(wt, "README.md"))
	if err != nil || string(readmeBytes) != "turn1\n" {
		t.Fatalf("expected README.md restored to turn1, got %q (err=%v)", string(readmeBytes), err)
	}
	newBytes, err := os.ReadFile(filepath.Join(wt, "turn1-new.txt"))
	if err != nil || string(newBytes) != "new1\n" {
		t.Fatalf("expected turn1-new.txt restored, got %q (err=%v)", string(newBytes), err)
	}
	if _, err := os.Stat(filepath.Join(wt, "extra.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected extra.txt removed after restore, err=%v", err)
	}

	if err := DeleteSessionCheckpoints(ctx, repo, "s-cp"); err != nil {
		t.Fatalf("DeleteSessionCheckpoints: %v", err)
	}
	if err := RestoreCheckpoint(ctx, wt, "s-cp", "turn-1"); err == nil {
		t.Fatal("expected RestoreCheckpoint to fail after DeleteSessionCheckpoints")
	}
}

func TestPruneOrphanWorktreesAndBootstrap(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)

	// Setup active and orphan worktrees.
	wtActive := filepath.Join(repo, ".litecode", "worktrees", "active-1")
	wtOrphan := filepath.Join(repo, ".litecode", "worktrees", "orphan-1")
	if err := WorktreeAdd(ctx, repo, wtActive, "litecode/active-1"); err != nil {
		t.Fatalf("WorktreeAdd active: %v", err)
	}
	if err := WorktreeAdd(ctx, repo, wtOrphan, "litecode/orphan-1"); err != nil {
		t.Fatalf("WorktreeAdd orphan: %v", err)
	}
	if _, err := CreateCheckpoint(ctx, wtOrphan, "orphan-1", "t1"); err != nil {
		t.Fatalf("CreateCheckpoint orphan: %v", err)
	}
	// Stray non-directory file and invalid session ID directory should be ignored.
	strayFile := filepath.Join(repo, ".litecode", "worktrees", ".DS_Store")
	if err := os.WriteFile(strayFile, []byte("junk"), 0o644); err != nil {
		t.Fatalf("write stray file: %v", err)
	}
	invalidDir := filepath.Join(repo, ".litecode", "worktrees", "bad..id")
	if err := os.MkdirAll(invalidDir, 0o755); err != nil {
		t.Fatalf("mkdir invalid dir: %v", err)
	}

	pruned, err := PruneOrphanWorktrees(ctx, repo, map[string]bool{"active-1": true})
	if err != nil {
		t.Fatalf("PruneOrphanWorktrees: %v", err)
	}
	if len(pruned) != 1 || pruned[0] != "orphan-1" {
		t.Fatalf("expected [orphan-1] pruned, got %v", pruned)
	}
	if _, err := os.Stat(wtOrphan); !os.IsNotExist(err) {
		t.Fatalf("expected orphan worktree removed, err=%v", err)
	}
	if _, err := os.Stat(wtActive); err != nil {
		t.Fatalf("expected active worktree preserved, err=%v", err)
	}
	if _, err := os.Stat(strayFile); err != nil {
		t.Fatalf("expected stray file .DS_Store untouched, err=%v", err)
	}
	if _, err := os.Stat(invalidDir); err != nil {
		t.Fatalf("expected invalid-ID dir untouched, err=%v", err)
	}

	// Test RunWorktreeBootstrap: valid config.
	_ = os.WriteFile(filepath.Join(repo, ".env.local"), []byte("TOKEN=abc\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(repo, "node_modules", "pkg"), 0o755)
	cfgJSON := `{
		"copyIgnoredFiles": [".env.local"],
		"symlinkDirs": ["node_modules"],
		"postCreateCommand": "echo bootstrapped > .bootstrapped"
	}`
	if err := os.WriteFile(filepath.Join(repo, ".litecode.json"), []byte(cfgJSON), 0o644); err != nil {
		t.Fatalf("write .litecode.json: %v", err)
	}

	if err := RunWorktreeBootstrap(ctx, repo, wtActive); err != nil {
		t.Fatalf("RunWorktreeBootstrap: %v", err)
	}
	envBytes, err := os.ReadFile(filepath.Join(wtActive, ".env.local"))
	if err != nil || string(envBytes) != "TOKEN=abc\n" {
		t.Fatalf("expected .env.local copied, got %q (err=%v)", string(envBytes), err)
	}
	linkInfo, err := os.Lstat(filepath.Join(wtActive, "node_modules"))
	if err != nil || linkInfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected node_modules symlinked, err=%v", err)
	}
	bootBytes, err := os.ReadFile(filepath.Join(wtActive, ".bootstrapped"))
	if err != nil || strings.TrimSpace(string(bootBytes)) != "bootstrapped" {
		t.Fatalf("expected postCreateCommand output, got %q (err=%v)", string(bootBytes), err)
	}

	// Re-running RunWorktreeBootstrap on the same worktree must be idempotent (existing symlinkDirs).
	if err := RunWorktreeBootstrap(ctx, repo, wtActive); err != nil {
		t.Fatalf("RunWorktreeBootstrap idempotent second call: %v", err)
	}

	// Test RunWorktreeBootstrap: malicious ../ traversal rejection.
	badCfg := `{"copyIgnoredFiles": ["../etc/passwd"]}`
	_ = os.WriteFile(filepath.Join(repo, ".litecode.json"), []byte(badCfg), 0o644)
	if err := RunWorktreeBootstrap(ctx, repo, wtActive); err == nil {
		t.Fatal("expected RunWorktreeBootstrap to reject ../ path traversal")
	}

	// Test RunWorktreeBootstrapWithOptions: allowPostCreate=false skips postCreateCommand.
	skipCfg := `{
		"copyIgnoredFiles": [".env.local"],
		"postCreateCommand": "echo should-not-run > .skipped"
	}`
	if err := os.WriteFile(filepath.Join(repo, ".litecode.json"), []byte(skipCfg), 0o644); err != nil {
		t.Fatalf("write skipCfg: %v", err)
	}
	if err := RunWorktreeBootstrapWithOptions(ctx, repo, wtActive, false); err != nil {
		t.Fatalf("RunWorktreeBootstrapWithOptions(false): %v", err)
	}
	if _, err := os.Stat(filepath.Join(wtActive, ".skipped")); !os.IsNotExist(err) {
		t.Fatalf("expected postCreateCommand to be skipped when allowPostCreate=false")
	}

	// Verify .litecode/ was added idempotently (exactly once) to .git/info/exclude.
	excludeBytes, err := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	if err != nil {
		t.Fatalf("read info/exclude: %v", err)
	}
	count := 0
	for _, line := range strings.Split(string(excludeBytes), "\n") {
		if strings.TrimSpace(line) == ".litecode/" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected .litecode/ once in info/exclude, got %d (%q)", count, string(excludeBytes))
	}
}

func TestWorktreeAddFromValidationAndEmptyRepo(t *testing.T) {
	ctx := context.Background()
	emptyRepo := t.TempDir()
	if _, err := run(ctx, emptyRepo, "init"); err != nil {
		t.Fatalf("git init: %v", err)
	}

	wt := filepath.Join(emptyRepo, ".litecode", "worktrees", "s1")
	if err := WorktreeAddFrom(ctx, emptyRepo, wt, "", ""); err == nil {
		t.Fatal("expected empty branchName error")
	}
	if err := WorktreeAddFrom(ctx, emptyRepo, wt, "-evil", ""); err == nil {
		t.Fatal("expected dash-prefixed branchName error")
	}
	if err := WorktreeAddFrom(ctx, emptyRepo, wt, "litecode/s1", "-evil"); err == nil {
		t.Fatal("expected dash-prefixed baseRef error")
	}
	err := WorktreeAddFrom(ctx, emptyRepo, wt, "litecode/s1", "")
	if err == nil || !strings.Contains(err.Error(), "no commits yet") {
		t.Fatalf("expected friendly no-commits error, got %v", err)
	}
}
