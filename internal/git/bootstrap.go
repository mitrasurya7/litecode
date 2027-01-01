package git

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// BootstrapConfig defines optional per-repository worktree initialization in .litecode.json.
type BootstrapConfig struct {
	CopyIgnoredFiles  []string `json:"copyIgnoredFiles"`
	SymlinkDirs       []string `json:"symlinkDirs"`
	PostCreateCommand string   `json:"postCreateCommand"`
}

// PruneOrphanWorktrees scans <repoPath>/.litecode/worktrees/* and removes worktrees,
// branches (litecode/<id>, litecode/sub-<id>), and checkpoint refs not in activeSessionIDs.
// Supports both single-repo workspaces and multi-repo parent folders (sub-repos).
func PruneOrphanWorktrees(ctx context.Context, repoPath string, activeSessionIDs map[string]bool) ([]string, error) {
	worktreesDir := filepath.Join(repoPath, ".litecode", "worktrees")
	entries, err := os.ReadDir(worktreesDir)
	if err != nil {
		if os.IsNotExist(err) {
			pruneWorktreeMetadata(ctx, repoPath)
			return nil, nil
		}
		return nil, err
	}

	var pruned []string
	var firstErr error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		if validateCheckpointID("sessionID", id) != nil {
			continue
		}
		if activeSessionIDs[id] {
			continue
		}
		wtPath := filepath.Join(worktreesDir, id)
		origin := resolveWorktreeOriginRepo(wtPath, repoPath)
		if err := WorktreeRemove(ctx, origin, wtPath, "litecode/"+id); err != nil && firstErr == nil {
			firstErr = err
		}
		if _, err := run(ctx, origin, "branch", "-D", "litecode/sub-"+id); err != nil {
			if !strings.Contains(err.Error(), "not found") && firstErr == nil {
				firstErr = err
			}
		}
		if err := DeleteSessionCheckpoints(ctx, origin, id); err != nil && firstErr == nil {
			firstErr = err
		}
		pruned = append(pruned, id)
	}

	pruneWorktreeMetadata(ctx, repoPath)
	return pruned, firstErr
}

// resolveWorktreeOriginRepo reads <wtPath>/.git ("gitdir: <origin>/.git/worktrees/<name>")
// to find the owning repository, falling back to fallbackRepo.
func resolveWorktreeOriginRepo(wtPath, fallbackRepo string) string {
	data, err := os.ReadFile(filepath.Join(wtPath, ".git"))
	if err != nil {
		return fallbackRepo
	}
	line := strings.TrimSpace(string(data))
	if !strings.HasPrefix(line, "gitdir:") {
		return fallbackRepo
	}
	gitdir := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
	if gitdir == "" {
		return fallbackRepo
	}
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Clean(filepath.Join(wtPath, gitdir))
	}
	slash := filepath.ToSlash(gitdir)
	if idx := strings.Index(slash, "/.git/worktrees/"); idx > 0 {
		return filepath.FromSlash(slash[:idx])
	}
	return fallbackRepo
}

func pruneWorktreeMetadata(ctx context.Context, repoPath string) {
	if _, err := os.Stat(filepath.Join(repoPath, ".git")); err == nil {
		_, _ = run(ctx, repoPath, "worktree", "prune")
	}
	for _, sub := range DiscoverSubRepos(ctx, repoPath) {
		_, _ = run(ctx, filepath.Join(repoPath, sub), "worktree", "prune")
	}
}

// RunWorktreeBootstrap reads optional <repoPath>/.litecode.json, validates all paths,
// copies listed ignored files, symlinks listed directories, and runs postCreateCommand.
func RunWorktreeBootstrap(ctx context.Context, repoPath, worktreePath string) error {
	return RunWorktreeBootstrapWithOptions(ctx, repoPath, worktreePath, true)
}

// RunWorktreeBootstrapWithOptions is like RunWorktreeBootstrap, allowing callers
// to disable postCreateCommand execution for untrusted repositories.
func RunWorktreeBootstrapWithOptions(ctx context.Context, repoPath, worktreePath string, allowPostCreate bool) error {
	cfgPath := filepath.Join(repoPath, ".litecode.json")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read .litecode.json: %w", err)
	}

	var cfg BootstrapConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("parse .litecode.json: %w", err)
	}

	for _, rel := range cfg.CopyIgnoredFiles {
		cleanedRepo, err := cleanSafeRelPath(repoPath, rel)
		if err != nil {
			return fmt.Errorf("invalid copyIgnoredFiles entry %q: %w", rel, err)
		}
		cleanedWT, err := cleanSafeRelPath(worktreePath, rel)
		if err != nil {
			return fmt.Errorf("invalid copyIgnoredFiles target %q: %w", rel, err)
		}
		src := filepath.Join(repoPath, filepath.FromSlash(cleanedRepo))
		dst := filepath.Join(worktreePath, filepath.FromSlash(cleanedWT))

		info, err := os.Lstat(src)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("stat %s: %w", rel, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("copyIgnoredFiles entry is not a regular file: %s", rel)
		}
		if err := copyRegularFile(src, dst, info.Mode().Perm()); err != nil {
			return fmt.Errorf("copy %s: %w", rel, err)
		}
	}

	for _, rel := range cfg.SymlinkDirs {
		cleanedRepo, err := cleanSafeRelPath(repoPath, rel)
		if err != nil {
			return fmt.Errorf("invalid symlinkDirs entry %q: %w", rel, err)
		}
		dst := filepath.Join(worktreePath, filepath.FromSlash(cleanedRepo))
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		cleanedWT, err := cleanSafeRelPath(worktreePath, rel)
		if err != nil {
			return fmt.Errorf("invalid symlinkDirs target %q: %w", rel, err)
		}
		src := filepath.Join(repoPath, filepath.FromSlash(cleanedRepo))
		dst = filepath.Join(worktreePath, filepath.FromSlash(cleanedWT))

		info, err := os.Lstat(src)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("stat %s: %w", rel, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("symlinkDirs entry is not a directory: %s", rel)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("mkdir parent for %s: %w", rel, err)
		}
		if err := os.Symlink(src, dst); err != nil {
			return fmt.Errorf("symlink %s: %w", rel, err)
		}
	}

	if allowPostCreate {
		if cmdStr := strings.TrimSpace(cfg.PostCreateCommand); cmdStr != "" {
			var cmd *exec.Cmd
			if runtime.GOOS == "windows" {
				cmd = exec.CommandContext(ctx, "cmd", "/C", cmdStr)
			} else {
				cmd = exec.CommandContext(ctx, "sh", "-c", cmdStr)
			}
			cmd.Dir = worktreePath
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				msg := strings.TrimSpace(stderr.String())
				if msg == "" {
					msg = strings.TrimSpace(stdout.String())
				}
				return fmt.Errorf("postCreateCommand failed: %w (%s)", err, msg)
			}
		}
	}

	return nil
}

func copyRegularFile(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
