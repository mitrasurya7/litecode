package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"

	"litecode/internal/db"
	"litecode/internal/git"
	"litecode/internal/pty"
)

type createSubagentRequest struct {
	Title          string `json:"title"`
	Role           string `json:"role"`
	RepoSubpath    string `json:"repo_subpath,omitempty"`
	AgentCommand   string `json:"agent_command"`
	Prompt         string `json:"prompt"`
	ModelID        string `json:"model_id"`
	ModeID         string `json:"mode_id"`
	PermissionMode string `json:"permission_mode"`
	UseWorktree    *bool  `json:"use_worktree"`
	InheritContext bool   `json:"inherit_context"`
}

type reportToParentRequest struct {
	Message string `json:"message,omitempty"`
}

func (s *Server) handleListSubagents(w http.ResponseWriter, r *http.Request) {
	parentID := chi.URLParam(r, "id")
	if _, err := s.store.GetSession(r.Context(), parentID); errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	children, err := s.store.ListChildSessions(r.Context(), parentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.resolveSessionBranches(r.Context(), children)
	writeJSON(w, http.StatusOK, children)
}

func (s *Server) handleCreateSubagent(w http.ResponseWriter, r *http.Request) {
	parentID := chi.URLParam(r, "id")
	parent, err := s.store.GetSession(r.Context(), parentID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "parent session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	ws, err := s.store.GetWorkspace(r.Context(), parent.WorkspaceID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var req createSubagentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	agentCmd := strings.TrimSpace(req.AgentCommand)
	modelID := strings.TrimSpace(req.ModelID)
	if agentCmd == "" {
		agentCmd = parent.AgentCommand
		if modelID == "" {
			modelID = parent.ModelID
		}
	}
	role := strings.TrimSpace(req.Role)
	prompt := strings.TrimSpace(req.Prompt)
	title := strings.TrimSpace(req.Title)
	if title == "" {
		if prompt != "" {
			firstLine := strings.SplitN(prompt, "\n", 2)[0]
			if len(firstLine) > 64 {
				firstLine = firstLine[:61] + "..."
			}
			title = firstLine
		} else if role != "" {
			title = role + " sub-agent"
		} else {
			title = "Sub-agent"
		}
	}

	targetSubpath := strings.TrimSpace(req.RepoSubpath)
	if targetSubpath == "" {
		targetSubpath = parent.RepoSubpath
	}
	originRepo, repoSubpath, err := resolveRepoSubpath(ws.RepoPath, targetSubpath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Sub-agents default to isolated worktrees on Git repos so parallel child tasks never collide,
	// and share the target directory automatically on non-Git folders and research threads.
	isResearch := ws.ID == db.ResearchWorkspaceID
	isGit := !isResearch && git.ValidateRepo(r.Context(), originRepo) == nil
	useWorktree := isGit
	if req.UseWorktree != nil {
		useWorktree = *req.UseWorktree
	}
	if useWorktree && !isGit {
		writeError(w, http.StatusBadRequest, "not a git repository: initialize Git in this folder to use isolated worktrees")
		return
	}

	id := newID()
	branchName := ""
	worktreePath := originRepo
	if isResearch {
		branchName = "research"
	} else if !useWorktree {
		if parent.RepoSubpath == repoSubpath {
			worktreePath = parent.WorktreePath
			branchName = parent.BranchName
		}
		if cur, err := git.CurrentBranch(r.Context(), worktreePath); err == nil && cur != "" {
			branchName = cur
		} else if branchName == "" {
			branchName = "local"
		}
	}
	if useWorktree {
		branchName = "litecode/sub-" + id
		worktreePath = filepath.Join(ws.RepoPath, ".litecode", "worktrees", id)
		baseRef := ""
		if parent.RepoSubpath == repoSubpath &&
			isIsolatedWorktree(originRepo, parent.WorktreePath) &&
			parent.BranchName != "" &&
			parent.BranchName != "local" {
			baseRef = parent.BranchName
		}
		if err := git.WorktreeAddFrom(r.Context(), originRepo, worktreePath, branchName, baseRef); err != nil {
			writeError(w, http.StatusInternalServerError, "create sub-agent worktree: "+err.Error())
			return
		}
	}

	cleanupWorktree := func() {
		if useWorktree {
			_ = git.WorktreeRemove(r.Context(), originRepo, worktreePath, branchName)
		}
	}

	sess, err := s.store.CreateSession(r.Context(), db.Session{
		ID:              id,
		WorkspaceID:     ws.ID,
		ParentSessionID: parent.ID,
		Role:            role,
		RepoSubpath:     repoSubpath,
		Title:           title,
		BranchName:      branchName,
		WorktreePath:    worktreePath,
		AgentCommand:    agentCmd,
		ModelID:         modelID,
		Status:          "running",
	})
	if err != nil {
		cleanupWorktree()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	ctxPrefix := s.buildSubagentContextPrefix(r.Context(), parent, role, req.InheritContext)
	if !isResearch {
		wsPrefix := buildWorkspaceContextPrefix(r.Context(), ws, repoSubpath, worktreePath)
		ctxPrefix = combineContextPrefixes(wsPrefix, ctxPrefix)
	}
	var skillFPs map[string]string
	if prompt != "" {
		var skillPrefix string
		skillPrefix, skillFPs = s.buildSkillContextPrefix(r.Context(), worktreePath, prompt, nil, true)
		ctxPrefix = combineContextPrefixes(skillPrefix, ctxPrefix)
	}
	onExit := s.sessionOnExit(id)

	if pty.IsACPCommand(agentCmd) {
		opts := pty.ACPStartOptions{
			InitialPrompt:            prompt,
			InitialModel:             modelID,
			InitialMode:              req.ModeID,
			PermissionMode:           req.PermissionMode,
			ContextPrefix:            ctxPrefix,
			InitialSkillFingerprints: skillFPs,
		}
		if _, err := s.acpMgr.StartWithOptions(id, worktreePath, agentCmd, opts, onExit); err != nil {
			_ = s.store.DeleteSession(r.Context(), id)
			cleanupWorktree()
			writeError(w, http.StatusInternalServerError, "start acp sub-agent: "+err.Error())
			return
		}
	} else {
		effectivePrompt := prompt
		if ctxPrefix != "" && prompt != "" {
			effectivePrompt = ctxPrefix + prompt
		}
		launchCmd := buildAgentCommand(agentCmd, effectivePrompt)
		var startErr error
		if p, ok := findProviderByCommand(agentCmd); ok {
			scopeDir := s.accountScopeDir(p)
			if err := os.MkdirAll(scopeDir, 0o700); err != nil {
				_ = s.store.DeleteSession(r.Context(), id)
				cleanupWorktree()
				writeError(w, http.StatusInternalServerError, "create account scope: "+err.Error())
				return
			}
			_, startErr = s.ptyMgr.StartWithEnv(id, worktreePath, launchCmd, pty.ACPEnv(scopeDir), onExit)
		} else {
			_, startErr = s.ptyMgr.Start(id, worktreePath, launchCmd, onExit)
		}
		if startErr != nil {
			_ = s.store.DeleteSession(r.Context(), id)
			cleanupWorktree()
			writeError(w, http.StatusInternalServerError, "start sub-agent: "+startErr.Error())
			return
		}
	}

	s.resolveSessionBranch(r.Context(), &sess)
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) buildSubagentContextPrefix(ctx context.Context, parent db.Session, role string, inheritContext bool) string {
	var parts []string
	parentLabel := parent.Title
	if parentLabel == "" {
		parentLabel = parent.BranchName
	}
	if role != "" {
		parts = append(parts, fmt.Sprintf("You are running as a \"%s\" sub-agent delegated from parent thread \"%s\". Focus tightly on your assigned task and return a concise, actionable result.", role, parentLabel))
	} else {
		parts = append(parts, fmt.Sprintf("You are running as a sub-agent delegated from parent thread \"%s\". Focus tightly on your assigned task and return a concise, actionable result.", parentLabel))
	}
	if inheritContext {
		if rawEvents, err := s.store.ListSessionEvents(ctx, parent.ID); err == nil && len(rawEvents) > 0 {
			if ctxSummary := buildSubagentParentSummary(rawEvents, 2800); ctxSummary != "" {
				parts = append(parts, ctxSummary)
			}
		}
	}
	return strings.Join(parts, "\n\n") + "\n\nAssigned task:\n"
}

func buildSubagentParentSummary(rawEvents []string, maxChars int) string {
	type turn struct {
		role string
		text string
	}
	var turns []turn
	for _, raw := range rawEvents {
		var ev pty.ACPEvent
		if json.Unmarshal([]byte(raw), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "user":
			if t := strings.TrimSpace(ev.Text); t != "" {
				turns = append(turns, turn{role: "User", text: t})
			}
		case "assistant_chunk":
			if ev.Text == "" {
				continue
			}
			if len(turns) > 0 && turns[len(turns)-1].role == "Assistant" {
				turns[len(turns)-1].text += ev.Text
			} else {
				turns = append(turns, turn{role: "Assistant", text: ev.Text})
			}
		}
	}
	if len(turns) == 0 {
		return ""
	}
	var selected []string
	total := 0
	for i := len(turns) - 1; i >= 0; i-- {
		entry := turns[i].role + ": " + strings.TrimSpace(turns[i].text)
		if total+len(entry) > maxChars && len(selected) > 0 {
			break
		}
		selected = append(selected, entry)
		total += len(entry) + 1
	}
	for i, j := 0, len(selected)-1; i < j; i, j = i+1, j-1 {
		selected[i], selected[j] = selected[j], selected[i]
	}
	return "Parent thread context:\n" + strings.Join(selected, "\n")
}

func extractLatestAssistantSummary(rawEvents []string, maxChars int) string {
	var current strings.Builder
	var last string
	for _, raw := range rawEvents {
		var ev pty.ACPEvent
		if json.Unmarshal([]byte(raw), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "user":
			if s := strings.TrimSpace(current.String()); s != "" {
				last = s
			}
			current.Reset()
		case "assistant_chunk":
			current.WriteString(ev.Text)
		}
	}
	if s := strings.TrimSpace(current.String()); s != "" {
		last = s
	}
	if len(last) > maxChars {
		last = last[:maxChars-3] + "..."
	}
	return last
}

func (s *Server) handleReportToParent(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sub, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if sub.ParentSessionID == "" {
		writeError(w, http.StatusBadRequest, "session is not a sub-agent")
		return
	}

	parent, err := s.store.GetSession(r.Context(), sub.ParentSessionID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "parent session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var req reportToParentRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
	}

	body := strings.TrimSpace(req.Message)
	if body == "" {
		if rawEvents, err := s.store.ListSessionEvents(r.Context(), sub.ID); err == nil {
			body = extractLatestAssistantSummary(rawEvents, 3500)
		}
	}

	statusSummary := ""
	if st, err := git.Status(r.Context(), sub.WorktreePath); err == nil && strings.TrimSpace(st) != "" {
		lines := strings.Split(strings.TrimSpace(st), "\n")
		if len(lines) > 20 {
			lines = append(lines[:20], fmt.Sprintf("... (%d more files)", len(lines)-20))
		}
		statusSummary = "Modified files in sub-agent worktree (" + sub.BranchName + "):\n" + strings.Join(lines, "\n")
	}

	if body == "" && statusSummary == "" {
		writeError(w, http.StatusBadRequest, "no output or file changes to report from sub-agent")
		return
	}

	label := sub.Title
	if label == "" {
		label = sub.BranchName
	}
	if sub.Role != "" {
		label = sub.Role + " — " + label
	}

	var report strings.Builder
	fmt.Fprintf(&report, "[Sub-agent Report: %s (branch: %s)]\n", label, sub.BranchName)
	if body != "" {
		report.WriteString("\n")
		report.WriteString(body)
	}
	if statusSummary != "" {
		report.WriteString("\n\n")
		report.WriteString(statusSummary)
	}
	reportText := report.String()

	// Deliver to parent ACP or PTY process (or resume idle ACP parent).
	if parentProc, err := s.acpMgr.Get(parent.ID); err == nil {
		if err := parentProc.Prompt(reportText); err != nil {
			writeError(w, http.StatusConflict, "deliver to parent: "+err.Error())
			return
		}
	} else if pty.IsACPCommand(parent.AgentCommand) {
		if _, err := os.Stat(parent.WorktreePath); err != nil {
			writeError(w, http.StatusGone, "parent worktree no longer exists")
			return
		}
		var ctxPrefix string
		if rawEvents, err := s.store.ListSessionEvents(r.Context(), parent.ID); err == nil && len(rawEvents) > 0 {
			ctxPrefix = buildResumeContext(rawEvents, 4000)
		}
		if err := s.store.UpdateSessionStatus(r.Context(), parent.ID, "running"); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		opts := pty.ACPStartOptions{
			InitialPrompt: reportText,
			ContextPrefix: ctxPrefix,
		}
		if _, err := s.acpMgr.StartWithOptions(parent.ID, parent.WorktreePath, parent.AgentCommand, opts, s.sessionOnExit(parent.ID)); err != nil {
			_ = s.store.UpdateSessionStatus(r.Context(), parent.ID, "error")
			writeError(w, http.StatusInternalServerError, "resume parent session: "+err.Error())
			return
		}
	} else if parentPTY, err := s.ptyMgr.Get(parent.ID); err == nil {
		if _, err := parentPTY.Write([]byte(reportText + "\n")); err != nil {
			writeError(w, http.StatusConflict, "write to parent terminal: "+err.Error())
			return
		}
	} else {
		writeError(w, http.StatusConflict, "parent session is not running")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status":            "reported",
		"parent_session_id": parent.ID,
		"summary":           reportText,
	})
}

// ownsWorktree returns true when sess has its own isolated worktree that is not
// shared by any remaining session outside deletingIDs.
func (s *Server) ownsWorktree(ctx context.Context, repoPath string, sess db.Session, deletingIDs map[string]bool) bool {
	if !isIsolatedWorktree(repoPath, sess.WorktreePath) {
		return false
	}
	target := filepath.Clean(sess.WorktreePath)
	all, err := s.store.ListSessions(ctx, sess.WorkspaceID)
	if err != nil {
		return true
	}
	for _, other := range all {
		if other.ID == sess.ID || deletingIDs[other.ID] {
			continue
		}
		if filepath.Clean(other.WorktreePath) == target {
			return false
		}
	}
	return true
}
