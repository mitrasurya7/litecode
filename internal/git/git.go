package git

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, msg)
	}
	return stdout.String(), nil
}

// ValidateRepo verifies that repoPath is an existing directory inside a Git working tree.
func ValidateRepo(ctx context.Context, repoPath string) error {
	info, err := os.Stat(repoPath)
	if err != nil {
		return fmt.Errorf("stat repo path: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("repo path is not a directory: %s", repoPath)
	}
	out, err := run(ctx, repoPath, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		return fmt.Errorf("not a git repository: %w", err)
	}
	if strings.TrimSpace(out) != "true" {
		return fmt.Errorf("path is not inside a git work tree: %s", repoPath)
	}
	return nil
}

// DiscoverSubRepos scans direct child directories (depth 1) of rootPath and returns
// sorted names of subdirectories that are Git repositories.
func DiscoverSubRepos(ctx context.Context, rootPath string) []string {
	entries, err := os.ReadDir(rootPath)
	if err != nil {
		return nil
	}
	var repos []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" {
			continue
		}
		// Skip symlinks and non-directories to avoid cycles.
		if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			continue
		}
		subPath := filepath.Join(rootPath, name)
		// Fast path: require .git entry inside the child folder before invoking git.
		if _, err := os.Stat(filepath.Join(subPath, ".git")); err != nil {
			continue
		}
		if ValidateRepo(ctx, subPath) == nil {
			repos = append(repos, name)
		}
	}
	sort.Strings(repos)
	return repos
}

// WorktreeAdd creates a new git worktree on a new branch from HEAD.
func WorktreeAdd(ctx context.Context, repoPath, worktreePath, branchName string) error {
	return WorktreeAddFrom(ctx, repoPath, worktreePath, branchName, "")
}

// WorktreeAddFrom creates a new git worktree on a new branch branched from baseRef (or HEAD if empty).
func WorktreeAddFrom(ctx context.Context, repoPath, worktreePath, branchName, baseRef string) error {
	if err := os.MkdirAll(filepath.Dir(worktreePath), 0o755); err != nil {
		return fmt.Errorf("create worktree parent dir: %w", err)
	}
	args := []string{"worktree", "add", "-b", branchName, worktreePath}
	if ref := strings.TrimSpace(baseRef); ref != "" {
		args = append(args, ref)
	}
	_, err := run(ctx, repoPath, args...)
	return err
}

// WorktreeRemove forcibly removes a git worktree and deletes its temporary branch.
func WorktreeRemove(ctx context.Context, repoPath, worktreePath, branchName string) error {
	var firstErr error
	if _, err := run(ctx, repoPath, "worktree", "remove", "--force", worktreePath); err != nil {
		// If the directory was already removed externally, prune will clean metadata.
		if _, statErr := os.Stat(worktreePath); !os.IsNotExist(statErr) {
			firstErr = err
		}
	}
	_, _ = run(ctx, repoPath, "worktree", "prune")
	if err := os.RemoveAll(worktreePath); err != nil && firstErr == nil {
		firstErr = err
	}
	if branchName != "" {
		if _, err := run(ctx, repoPath, "branch", "-D", branchName); err != nil {
			if !strings.Contains(err.Error(), "not found") && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// Status returns the short porcelain status for the given worktree.
func Status(ctx context.Context, worktreePath string) (string, error) {
	return run(ctx, worktreePath, "status", "--porcelain")
}

// CurrentBranch returns the active checked-out branch name for dir (or short HEAD SHA if detached).
func CurrentBranch(ctx context.Context, dir string) (string, error) {
	if out, err := run(ctx, dir, "symbolic-ref", "--short", "HEAD"); err == nil {
		if b := strings.TrimSpace(out); b != "" {
			return b, nil
		}
	}
	out, err := run(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	b := strings.TrimSpace(out)
	if b == "HEAD" {
		if sha, shaErr := run(ctx, dir, "rev-parse", "--short", "HEAD"); shaErr == nil {
			if s := strings.TrimSpace(sha); s != "" {
				return s, nil
			}
		}
	}
	return b, nil
}

// Diff returns the unified diff against HEAD in the given worktree.
func Diff(ctx context.Context, worktreePath string) (string, error) {
	out, err := run(ctx, worktreePath, "diff", "HEAD")
	if err != nil {
		// Fallback for repositories with no commits yet.
		return run(ctx, worktreePath, "diff")
	}
	return out, nil
}

// CommitAndMerge stages and commits any pending changes in worktreePath, then merges branchName into repoPath.
func CommitAndMerge(ctx context.Context, repoPath, worktreePath, branchName, commitMsg string) error {
	status, err := Status(ctx, worktreePath)
	if err != nil {
		return err
	}
	if strings.TrimSpace(status) != "" {
		if _, err := run(ctx, worktreePath, "add", "-A"); err != nil {
			return err
		}
		if strings.TrimSpace(commitMsg) == "" {
			commitMsg = "litecode: apply session " + branchName
		}
		if _, err := run(ctx, worktreePath, "commit", "-m", commitMsg); err != nil {
			return err
		}
	}

	if _, err := run(ctx, repoPath, "merge", "--no-edit", branchName); err != nil {
		// Keep the user's main working tree clean if merge conflicts occur.
		_, _ = run(ctx, repoPath, "merge", "--abort")
		return err
	}
	return nil
}
