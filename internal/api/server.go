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
	"strconv"
	"strings"
	"sync"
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
	liveBrowser     *liveBrowserManager
	lifecycle       *lifecycleTracker
	router          chi.Router
	upgrader        websocket.Upgrader
	skillsDir       string
	skillsDirCustom bool
	researchDir     string

	customModelsMu sync.Mutex
	customModels   map[string]cachedCustomModels

	remoteMu       sync.RWMutex
	remoteToken    string
	remoteFromFlag bool
	listenPort     int
	lanAccessible  bool
	tailscaleErr   string
	mcpToken       string
	authLimiter    *authRateLimiter

	csrfMu              sync.RWMutex
	loopbackAuthEnabled bool
	bootSecret          string
	csrfToken           string
	localRuntimeToken   string

	quitMu sync.RWMutex
	quitFn func()

	updater         *updater
	restartMu       sync.RWMutex
	restartFn       func()
	worktreePruneMu sync.Mutex
	subagentSpawnMu sync.Mutex
	remoteTunnels   *remoteTunnelManager
}

func New(store *db.Store, ptyMgr *pty.Manager, staticHandler http.Handler) *Server {
	acpMgr := pty.NewACPManager()
	acpMgr.SetPersistHandler(func(sessionID string, ev pty.ACPEvent) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if ev.Type == "turn_done" {
			_ = store.CompactSessionTurnEvents(ctx, sessionID)
			return
		}
		if ev.Type == "permission_request" && ev.Status == "resolved" {
			_ = store.UpdateSessionPermissionStatus(ctx, sessionID, ev.RawID, ev.Status, ev.Text)
			return
		}
		if ev.InputTokens > 0 || ev.OutputTokens > 0 || ev.TotalTokens > 0 {
			if sess, err := store.GetSession(ctx, sessionID); err == nil {
				_ = store.RecordSessionUsage(ctx, db.SessionUsage{
					SessionID:    sessionID,
					WorkspaceID:  sess.WorkspaceID,
					ModelID:      sess.ModelID,
					InputTokens:  ev.InputTokens,
					OutputTokens: ev.OutputTokens,
					CachedTokens: ev.CachedTokens,
					TotalTokens:  ev.TotalTokens,
				})
			}
		}
		raw, err := json.Marshal(ev)
		if err != nil {
			return
		}
		_ = store.AppendSessionEvent(ctx, sessionID, string(raw))
	})
	liveBrowser := newLiveBrowserManager()
	mcpToken := generateMCPToken()
	acpMgr.SetCustomProviderResolver(func(id string) (pty.OpenAIProviderConfig, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		cp, err := store.GetCustomProvider(ctx, id)
		if err != nil {
			return pty.OpenAIProviderConfig{}, err
		}
		maxToolSteps := 0
		if raw, settingErr := store.GetAppSetting(ctx, "openai_max_tool_steps"); settingErr == nil {
			maxToolSteps, _ = strconv.Atoi(strings.TrimSpace(raw))
		}
		return pty.OpenAIProviderConfig{
			ID:           cp.ID,
			Name:         cp.Name,
			BaseURL:      cp.BaseURL,
			APIKey:       cp.APIKey,
			Model:        cp.Model,
			MaxToolSteps: maxToolSteps,
		}, nil
	})

	s := &Server{
		store:         store,
		ptyMgr:        ptyMgr,
		acpMgr:        acpMgr,
		liveBrowser:   liveBrowser,
		lifecycle:     newLifecycleTracker(),
		updater:       newUpdater(),
		mcpToken:      mcpToken,
		authLimiter:   newAuthRateLimiter(),
		remoteTunnels: newRemoteTunnelManager(),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			CheckOrigin:     allowLocalOrigin,
		},
	}

	s.loadPersistedRemoteToken()
	acpMgr.SetMCPServersProvider(func(sessionID string) []pty.MCPServer {
		servers := rewriteBrowserMCPForLive(loadEnabledACPMCPServers(store), liveBrowser.CDPURL())
		if srv, ok := s.litecodeMCPServerConfig(sessionID); ok {
			servers = append(servers, srv)
		}
		return servers
	})

	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(s.requestGuard)
	r.Use(localCORS)

	r.Route("/api", func(r chi.Router) {
		r.Get("/health", s.handleHealth)
		r.Get("/update/status", s.handleUpdateStatus)
		r.Group(func(r chi.Router) {
			r.Use(localOnly)
			r.Get("/auth/csrf", s.handleGetCSRF)
			r.Get("/remote/pairing", s.handleGetRemotePairing)
			r.Post("/remote/token", s.handleGenerateRemoteToken)
			r.Delete("/remote/token", s.handleDeleteRemoteToken)
			r.Get("/remote/devices", s.handleListPairedDevices)
			r.Post("/remote/devices", s.handleCreatePairedDevice)
			r.Delete("/remote/devices/{id}", s.handleDeletePairedDevice)
			r.Get("/remote/hosts", s.handleListRemoteHosts)
			r.Post("/remote/hosts", s.handleCreateRemoteHost)
			r.Get("/remote/hosts/active", s.handleGetActiveRemoteHost)
			r.Put("/remote/hosts/active", s.handleSetActiveRemoteHost)
			r.Put("/remote/hosts/{id}", s.handleUpdateRemoteHost)
			r.Delete("/remote/hosts/{id}", s.handleDeleteRemoteHost)
			r.Post("/remote/hosts/{id}/test", s.handleTestRemoteHost)
			r.Post("/remote/hosts/{id}/bootstrap", s.handleBootstrapRemoteHost)
			r.Post("/remote/hosts/{id}/connect", s.handleConnectRemoteHost)
			r.Post("/remote/hosts/{id}/disconnect", s.handleDisconnectRemoteHost)
			r.Get("/remote/hosts/{id}/ls", s.handleListRemoteDirs)
			r.HandleFunc("/remote/hosts/{id}/proxy/*", s.handleProxyRemoteHost)
			r.Post("/remote/tailscale", s.handleStartTailscaleServe)
			r.Post("/app/quit", s.handleAppQuit)
			r.Post("/update/apply", s.handleUpdateApply)
		})
		r.Get("/settings", s.handleGetSettings)
		r.Put("/settings", s.handlePutSettings)
		r.Get("/voice/status", s.handleVoiceStatus)
		r.Post("/voice/download-model", s.handleVoiceDownloadModel)
		r.Post("/voice/transcribe", s.handleVoiceTranscribe)
		r.Get("/voice/tts/status", s.handleTTSStatus)
		r.Post("/voice/tts/download-model", s.handleTTSDownloadModel)
		r.Post("/voice/tts/speak", s.handleTTSSpeak)
		r.Get("/gh/status", s.handleGHStatus)
		r.Get("/lifecycle", s.handleLifecycle)
		r.Post("/dialog/folder", s.handlePickFolder)
		r.Post("/attachments", s.handleUploadAttachment)
		r.Get("/attachments/{name}", s.handleGetAttachment)
		r.Post("/clipboard/image", s.handleClipboardImage)
		r.Get("/clipboard/text", s.handleClipboardText)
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
		r.Put("/custom-providers/{id}", s.handleUpdateCustomProvider)
		r.Post("/custom-providers/fetch-models", s.handleFetchCustomProviderModels)
		r.Delete("/custom-providers/{id}", s.handleDeleteCustomProvider)
		r.Post("/custom-providers/{id}/test", s.handleTestCustomProvider)

		r.Get("/mcp-servers", s.handleListMCPServers)
		r.Post("/mcp-servers", s.handleCreateMCPServer)
		r.Get("/mcp-servers/browser-deps", s.handleBrowserMCPDeps)
		r.Post("/mcp-servers/browser-deps/install", s.handleInstallPlaywrightChromium)
		r.Patch("/mcp-servers/{id}/toggle", s.handleToggleMCPServer)
		r.Delete("/mcp-servers/{id}", s.handleDeleteMCPServer)
		r.Post("/mcp/litecode", s.handleLiteCodeMCP)

		r.Get("/browser/live/status", s.handleLiveBrowserStatus)
		r.Post("/browser/live/start", s.handleLiveBrowserStart)
		r.Post("/browser/live/stop", s.handleLiveBrowserStop)
		r.Post("/browser/live/navigate", s.handleLiveBrowserNavigate)
		r.Get("/browser/live/stream", s.handleLiveBrowserStream)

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

		r.Get("/usage", s.handleUsageOverview)
		r.Delete("/usage", s.handleResetUsage)

		r.Get("/workspaces", s.handleListWorkspaces)
		r.Post("/workspaces", s.handleCreateWorkspace)
		r.Patch("/workspaces/{id}", s.handleUpdateWorkspace)
		r.Get("/workspaces/{id}/branches", s.handleWorkspaceBranches)
		r.Get("/workspaces/{id}/repos", s.handleWorkspaceRepos)
		r.Get("/workspaces/{id}/search-files", s.handleWorkspaceSearchFiles)
		r.Get("/workspaces/{id}/usage", s.handleWorkspaceUsage)
		r.Delete("/workspaces/{id}/usage", s.handleResetWorkspaceUsage)
		r.Delete("/workspaces/{id}", s.handleDeleteWorkspace)

		r.Get("/prompt-templates", s.handleListPromptTemplates)
		r.Post("/prompt-templates", s.handleCreatePromptTemplate)
		r.Put("/prompt-templates/{id}", s.handleUpdatePromptTemplate)
		r.Delete("/prompt-templates/{id}", s.handleDeletePromptTemplate)

		r.Get("/sessions", s.handleListSessions)
		r.Post("/sessions", s.handleCreateSession)
		r.Get("/sessions/{id}", s.handleGetSession)
		r.Get("/sessions/{id}/subagents", s.handleListSubagents)
		r.Post("/sessions/{id}/subagents", s.handleCreateSubagent)
		r.Post("/sessions/{id}/prompt", s.handleSendSessionPrompt)
		r.Post("/sessions/{id}/report-to-parent", s.handleReportToParent)
		r.Post("/sessions/{id}/btw", s.handleSessionBtw)
		r.Get("/sessions/{id}/events", s.handleSessionEvents)
		r.Get("/sessions/{id}/spawn-proposals", s.handleListSpawnProposals)
		r.Put("/sessions/{id}/spawn-proposals/{key}", s.handleUpsertSpawnProposal)
		r.Get("/sessions/{id}/export", s.handleSessionExport)
		r.Get("/sessions/{id}/usage", s.handleSessionUsage)
		r.Get("/sessions/{id}/stream", s.handleSessionStream)
		r.Post("/sessions/{id}/resume", s.handleResumeSession)
		r.Post("/sessions/{id}/stop", s.handleStopSession)
		r.Patch("/sessions/{id}/model", s.handleUpdateSessionModel)
		r.Patch("/sessions/{id}/title", s.handleUpdateSessionTitle)
		r.Post("/sessions/{id}/generate-title", s.handleRegenerateSessionTitle)
		r.Get("/sessions/{id}/diff", s.handleSessionDiff)
		r.Post("/sessions/{id}/pr", s.handleSessionCreatePR)
		r.Get("/sessions/{id}/pr/status", s.handleSessionPRStatus)
		r.Post("/sessions/{id}/pr/ci-logs", s.handleSessionPRCILogs)
		r.Post("/sessions/{id}/pr/generate-title", s.handleSessionGeneratePRTitle)
		r.Post("/sessions/{id}/shell", s.handleSessionShellStart)
		r.Get("/sessions/{id}/shells", s.handleSessionShellList)
		r.Delete("/sessions/{id}/shells/{shellId}", s.handleSessionShellStop)
		r.Get("/sessions/{id}/files", s.handleSessionFiles)
		r.Get("/sessions/{id}/search-files", s.handleSessionSearchFiles)
		r.Get("/sessions/{id}/grep-files", s.handleSessionGrepFiles)
		r.Get("/sessions/{id}/file", s.handleSessionFile)
		r.Put("/sessions/{id}/file", s.handleUpdateSessionFile)
		r.Get("/sessions/{id}/file/raw", s.handleSessionFileRaw)
		r.Post("/sessions/{id}/merge", s.handleSessionMerge)
		r.Get("/sessions/{id}/merge-check", s.handleSessionMergeCheck)
		r.Post("/sessions/{id}/verify", s.handleSessionVerify)
		r.Post("/sessions/{id}/rebase", s.handleSessionRebase)
		r.Post("/sessions/{id}/stage", s.handleSessionStage)
		r.Post("/sessions/{id}/discard", s.handleSessionDiscard)
		r.Post("/sessions/{id}/checkpoint", s.handleSessionCheckpoint)
		r.Post("/sessions/{id}/rewind", s.handleSessionRewind)
		r.Delete("/sessions/{id}", s.handleDeleteSession)
		r.Get("/worktrees/stats", s.handleWorktreeStats)
		r.Post("/worktrees/prune", s.handleWorktreePrune)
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
	if s.remoteTunnels != nil {
		s.remoteTunnels.closeAll()
	}
	if s.liveBrowser != nil {
		s.liveBrowser.Close()
	}
	if s.lifecycle != nil {
		s.lifecycle.Close()
	}
	if s.acpMgr != nil {
		s.acpMgr.CloseAll()
	}
}

// SetQuitHandler registers a callback invoked by POST /api/app/quit so the
// desktop shell can exit after the user confirms closing in the UI.
func (s *Server) SetQuitHandler(fn func()) {
	s.quitMu.Lock()
	s.quitFn = fn
	s.quitMu.Unlock()
}

func (s *Server) handleAppQuit(w http.ResponseWriter, _ *http.Request) {
	s.quitMu.RLock()
	fn := s.quitFn
	s.quitMu.RUnlock()
	if fn == nil {
		writeError(w, http.StatusNotFound, "quit handler not configured")
		return
	}
	w.WriteHeader(http.StatusNoContent)
	go fn()
}

// ActiveWorkingSessionCount returns the number of sessions currently working,
// awaiting approval, or running as a non-ACP PTY process.
func (s *Server) ActiveWorkingSessionCount(ctx context.Context) int {
	active := make(map[string]struct{})
	if s.acpMgr != nil {
		for id := range s.acpMgr.WorkingSessions() {
			active[id] = struct{}{}
		}
		for id := range s.acpMgr.PendingApprovals() {
			active[id] = struct{}{}
		}
	}
	if s.store != nil {
		if sessions, err := s.store.ListSessions(ctx, ""); err == nil {
			for _, sess := range sessions {
				if !pty.IsACPCommand(sess.AgentCommand) && sess.Status == "running" {
					active[sess.ID] = struct{}{}
				}
			}
		}
	}
	return len(active)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "litecode",
		"version": Version,
	})
}

func isValidSettingKey(k string) bool {
	if len(k) == 0 || len(k) > 64 {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	raw, err := s.store.ListAppSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make(map[string]json.RawMessage, len(raw))
	for k, v := range raw {
		if isInternalSettingKey(k) {
			continue
		}
		if json.Valid([]byte(v)) {
			out[k] = json.RawMessage(v)
		} else if encoded, err := json.Marshal(v); err == nil {
			out[k] = json.RawMessage(encoded)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var patch map[string]json.RawMessage
	if err := decodeJSON(w, r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	for k, v := range patch {
		if !isValidSettingKey(k) || isInternalSettingKey(k) {
			writeError(w, http.StatusBadRequest, "invalid setting key")
			return
		}
		trimmed := strings.TrimSpace(string(v))
		if trimmed == "" || !json.Valid([]byte(trimmed)) {
			writeError(w, http.StatusBadRequest, "invalid setting value for "+k)
			return
		}
		if err := s.store.SetAppSetting(r.Context(), k, trimmed); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.handleGetSettings(w, r)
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

// hasACPAuthData checks whether LiteCode's isolated Antigravity ACP home has
// actual sign-in state (not just runtime/cache/onboarding files created before login).
func hasACPAuthData(acpHome string) bool {
	if data, err := os.ReadFile(filepath.Join(acpHome, ".gemini", "antigravity-cli", "cache", "acp-auth-state.json")); err == nil {
		var st struct {
			MethodID string `json:"methodId"`
		}
		if json.Unmarshal(data, &st) == nil && strings.TrimSpace(st.MethodID) != "" {
			return true
		}
	}
	if hasNonEmptyFile(filepath.Join(acpHome, ".config", "antigravity", "credential-user-scope")) ||
		hasNonEmptyFile(filepath.Join(acpHome, "Library", "Application Support", "antigravity", "credential-user-scope")) {
		return true
	}
	if hasJSONCredentials(filepath.Join(acpHome, ".gemini", "oauth_creds.json")) ||
		hasJSONCredentials(filepath.Join(acpHome, ".gemini", "antigravity-cli", "oauth_creds.json")) {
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
	providerModels := s.acpMgr.CachedProviderModels()
	if cps, err := s.store.ListCustomProviders(r.Context()); err == nil && len(cps) > 0 {
		results := make([][]pty.ACPOption, len(cps))
		var wg sync.WaitGroup
		fetchCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		for i, cp := range cps {
			wg.Add(1)
			go func(idx int, p db.CustomProvider) {
				defer wg.Done()
				results[idx] = s.resolveCustomProviderModels(fetchCtx, p)
			}(i, cp)
		}
		wg.Wait()
		for i, cp := range cps {
			if len(results[i]) > 0 {
				providerModels["custom:"+cp.ID] = results[i]
			}
		}
	}
	models, modes := s.acpMgr.CachedMeta()
	if len(models) > 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"models":          models,
			"modes":           modes,
			"codex_models":    codexModels,
			"provider_models": providerModels,
			"source":          "acp_live",
		})
		return
	}

	if _, err := exec.LookPath("agy"); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"models":          []pty.ACPOption{},
			"modes":           []pty.ACPOption{},
			"codex_models":    codexModels,
			"provider_models": providerModels,
			"source":          "none",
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
				"models":          parsed,
				"modes":           modes,
				"codex_models":    codexModels,
				"provider_models": providerModels,
				"source":          "agy_models",
			})
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"models":          []pty.ACPOption{},
		"modes":           modes,
		"codex_models":    codexModels,
		"provider_models": providerModels,
		"source":          "none",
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
	p, _ := findProvider("agy")
	if err := clearProviderAuthState(p, s.acpMgr.Home()); err != nil {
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
	go s.cleanupOrphanAttachments(context.Background(), 10*time.Minute)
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

func cleanupWorktreeDetached(ctx context.Context, originRepo, worktreePath, branchName string) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	_ = git.WorktreeRemove(cleanupCtx, originRepo, worktreePath, branchName)
}

// createIsolatedWorktree creates a new git worktree on a dedicated branch (branched
// from parentSess.BranchName when parentSess uses an isolated worktree on the same
// repoSubpath) and runs .litecode.json bootstrap. It returns a rollback func that
// safely removes the worktree even if ctx has been canceled.
func createIsolatedWorktree(
	ctx context.Context,
	wsRepoPath, originRepo, repoSubpath, sessionID string,
	parentSess *db.Session,
) (worktreePath, branchName string, cleanup func(), err error) {
	branchName = "litecode/" + sessionID
	baseRef := ""
	if parentSess != nil {
		branchName = "litecode/sub-" + sessionID
		if parentSess.RepoSubpath == repoSubpath &&
			isIsolatedWorktree(originRepo, parentSess.WorktreePath) &&
			parentSess.BranchName != "" &&
			parentSess.BranchName != "local" {
			baseRef = parentSess.BranchName
		}
	}
	worktreePath = filepath.Join(wsRepoPath, ".litecode", "worktrees", sessionID)
	if err := git.WorktreeAddFrom(ctx, originRepo, worktreePath, branchName, baseRef); err != nil {
		return "", "", nil, fmt.Errorf("create worktree: %w", err)
	}
	cleanup = func() {
		cleanupWorktreeDetached(ctx, originRepo, worktreePath, branchName)
	}
	if err := git.RunWorktreeBootstrap(ctx, originRepo, worktreePath); err != nil {
		cleanup()
		return "", "", nil, fmt.Errorf("bootstrap worktree: %w", err)
	}
	return worktreePath, branchName, cleanup, nil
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

const litecodeBrowserInstruction = "Browser automation: When asked to open, inspect, click, fill, test, or interact with a web page, prefer the `litecode_browser` MCP tool over separate headless browser tools (like Playwright or Chrome DevTools MCP) so actions run visibly inside LiteCode's Live Browser panel with the animated cursor."

const singleRepoSpawnInstruction = "Sub-agent delegation: When the user asks to delegate work to sub-agents or run parallel isolated tasks, do not call hidden internal sub-agent tools. You can either use the `litecode` MCP tools (such as `litecode_get_context` to inspect sub-agents and available providers, `litecode_spawn_subagent`, `litecode_cancel_subagent`, `litecode_resolve_permission`, `litecode_send_prompt`, `litecode_read_subagent`) to manage isolated child threads directly, or—when proposing a final plan for manual user approval—emit a fenced ```litecode-spawn block (do not repeat it in intermediate revisions, and check active sub-agents via `litecode_get_context` before spawning to avoid duplicates):\n```litecode-spawn\n{\"tasks\":[{\"title\":\"Short title\",\"role\":\"Optional role\",\"prompt\":\"Detailed task instructions\"}]}\n```\n\n" + litecodeBrowserInstruction

func buildWorkspaceContextPrefix(ctx context.Context, ws db.Workspace, repoSubpath, worktreePath string) string {
	if git.ValidateRepo(ctx, ws.RepoPath) == nil {
		return singleRepoSpawnInstruction
	}
	subRepos := git.DiscoverSubRepos(ctx, ws.RepoPath)
	if len(subRepos) == 0 {
		return litecodeBrowserInstruction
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
			b.WriteString("\nOnly edit files inside your current working directory. If changes are also needed in sibling repositories, explain your plan and propose isolated worktree sub-agents once the plan is final using a fenced ```litecode-spawn block (do not repeat it in intermediate drafts):\n```litecode-spawn\n{\"tasks\":[{\"repo\":\"<repo-name>\",\"title\":\"Short title\",\"prompt\":\"Detailed task instructions\"}]}\n```")
		}
	} else {
		var list []string
		for _, r := range subRepos {
			list = append(list, fmt.Sprintf("%s (%s)", r, filepath.Join(ws.RepoPath, r)))
		}
		fmt.Fprintf(&b, "Workspace context: %q (%s) is a multi-repo parent folder containing Git repositories: %s.",
			ws.Name, ws.RepoPath, strings.Join(list, ", "))
		b.WriteString("\nWhen asked to implement changes across one or more repositories, inspect the relevant code, explain your plan, and ask the user for approval once the plan is final by emitting a fenced ```litecode-spawn block so LiteCode can show an approval card to spawn isolated git worktree threads per repository (do not repeat it in intermediate drafts):\n```litecode-spawn\n{\"tasks\":[{\"repo\":\"<repo-name>\",\"title\":\"Short title\",\"prompt\":\"Detailed task instructions\"}]}\n```")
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

	if parentSess != nil {
		if status, err := s.checkSubagentDepthQuota(r.Context(), parentSess.ID); err != nil {
			writeError(w, status, err.Error())
			return
		}
	}
	if status, err := s.checkConcurrencyQuota(r.Context()); err != nil {
		writeError(w, status, err.Error())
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
	cleanupWorktree := func() {}
	if useWorktree {
		if err := git.ValidateRepo(r.Context(), originRepo); err != nil {
			writeError(w, http.StatusBadRequest, "not a git repository: initialize Git in this folder to use isolated worktrees")
			return
		}
		var err error
		worktreePath, branchName, cleanupWorktree, err = createIsolatedWorktree(r.Context(), ws.RepoPath, originRepo, repoSubpath, id, parentSess)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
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
		ModelID:         strings.TrimSpace(req.ModelID),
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
	wsPrefix = combineContextPrefixes(wsPrefix, s.buildActiveSSHContextPrefix(r.Context()))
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
		if p, ok := findProviderByCommand(req.AgentCommand); ok {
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
		if _, activeErr := s.acpMgr.Get(id); activeErr == nil {
			return
		}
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
	AgentCommand   string `json:"agent_command,omitempty"`
	ModelID        string `json:"model_id,omitempty"`
	ModeID         string `json:"mode_id,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	FromMark       string `json:"from_mark,omitempty"`
	FromLabel      string `json:"from_label,omitempty"`
	ToMark         string `json:"to_mark,omitempty"`
	ToLabel        string `json:"to_label,omitempty"`
}

func sameAgentProvider(cmdA, cmdB string) bool {
	fa := strings.Fields(strings.TrimSpace(cmdA))
	fb := strings.Fields(strings.TrimSpace(cmdB))
	if len(fa) == 0 || len(fb) == 0 {
		return false
	}
	return filepath.Base(fa[0]) == filepath.Base(fb[0])
}

func hasConversationTurns(rawEvents []string) bool {
	for _, raw := range rawEvents {
		var ev pty.ACPEvent
		if json.Unmarshal([]byte(raw), &ev) != nil {
			continue
		}
		if (ev.Type == "user" || ev.Type == "assistant_chunk") && strings.TrimSpace(ev.Text) != "" {
			return true
		}
	}
	return false
}

func lastPersistedHandoff(rawEvents []string) *pty.ACPEvent {
	for i := len(rawEvents) - 1; i >= 0; i-- {
		var ev pty.ACPEvent
		if json.Unmarshal([]byte(rawEvents[i]), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "handoff":
			return &ev
		case "user", "assistant_chunk", "tool_call":
			return nil
		}
	}
	return nil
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

	var req resumeSessionRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
	}

	nextCmd := strings.TrimSpace(req.AgentCommand)
	if nextCmd != "" {
		if !pty.IsACPCommand(nextCmd) {
			writeError(w, http.StatusBadRequest, "only ACP commands are supported")
			return
		}
		if p, ok := findProviderByCommand(nextCmd); ok {
			if _, lookErr := pty.LookupCLI(p.cmd); lookErr != nil {
				writeError(w, http.StatusBadRequest, p.cmd+" CLI was not found on PATH")
				return
			}
		}
	} else if !pty.IsACPCommand(sess.AgentCommand) {
		writeError(w, http.StatusBadRequest, "only ACP sessions can be resumed")
		return
	}

	providerChanged := nextCmd != "" && !sameAgentProvider(sess.AgentCommand, nextCmd)
	cmdChanged := nextCmd != "" && nextCmd != strings.TrimSpace(sess.AgentCommand)
	nextModel := strings.TrimSpace(req.ModelID)

	if !cmdChanged {
		if proc, err := s.acpMgr.Get(id); err == nil {
			if nextModel != "" {
				if err := proc.SetModel(nextModel); err == nil {
					_ = s.store.UpdateSessionModel(r.Context(), id, nextModel)
					sess.ModelID = nextModel
				}
			}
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
	}

	if !cmdChanged && nextModel == "" {
		nextModel = sess.ModelID
	}

	if sess.WorkspaceID == db.ResearchWorkspaceID {
		_ = os.MkdirAll(sess.WorktreePath, 0o755)
	}
	if _, err := os.Stat(sess.WorktreePath); err != nil {
		writeError(w, http.StatusGone, "session worktree no longer exists")
		return
	}

	if cmdChanged {
		_ = s.ptyMgr.Stop(id)
		_ = s.acpMgr.StopSilent(id)
		sess.AgentCommand = nextCmd
	}

	rawEvents, _ := s.store.ListSessionEvents(r.Context(), id)
	if providerChanged && hasConversationTurns(rawEvents) && (req.FromLabel != "" || req.ToLabel != "") {
		fromMark := strings.TrimSpace(req.FromMark)
		fromLabel := strings.TrimSpace(req.FromLabel)
		toMark := strings.TrimSpace(req.ToMark)
		toLabel := strings.TrimSpace(req.ToLabel)
		if prev := lastPersistedHandoff(rawEvents); prev != nil && prev.FromLabel != "" {
			fromMark = prev.FromMark
			fromLabel = prev.FromLabel
		}
		if fromLabel != toLabel || fromMark != toMark {
			ev := pty.ACPEvent{
				Type:         "handoff",
				FromMark:     fromMark,
				FromLabel:    fromLabel,
				ToMark:       toMark,
				ToLabel:      toLabel,
				CurrentModel: strings.TrimSpace(req.ModelID),
			}
			if raw, mErr := json.Marshal(ev); mErr == nil {
				_ = s.store.AppendSessionEvent(r.Context(), id, string(raw))
			}
		}
	}

	var wsPrefix string
	if sess.WorkspaceID == db.ResearchWorkspaceID {
		wsPrefix = "Session context: This is a standalone Research & Reasoning discussion thread (not bound to a project repository). Focus on reasoning, technical analysis, brainstorming, and answering clearly without assuming a local codebase unless the user shares one."
	} else if ws, wsErr := s.store.GetWorkspace(r.Context(), sess.WorkspaceID); wsErr == nil {
		wsPrefix = buildWorkspaceContextPrefix(r.Context(), ws, sess.RepoSubpath, sess.WorktreePath)
	}
	wsPrefix = combineContextPrefixes(wsPrefix, s.buildActiveSSHContextPrefix(r.Context()))

	var ctxPrefix string
	if len(rawEvents) > 0 {
		ctxPrefix = buildResumeContext(rawEvents, 12000)
	}
	ctxPrefix = combineContextPrefixes(wsPrefix, ctxPrefix)

	var skillFPs map[string]string
	if strings.TrimSpace(req.Prompt) != "" {
		var skillPrefix string
		skillPrefix, skillFPs = s.buildSkillContextPrefix(r.Context(), sess.WorktreePath, req.Prompt, nil, true)
		ctxPrefix = combineContextPrefixes(skillPrefix, ctxPrefix)
	}

	if cmdChanged {
		if err := s.store.UpdateSessionAgent(r.Context(), id, sess.AgentCommand, nextModel, "running"); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		sess.ModelID = nextModel
	} else {
		if nextModel != sess.ModelID {
			if err := s.store.UpdateSessionModel(r.Context(), id, nextModel); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			sess.ModelID = nextModel
		}
		if err := s.store.UpdateSessionStatus(r.Context(), id, "running"); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	sess.Status = "running"

	opts := pty.ACPStartOptions{
		InitialPrompt:            req.Prompt,
		InitialModel:             nextModel,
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

func (s *Server) handleUpdateSessionModel(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		ModelID string `json:"model_id"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	modelID := strings.TrimSpace(req.ModelID)
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if proc, err := s.acpMgr.Get(id); err == nil && modelID != "" {
		if setErr := proc.SetModel(modelID); setErr != nil {
			writeError(w, http.StatusInternalServerError, "set model: "+setErr.Error())
			return
		}
	}
	if err := s.store.UpdateSessionModel(r.Context(), id, modelID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sess.ModelID = modelID
	s.resolveSessionBranch(r.Context(), &sess)
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleUpdateSessionTitle(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Title string `json:"title"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		writeError(w, http.StatusBadRequest, "title is required")
		return
	}
	if runes := []rune(title); len(runes) > 120 {
		title = strings.TrimSpace(string(runes[:120]))
	}
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.UpdateSessionTitle(r.Context(), id, title); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sess.Title = title
	s.resolveSessionBranch(r.Context(), &sess)
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleRegenerateSessionTitle(w http.ResponseWriter, r *http.Request) {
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

	var events []pty.ACPEvent
	if proc, err := s.acpMgr.Get(sess.ID); err == nil {
		events = proc.SnapshotEvents()
	}
	if len(events) == 0 {
		if rawList, err := s.store.ListSessionEvents(r.Context(), sess.ID); err == nil {
			events = make([]pty.ACPEvent, 0, len(rawList))
			for _, raw := range rawList {
				var ev pty.ACPEvent
				if json.Unmarshal([]byte(raw), &ev) == nil {
					events = append(events, ev)
				}
			}
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	convo := summarizeEventsForBtw(events, 4000)
	var gitContext string
	if convo == "" && sess.WorktreePath != "" && sess.WorkspaceID != db.ResearchWorkspaceID {
		statusOut, _ := runGitIn(ctx, sess.WorktreePath, "status", "--short")
		logOut, _ := runGitIn(ctx, sess.WorktreePath, "log", "-n", "5", "--oneline")
		gitContext = strings.TrimSpace(string(statusOut) + "\n" + string(logOut))
	}

	if convo == "" && gitContext == "" && strings.TrimSpace(sess.Title) == "" {
		writeError(w, http.StatusBadRequest, "no conversation or changes found to summarize")
		return
	}

	var b strings.Builder
	b.WriteString("Generate a single short, clear title summarizing this coding/chat session.\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Output ONLY the single-line title text (3 to 7 words, maximum 60 characters).\n")
	b.WriteString("- Match the user's primary language in the conversation.\n")
	b.WriteString("- No quotes, no backticks, no markdown, no prefixes, no trailing period.\n")
	b.WriteString("- Do NOT run shell commands, invoke tools, or modify files.\n\n")
	if sess.Title != "" {
		b.WriteString("Current title: " + sess.Title + "\n")
	}
	if convo != "" {
		b.WriteString("\nConversation:\n" + convo + "\n")
	} else if gitContext != "" {
		b.WriteString("\nRepository activity:\n" + gitContext + "\n")
	}

	cmd := sess.AgentCommand
	if !pty.IsACPCommand(cmd) {
		cmd = "agy acp --stdio --sandbox"
	}

	raw, err := s.acpMgr.GenerateTextStream(ctx, sess.WorktreePath, cmd, sess.ModelID, b.String(), nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to generate title: "+err.Error())
		return
	}

	title := cleanGeneratedTitle(raw, 72)
	if title == "" {
		writeError(w, http.StatusBadGateway, "AI returned an empty title")
		return
	}

	if err := s.store.UpdateSessionTitle(r.Context(), id, title); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sess.Title = title
	s.resolveSessionBranch(r.Context(), &sess)
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleStopSession(w http.ResponseWriter, r *http.Request) {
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

	if proc, err := s.acpMgr.Get(id); err == nil {
		_ = proc.Cancel()
		_ = s.acpMgr.StopSilent(id)
	}
	_ = s.ptyMgr.Stop(id)

	if err := s.store.UpdateSessionStatus(r.Context(), id, "idle"); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sess.Status = "idle"
	sess.IsWorking = false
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

const (
	defaultMaxConcurrentRunningSessions = 5
	defaultMaxSubagentDepth             = 2
	wsPingInterval                      = 25 * time.Second
	wsPongWait                          = 60 * time.Second
)

func envIntQuota(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	if v, err := strconv.Atoi(raw); err == nil && v > 0 {
		return v
	}
	return fallback
}

func (s *Server) checkConcurrencyQuota(ctx context.Context) (int, error) {
	maxRunning := envIntQuota("LITECODE_MAX_CONCURRENT_SESSIONS", defaultMaxConcurrentRunningSessions)
	running, err := s.store.CountRunningSessions(ctx)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if running >= maxRunning {
		return http.StatusTooManyRequests, fmt.Errorf("concurrency limit reached: %d/%d running sessions", running, maxRunning)
	}
	return 0, nil
}

func (s *Server) checkSubagentDepthQuota(ctx context.Context, parentID string) (int, error) {
	maxDepth := envIntQuota("LITECODE_MAX_SUBAGENT_DEPTH", defaultMaxSubagentDepth)
	depth := 1
	curID := parentID
	visited := map[string]bool{}
	for curID != "" {
		if visited[curID] {
			break
		}
		visited[curID] = true
		p, err := s.store.GetSession(ctx, curID)
		if err != nil {
			break
		}
		if strings.TrimSpace(p.ParentSessionID) == "" {
			break
		}
		depth++
		curID = p.ParentSessionID
	}
	if depth > maxDepth {
		return http.StatusTooManyRequests, fmt.Errorf("sub-agent depth limit reached (max %d)", maxDepth)
	}
	return 0, nil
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

	q := r.URL.Query()
	usePaged := q.Get("paged") == "1" || q.Has("before_id") || q.Has("after_id") || q.Has("limit")
	if usePaged {
		var beforeID, afterID int64
		limit := 200
		if raw := strings.TrimSpace(q.Get("before_id")); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 0 {
				writeError(w, http.StatusBadRequest, "invalid before_id")
				return
			}
			beforeID = v
		}
		if raw := strings.TrimSpace(q.Get("after_id")); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 0 {
				writeError(w, http.StatusBadRequest, "invalid after_id")
				return
			}
			afterID = v
		}
		if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
			v, err := strconv.Atoi(raw)
			if err != nil || v <= 0 {
				writeError(w, http.StatusBadRequest, "invalid limit")
				return
			}
			if v > 500 {
				v = 500
			}
			limit = v
		}

		records, err := s.store.ListSessionEventsPage(r.Context(), id, beforeID, afterID, limit+1)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		hasMore := len(records) > limit
		if hasMore {
			if afterID > 0 {
				records = records[:limit]
			} else {
				records = records[len(records)-limit:]
			}
		}

		items := make([]map[string]any, 0, len(records))
		for _, rec := range records {
			items = append(items, map[string]any{
				"id":         rec.ID,
				"payload":    json.RawMessage(rec.Payload),
				"created_at": rec.CreatedAt,
			})
		}
		var nextBeforeID, lastID int64
		if len(records) > 0 {
			if hasMore && afterID == 0 {
				nextBeforeID = records[0].ID
			}
			lastID = records[len(records)-1].ID
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"events":         items,
			"next_before_id": nextBeforeID,
			"last_id":        lastID,
			"has_more":       hasMore,
		})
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

func (s *Server) handleSessionExport(w http.ResponseWriter, r *http.Request) {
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
	records, err := s.store.ListSessionEventsWithID(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "md" {
		writeError(w, http.StatusBadRequest, "format must be 'json' or 'md'")
		return
	}

	if format == "md" {
		var b strings.Builder
		title := strings.TrimSpace(sess.Title)
		if title == "" {
			title = sess.ID
		}
		fmt.Fprintf(&b, "# %s\n\n", title)
		fmt.Fprintf(&b, "- **Session ID:** `%s`\n", sess.ID)
		fmt.Fprintf(&b, "- **Status:** `%s`\n", sess.Status)
		if sess.BranchName != "" {
			fmt.Fprintf(&b, "- **Branch:** `%s`\n", sess.BranchName)
		}
		if sess.ModelID != "" {
			fmt.Fprintf(&b, "- **Model:** `%s`\n", sess.ModelID)
		}
		b.WriteString("\n---\n\n")

		var lastRole string
		for _, rec := range records {
			var ev pty.ACPEvent
			if json.Unmarshal([]byte(rec.Payload), &ev) != nil {
				continue
			}
			switch ev.Type {
			case "user":
				b.WriteString("## User\n\n")
				b.WriteString(ev.Text)
				b.WriteString("\n\n")
				lastRole = "user"
			case "assistant_chunk":
				if lastRole != "assistant" {
					b.WriteString("## Assistant\n\n")
					lastRole = "assistant"
				}
				b.WriteString(ev.Text)
			case "tool_call":
				if lastRole == "assistant" {
					b.WriteString("\n\n")
				}
				label := strings.TrimSpace(ev.Title)
				if label == "" {
					label = "Tool call"
				}
				fmt.Fprintf(&b, "> **Tool:** %s (%s)\n\n", label, ev.Status)
				lastRole = "tool"
			case "error":
				if lastRole == "assistant" {
					b.WriteString("\n\n")
				}
				fmt.Fprintf(&b, "> **Error:** %s\n\n", ev.Text)
				lastRole = "error"
			}
		}
		if lastRole == "assistant" {
			b.WriteString("\n")
		}
		if r.URL.Query().Get("include_diff") == "1" && sess.WorkspaceID != db.ResearchWorkspaceID && git.ValidateRepo(r.Context(), sess.WorktreePath) == nil {
			if st, err := git.Status(r.Context(), sess.WorktreePath); err == nil && strings.TrimSpace(st) != "" {
				b.WriteString("\n---\n\n## Git Status Summary\n\n```text\n")
				b.WriteString(strings.TrimSpace(st))
				b.WriteString("\n```\n")
			}
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="litecode-%s.md"`, sess.ID))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(b.String()))
		return
	}

	out := make([]map[string]any, 0, len(records))
	for _, rec := range records {
		out = append(out, map[string]any{
			"id":         rec.ID,
			"payload":    json.RawMessage(rec.Payload),
			"created_at": rec.CreatedAt,
		})
	}
	var diffSummary string
	if r.URL.Query().Get("include_diff") == "1" && sess.WorkspaceID != db.ResearchWorkspaceID && git.ValidateRepo(r.Context(), sess.WorktreePath) == nil {
		if st, err := git.Status(r.Context(), sess.WorktreePath); err == nil {
			diffSummary = strings.TrimSpace(st)
		}
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="litecode-%s.json"`, sess.ID))
	payload := map[string]any{
		"session": sess,
		"events":  out,
	}
	if diffSummary != "" {
		payload["git_status"] = diffSummary
	}
	writeJSON(w, http.StatusOK, payload)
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
	var sinceSeq int64
	if raw := strings.TrimSpace(r.URL.Query().Get("since_seq")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
			sinceSeq = v
		}
	}

	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(wsPongWait))
	})

	snapshot, ch, unsub := proc.SubscribeWithHistory(func() []pty.ACPEvent {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var (
			records []db.SessionEventRecord
			err     error
		)
		if sinceSeq > 0 {
			records, err = s.store.ListSessionEventsPage(ctx, sessionID, 0, sinceSeq, 1000)
		} else {
			records, err = s.store.ListSessionEventsWithID(ctx, sessionID)
		}
		if err != nil || len(records) == 0 {
			return nil
		}
		events := make([]pty.ACPEvent, 0, len(records))
		for _, rec := range records {
			var ev pty.ACPEvent
			if json.Unmarshal([]byte(rec.Payload), &ev) == nil {
				ev.Seq = rec.ID
				events = append(events, ev)
			}
		}
		return events
	})
	defer unsub()

	var writeMu sync.Mutex
	writeJSON := func(v any, timeout time.Duration) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(timeout))
		return conn.WriteJSON(v)
	}
	writePing := func() error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
	}

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		for _, ev := range snapshot {
			if err := writeJSON(ev, 10*time.Second); err != nil {
				return
			}
		}
		if err := writeJSON(pty.ACPEvent{Type: "snapshot_done"}, 10*time.Second); err != nil {
			return
		}
		pingTicker := time.NewTicker(wsPingInterval)
		defer pingTicker.Stop()
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					_ = conn.WriteControl(
						websocket.CloseMessage,
						websocket.FormatCloseMessage(websocket.CloseNormalClosure, "session ended"),
						time.Now().Add(2*time.Second),
					)
					return
				}
				if err := writeJSON(ev, 10*time.Second); err != nil {
					return
				}
			case <-pingTicker.C:
				if err := writePing(); err != nil {
					return
				}
			}
		}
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
				_ = writeJSON(pty.ACPEvent{Type: "error", Text: err.Error()}, 5*time.Second)
			} else {
				proc.MarkSkillsInjected(skillFPs)
			}
		case "permission_response":
			_ = proc.RespondPermission(ctrl.RawID, ctrl.OptionID)
		case "set_model":
			modelID := strings.TrimSpace(ctrl.ModelID)
			if err := proc.SetModel(modelID); err != nil {
				_ = writeJSON(pty.ACPEvent{Type: "error", Text: "set model: " + err.Error()}, 5*time.Second)
			} else if modelID != "" {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = s.store.UpdateSessionModel(ctx, sessionID, modelID)
				cancel()
			}
		case "set_mode":
			if err := proc.SetMode(ctrl.ModeID); err != nil {
				_ = writeJSON(pty.ACPEvent{Type: "error", Text: "set mode: " + err.Error()}, 5*time.Second)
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

	if sess.WorkspaceID == db.ResearchWorkspaceID {
		writeJSON(w, http.StatusOK, map[string]any{
			"session_id":  sess.ID,
			"branch_name": sess.BranchName,
			"diff":        "",
			"status":      "",
			"is_git_repo": false,
		})
		return
	}

	if git.ValidateRepo(r.Context(), sess.WorktreePath) != nil {
		subRepos := git.DiscoverSubRepos(r.Context(), sess.WorktreePath)
		if len(subRepos) == 0 {
			writeJSON(w, http.StatusOK, map[string]any{
				"session_id":  sess.ID,
				"branch_name": sess.BranchName,
				"diff":        "",
				"status":      "",
				"is_git_repo": false,
			})
			return
		}
		var diffParts, statusParts []string
		for _, sub := range subRepos {
			subPath := filepath.Join(sess.WorktreePath, sub)
			if d, err := git.Diff(r.Context(), subPath); err == nil && strings.TrimSpace(d) != "" {
				diffParts = append(diffParts, prefixUnifiedDiff(sub, d))
			}
			if st, err := git.Status(r.Context(), subPath); err == nil && strings.TrimSpace(st) != "" {
				statusParts = append(statusParts, prefixPorcelainStatus(sub, st))
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"session_id":  sess.ID,
			"branch_name": "",
			"diff":        strings.Join(diffParts, ""),
			"status":      strings.Join(statusParts, ""),
			"is_git_repo": true,
			"multi_repo":  true,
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

func prefixUnifiedDiff(sub, raw string) string {
	var b strings.Builder
	lines := strings.Split(raw, "\n")
	inHeader := false
	for i, line := range lines {
		if strings.HasPrefix(line, "diff --git a/") {
			inHeader = true
			rest := strings.TrimPrefix(line, "diff --git a/")
			line = "diff --git a/" + sub + "/" + strings.Replace(rest, " b/", " b/"+sub+"/", 1)
		} else if inHeader {
			if strings.HasPrefix(line, "@@") {
				inHeader = false
			} else if strings.HasPrefix(line, "--- a/") {
				line = "--- a/" + sub + "/" + strings.TrimPrefix(line, "--- a/")
			} else if strings.HasPrefix(line, "+++ b/") {
				line = "+++ b/" + sub + "/" + strings.TrimPrefix(line, "+++ b/")
			} else if strings.HasPrefix(line, "rename from ") {
				line = "rename from " + sub + "/" + strings.TrimPrefix(line, "rename from ")
			} else if strings.HasPrefix(line, "rename to ") {
				line = "rename to " + sub + "/" + strings.TrimPrefix(line, "rename to ")
			} else if strings.HasPrefix(line, "copy from ") {
				line = "copy from " + sub + "/" + strings.TrimPrefix(line, "copy from ")
			} else if strings.HasPrefix(line, "copy to ") {
				line = "copy to " + sub + "/" + strings.TrimPrefix(line, "copy to ")
			}
		}
		b.WriteString(line)
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	if !strings.HasSuffix(raw, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

func prefixPorcelainStatus(sub, raw string) string {
	var b strings.Builder
	for _, line := range strings.Split(raw, "\n") {
		if len(line) < 4 {
			continue
		}
		prefix := line[:3]
		pathPart := line[3:]
		if from, to, ok := strings.Cut(pathPart, " -> "); ok {
			pathPart = sub + "/" + from + " -> " + sub + "/" + to
		} else {
			pathPart = sub + "/" + pathPart
		}
		b.WriteString(prefix)
		b.WriteString(pathPart)
		b.WriteByte('\n')
	}
	return b.String()
}

type mergeSessionRequest struct {
	Message string `json:"message"`
	Cleanup bool   `json:"cleanup"`
	Target  string `json:"target,omitempty"` // "parent" (default for sub-agents with isolated parent) or "main"
}

func (s *Server) handleSessionMergeCheck(w http.ResponseWriter, r *http.Request) {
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
	originRepo := sessionOriginRepo(ws.RepoPath, sess)
	if sess.BranchName == "" || git.ValidateRepo(r.Context(), originRepo) != nil {
		writeJSON(w, http.StatusOK, git.MergeCheckResult{Clean: true})
		return
	}
	res, err := git.CheckMerge(r.Context(), originRepo, sess.BranchName)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSessionRebase(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		TargetBranch string `json:"target_branch"`
		Abort        bool   `json:"abort"`
	}
	_ = decodeJSON(w, r, &req)
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Abort {
		if err := git.AbortRebase(r.Context(), sess.WorktreePath); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"aborted": true})
		return
	}
	target := strings.TrimSpace(req.TargetBranch)
	if target == "" {
		ws, err := s.store.GetWorkspace(r.Context(), sess.WorkspaceID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		originRepo := sessionOriginRepo(ws.RepoPath, sess)
		cur, err := git.CurrentBranch(r.Context(), originRepo)
		if err != nil || cur == "" {
			writeError(w, http.StatusBadRequest, "could not determine target branch")
			return
		}
		target = cur
	}
	conflicts, err := git.RebaseWorktree(r.Context(), sess.WorktreePath, target)
	if err != nil {
		if len(conflicts) > 0 {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":     err.Error(),
				"conflicts": conflicts,
			})
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rebased": true, "target_branch": target})
}

func (s *Server) handleSessionStage(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Files   []string `json:"files"`
		Unstage bool     `json:"unstage"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Files) == 0 {
		writeError(w, http.StatusBadRequest, "files is required")
		return
	}
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Unstage {
		err = git.UnstageFiles(r.Context(), sess.WorktreePath, req.Files)
	} else {
		err = git.StageFiles(r.Context(), sess.WorktreePath, req.Files)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "files": req.Files, "unstaged": req.Unstage})
}

func (s *Server) handleSessionDiscard(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Files []string `json:"files"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Files) == 0 {
		writeError(w, http.StatusBadRequest, "files is required")
		return
	}
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := git.DiscardFiles(r.Context(), sess.WorktreePath, req.Files); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"discarded": true, "files": req.Files})
}

func (s *Server) handleSessionCheckpoint(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		TurnID string `json:"turn_id"`
	}
	_ = decodeJSON(w, r, &req)
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	turnID := strings.TrimSpace(req.TurnID)
	if turnID == "" {
		turnID = newID()
	}
	treeSHA, err := git.CreateCheckpoint(r.Context(), sess.WorktreePath, sess.ID, turnID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"turn_id":  turnID,
		"tree_sha": treeSHA,
	})
}

func (s *Server) handleSessionRewind(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		TurnID string `json:"turn_id"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	turnID := strings.TrimSpace(req.TurnID)
	if turnID == "" {
		writeError(w, http.StatusBadRequest, "turn_id is required")
		return
	}
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := git.RestoreCheckpoint(r.Context(), sess.WorktreePath, sess.ID, turnID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rewound": true, "turn_id": turnID})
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
				if err := git.WorktreeRemove(r.Context(), dOrigin, d.WorktreePath, d.BranchName); err != nil {
					writeError(w, http.StatusInternalServerError, "merged, but sub-agent cleanup failed: "+err.Error())
					return
				}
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
	if status, err := s.deleteSession(r.Context(), id); err != nil {
		writeError(w, status, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteSession(ctx context.Context, id string) (int, error) {
	sess, err := s.store.GetSession(ctx, id)
	if errors.Is(err, db.ErrNotFound) {
		return http.StatusNotFound, errors.New("session not found")
	}
	if err != nil {
		return http.StatusInternalServerError, err
	}

	ws, err := s.store.GetWorkspace(ctx, sess.WorkspaceID)
	if err != nil {
		return http.StatusInternalServerError, err
	}

	descendants, err := s.store.ListDescendantSessions(ctx, sess.ID)
	if err != nil {
		return http.StatusInternalServerError, err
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
		if s.ownsWorktree(ctx, dOrigin, d, deletingIDs) {
			if err := git.WorktreeRemove(ctx, dOrigin, d.WorktreePath, d.BranchName); err != nil {
				return http.StatusInternalServerError, fmt.Errorf("cleanup sub-agent worktree: %w", err)
			}
		}
	}

	_ = s.ptyMgr.Stop(sess.ID)
	s.stopSessionShells(sess.ID)
	_ = s.acpMgr.Stop(sess.ID)
	originRepo := sessionOriginRepo(ws.RepoPath, sess)
	if s.ownsWorktree(ctx, originRepo, sess, deletingIDs) {
		if err := git.WorktreeRemove(ctx, originRepo, sess.WorktreePath, sess.BranchName); err != nil {
			return http.StatusInternalServerError, fmt.Errorf("cleanup worktree: %w", err)
		}
	}
	if err := s.store.DeleteSession(ctx, sess.ID); err != nil {
		return http.StatusInternalServerError, err
	}
	go s.cleanupOrphanAttachments(context.Background(), 10*time.Minute)
	return http.StatusNoContent, nil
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
	secSite := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
	if secSite != "" && secSite != "same-origin" && secSite != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return isLoopbackHost(u.Hostname())
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// localOnly rejects DNS-rebinding requests (non-loopback Host), proxied
// requests (X-Forwarded-* / Forwarded), and cross-site state-changing requests
// (non-loopback Origin). CORS headers alone don't stop "simple" cross-origin
// POSTs from executing.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isDirectLocalRequest(r) {
			writeError(w, http.StatusForbidden, "forbidden: non-local request")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func localCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && allowLocalOrigin(r) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-LiteCode-CSRF, X-LiteCode-Local-Token, Authorization")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
