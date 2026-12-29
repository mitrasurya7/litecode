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
func PruneOrphanWorktrees(ctx context.Context, repoPath string, activeSessionIDs map[string]bool) ([]string, error) {
	worktreesDir := filepath.Join(repoPath, ".litecode", "worktrees")
	entries, err := os.ReadDir(worktreesDir)
	if err != nil {
		if os.IsNotExist(err) {
			_, _ = run(ctx, repoPath, "worktree", "prune")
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
		if err := WorktreeRemove(ctx, repoPath, wtPath, "litecode/"+id); err != nil && firstErr == nil {
			firstErr = err
		}
		if _, err := run(ctx, repoPath, "branch", "-D", "litecode/sub-"+id); err != nil {
			if !strings.Contains(err.Error(), "not found") && firstErr == nil {
				firstErr = err
			}
		}
		if err := DeleteSessionCheckpoints(ctx, repoPath, id); err != nil && firstErr == nil {
			firstErr = err
		}
		pruned = append(pruned, id)
	}

	_, _ = run(ctx, repoPath, "worktree", "prune")
	return pruned, firstErr
}

// RunWorktreeBootstrap reads optional <repoPath>/.litecode.json, validates all paths,
// copies listed ignored files, symlinks listed directories, and runs postCreateCommand.
func RunWorktreeBootstrap(ctx context.Context, repoPath, worktreePath string) error {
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
