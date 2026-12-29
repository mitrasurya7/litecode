package api

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"litecode/internal/db"
	"litecode/internal/git"
)

type WorktreeStatsResponse struct {
	TotalBytes       int64 `json:"total_bytes"`
	ReclaimableBytes int64 `json:"reclaimable_bytes"`
	TotalCount       int   `json:"total_count"`
	OrphanCount      int   `json:"orphan_count"`
	CompletedCount   int   `json:"completed_count"`
	ActiveCount      int   `json:"active_count"`
}

type WorktreePruneResponse struct {
	PrunedOrphans   int      `json:"pruned_orphans"`
	PrunedCompleted int      `json:"pruned_completed"`
	FreedBytes      int64    `json:"freed_bytes"`
	Errors          []string `json:"errors,omitempty"`
}

// DefaultCompletedWorktreeRetention is how long clean, merged completed worktrees
// are kept before startup GC automatically removes them.
const DefaultCompletedWorktreeRetention = 7 * 24 * time.Hour

// RunStartupWorktreeGC prunes clean, merged completed worktrees older than
// completedRetention (when > 0) and all orphan worktree folders across workspaces.
func (s *Server) RunStartupWorktreeGC(ctx context.Context, completedRetention time.Duration) (prunedOrphans, prunedCompleted int, err error) {
	if s.store == nil {
		return 0, 0, nil
	}
	s.worktreePruneMu.Lock()
	defer s.worktreePruneMu.Unlock()

	workspaces, err := s.store.ListWorkspaces(ctx)
	if err != nil {
		return 0, 0, err
	}
	wsByID := make(map[string]db.Workspace, len(workspaces))
	for _, ws := range workspaces {
		wsByID[ws.ID] = ws
	}
	sessions, err := s.store.ListSessions(ctx, "")
	if err != nil {
		return 0, 0, err
	}

	var errs []string
	if completedRetention > 0 {
		cutoff := time.Now().Add(-completedRetention)
		workingIDs := s.activeWorkingSessionIDs()
		prunable := make(map[string]db.Session)
		for _, sess := range sessions {
			ws, ok := wsByID[sess.WorkspaceID]
			if !ok || ws.ID == db.ResearchWorkspaceID {
				continue
			}
			if last := worktreeLastActivity(sess); !last.IsZero() && last.After(cutoff) {
				continue
			}
			if s.isPrunableCompletedSession(ctx, ws, sess, workingIDs) {
				prunable[sess.ID] = sess
			}
		}
		for id, sess := range prunable {
			if sess.ParentSessionID != "" {
				if _, parentPrunable := prunable[sess.ParentSessionID]; parentPrunable {
					continue
				}
			}
			if _, delErr := s.deleteSession(ctx, id); delErr != nil {
				errs = append(errs, fmt.Sprintf("completed %s: %v", id, delErr))
				continue
			}
			prunedCompleted++
		}
		if prunedCompleted > 0 {
			if refreshed, listErr := s.store.ListSessions(ctx, ""); listErr == nil {
				sessions = refreshed
			}
		}
	}

	activeIDs := make(map[string]bool, len(sessions))
	for _, sess := range sessions {
		activeIDs[sess.ID] = true
	}

	for _, ws := range workspaces {
		if ws.ID == db.ResearchWorkspaceID || strings.TrimSpace(ws.RepoPath) == "" {
			continue
		}
		info, statErr := os.Stat(ws.RepoPath)
		if statErr != nil || !info.IsDir() {
			continue
		}
		pruned, pruneErr := git.PruneOrphanWorktrees(ctx, ws.RepoPath, activeIDs)
		prunedOrphans += len(pruned)
		if pruneErr != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", ws.Name, pruneErr))
		}
	}
	if len(errs) > 0 {
		return prunedOrphans, prunedCompleted, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return prunedOrphans, prunedCompleted, nil
}

// PruneOrphanWorktreesAll scans all registered workspaces and prunes worktree
// folders under .litecode/worktrees/ that no longer have a session in SQLite.
func (s *Server) PruneOrphanWorktreesAll(ctx context.Context) (int, error) {
	orphans, _, err := s.RunStartupWorktreeGC(ctx, 0)
	return orphans, err
}

func worktreeLastActivity(sess db.Session) time.Time {
	t := sess.CreatedAt
	if sess.WorktreePath != "" {
		if info, err := os.Stat(sess.WorktreePath); err == nil && info.ModTime().After(t) {
			t = info.ModTime()
		}
	}
	return t
}

func (s *Server) handleWorktreeStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	workspaces, err := s.store.ListWorkspaces(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sessions, err := s.store.ListSessions(ctx, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	sessionByID := make(map[string]db.Session, len(sessions))
	for _, sess := range sessions {
		sessionByID[sess.ID] = sess
	}
	workingIDs := s.activeWorkingSessionIDs()

	var stats WorktreeStatsResponse
	for _, ws := range workspaces {
		if ws.ID == db.ResearchWorkspaceID || strings.TrimSpace(ws.RepoPath) == "" {
			continue
		}
		wtDir := filepath.Join(ws.RepoPath, ".litecode", "worktrees")
		entries, err := os.ReadDir(wtDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			id := entry.Name()
			wtPath := filepath.Join(wtDir, id)
			size := dirDiskBytes(wtPath)
			stats.TotalCount++
			stats.TotalBytes += size

			sess, exists := sessionByID[id]
			if !exists {
				stats.OrphanCount++
				stats.ReclaimableBytes += size
				continue
			}
			if s.isPrunableCompletedSession(ctx, ws, sess, workingIDs) {
				stats.CompletedCount++
				stats.ReclaimableBytes += size
			} else {
				stats.ActiveCount++
			}
		}
	}

	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleWorktreePrune(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s.worktreePruneMu.Lock()
	defer s.worktreePruneMu.Unlock()

	workspaces, err := s.store.ListWorkspaces(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	wsByID := make(map[string]db.Workspace, len(workspaces))
	for _, ws := range workspaces {
		wsByID[ws.ID] = ws
	}
	sessions, err := s.store.ListSessions(ctx, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	workingIDs := s.activeWorkingSessionIDs()

	// Collect prunable completed sessions first; skip those whose ancestor is also prunable.
	prunable := make(map[string]db.Session)
	for _, sess := range sessions {
		ws, ok := wsByID[sess.WorkspaceID]
		if !ok || ws.ID == db.ResearchWorkspaceID {
			continue
		}
		if s.isPrunableCompletedSession(ctx, ws, sess, workingIDs) {
			prunable[sess.ID] = sess
		}
	}

	var resp WorktreePruneResponse
	for id, sess := range prunable {
		if sess.ParentSessionID != "" {
			if _, parentPrunable := prunable[sess.ParentSessionID]; parentPrunable {
				continue
			}
		}
		ws := wsByID[sess.WorkspaceID]
		size := dirDiskBytes(sess.WorktreePath)
		descendants, _ := s.store.ListDescendantSessions(ctx, id)
		prunedCount := 1
		for _, d := range descendants {
			dOrigin := sessionOriginRepo(ws.RepoPath, d)
			if isIsolatedWorktree(dOrigin, d.WorktreePath) && filepath.Clean(d.WorktreePath) != filepath.Clean(sess.WorktreePath) {
				size += dirDiskBytes(d.WorktreePath)
				prunedCount++
			}
		}
		if _, delErr := s.deleteSession(ctx, id); delErr != nil {
			resp.Errors = append(resp.Errors, fmt.Sprintf("completed %s: %v", id, delErr))
			continue
		}
		resp.PrunedCompleted += prunedCount
		resp.FreedBytes += size
	}

	// Re-read remaining sessions so orphan detection is exact.
	remaining, err := s.store.ListSessions(ctx, "")
	if err != nil {
		resp.Errors = append(resp.Errors, fmt.Sprintf("list sessions: %v", err))
		writeJSON(w, http.StatusOK, resp)
		return
	}
	activeIDs := make(map[string]bool, len(remaining))
	for _, sess := range remaining {
		activeIDs[sess.ID] = true
	}

	for _, ws := range workspaces {
		if ws.ID == db.ResearchWorkspaceID || strings.TrimSpace(ws.RepoPath) == "" {
			continue
		}
		info, statErr := os.Stat(ws.RepoPath)
		if statErr != nil || !info.IsDir() {
			continue
		}
		// Measure orphan directories before pruning so FreedBytes is accurate.
		orphanSizes := make(map[string]int64)
		wtDir := filepath.Join(ws.RepoPath, ".litecode", "worktrees")
		if entries, readErr := os.ReadDir(wtDir); readErr == nil {
			for _, entry := range entries {
				if entry.IsDir() && !activeIDs[entry.Name()] {
					orphanSizes[entry.Name()] = dirDiskBytes(filepath.Join(wtDir, entry.Name()))
				}
			}
		}
		pruned, pruneErr := git.PruneOrphanWorktrees(ctx, ws.RepoPath, activeIDs)
		for _, id := range pruned {
			resp.PrunedOrphans++
			resp.FreedBytes += orphanSizes[id]
		}
		if pruneErr != nil {
			resp.Errors = append(resp.Errors, fmt.Sprintf("%s: %v", ws.Name, pruneErr))
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) activeWorkingSessionIDs() map[string]bool {
	active := make(map[string]bool)
	if s.acpMgr != nil {
		for id := range s.acpMgr.WorkingSessions() {
			active[id] = true
		}
		for id := range s.acpMgr.PendingApprovals() {
			active[id] = true
		}
	}
	return active
}

func (s *Server) isPrunableCompletedSession(ctx context.Context, ws db.Workspace, sess db.Session, workingIDs map[string]bool) bool {
	if sess.Status != "completed" || workingIDs[sess.ID] {
		return false
	}
	descendants, err := s.store.ListDescendantSessions(ctx, sess.ID)
	if err != nil {
		return false
	}
	deletingIDs := map[string]bool{sess.ID: true}
	for _, d := range descendants {
		if d.Status != "completed" || workingIDs[d.ID] {
			return false
		}
		deletingIDs[d.ID] = true
	}
	originRepo := sessionOriginRepo(ws.RepoPath, sess)
	if !s.ownsWorktree(ctx, originRepo, sess, deletingIDs) {
		return false
	}
	if !git.IsWorktreeCleanAndMerged(ctx, originRepo, sess.WorktreePath, sess.BranchName) {
		return false
	}
	for _, d := range descendants {
		dOrigin := sessionOriginRepo(ws.RepoPath, d)
		if isIsolatedWorktree(dOrigin, d.WorktreePath) &&
			!git.IsWorktreeCleanAndMerged(ctx, dOrigin, d.WorktreePath, d.BranchName) {
			return false
		}
	}
	return true
}

// dirDiskBytes sums regular file sizes under root without following symlinks.
func dirDiskBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if !d.IsDir() {
			if info, infoErr := d.Info(); infoErr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}
