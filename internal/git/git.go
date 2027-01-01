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
	branchName = strings.TrimSpace(branchName)
	if branchName == "" || strings.HasPrefix(branchName, "-") {
		return fmt.Errorf("invalid branch name: %q", branchName)
	}
	ref := strings.TrimSpace(baseRef)
	if strings.HasPrefix(ref, "-") {
		return fmt.Errorf("invalid base ref: %q", ref)
	}
	checkRef := "HEAD"
	if ref != "" {
		checkRef = ref
	}
	if _, err := run(ctx, repoPath, "rev-parse", "--verify", "--quiet", checkRef+"^{commit}"); err != nil {
		if ref == "" {
			return fmt.Errorf("repository has no commits yet: create an initial commit before using isolated worktrees")
		}
		return fmt.Errorf("invalid base ref %q: %w", ref, err)
	}
	if err := os.MkdirAll(filepath.Dir(worktreePath), 0o755); err != nil {
		return fmt.Errorf("create worktree parent dir: %w", err)
	}
	args := []string{"worktree", "add", "-b", branchName, worktreePath}
	if ref != "" {
		args = append(args, ref)
	}
	if _, err := run(ctx, repoPath, args...); err != nil {
		return err
	}
	_ = ensureInfoExclude(ctx, repoPath, ".litecode/")
	return nil
}

// ensureInfoExclude idempotently appends entry to the repo's local info/exclude file
// (without touching the tracked .gitignore).
func ensureInfoExclude(ctx context.Context, repoPath, entry string) error {
	out, err := run(ctx, repoPath, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	excludePath := strings.TrimSpace(out)
	if excludePath == "" {
		return nil
	}
	if !filepath.IsAbs(excludePath) {
		excludePath = filepath.Join(repoPath, excludePath)
	}
	data, err := os.ReadFile(excludePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	target := strings.TrimSpace(entry)
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == target {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
		return err
	}
	var prefix string
	if len(data) > 0 && data[len(data)-1] != '\n' {
		prefix = "\n"
	}
	f, err := os.OpenFile(excludePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := f.WriteString(prefix + target + "\n")
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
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

// IsWorktreeCleanAndMerged reports whether worktreePath has no uncommitted changes
// and branchName has no commits ahead of repoPath's HEAD.
func IsWorktreeCleanAndMerged(ctx context.Context, repoPath, worktreePath, branchName string) bool {
	status, err := Status(ctx, worktreePath)
	if err != nil || strings.TrimSpace(status) != "" {
		return false
	}
	if branch := strings.TrimSpace(branchName); branch != "" && branch != "local" && !strings.HasPrefix(branch, "-") {
		out, err := run(ctx, repoPath, "rev-list", "--count", "HEAD.."+branch)
		if err == nil && strings.TrimSpace(out) != "0" {
			return false
		}
	}
	return true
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

// MergeStrategy defines how a session branch is integrated into the target branch.
type MergeStrategy string

const (
	MergeStrategyMerge    MergeStrategy = "merge"
	MergeStrategySquash   MergeStrategy = "squash"
	MergeStrategyRebaseFF MergeStrategy = "rebase-ff"
)

// MergeCheckResult summarizes whether a branch can be merged cleanly without touching the working tree.
type MergeCheckResult struct {
	Clean       bool     `json:"clean"`
	TargetDirty bool     `json:"targetDirty"`
	Conflicts   []string `json:"conflicts"`
}

func runWithExitCode(ctx context.Context, dir string, args ...string) (stdoutStr, stderrStr string, exitCode int, err error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return stdout.String(), stderr.String(), ee.ExitCode(), err
		}
		return stdout.String(), stderr.String(), -1, err
	}
	return stdout.String(), stderr.String(), 0, nil
}

// CheckMerge performs a zero-touch conflict check for merging branchName into HEAD of repoPath.
func CheckMerge(ctx context.Context, repoPath, branchName string) (MergeCheckResult, error) {
	if strings.TrimSpace(branchName) == "" || strings.HasPrefix(branchName, "-") {
		return MergeCheckResult{}, fmt.Errorf("invalid branch name: %q", branchName)
	}
	status, err := Status(ctx, repoPath)
	if err != nil {
		return MergeCheckResult{}, err
	}
	res := MergeCheckResult{}
	for _, line := range strings.Split(status, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "?? .litecode/" || trimmed == "?? .litecode" {
			continue
		}
		res.TargetDirty = true
		break
	}

	stdout, stderr, code, err := runWithExitCode(ctx, repoPath, "merge-tree", "--write-tree", "HEAD", branchName)
	if err == nil {
		res.Clean = true
		return res, nil
	}
	if code == 1 {
		res.Conflicts = parseMergeTreeConflicts(stdout)
		if len(res.Conflicts) == 0 {
			res.Conflicts = []string{"unknown conflict"}
		}
		res.Clean = false
		return res, nil
	}

	// Fallback for older git (< 2.38) that does not support --write-tree.
	lowerErr := strings.ToLower(stderr)
	if strings.Contains(lowerErr, "unknown option") || strings.Contains(lowerErr, "usage: git merge-tree") {
		baseOut, baseErr := run(ctx, repoPath, "merge-base", "HEAD", branchName)
		if baseErr != nil {
			return MergeCheckResult{}, baseErr
		}
		out, mtErr := run(ctx, repoPath, "merge-tree", strings.TrimSpace(baseOut), "HEAD", branchName)
		if mtErr != nil {
			return MergeCheckResult{}, mtErr
		}
		res.Conflicts = parseLegacyMergeTreeConflicts(out)
		res.Clean = len(res.Conflicts) == 0
		return res, nil
	}

	msg := strings.TrimSpace(stderr)
	if msg == "" {
		msg = strings.TrimSpace(stdout)
	}
	return MergeCheckResult{}, fmt.Errorf("git merge-tree --write-tree HEAD %s: %w (%s)", branchName, err, msg)
}

func parseMergeTreeConflicts(out string) []string {
	seen := make(map[string]bool)
	var conflicts []string
	lines := strings.Split(out, "\n")
	// Lines before the first blank line (after line 0 tree SHA) have format: "<mode> <oid> <stage>\t<path>"
	for i, line := range lines {
		if i == 0 {
			continue
		}
		if strings.TrimSpace(line) == "" {
			break
		}
		if idx := strings.IndexByte(line, '\t'); idx >= 0 {
			p := line[idx+1:]
			if p != "" && !seen[p] {
				seen[p] = true
				conflicts = append(conflicts, p)
			}
		}
	}
	if len(conflicts) > 0 {
		return conflicts
	}
	// Fallback: parse "CONFLICT (...): ... in <path>" lines
	for _, line := range lines {
		if strings.HasPrefix(line, "CONFLICT ") {
			if idx := strings.LastIndex(line, " in "); idx >= 0 {
				p := strings.TrimSpace(line[idx+4:])
				if p != "" && !seen[p] {
					seen[p] = true
					conflicts = append(conflicts, p)
				}
			}
		}
	}
	return conflicts
}

func parseLegacyMergeTreeConflicts(out string) []string {
	seen := make(map[string]bool)
	var conflicts []string
	var currentPath string
	hasConflict := false
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "@") {
			if hasConflict && currentPath != "" && !seen[currentPath] {
				seen[currentPath] = true
				conflicts = append(conflicts, currentPath)
			}
			hasConflict = false
			currentPath = ""
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "our ") || strings.HasPrefix(trimmed, "their ") {
			fields := strings.Fields(trimmed)
			if len(fields) >= 4 {
				currentPath = strings.Join(fields[3:], " ")
			}
		} else if strings.Contains(line, "<<<<<<<") {
			hasConflict = true
		}
	}
	if hasConflict && currentPath != "" && !seen[currentPath] {
		conflicts = append(conflicts, currentPath)
	}
	return conflicts
}

// RebaseWorktree rebases the checked-out branch in worktreePath onto targetRef.
// On conflict, it returns the list of conflicted file paths and the rebase error.
func RebaseWorktree(ctx context.Context, worktreePath, targetRef string) ([]string, error) {
	if strings.TrimSpace(targetRef) == "" || strings.HasPrefix(targetRef, "-") {
		return nil, fmt.Errorf("invalid target ref: %q", targetRef)
	}
	if _, err := run(ctx, worktreePath, "rebase", targetRef); err != nil {
		out, _ := run(ctx, worktreePath, "diff", "--name-only", "--diff-filter=U")
		var conflicts []string
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				conflicts = append(conflicts, line)
			}
		}
		return conflicts, err
	}
	return nil, nil
}

// AbortRebase aborts an in-progress rebase in worktreePath.
func AbortRebase(ctx context.Context, worktreePath string) error {
	_, err := run(ctx, worktreePath, "rebase", "--abort")
	return err
}

// CommitAndMerge stages and commits any pending changes in worktreePath, then merges branchName into repoPath.
func CommitAndMerge(ctx context.Context, repoPath, worktreePath, branchName, commitMsg string) error {
	return CommitAndMergeWithOptions(ctx, repoPath, worktreePath, branchName, commitMsg, MergeStrategyMerge, nil)
}

// CommitAndMergeWithOptions stages (all or selectedFiles) and commits pending changes in worktreePath,
// then integrates branchName into repoPath using the specified MergeStrategy.
func CommitAndMergeWithOptions(ctx context.Context, repoPath, worktreePath, branchName, commitMsg string, strategy MergeStrategy, selectedFiles []string) error {
	if strings.TrimSpace(branchName) == "" || strings.HasPrefix(branchName, "-") {
		return fmt.Errorf("invalid branch name: %q", branchName)
	}
	if strategy == "" {
		strategy = MergeStrategyMerge
	}
	switch strategy {
	case MergeStrategyMerge, MergeStrategySquash, MergeStrategyRebaseFF:
	default:
		return fmt.Errorf("unsupported merge strategy: %q", strategy)
	}

	if strings.TrimSpace(commitMsg) == "" {
		commitMsg = "litecode: apply session " + branchName
	}

	status, err := Status(ctx, worktreePath)
	if err != nil {
		return err
	}
	if strings.TrimSpace(status) != "" {
		if len(selectedFiles) > 0 {
			// Clear any pre-staged files so only selectedFiles are committed.
			if _, err := run(ctx, worktreePath, "reset", "-q", "HEAD"); err != nil {
				_, _ = run(ctx, worktreePath, "rm", "--cached", "-r", "-q", "--ignore-unmatch", ".")
			}
			if err := StageFiles(ctx, worktreePath, selectedFiles); err != nil {
				return err
			}
			staged, err := run(ctx, worktreePath, "diff", "--cached", "--name-only")
			if err != nil {
				return err
			}
			if strings.TrimSpace(staged) != "" {
				if _, err := run(ctx, worktreePath, "commit", "-m", commitMsg); err != nil {
					return err
				}
			}
		} else {
			if _, err := run(ctx, worktreePath, "add", "-A"); err != nil {
				return err
			}
			if _, err := run(ctx, worktreePath, "commit", "-m", commitMsg); err != nil {
				return err
			}
		}
	}

	switch strategy {
	case MergeStrategyMerge:
		if _, err := run(ctx, repoPath, "merge", "--no-edit", branchName); err != nil {
			_, _ = run(ctx, repoPath, "merge", "--abort")
			return err
		}
	case MergeStrategySquash:
		if _, err := run(ctx, repoPath, "merge", "--squash", branchName); err != nil {
			_, _ = run(ctx, repoPath, "reset", "--merge")
			return err
		}
		staged, err := run(ctx, repoPath, "diff", "--cached", "--name-only")
		if err != nil {
			_, _ = run(ctx, repoPath, "reset", "--merge")
			return err
		}
		if strings.TrimSpace(staged) != "" {
			if _, err := run(ctx, repoPath, "commit", "-m", commitMsg); err != nil {
				_, _ = run(ctx, repoPath, "reset", "--merge")
				return err
			}
		}
	case MergeStrategyRebaseFF:
		targetRef, err := CurrentBranch(ctx, repoPath)
		if err != nil {
			return err
		}
		if conflicts, err := RebaseWorktree(ctx, worktreePath, targetRef); err != nil {
			_ = AbortRebase(ctx, worktreePath)
			if len(conflicts) > 0 {
				return fmt.Errorf("rebase conflict on %s: %w", strings.Join(conflicts, ", "), err)
			}
			return err
		}
		if _, err := run(ctx, repoPath, "merge", "--ff-only", branchName); err != nil {
			_, _ = run(ctx, repoPath, "merge", "--abort")
			return err
		}
	}
	return nil
}
