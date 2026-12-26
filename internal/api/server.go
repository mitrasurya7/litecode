package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/gorilla/websocket"

	"litecode/internal/db"
	"litecode/internal/git"
	"litecode/internal/pty"
)

type Server struct {
	store           *db.Store
	ptyMgr          *pty.Manager
	acpMgr          *pty.ACPManager
	lifecycle       *lifecycleTracker
	router          chi.Router
	upgrader        websocket.Upgrader
	skillsDir       string
	skillsDirCustom bool
	researchDir     string
}

func New(store *db.Store, ptyMgr *pty.Manager, staticHandler http.Handler) *Server {
	acpMgr := pty.NewACPManager()
	acpMgr.SetPersistHandler(func(sessionID string, ev pty.ACPEvent) {
		raw, err := json.Marshal(ev)
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = store.AppendSessionEvent(ctx, sessionID, string(raw))
	})
	acpMgr.SetMCPServersProvider(func() []pty.MCPServer {
		return loadEnabledACPMCPServers(store)
	})

	s := &Server{
		store:     store,
		ptyMgr:    ptyMgr,
		acpMgr:    acpMgr,
		lifecycle: newLifecycleTracker(),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			CheckOrigin:     allowLocalOrigin,
		},
	}

	r := chi.NewRouter()
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(localCORS)

	r.Route("/api", func(r chi.Router) {
		r.Get("/health", s.handleHealth)
		r.Get("/gh/status", s.handleGHStatus)
		r.Get("/lifecycle", s.handleLifecycle)
		r.Post("/dialog/folder", s.handlePickFolder)
		r.Post("/attachments", s.handleUploadAttachment)
		r.Get("/attachments/{name}", s.handleGetAttachment)
		r.Post("/clipboard/image", s.handleClipboardImage)
		r.Get("/ides", s.handleListIDEs)
		r.Get("/shells", s.handleListShells)
		r.Post("/open", s.handleOpenInIDE)
		r.Get("/providers", s.handleListProviders)
		r.Get("/accounts", s.handleListAccounts)
		r.Post("/accounts/{provider}/login", s.handleAccountLogin)
		r.Post("/accounts/{provider}/install", s.handleAccountInstall)
		r.Post("/accounts/{provider}/logout", s.handleAccountLogout)
		r.Get("/custom-providers", s.handleListCustomProviders)
		r.Post("/custom-providers", s.handleCreateCustomProvider)
		r.Post("/custom-providers/fetch-models", s.handleFetchCustomProviderModels)
		r.Delete("/custom-providers/{id}", s.handleDeleteCustomProvider)
		r.Post("/custom-providers/{id}/test", s.handleTestCustomProvider)

		r.Get("/mcp-servers", s.handleListMCPServers)
		r.Post("/mcp-servers", s.handleCreateMCPServer)
		r.Patch("/mcp-servers/{id}/toggle", s.handleToggleMCPServer)
		r.Delete("/mcp-servers/{id}", s.handleDeleteMCPServer)

		r.Get("/skills", s.handleListSkills)
		r.Post("/skills", s.handleCreateSkill)
		r.Post("/skills/install-template", s.handleInstallSkillTemplate)
		r.Post("/skills/import", s.handleImportSkill)
		r.Put("/skills/{id}", s.handleUpdateSkill)
		r.Patch("/skills/{id}/toggle", s.handleToggleSkill)
		r.Delete("/skills/{id}", s.handleDeleteSkill)

		r.Get("/acp/status", s.handleACPStatus)
		r.Get("/acp/models", s.handleACPModels)
		r.Post("/acp/login", s.handleACPLogin)
		r.Post("/acp/logout", s.handleACPLogout)

		r.Get("/workspaces", s.handleListWorkspaces)
		r.Post("/workspaces", s.handleCreateWorkspace)
		r.Get("/workspaces/{id}/branches", s.handleWorkspaceBranches)
		r.Delete("/workspaces/{id}", s.handleDeleteWorkspace)

		r.Get("/sessions", s.handleListSessions)
		r.Post("/sessions", s.handleCreateSession)
		r.Get("/sessions/{id}", s.handleGetSession)
		r.Get("/sessions/{id}/subagents", s.handleListSubagents)
		r.Post("/sessions/{id}/subagents", s.handleCreateSubagent)
		r.Post("/sessions/{id}/report-to-parent", s.handleReportToParent)
		r.Post("/sessions/{id}/btw", s.handleSessionBtw)
		r.Get("/sessions/{id}/events", s.handleSessionEvents)
		r.Get("/sessions/{id}/stream", s.handleSessionStream)
		r.Post("/sessions/{id}/resume", s.handleResumeSession)
		r.Get("/sessions/{id}/diff", s.handleSessionDiff)
		r.Post("/sessions/{id}/pr", s.handleSessionCreatePR)
		r.Post("/sessions/{id}/pr/generate-title", s.handleSessionGeneratePRTitle)
		r.Post("/sessions/{id}/shell", s.handleSessionShellStart)
		r.Get("/sessions/{id}/shells", s.handleSessionShellList)
		r.Delete("/sessions/{id}/shells/{shellId}", s.handleSessionShellStop)
		r.Get("/sessions/{id}/files", s.handleSessionFiles)
		r.Get("/sessions/{id}/search-files", s.handleSessionSearchFiles)
		r.Get("/sessions/{id}/file", s.handleSessionFile)
		r.Put("/sessions/{id}/file", s.handleUpdateSessionFile)
		r.Get("/sessions/{id}/file/raw", s.handleSessionFileRaw)
		r.Post("/sessions/{id}/merge", s.handleSessionMerge)
		r.Delete("/sessions/{id}", s.handleDeleteSession)
	})

	if staticHandler != nil {
		r.Handle("/*", staticHandler)
	} else {
		r.Get("/", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]string{
				"service": "litecode",
				"status":  "running",
			})
		})
	}

	s.router = r
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.router.ServeHTTP(w, r)
}

func (s *Server) Close() {
	if s.lifecycle != nil {
		s.lifecycle.Close()
	}
	if s.acpMgr != nil {
		s.acpMgr.CloseAll()
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "litecode",
	})
}

func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	path, cancelled, err := pickFolder(r.Context())
	if errors.Is(err, errNoFolderDialog) {
		writeError(w, http.StatusNotImplemented, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":      path,
		"cancelled": cancelled,
	})
}

const acpLoginSessionID = "acp-login"

// hasACPAuthData checks whether LiteCode's isolated ACP home has any non-log
// state written inside .gemini/ without ever reading credential file contents.
func hasACPAuthData(acpHome string) bool {
	root := filepath.Join(acpHome, ".gemini", "antigravity-cli")
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if name == "log" || name == "logs" {
			continue
		}
		return true
	}
	return false
}

func (s *Server) handleACPStatus(w http.ResponseWriter, _ *http.Request) {
	home := s.acpMgr.Home()
	_, lookErr := exec.LookPath("agy")
	_, loginActiveErr := s.ptyMgr.Get(acpLoginSessionID)
	writeJSON(w, http.StatusOK, map[string]any{
		"acp_home":      home,
		"installed":     lookErr == nil,
		"authenticated": hasACPAuthData(home),
		"login_running": loginActiveErr == nil,
	})
}

func (s *Server) codexModelsPayload() []pty.ACPOption {
	if cached := s.acpMgr.CachedCodexModels(); len(cached) > 0 {
		return cached
	}
	p, ok := findProvider("codex")
	if !ok {
		return []pty.ACPOption{}
	}
	if _, err := pty.LookupCLI(p.cmd); err != nil {
		return []pty.ACPOption{}
	}
	cachePath := filepath.Join(s.accountScopeDir(p), ".codex", "models_cache.json")
	if parsed := readCodexModelsCache(cachePath); len(parsed) > 0 {
		return parsed
	}
	return []pty.ACPOption{}
}

func readCodexModelsCache(path string) []pty.ACPOption {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var cache struct {
		Models []struct {
			Slug                     string `json:"slug"`
			DisplayName              string `json:"display_name"`
			Description              string `json:"description"`
			Visibility               string `json:"visibility"`
			SupportedReasoningLevels []struct {
				Effort      string `json:"effort"`
				Description string `json:"description"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &cache) != nil {
		return nil
	}
	out := make([]pty.ACPOption, 0)
	for _, m := range cache.Models {
		if m.Visibility != "" && m.Visibility != "list" {
			continue
		}
		id := strings.TrimSpace(m.Slug)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(m.DisplayName)
		if name == "" {
			name = id
		}
		if len(m.SupportedReasoningLevels) > 0 {
			for _, lv := range m.SupportedReasoningLevels {
				ef := strings.TrimSpace(lv.Effort)
				if ef == "" {
					continue
				}
				label := strings.ToUpper(ef[:1]) + ef[1:]
				if strings.EqualFold(ef, "xhigh") {
					label = "XHigh"
				}
				desc := m.Description
				if lv.Description != "" {
					desc = lv.Description
				}
				out = append(out, pty.ACPOption{
					ID:          id + "::" + ef,
					Name:        name + " (" + label + ")",
					Description: desc,
				})
			}
		} else {
			out = append(out, pty.ACPOption{
				ID:          id,
				Name:        name,
				Description: m.Description,
			})
		}
	}
	return out
}

func (s *Server) handleACPModels(w http.ResponseWriter, r *http.Request) {
	codexModels := s.codexModelsPayload()
	models, modes := s.acpMgr.CachedMeta()
	if len(models) > 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"models":       models,
			"modes":        modes,
			"codex_models": codexModels,
			"source":       "acp_live",
		})
		return
	}

	if _, err := exec.LookPath("agy"); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"models":       []pty.ACPOption{},
			"modes":        []pty.ACPOption{},
			"codex_models": codexModels,
			"source":       "none",
		})
		return
	}

	home := s.acpMgr.Home()
	_ = os.MkdirAll(home, 0o700)

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "agy", "models")
	cmd.Env = pty.ACPEnv(home)
	out, err := cmd.Output()
	if err == nil {
		parsed := parseAgyModelsOutput(string(out))
		if len(parsed) > 0 {
			writeJSON(w, http.StatusOK, map[string]any{
				"models":       parsed,
				"modes":        modes,
				"codex_models": codexModels,
				"source":       "agy_models",
			})
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"models":       []pty.ACPOption{},
		"modes":        modes,
		"codex_models": codexModels,
		"source":       "none",
	})
}

func parseAgyModelsOutput(raw string) []pty.ACPOption {
	lines := strings.Split(raw, "\n")
	out := make([]pty.ACPOption, 0)
	seen := make(map[string]struct{})
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		// Skip log lines or table headers.
		if strings.HasPrefix(line, "I") && len(line) > 5 && line[1] >= '0' && line[1] <= '9' {
			continue
		}
		if strings.HasPrefix(line, "E") && len(line) > 5 && line[1] >= '0' && line[1] <= '9' {
			continue
		}
		if strings.HasPrefix(lower, "available models") || strings.HasPrefix(lower, "model") && strings.Contains(lower, "description") {
			continue
		}
		if strings.HasPrefix(line, "---") || strings.HasPrefix(line, "===") {
			continue
		}
		// Strip bullet prefixes like "* " or "- ".
		line = strings.TrimLeft(line, "*-• ")
		if line == "" {
			continue
		}
		id := line
		name := line
		if parts := strings.SplitN(line, "  ", 2); len(parts) == 2 {
			id = strings.TrimSpace(parts[0])
			name = strings.TrimSpace(parts[1])
		} else if parts := strings.SplitN(line, "\t", 2); len(parts) == 2 {
			id = strings.TrimSpace(parts[0])
			name = strings.TrimSpace(parts[1])
		}
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, pty.ACPOption{ID: id, Name: name})
	}
	return out
}

func (s *Server) handleACPLogin(w http.ResponseWriter, _ *http.Request) {
	if _, err := exec.LookPath("agy"); err != nil {
		writeError(w, http.StatusNotFound, "agy CLI not found on PATH")
		return
	}
	home := s.acpMgr.Home()
	if err := os.MkdirAll(home, 0o700); err != nil {
		writeError(w, http.StatusInternalServerError, "create acp home: "+err.Error())
		return
	}
	_ = s.ptyMgr.Stop(acpLoginSessionID)
	if _, err := s.ptyMgr.StartWithEnv(acpLoginSessionID, home, "agy acp --login", pty.ACPEnv(home), nil); err != nil {
		writeError(w, http.StatusInternalServerError, "start acp login: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"session_id": acpLoginSessionID,
		"acp_home":   home,
	})
}

func (s *Server) handleACPLogout(w http.ResponseWriter, _ *http.Request) {
	_ = s.ptyMgr.Stop(acpLoginSessionID)
	geminiDir := filepath.Join(s.acpMgr.Home(), ".gemini")
	if err := os.RemoveAll(geminiDir); err != nil {
		writeError(w, http.StatusInternalServerError, "clear isolated acp state: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "logged_out"})
}

func (s *Server) SetResearchDir(dir string) {
	s.researchDir = dir
}

func (s *Server) defaultResearchDir() string {
	if s.researchDir != "" {
		return s.researchDir
	}
	return filepath.Join(filepath.Dir(s.acpMgr.Home()), "research")
}

func (s *Server) ensureResearchWorkspace(ctx context.Context) (db.Workspace, error) {
	dir := s.defaultResearchDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return db.Workspace{}, fmt.Errorf("create research directory: %w", err)
	}
	ws, err := s.store.GetWorkspace(ctx, db.ResearchWorkspaceID)
	if err == nil {
		if ws.RepoPath != "" {
			_ = os.MkdirAll(ws.RepoPath, 0o755)
		}
		return ws, nil
	}
	if !errors.Is(err, db.ErrNotFound) {
		return db.Workspace{}, err
	}
	ws, err = s.store.CreateWorkspace(ctx, db.Workspace{
		ID:       db.ResearchWorkspaceID,
		Name:     "Research",
		RepoPath: dir,
	})
	if err != nil {
		// Handle concurrent creation cleanly.
		if existing, getErr := s.store.GetWorkspace(ctx, db.ResearchWorkspaceID); getErr == nil {
			return existing, nil
		}
		return db.Workspace{}, err
	}
	return ws, nil
}

func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListWorkspaces(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	filtered := make([]db.Workspace, 0, len(list))
	for _, ws := range list {
		if ws.ID == db.ResearchWorkspaceID {
			continue
		}
		ws.IsGitRepo = git.ValidateRepo(r.Context(), ws.RepoPath) == nil
		if !ws.IsGitRepo {
			ws.SubRepos = git.DiscoverSubRepos(r.Context(), ws.RepoPath)
		}
		filtered = append(filtered, ws)
	}
	writeJSON(w, http.StatusOK, filtered)
}

type createWorkspaceRequest struct {
	Name     string `json:"name"`
	RepoPath string `json:"repo_path"`
	InitGit  bool   `json:"init_git,omitempty"`
}

func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	var req createWorkspaceRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	req.RepoPath = strings.TrimSpace(req.RepoPath)
	if req.RepoPath == "" {
		writeError(w, http.StatusBadRequest, "repo_path is required")
		return
	}
	absPath, err := filepath.Abs(req.RepoPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid repo_path: "+err.Error())
		return
	}
	info, err := os.Stat(absPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid repo_path: "+err.Error())
		return
	}
	if !info.IsDir() {
		writeError(w, http.StatusBadRequest, "repo_path is not a directory: "+absPath)
		return
	}

	isGit := git.ValidateRepo(r.Context(), absPath) == nil
	if !isGit && req.InitGit {
		if out, initErr := runGitIn(r.Context(), absPath, "init"); initErr != nil {
			writeError(w, http.StatusBadRequest, "git init failed: "+strings.TrimSpace(string(out)))
			return
		}
		// Empty initial commit gives git worktree a valid HEAD without staging untracked files (like .env).
		if out, commitErr := runGitIn(r.Context(), absPath, "-c", "user.name=LiteCode", "-c", "user.email=litecode@local", "commit", "--allow-empty", "-m", "chore: initial commit"); commitErr != nil {
			writeError(w, http.StatusBadRequest, "initial commit failed: "+strings.TrimSpace(string(out)))
			return
		}
		isGit = true
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = filepath.Base(absPath)
	}

	ws, err := s.store.CreateWorkspace(r.Context(), db.Workspace{
		ID:       newID(),
		Name:     name,
		RepoPath: absPath,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	ws.IsGitRepo = isGit
	if !isGit {
		ws.SubRepos = git.DiscoverSubRepos(r.Context(), absPath)
	}
	writeJSON(w, http.StatusCreated, ws)
}

func (s *Server) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == db.ResearchWorkspaceID {
		writeError(w, http.StatusBadRequest, "cannot delete built-in research workspace")
		return
	}
	ws, err := s.store.GetWorkspace(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	sessions, err := s.store.ListSessions(r.Context(), ws.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, sess := range sessions {
		_ = s.ptyMgr.Stop(sess.ID)
		s.stopSessionShells(sess.ID)
		_ = s.acpMgr.Stop(sess.ID)
		originRepo := sessionOriginRepo(ws.RepoPath, sess)
		if isIsolatedWorktree(originRepo, sess.WorktreePath) {
			_ = git.WorktreeRemove(r.Context(), originRepo, sess.WorktreePath, sess.BranchName)
		}
	}

	if err := s.store.DeleteWorkspace(r.Context(), ws.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	workspaceID := r.URL.Query().Get("workspace_id")
	list, err := s.store.ListSessions(r.Context(), workspaceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.resolveSessionBranches(r.Context(), list)
	writeJSON(w, http.StatusOK, list)
}

// resolveSessionBranches updates branch_name to the live checked-out git branch
// for sessions running directly in a repository (or legacy "local" rows).
func (s *Server) resolveSessionBranches(ctx context.Context, sessions []db.Session) {
	if len(sessions) == 0 {
		return
	}
	repoByWS := make(map[string]string)
	if wss, err := s.store.ListWorkspaces(ctx); err == nil {
		for _, ws := range wss {
			repoByWS[ws.ID] = ws.RepoPath
		}
	}
	branchCache := make(map[string]string)
	approvals := s.acpMgr.PendingApprovals()
	workingACP := s.acpMgr.WorkingSessions()
	for i := range sessions {
		sess := &sessions[i]
		if pty.IsACPCommand(sess.AgentCommand) {
			sess.IsWorking = workingACP[sess.ID]
		} else {
			sess.IsWorking = sess.Status == "running"
		}
		if ap, ok := approvals[sess.ID]; ok {
			sess.PendingApproval = ap.Title
			sess.PendingApprovalCount = ap.Count
		}
		if sess.WorkspaceID == db.ResearchWorkspaceID {
			sess.BranchName = "research"
			continue
		}
		repoPath := repoByWS[sess.WorkspaceID]
		originRepo := sessionOriginRepo(repoPath, *sess)
		needsLive := sess.BranchName == "" || sess.BranchName == "local" ||
			(repoPath != "" && !isIsolatedWorktree(originRepo, sess.WorktreePath))
		if !needsLive {
			continue
		}
		dir := filepath.Clean(sess.WorktreePath)
		if dir == "" || dir == "." {
			continue
		}
		b, ok := branchCache[dir]
		if !ok {
			if cur, err := git.CurrentBranch(ctx, dir); err == nil && cur != "" {
				b = cur
			}
			branchCache[dir] = b
		}
		if b != "" {
			sess.BranchName = b
		}
	}
}

func (s *Server) resolveSessionBranch(ctx context.Context, sess *db.Session) {
	if sess == nil {
		return
	}
	list := []db.Session{*sess}
	s.resolveSessionBranches(ctx, list)
	*sess = list[0]
}

type createSessionRequest struct {
	WorkspaceID     string `json:"workspace_id"`
	ParentSessionID string `json:"parent_session_id,omitempty"`
	Role            string `json:"role,omitempty"`
	RepoSubpath     string `json:"repo_subpath,omitempty"`
	Title           string `json:"title"`
	AgentCommand    string `json:"agent_command"`
	Prompt          string `json:"prompt"`
	ModelID         string `json:"model_id"`
	ModeID          string `json:"mode_id"`
	PermissionMode  string `json:"permission_mode"`
	UseWorktree     *bool  `json:"use_worktree"`
}

func isIsolatedWorktree(repoPath, worktreePath string) bool {
	return filepath.Clean(worktreePath) != filepath.Clean(repoPath)
}

func resolveRepoSubpath(wsPath, subpath string) (string, string, error) {
	sub := strings.TrimSpace(subpath)
	if sub == "" {
		return wsPath, "", nil
	}
	if strings.ContainsAny(sub, `/\`) || sub == "." || sub == ".." || strings.HasPrefix(sub, ".") {
		return "", "", fmt.Errorf("invalid repo_subpath: %q", subpath)
	}
	target := filepath.Join(wsPath, sub)
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		return "", "", fmt.Errorf("repo_subpath directory not found: %q", sub)
	}
	return target, sub, nil
}

func sessionOriginRepo(wsPath string, sess db.Session) string {
	if wsPath != "" && sess.RepoSubpath != "" {
		return filepath.Join(wsPath, sess.RepoSubpath)
	}
	return wsPath
}

func buildWorkspaceContextPrefix(ctx context.Context, ws db.Workspace, repoSubpath, worktreePath string) string {
	if git.ValidateRepo(ctx, ws.RepoPath) == nil {
		return ""
	}
	subRepos := git.DiscoverSubRepos(ctx, ws.RepoPath)
	if len(subRepos) == 0 {
		return ""
	}
	var b strings.Builder
	if repoSubpath != "" {
		var siblings []string
		for _, r := range subRepos {
			if r != repoSubpath {
				siblings = append(siblings, fmt.Sprintf("%s (%s)", r, filepath.Join(ws.RepoPath, r)))
			}
		}
		fmt.Fprintf(&b, "Workspace context: You are working in sub-repository %q (working directory: %s) inside parent project %q (%s).",
			repoSubpath, worktreePath, ws.Name, ws.RepoPath)
		if len(siblings) > 0 {
			fmt.Fprintf(&b, "\nSibling repositories available for read-only reference: %s.", strings.Join(siblings, ", "))
			b.WriteString("\nOnly edit files inside your current working directory. If changes are also needed in sibling repositories, explain your plan and propose isolated worktree sub-agents using a fenced ```litecode-spawn block:\n```litecode-spawn\n{\"tasks\":[{\"repo\":\"<repo-name>\",\"title\":\"Short title\",\"prompt\":\"Detailed task instructions\"}]}\n```")
		}
	} else {
		var list []string
		for _, r := range subRepos {
			list = append(list, fmt.Sprintf("%s (%s)", r, filepath.Join(ws.RepoPath, r)))
		}
		fmt.Fprintf(&b, "Workspace context: %q (%s) is a multi-repo parent folder containing Git repositories: %s.",
			ws.Name, ws.RepoPath, strings.Join(list, ", "))
		b.WriteString("\nWhen asked to implement changes across one or more repositories, inspect the relevant code, explain your plan, and ask the user for approval by emitting a fenced ```litecode-spawn block so LiteCode can spawn isolated git worktree threads per repository:\n```litecode-spawn\n{\"tasks\":[{\"repo\":\"<repo-name>\",\"title\":\"Short title\",\"prompt\":\"Detailed task instructions\"}]}\n```")
	}
	return b.String()
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req createSessionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.WorkspaceID = strings.TrimSpace(req.WorkspaceID)
	req.ParentSessionID = strings.TrimSpace(req.ParentSessionID)
	req.Role = strings.TrimSpace(req.Role)
	req.AgentCommand = strings.TrimSpace(req.AgentCommand)
	req.Prompt = strings.TrimSpace(req.Prompt)

	var parentSess *db.Session
	if req.ParentSessionID != "" {
		p, err := s.store.GetSession(r.Context(), req.ParentSessionID)
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "parent session not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		parentSess = &p
		if req.WorkspaceID == "" {
			req.WorkspaceID = p.WorkspaceID
		} else if req.WorkspaceID != p.WorkspaceID {
			writeError(w, http.StatusBadRequest, "parent session belongs to a different workspace")
			return
		}
		if req.AgentCommand == "" {
			req.AgentCommand = p.AgentCommand
		}
	}

	if req.AgentCommand == "" {
		writeError(w, http.StatusBadRequest, "agent_command is required")
		return
	}

	isResearch := req.WorkspaceID == "" || req.WorkspaceID == db.ResearchWorkspaceID
	var ws db.Workspace
	if isResearch {
		req.WorkspaceID = db.ResearchWorkspaceID
		var err error
		ws, err = s.ensureResearchWorkspace(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else {
		var err error
		ws, err = s.store.GetWorkspace(r.Context(), req.WorkspaceID)
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "workspace not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	title := strings.TrimSpace(req.Title)
	if title == "" && req.Prompt != "" {
		firstLine := strings.SplitN(req.Prompt, "\n", 2)[0]
		if len(firstLine) > 64 {
			firstLine = firstLine[:61] + "..."
		}
		title = firstLine
	}

	launchCmd := buildAgentCommand(req.AgentCommand, req.Prompt)

	var originRepo, repoSubpath string
	if isResearch {
		if strings.TrimSpace(req.RepoSubpath) != "" {
			writeError(w, http.StatusBadRequest, "repo_subpath is not supported for research threads")
			return
		}
		originRepo = ws.RepoPath
	} else {
		var err error
		originRepo, repoSubpath, err = resolveRepoSubpath(ws.RepoPath, req.RepoSubpath)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	id := newID()
	useWorktree := req.UseWorktree != nil && *req.UseWorktree
	if isResearch && useWorktree {
		writeError(w, http.StatusBadRequest, "research threads do not use git worktrees")
		return
	}
	worktreePath := originRepo
	branchName := ""
	if isResearch {
		branchName = "research"
	} else {
		if parentSess != nil && !useWorktree && parentSess.RepoSubpath == repoSubpath {
			worktreePath = parentSess.WorktreePath
			branchName = parentSess.BranchName
		}
		if !useWorktree {
			if cur, err := git.CurrentBranch(r.Context(), worktreePath); err == nil && cur != "" {
				branchName = cur
			} else if branchName == "" {
				branchName = "local"
			}
		}
	}
	if useWorktree {
		if err := git.ValidateRepo(r.Context(), originRepo); err != nil {
			writeError(w, http.StatusBadRequest, "not a git repository: initialize Git in this folder to use isolated worktrees")
			return
		}
		branchName = "litecode/" + id
		baseRef := ""
		if parentSess != nil {
			branchName = "litecode/sub-" + id
			if parentSess.RepoSubpath == repoSubpath &&
				isIsolatedWorktree(originRepo, parentSess.WorktreePath) &&
				parentSess.BranchName != "" &&
				parentSess.BranchName != "local" {
				baseRef = parentSess.BranchName
			}
		}
		worktreePath = filepath.Join(ws.RepoPath, ".litecode", "worktrees", id)
		if err := git.WorktreeAddFrom(r.Context(), originRepo, worktreePath, branchName, baseRef); err != nil {
			writeError(w, http.StatusInternalServerError, "create worktree: "+err.Error())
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
		ParentSessionID: req.ParentSessionID,
		Role:            req.Role,
		RepoSubpath:     repoSubpath,
		Title:           title,
		BranchName:      branchName,
		WorktreePath:    worktreePath,
		AgentCommand:    req.AgentCommand,
		Status:          "running",
	})
	if err != nil {
		cleanupWorktree()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	onExit := s.sessionOnExit(id)

	var skillPrefix string
	var skillFingerprints map[string]string
	if req.Prompt != "" {
		skillPrefix, skillFingerprints = s.buildSkillContextPrefix(r.Context(), worktreePath, req.Prompt, nil, true)
	}
	var wsPrefix string
	if isResearch {
		wsPrefix = "Session context: This is a standalone Research & Reasoning discussion thread (not bound to a project repository). Focus on reasoning, technical analysis, brainstorming, and answering clearly without assuming a local codebase unless the user shares one."
	} else {
		wsPrefix = buildWorkspaceContextPrefix(r.Context(), ws, repoSubpath, worktreePath)
	}
	contextPrefix := combineContextPrefixes(wsPrefix, skillPrefix)

	if pty.IsACPCommand(req.AgentCommand) {
		opts := pty.ACPStartOptions{
			InitialPrompt:            req.Prompt,
			InitialModel:             req.ModelID,
			InitialMode:              req.ModeID,
			PermissionMode:           req.PermissionMode,
			ContextPrefix:            contextPrefix,
			InitialSkillFingerprints: skillFingerprints,
		}
		if _, err := s.acpMgr.StartWithOptions(id, worktreePath, req.AgentCommand, opts, onExit); err != nil {
			_ = s.store.DeleteSession(r.Context(), id)
			cleanupWorktree()
			writeError(w, http.StatusInternalServerError, "start acp agent: "+err.Error())
			return
		}
	} else {
		if contextPrefix != "" && req.Prompt != "" {
			launchCmd = buildAgentCommand(req.AgentCommand, contextPrefix+req.Prompt)
		}
		var startErr error
		if p, ok := findProviderByCommand(req.AgentCommand); ok && p.id != "omp" {
			// Wrap provider CLIs in their isolated account scope so global user configs stay untouched.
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
			writeError(w, http.StatusInternalServerError, "start agent: "+startErr.Error())
			return
		}
	}

	s.resolveSessionBranch(r.Context(), &sess)
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) sessionOnExit(id string) pty.ExitHandler {
	return func(exitCode int, err error) {
		status := "completed"
		if errors.Is(err, pty.ErrIdleClosed) {
			status = "idle"
		} else if exitCode != 0 {
			status = "error"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.store.UpdateSessionStatus(ctx, id, status)
	}
}

type resumeSessionRequest struct {
	Prompt         string `json:"prompt,omitempty"`
	ModelID        string `json:"model_id,omitempty"`
	ModeID         string `json:"mode_id,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
}

func (s *Server) handleResumeSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !pty.IsACPCommand(sess.AgentCommand) {
		writeError(w, http.StatusBadRequest, "only ACP sessions can be resumed")
		return
	}

	var req resumeSessionRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
	}

	if proc, err := s.acpMgr.Get(id); err == nil {
		if p := strings.TrimSpace(req.Prompt); p != "" {
			skillPrefix, skillFPs := s.buildSkillContextPrefix(r.Context(), sess.WorktreePath, p, proc, true)
			if err := proc.PromptWithContext(p, skillPrefix); err != nil {
				writeError(w, http.StatusConflict, err.Error())
				return
			}
			proc.MarkSkillsInjected(skillFPs)
		}
		s.resolveSessionBranch(r.Context(), &sess)
		writeJSON(w, http.StatusOK, sess)
		return
	}

	if sess.WorkspaceID == db.ResearchWorkspaceID {
		_ = os.MkdirAll(sess.WorktreePath, 0o755)
	}
	if _, err := os.Stat(sess.WorktreePath); err != nil {
		writeError(w, http.StatusGone, "session worktree no longer exists")
		return
	}

	var ctxPrefix string
	if rawEvents, err := s.store.ListSessionEvents(r.Context(), id); err == nil && len(rawEvents) > 0 {
		ctxPrefix = buildResumeContext(rawEvents, 4000)
	}
	var skillFPs map[string]string
	if strings.TrimSpace(req.Prompt) != "" {
		var skillPrefix string
		skillPrefix, skillFPs = s.buildSkillContextPrefix(r.Context(), sess.WorktreePath, req.Prompt, nil, true)
		ctxPrefix = combineContextPrefixes(skillPrefix, ctxPrefix)
	}

	if err := s.store.UpdateSessionStatus(r.Context(), id, "running"); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sess.Status = "running"

	opts := pty.ACPStartOptions{
		InitialPrompt:            req.Prompt,
		InitialModel:             req.ModelID,
		InitialMode:              req.ModeID,
		PermissionMode:           req.PermissionMode,
		ContextPrefix:            ctxPrefix,
		InitialSkillFingerprints: skillFPs,
	}
	if _, err := s.acpMgr.StartWithOptions(id, sess.WorktreePath, sess.AgentCommand, opts, s.sessionOnExit(id)); err != nil {
		_ = s.store.UpdateSessionStatus(r.Context(), id, "error")
		writeError(w, http.StatusInternalServerError, "resume acp agent: "+err.Error())
		return
	}

	s.resolveSessionBranch(r.Context(), &sess)
	writeJSON(w, http.StatusOK, sess)
}

func buildResumeContext(rawEvents []string, maxChars int) string {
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
	return "Previous conversation context (continue seamlessly from here):\n" +
		strings.Join(selected, "\n") +
		"\n\nLatest user message:\n"
}

// buildAgentCommand safely attaches an initial prompt for supported interactive CLIs
// using the metadata registered in knownProviders.
func buildAgentCommand(baseCmd, prompt string) string {
	if prompt == "" {
		return baseCmd
	}
	base := strings.TrimSpace(baseCmd)
	fields := strings.Fields(base)
	if len(fields) == 0 {
		return baseCmd
	}
	p, ok := findProviderByCommand(base)
	if !ok {
		return base
	}
	if p.promptFlag != "" {
		if !strings.Contains(base, " "+p.promptFlag+" ") && !strings.Contains(base, " --prompt-interactive") {
			return base + " " + p.promptFlag + " " + shellSingleQuote(prompt)
		}
		return base
	}
	if (p.kind == "cli" || p.id == "codex" || p.id == "claude") && len(fields) == 1 {
		return base + " " + shellSingleQuote(prompt)
	}
	return base
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.resolveSessionBranch(r.Context(), &sess)
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleSessionEvents(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := s.store.GetSession(r.Context(), id); errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	rawList, err := s.store.ListSessionEvents(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	events := make([]json.RawMessage, 0, len(rawList))
	for _, raw := range rawList {
		events = append(events, json.RawMessage(raw))
	}
	writeJSON(w, http.StatusOK, events)
}

type wsClientMessage struct {
	Type     string          `json:"type"`
	Data     string          `json:"data,omitempty"`
	Text     string          `json:"text,omitempty"`
	Rows     uint16          `json:"rows,omitempty"`
	Cols     uint16          `json:"cols,omitempty"`
	RawID    json.RawMessage `json:"raw_id,omitempty"`
	OptionID string          `json:"option_id,omitempty"`
	ModelID        string          `json:"model_id,omitempty"`
	ModeID         string          `json:"mode_id,omitempty"`
	PermissionMode string          `json:"permission_mode,omitempty"`
}

func (s *Server) handleSessionStream(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if acpProc, err := s.acpMgr.Get(id); err == nil {
		s.streamACP(w, r, id, acpProc)
		return
	}

	proc, err := s.ptyMgr.Get(id)
	if errors.Is(err, pty.ErrNotFound) {
		if snap, ok := s.ptyMgr.RecentOutput(id); ok {
			conn, upErr := s.upgrader.Upgrade(w, r, nil)
			if upErr != nil {
				return
			}
			defer conn.Close()
			if len(snap) > 0 {
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				_ = conn.WriteMessage(websocket.TextMessage, snap)
			}
			_ = conn.WriteControl(
				websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, "session ended"),
				time.Now().Add(2*time.Second),
			)
			return
		}
		writeError(w, http.StatusNotFound, "active session stream not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	snapshot, ch, unsub := proc.Subscribe()
	defer unsub()

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		if len(snapshot) > 0 {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, snapshot); err != nil {
				return
			}
		}
		for chunk := range ch {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, chunk); err != nil {
				return
			}
		}
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, "session ended"),
			time.Now().Add(2*time.Second),
		)
	}()

	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			break
		}
		var ctrl wsClientMessage
		if json.Unmarshal(payload, &ctrl) == nil && ctrl.Type != "" {
			switch ctrl.Type {
			case "resize":
				_ = proc.Resize(ctrl.Rows, ctrl.Cols)
				continue
			case "input":
				_, _ = proc.Write([]byte(ctrl.Data))
				continue
			}
		}
		_, _ = proc.Write(payload)
	}

	unsub()
	<-writeDone
}

func (s *Server) streamACP(w http.ResponseWriter, r *http.Request, sessionID string, proc *pty.ACPProcess) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	snapshot, ch, unsub := proc.SubscribeWithHistory(func() []pty.ACPEvent {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		rawList, err := s.store.ListSessionEvents(ctx, sessionID)
		if err != nil || len(rawList) == 0 {
			return nil
		}
		events := make([]pty.ACPEvent, 0, len(rawList))
		for _, raw := range rawList {
			var ev pty.ACPEvent
			if json.Unmarshal([]byte(raw), &ev) == nil {
				events = append(events, ev)
			}
		}
		return events
	})
	defer unsub()

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		for _, ev := range snapshot {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteJSON(ev); err != nil {
				return
			}
		}
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if err := conn.WriteJSON(pty.ACPEvent{Type: "snapshot_done"}); err != nil {
			return
		}
		for ev := range ch {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteJSON(ev); err != nil {
				return
			}
		}
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, "session ended"),
			time.Now().Add(2*time.Second),
		)
	}()

	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			break
		}
		var ctrl wsClientMessage
		if json.Unmarshal(payload, &ctrl) != nil {
			continue
		}
		switch ctrl.Type {
		case "prompt":
			skillCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			skillPrefix, skillFPs := s.buildSkillContextPrefix(skillCtx, proc.WorkDir(), ctrl.Text, proc, true)
			cancel()
			if err := proc.PromptWithContext(ctrl.Text, skillPrefix); err != nil {
				_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				_ = conn.WriteJSON(pty.ACPEvent{Type: "error", Text: err.Error()})
			} else {
				proc.MarkSkillsInjected(skillFPs)
			}
		case "permission_response":
			_ = proc.RespondPermission(ctrl.RawID, ctrl.OptionID)
		case "set_model":
			if err := proc.SetModel(ctrl.ModelID); err != nil {
				_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				_ = conn.WriteJSON(pty.ACPEvent{Type: "error", Text: "set model: " + err.Error()})
			}
		case "set_mode":
			if err := proc.SetMode(ctrl.ModeID); err != nil {
				_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				_ = conn.WriteJSON(pty.ACPEvent{Type: "error", Text: "set mode: " + err.Error()})
			}
		case "set_permission_mode":
			proc.SetPermissionMode(ctrl.PermissionMode)
		case "cancel":
			_ = proc.Cancel()
		}
	}

	unsub()
	<-writeDone
}

func (s *Server) handleSessionDiff(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if sess.WorkspaceID == db.ResearchWorkspaceID || git.ValidateRepo(r.Context(), sess.WorktreePath) != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"session_id":  sess.ID,
			"branch_name": sess.BranchName,
			"diff":        "",
			"status":      "",
			"is_git_repo": false,
		})
		return
	}

	diff, err := git.Diff(r.Context(), sess.WorktreePath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	status, err := git.Status(r.Context(), sess.WorktreePath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.resolveSessionBranch(r.Context(), &sess)
	writeJSON(w, http.StatusOK, map[string]any{
		"session_id":  sess.ID,
		"branch_name": sess.BranchName,
		"diff":        diff,
		"status":      status,
		"is_git_repo": true,
	})
}

type mergeSessionRequest struct {
	Message string `json:"message"`
	Cleanup bool   `json:"cleanup"`
	Target  string `json:"target,omitempty"` // "parent" (default for sub-agents with isolated parent) or "main"
}

func (s *Server) handleSessionMerge(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if sess.WorkspaceID == db.ResearchWorkspaceID {
		writeError(w, http.StatusBadRequest, "research threads cannot be merged")
		return
	}
	ws, err := s.store.GetWorkspace(r.Context(), sess.WorkspaceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var req mergeSessionRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
	}

	originRepo := sessionOriginRepo(ws.RepoPath, sess)
	if !s.ownsWorktree(r.Context(), originRepo, sess, nil) {
		writeError(w, http.StatusBadRequest, "session is running directly in the main or shared repository")
		return
	}

	targetPath := originRepo
	mergedInto := "main"
	if sess.ParentSessionID != "" && strings.ToLower(strings.TrimSpace(req.Target)) != "main" {
		if parent, err := s.store.GetSession(r.Context(), sess.ParentSessionID); err == nil {
			if parent.RepoSubpath == sess.RepoSubpath &&
				isIsolatedWorktree(originRepo, parent.WorktreePath) &&
				filepath.Clean(parent.WorktreePath) != filepath.Clean(sess.WorktreePath) {
				targetPath = parent.WorktreePath
				mergedInto = parent.BranchName
			}
		}
	}

	_ = s.ptyMgr.Stop(sess.ID)
	s.stopSessionShells(sess.ID)
	_ = s.acpMgr.Stop(sess.ID)
	if err := git.CommitAndMerge(r.Context(), targetPath, sess.WorktreePath, sess.BranchName, req.Message); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err := s.store.UpdateSessionStatus(r.Context(), sess.ID, "completed"); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if req.Cleanup {
		descendants, err := s.store.ListDescendantSessions(r.Context(), sess.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "merged, but failed listing sub-agents: "+err.Error())
			return
		}
		deletingIDs := map[string]bool{sess.ID: true}
		for _, d := range descendants {
			deletingIDs[d.ID] = true
		}
		for _, d := range descendants {
			_ = s.ptyMgr.Stop(d.ID)
			s.stopSessionShells(d.ID)
			_ = s.acpMgr.Stop(d.ID)
			dOrigin := sessionOriginRepo(ws.RepoPath, d)
			if s.ownsWorktree(r.Context(), dOrigin, d, deletingIDs) {
				_ = git.WorktreeRemove(r.Context(), dOrigin, d.WorktreePath, d.BranchName)
			}
		}
		if err := git.WorktreeRemove(r.Context(), originRepo, sess.WorktreePath, sess.BranchName); err != nil {
			writeError(w, http.StatusInternalServerError, "merged, but cleanup failed: "+err.Error())
			return
		}
		if err := s.store.DeleteSession(r.Context(), sess.ID); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "merged_and_cleaned", "merged_into": mergedInto})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "merged", "merged_into": mergedInto})
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	ws, err := s.store.GetWorkspace(r.Context(), sess.WorkspaceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	descendants, err := s.store.ListDescendantSessions(r.Context(), sess.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	deletingIDs := map[string]bool{sess.ID: true}
	for _, d := range descendants {
		deletingIDs[d.ID] = true
	}

	for _, d := range descendants {
		_ = s.ptyMgr.Stop(d.ID)
		s.stopSessionShells(d.ID)
		_ = s.acpMgr.Stop(d.ID)
		dOrigin := sessionOriginRepo(ws.RepoPath, d)
		if s.ownsWorktree(r.Context(), dOrigin, d, deletingIDs) {
			if err := git.WorktreeRemove(r.Context(), dOrigin, d.WorktreePath, d.BranchName); err != nil {
				writeError(w, http.StatusInternalServerError, "cleanup sub-agent worktree: "+err.Error())
				return
			}
		}
	}

	_ = s.ptyMgr.Stop(sess.ID)
	s.stopSessionShells(sess.ID)
	_ = s.acpMgr.Stop(sess.ID)
	originRepo := sessionOriginRepo(ws.RepoPath, sess)
	if s.ownsWorktree(r.Context(), originRepo, sess, deletingIDs) {
		if err := git.WorktreeRemove(r.Context(), originRepo, sess.WorktreePath, sess.BranchName); err != nil {
			writeError(w, http.StatusInternalServerError, "cleanup worktree: "+err.Error())
			return
		}
	}
	if err := s.store.DeleteSession(r.Context(), sess.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func allowLocalOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := u.Hostname()
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func localCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && allowLocalOrigin(r) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
