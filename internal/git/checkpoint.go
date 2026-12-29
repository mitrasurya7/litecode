package git

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func validateCheckpointID(name, val string) error {
	if val == "" || len(val) > 128 {
		return fmt.Errorf("invalid %s: length must be 1..128", name)
	}
	if val == "." || val == ".." || strings.Contains(val, "..") || strings.HasSuffix(val, ".lock") {
		return fmt.Errorf("invalid %s: %q", name, val)
	}
	for i := 0; i < len(val); i++ {
		c := val[i]
		isValid := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-'
		if !isValid {
			return fmt.Errorf("invalid %s character %q in %q", name, c, val)
		}
	}
	return nil
}

func checkpointRef(sessionID, turnID string) string {
	return fmt.Sprintf("refs/litecode/checkpoints/%s/%s", sessionID, turnID)
}

func runWithEnv(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), extraEnv...)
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

func copyFileIfExists(src, dst string) (bool, error) {
	in, err := os.Open(src)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return false, err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return false, err
	}
	return true, out.Close()
}

// CreateCheckpoint snapshots the entire worktreePath (including untracked files) using an isolated
// temporary GIT_INDEX_FILE so the real staging index is never mutated, and stores the tree SHA
// at refs/litecode/checkpoints/<sessionID>/<turnID>.
func CreateCheckpoint(ctx context.Context, worktreePath, sessionID, turnID string) (string, error) {
	if err := validateCheckpointID("sessionID", sessionID); err != nil {
		return "", err
	}
	if err := validateCheckpointID("turnID", turnID); err != nil {
		return "", err
	}

	idxRel, err := run(ctx, worktreePath, "rev-parse", "--git-path", "index")
	if err != nil {
		return "", err
	}
	idxPath := strings.TrimSpace(idxRel)
	if !filepath.IsAbs(idxPath) {
		idxPath = filepath.Join(worktreePath, idxPath)
	}

	tmpFile, err := os.CreateTemp("", "litecode-index-*")
	if err != nil {
		return "", fmt.Errorf("create temp index: %w", err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)

	copied, err := copyFileIfExists(idxPath, tmpPath)
	if err != nil {
		return "", fmt.Errorf("copy index: %w", err)
	}
	if !copied {
		// Git rejects an empty 0-byte file as GIT_INDEX_FILE; remove so git creates a fresh one.
		_ = os.Remove(tmpPath)
	}

	env := []string{"GIT_INDEX_FILE=" + tmpPath}
	if _, err := runWithEnv(ctx, worktreePath, env, "add", "-A"); err != nil {
		return "", err
	}
	treeOut, err := runWithEnv(ctx, worktreePath, env, "write-tree")
	if err != nil {
		return "", err
	}
	treeSHA := strings.TrimSpace(treeOut)
	if treeSHA == "" {
		return "", fmt.Errorf("git write-tree returned empty SHA")
	}

	ref := checkpointRef(sessionID, turnID)
	if _, err := run(ctx, worktreePath, "update-ref", ref, treeSHA); err != nil {
		return "", err
	}
	return treeSHA, nil
}

// RestoreCheckpoint restores worktreePath to the snapshot stored at
// refs/litecode/checkpoints/<sessionID>/<turnID> and removes extra untracked files (excluding .litecode/).
func RestoreCheckpoint(ctx context.Context, worktreePath, sessionID, turnID string) error {
	if err := validateCheckpointID("sessionID", sessionID); err != nil {
		return err
	}
	if err := validateCheckpointID("turnID", turnID); err != nil {
		return err
	}

	ref := checkpointRef(sessionID, turnID)
	if _, err := run(ctx, worktreePath, "rev-parse", "--verify", ref+"^{tree}"); err != nil {
		return fmt.Errorf("checkpoint not found (%s): %w", ref, err)
	}
	if _, err := run(ctx, worktreePath, "read-tree", "--reset", "-u", ref); err != nil {
		return err
	}
	if _, err := run(ctx, worktreePath, "clean", "-fd", "--exclude=.litecode"); err != nil {
		return err
	}
	// Reset the real staging index back to HEAD without modifying working-tree files,
	// since read-tree --reset -u stages the entire checkpoint tree (including untracked/unstaged files).
	if _, err := run(ctx, worktreePath, "reset", "-q", "HEAD"); err != nil {
		_, _ = run(ctx, worktreePath, "rm", "--cached", "-r", "-q", "--ignore-unmatch", ".")
	}
	return nil
}

// DeleteSessionCheckpoints removes all checkpoint refs for sessionID in repoPath.
func DeleteSessionCheckpoints(ctx context.Context, repoPath, sessionID string) error {
	if err := validateCheckpointID("sessionID", sessionID); err != nil {
		return err
	}
	prefix := fmt.Sprintf("refs/litecode/checkpoints/%s", sessionID)
	out, err := run(ctx, repoPath, "for-each-ref", "--format=%(refname)", prefix)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		ref := strings.TrimSpace(line)
		if ref == "" {
			continue
		}
		if _, err := run(ctx, repoPath, "update-ref", "-d", ref); err != nil {
			return err
		}
	}
	return nil
}
