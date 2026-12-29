package git

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const DefaultMaxRiskyBytes int64 = 5 * 1024 * 1024

// RiskyFileWarning describes a dirty or untracked file that may be too large or contain secrets.
type RiskyFileWarning struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Size   int64  `json:"size,omitempty"`
}

func isWithinBase(absBase, target string, allowEqual bool) bool {
	if allowEqual && target == absBase {
		return true
	}
	return strings.HasPrefix(target, absBase+string(filepath.Separator))
}

// cleanSafeRelPath validates that rel is a safe relative path inside baseDir,
// rejecting empty paths, absolute paths, .git paths, .. traversal, and external symlinks.
func cleanSafeRelPath(baseDir, rel string) (string, error) {
	if strings.TrimSpace(rel) == "" || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("invalid relative path: %q", rel)
	}
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") {
		return "", fmt.Errorf("absolute path not allowed: %q", rel)
	}
	cleaned := filepath.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path traversal not allowed: %q", rel)
	}
	for _, seg := range strings.Split(cleaned, string(filepath.Separator)) {
		if seg == ".git" {
			return "", fmt.Errorf(".git path not allowed: %q", rel)
		}
	}

	absBase, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		return "", fmt.Errorf("resolve base dir: %w", err)
	}
	full := filepath.Join(absBase, cleaned)

	if info, lerr := os.Lstat(full); lerr == nil {
		resolved, rerr := filepath.EvalSymlinks(full)
		if rerr != nil {
			// Handle broken symlinks by inspecting the link target directly.
			if info.Mode()&os.ModeSymlink != 0 {
				linkTarget, readErr := os.Readlink(full)
				if readErr != nil {
					return "", fmt.Errorf("read symlink %q: %w", rel, readErr)
				}
				if !filepath.IsAbs(linkTarget) {
					linkTarget = filepath.Join(filepath.Dir(full), linkTarget)
				}
				linkTarget = filepath.Clean(linkTarget)
				if !isWithinBase(absBase, linkTarget, false) {
					return "", fmt.Errorf("symlink escapes workspace: %q", rel)
				}
			} else {
				return "", fmt.Errorf("resolve path %q: %w", rel, rerr)
			}
		} else if !isWithinBase(absBase, resolved, false) {
			return "", fmt.Errorf("path escapes workspace via symlink: %q", rel)
		}
	} else if os.IsNotExist(lerr) {
		// Walk up to the deepest existing ancestor to ensure no parent symlink escapes baseDir.
		cur := filepath.Dir(full)
		for len(cur) >= len(absBase) {
			if _, serr := os.Lstat(cur); serr == nil {
				resolved, rerr := filepath.EvalSymlinks(cur)
				if rerr != nil {
					return "", fmt.Errorf("resolve ancestor %q: %w", rel, rerr)
				}
				if !isWithinBase(absBase, resolved, true) {
					return "", fmt.Errorf("ancestor escapes workspace via symlink: %q", rel)
				}
				break
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	} else {
		return "", fmt.Errorf("stat path %q: %w", rel, lerr)
	}

	return filepath.ToSlash(cleaned), nil
}

func cleanSafeRelPaths(worktreePath string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	cleaned := make([]string, 0, len(paths))
	for _, p := range paths {
		c, err := cleanSafeRelPath(worktreePath, p)
		if err != nil {
			return nil, err
		}
		cleaned = append(cleaned, c)
	}
	return cleaned, nil
}

// StageFiles stages the specified relative paths in worktreePath.
func StageFiles(ctx context.Context, worktreePath string, paths []string) error {
	cleaned, err := cleanSafeRelPaths(worktreePath, paths)
	if err != nil || len(cleaned) == 0 {
		return err
	}
	args := append([]string{"add", "--"}, cleaned...)
	_, err = run(ctx, worktreePath, args...)
	return err
}

// UnstageFiles unstages the specified relative paths in worktreePath.
func UnstageFiles(ctx context.Context, worktreePath string, paths []string) error {
	cleaned, err := cleanSafeRelPaths(worktreePath, paths)
	if err != nil || len(cleaned) == 0 {
		return err
	}
	args := append([]string{"reset", "-q", "HEAD", "--"}, cleaned...)
	if _, err := run(ctx, worktreePath, args...); err != nil {
		// Fallback for repositories with no commits yet.
		rmArgs := append([]string{"rm", "--cached", "--ignore-unmatch", "-r", "--"}, cleaned...)
		_, rmErr := run(ctx, worktreePath, rmArgs...)
		return rmErr
	}
	return nil
}

// DiscardFiles restores tracked files and deletes untracked files safely inside worktreePath.
func DiscardFiles(ctx context.Context, worktreePath string, paths []string) error {
	cleaned, err := cleanSafeRelPaths(worktreePath, paths)
	if err != nil || len(cleaned) == 0 {
		return err
	}

	lsArgs := append([]string{"ls-files", "--others", "--exclude-standard", "-z", "--"}, cleaned...)
	untrackedOut, err := run(ctx, worktreePath, lsArgs...)
	if err != nil {
		return err
	}
	untrackedSet := make(map[string]bool)
	for _, item := range strings.Split(untrackedOut, "\x00") {
		if item != "" {
			untrackedSet[filepath.ToSlash(item)] = true
		}
	}

	var tracked []string
	for _, p := range cleaned {
		if untrackedSet[p] {
			if err := os.RemoveAll(filepath.Join(worktreePath, filepath.FromSlash(p))); err != nil {
				return fmt.Errorf("remove untracked %s: %w", p, err)
			}
		} else {
			tracked = append(tracked, p)
		}
	}

	if len(tracked) > 0 {
		coArgs := append([]string{"checkout", "--"}, tracked...)
		if _, err := run(ctx, worktreePath, coArgs...); err != nil {
			return err
		}
	}
	return nil
}

// ApplyPatchCached applies a unified diff patch to the index (staging or unstaging when reverse=true).
func ApplyPatchCached(ctx context.Context, worktreePath, patch string, reverse bool) error {
	if strings.TrimSpace(patch) == "" {
		return fmt.Errorf("empty patch")
	}
	args := []string{"apply", "--cached"}
	if reverse {
		args = append(args, "--reverse")
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = worktreePath
	cmd.Stdin = strings.NewReader(patch)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, msg)
	}
	return nil
}

// InspectRiskyFiles scans dirty and untracked files in worktreePath for oversized files
// or filenames matching sensitive secret patterns.
func InspectRiskyFiles(ctx context.Context, worktreePath string, maxBytes int64) ([]RiskyFileWarning, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxRiskyBytes
	}
	out, err := run(ctx, worktreePath, "status", "--porcelain", "-z", "-uall")
	if err != nil {
		return nil, err
	}

	var warnings []RiskyFileWarning
	seen := make(map[string]bool)
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue
		}
		xy := entry[:2]
		rel := entry[3:]
		// Renames and copies have an extra NUL-terminated source path following the destination.
		if xy[0] == 'R' || xy[0] == 'C' || xy[1] == 'R' || xy[1] == 'C' {
			i++
		}
		// Skip deleted files.
		if xy[0] == 'D' || xy[1] == 'D' {
			continue
		}
		cleaned, err := cleanSafeRelPath(worktreePath, rel)
		if err != nil || seen[cleaned] {
			continue
		}
		seen[cleaned] = true

		var reasons []string
		if isSecretFilename(filepath.Base(cleaned)) {
			reasons = append(reasons, "potential secret file")
		}
		var size int64
		fullPath := filepath.Join(worktreePath, filepath.FromSlash(cleaned))
		if info, serr := os.Lstat(fullPath); serr == nil && info.Mode().IsRegular() {
			size = info.Size()
			if size > maxBytes {
				reasons = append(reasons, fmt.Sprintf("exceeds %d bytes", maxBytes))
			}
		}
		if len(reasons) > 0 {
			warnings = append(warnings, RiskyFileWarning{
				Path:   cleaned,
				Reason: strings.Join(reasons, "; "),
				Size:   size,
			})
		}
	}
	return warnings, nil
}

func isSecretFilename(base string) bool {
	lower := strings.ToLower(base)
	if lower == ".env" || strings.HasPrefix(lower, ".env.") {
		return true
	}
	if strings.HasSuffix(lower, ".pem") || strings.HasSuffix(lower, ".key") {
		return true
	}
	if strings.Contains(lower, "credentials") {
		return true
	}
	if strings.HasPrefix(lower, "id_rsa") || strings.HasPrefix(lower, "id_ed25519") {
		return true
	}
	return false
}
