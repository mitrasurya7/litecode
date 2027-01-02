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
	AllowDuplicate bool   `json:"allow_duplicate,omitempty"`
}

type reportToParentRequest struct {
	Message string `json:"message,omitempty"`
}

type sendSessionPromptRequest struct {
	Prompt string `json:"prompt"`
}

func (s *Server) handleSendSessionPrompt(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	var req sendSessionPromptRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		writeError(w, http.StatusBadRequest, "prompt is required")
		return
	}
	target, err := s.store.GetSession(r.Context(), sessionID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	status, err := s.deliverSessionPrompt(r.Context(), target, prompt)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status":     "sent",
		"session_id": target.ID,
	})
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
	var req createSubagentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sess, status, err := s.createSubagent(r.Context(), parentID, req)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) createSubagent(ctx context.Context, parentID string, req createSubagentRequest) (db.Session, int, error) {
	parent, err := s.store.GetSession(ctx, parentID)
	if errors.Is(err, db.ErrNotFound) {
		return db.Session{}, http.StatusNotFound, errors.New("parent session not found")
	}
	if err != nil {
		return db.Session{}, http.StatusInternalServerError, err
	}
	if status, err := s.checkSubagentDepthQuota(ctx, parent.ID); err != nil {
		return db.Session{}, status, err
	}
	if status, err := s.checkConcurrencyQuota(ctx); err != nil {
		return db.Session{}, status, err
	}

	ws, err := s.store.GetWorkspace(ctx, parent.WorkspaceID)
	if errors.Is(err, db.ErrNotFound) {
		return db.Session{}, http.StatusNotFound, errors.New("workspace not found")
	}
	if err != nil {
		return db.Session{}, http.StatusInternalServerError, err
	}

	agentCmd := strings.TrimSpace(req.AgentCommand)
	modelID := strings.TrimSpace(req.ModelID)
	if agentCmd == "" {
		agentCmd = parent.AgentCommand
		if modelID == "" {
			modelID = parent.ModelID
		}
	} else if p, ok := findProvider(agentCmd); ok {
		agentCmd = p.launchCmd
	}
	if !strings.HasPrefix(agentCmd, "openai-api:") {
		if p, ok := findProviderByCommand(agentCmd); ok {
			if _, lookErr := pty.LookupCLI(p.cmd); lookErr != nil {
				return db.Session{}, http.StatusBadRequest, fmt.Errorf("%s CLI was not found on PATH", p.cmd)
			}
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
		return db.Session{}, http.StatusBadRequest, err
	}

	// Serialize duplicate check + worktree creation + DB insert so concurrent
	// identical spawn requests cannot both pass the active-duplicate check.
	s.subagentSpawnMu.Lock()
	unlockSpawn := true
	defer func() {
		if unlockSpawn {
			s.subagentSpawnMu.Unlock()
		}
	}()

	if !req.AllowDuplicate {
		if dup, ok := s.findActiveDuplicateSubagent(ctx, parent.ID, repoSubpath, title); ok {
			scope := repoSubpath
			if scope == "" {
				scope = "workspace root"
			}
			return db.Session{}, http.StatusConflict, fmt.Errorf(
				"active sub-agent %q (%s) is already running for %s; reuse it, cancel/delete it (with delete=true to clean up its worktree and branch), or pass allow_duplicate=true",
				dup.Title, dup.ID, scope,
			)
		}
	}

	// Sub-agents default to isolated worktrees on Git repos so parallel child tasks never collide,
	// and share the target directory automatically on non-Git folders and research threads.
	isResearch := ws.ID == db.ResearchWorkspaceID
	isGit := !isResearch && git.ValidateRepo(ctx, originRepo) == nil
	useWorktree := isGit
	if req.UseWorktree != nil {
		useWorktree = *req.UseWorktree
	}
	if useWorktree && !isGit {
		return db.Session{}, http.StatusBadRequest, errors.New("not a git repository: initialize Git in this folder to use isolated worktrees")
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
		if cur, err := git.CurrentBranch(ctx, worktreePath); err == nil && cur != "" {
			branchName = cur
		} else if branchName == "" {
			branchName = "local"
		}
	}
	cleanupWorktree := func() {}
	if useWorktree {
		worktreePath, branchName, cleanupWorktree, err = createIsolatedWorktree(ctx, ws.RepoPath, originRepo, repoSubpath, id, &parent)
		if err != nil {
			return db.Session{}, http.StatusInternalServerError, fmt.Errorf("sub-agent %w", err)
		}
	}

	sess, err := s.store.CreateSession(ctx, db.Session{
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
		return db.Session{}, http.StatusInternalServerError, err
	}
	// Session row is now committed with status="running"; release lock before starting the agent process.
	s.subagentSpawnMu.Unlock()
	unlockSpawn = false

	ctxPrefix := s.buildSubagentContextPrefix(ctx, parent, role, req.InheritContext)
	if !isResearch {
		wsPrefix := buildWorkspaceContextPrefix(ctx, ws, repoSubpath, worktreePath)
		ctxPrefix = combineContextPrefixes(wsPrefix, ctxPrefix)
	}
	ctxPrefix = combineContextPrefixes(s.buildActiveSSHContextPrefix(ctx), ctxPrefix)
	var skillFPs map[string]string
	if prompt != "" {
		var skillPrefix string
		skillPrefix, skillFPs = s.buildSkillContextPrefix(ctx, worktreePath, prompt, nil, true)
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
			_ = s.store.DeleteSession(ctx, id)
			cleanupWorktree()
			return db.Session{}, http.StatusInternalServerError, fmt.Errorf("start acp sub-agent: %w", err)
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
				_ = s.store.DeleteSession(ctx, id)
				cleanupWorktree()
				return db.Session{}, http.StatusInternalServerError, fmt.Errorf("create account scope: %w", err)
			}
			_, startErr = s.ptyMgr.StartWithEnv(id, worktreePath, launchCmd, pty.ACPEnv(scopeDir), onExit)
		} else {
			_, startErr = s.ptyMgr.Start(id, worktreePath, launchCmd, onExit)
		}
		if startErr != nil {
			_ = s.store.DeleteSession(ctx, id)
			cleanupWorktree()
			return db.Session{}, http.StatusInternalServerError, fmt.Errorf("start sub-agent: %w", startErr)
		}
	}

	s.resolveSessionBranch(ctx, &sess)
	return sess, http.StatusCreated, nil
}

func (s *Server) findActiveDuplicateSubagent(ctx context.Context, parentID, repoSubpath, title string) (db.Session, bool) {
	normTitle := strings.ToLower(strings.TrimSpace(title))
	if normTitle == "" {
		return db.Session{}, false
	}
	normRepo := strings.TrimSpace(repoSubpath)
	children, err := s.store.ListChildSessions(ctx, parentID)
	if err != nil {
		return db.Session{}, false
	}
	workingACP := s.acpMgr.WorkingSessions()
	for _, child := range children {
		if strings.TrimSpace(child.RepoSubpath) != normRepo {
			continue
		}
		if strings.ToLower(strings.TrimSpace(child.Title)) != normTitle {
			continue
		}
		isActive := child.Status == "running"
		if pty.IsACPCommand(child.AgentCommand) {
			isActive = isActive || workingACP[child.ID]
		}
		if isActive {
			return child, true
		}
	}
	return db.Session{}, false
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
	if status, err := s.deliverSessionPrompt(r.Context(), parent, reportText); err != nil {
		writeError(w, status, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status":            "reported",
		"parent_session_id": parent.ID,
		"summary":           reportText,
	})
}

func (s *Server) deliverSessionPrompt(ctx context.Context, target db.Session, text string) (int, error) {
	if proc, err := s.acpMgr.Get(target.ID); err == nil {
		if err := proc.Prompt(text); err != nil {
			return http.StatusConflict, fmt.Errorf("deliver prompt: %w", err)
		}
		return http.StatusOK, nil
	}
	if pty.IsACPCommand(target.AgentCommand) {
		if _, err := os.Stat(target.WorktreePath); err != nil {
			return http.StatusGone, errors.New("session worktree no longer exists")
		}
		var ctxPrefix string
		if rawEvents, err := s.store.ListSessionEvents(ctx, target.ID); err == nil && len(rawEvents) > 0 {
			ctxPrefix = buildResumeContext(rawEvents, 4000)
		}
		if err := s.store.UpdateSessionStatus(ctx, target.ID, "running"); err != nil {
			return http.StatusInternalServerError, err
		}
		opts := pty.ACPStartOptions{
			InitialPrompt: text,
			InitialModel:  target.ModelID,
			ContextPrefix: ctxPrefix,
		}
		if _, err := s.acpMgr.StartWithOptions(target.ID, target.WorktreePath, target.AgentCommand, opts, s.sessionOnExit(target.ID)); err != nil {
			_ = s.store.UpdateSessionStatus(ctx, target.ID, "error")
			return http.StatusInternalServerError, fmt.Errorf("resume session: %w", err)
		}
		return http.StatusOK, nil
	}
	if procPTY, err := s.ptyMgr.Get(target.ID); err == nil {
		if _, err := procPTY.Write([]byte(text + "\n")); err != nil {
			return http.StatusConflict, fmt.Errorf("write to terminal: %w", err)
		}
		return http.StatusOK, nil
	}
	return http.StatusConflict, errors.New("session is not running")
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
		return false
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

func (s *Server) handleListSpawnProposals(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	if _, err := s.store.GetSession(r.Context(), sessionID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	states, err := s.store.ListSpawnProposalStates(r.Context(), sessionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, states)
}

func (s *Server) handleUpsertSpawnProposal(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	proposalKey := strings.TrimSpace(chi.URLParam(r, "key"))
	if proposalKey == "" || len(proposalKey) > 128 {
		writeError(w, http.StatusBadRequest, "invalid proposal key")
		return
	}
	var req db.SpawnProposalState
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if req.Status != "spawned" && req.Status != "dismissed" {
		writeError(w, http.StatusBadRequest, "status must be 'spawned' or 'dismissed'")
		return
	}
	if req.Count < 0 {
		writeError(w, http.StatusBadRequest, "count must be non-negative")
		return
	}
	if _, err := s.store.GetSession(r.Context(), sessionID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.UpsertSpawnProposalState(r.Context(), sessionID, proposalKey, req); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, req)
}
