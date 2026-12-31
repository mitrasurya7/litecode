package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"litecode/internal/db"
	"litecode/internal/git"
	"litecode/internal/pty"
)

type ProviderInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Command    string `json:"command"`
	LaunchCmd  string `json:"launch_cmd"`
	Kind       string `json:"kind"`
	Category   string `json:"category"`
	Mark       string `json:"mark,omitempty"`
	InstallCmd string `json:"install_cmd,omitempty"`
	Installed  bool   `json:"installed"`
}

type ProviderAccount struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Command        string `json:"command"`
	Category       string `json:"category"`
	Mark           string `json:"mark,omitempty"`
	GlobalConfig   string `json:"global_config"`
	ScopeDir       string `json:"scope_dir"`
	LoginCmd       string `json:"login_cmd"`
	LoginLabel     string `json:"login_label"`
	InstallCmd     string `json:"install_cmd,omitempty"`
	Installed      bool   `json:"installed"`
	Authenticated  bool   `json:"authenticated"`
	LoginRunning   bool   `json:"login_running"`
	InstallRunning bool   `json:"install_running"`
}

type providerDef struct {
	id           string
	name         string
	cmd          string
	launchCmd    string
	kind         string // "acp" | "cli"
	category     string // "official" | "community"
	mark         string
	promptFlag   string
	globalConfig string
	stateSubdir  string
	loginCmd     string
	loginLabel   string
	installCmd   string
}

var knownProviders = []providerDef{
	{"agy", "Antigravity (agy)", "agy", "agy acp --stdio", "acp", "official", "", "-i", "~/.gemini", ".gemini", "agy acp --login", "Google", ""},
	{"omp", "OMP (Oh My Pi)", "omp", "omp --mode=acp", "acp", "official", "Om", "", "~/.omp", ".omp", "omp", "OMP", "curl -fsSL https://omp.sh/install | sh"},
	{"codex", "Codex", "codex", "codex app-server --stdio", "acp", "official", "Cx", "", "~/.codex", ".codex", "codex login", "OpenAI", "npm install -g @openai/codex"},
	{"claude", "Claude Code", "claude", "claude -p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --permission-prompt-tool stdio", "acp", "official", "Cl", "", "~/.claude", ".claude", "claude auth login", "Anthropic", "curl -fsSL https://claude.ai/install.sh | bash"},
	{"opencode", "OpenCode", "opencode", "opencode acp", "acp", "community", "Oc", "--prompt", "~/.config/opencode", ".config/opencode", "opencode auth login", "OpenCode", "curl -fsSL https://opencode.ai/v2/install | bash"},
}

func findProvider(id string) (providerDef, bool) {
	for _, p := range knownProviders {
		if p.id == id {
			return p, true
		}
	}
	return providerDef{}, false
}

func findProviderByCommand(cmd string) (providerDef, bool) {
	fields := strings.Fields(strings.TrimSpace(cmd))
	if len(fields) == 0 {
		return providerDef{}, false
	}
	bin := filepath.Base(fields[0])
	for _, p := range knownProviders {
		if bin == p.cmd {
			return p, true
		}
	}
	return providerDef{}, false
}

func (s *Server) accountScopeDir(p providerDef) string {
	// Keep Antigravity's existing ~/.litecode/acp-home so current users stay signed in.
	if p.id == "agy" {
		return s.acpMgr.Home()
	}
	return filepath.Join(filepath.Dir(s.acpMgr.Home()), "accounts", p.id)
}

func accountLoginSessionID(providerID string) string {
	if providerID == "agy" {
		return acpLoginSessionID
	}
	return "account-login-" + providerID
}

func accountInstallSessionID(providerID string) string {
	return "account-install-" + providerID
}

func hasNonEmptyFile(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && len(bytes.TrimSpace(data)) > 0
}

func hasNonEmptyStringValue(v any) bool {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) != ""
	case map[string]any:
		for _, val := range x {
			if hasNonEmptyStringValue(val) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if hasNonEmptyStringValue(item) {
				return true
			}
		}
	}
	return false
}

func hasJSONCredentials(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil || len(raw) == 0 {
		return false
	}
	return hasNonEmptyStringValue(raw)
}

func sqliteHasAnyRow(dbPath string, tables ...string) bool {
	if _, err := os.Stat(dbPath); err != nil {
		return false
	}
	slashPath := filepath.ToSlash(dbPath)
	if !strings.HasPrefix(slashPath, "/") {
		slashPath = "/" + slashPath
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slashPath,
		RawQuery: "mode=ro&_pragma=busy_timeout(500)",
	}
	conn, err := sql.Open("sqlite", u.String())
	if err != nil {
		return false
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	for _, table := range tables {
		var one int
		if err := conn.QueryRowContext(ctx, `SELECT 1 FROM "`+table+`" LIMIT 1`).Scan(&one); err == nil {
			return true
		}
	}
	return false
}

func hasClaudeAuth(scopeDir string) bool {
	if hasJSONCredentials(filepath.Join(scopeDir, ".claude", ".credentials.json")) {
		return true
	}
	if data, err := os.ReadFile(filepath.Join(scopeDir, ".claude", "config.json")); err == nil {
		var cfg struct {
			PrimaryAPIKey string `json:"primaryApiKey"`
		}
		if json.Unmarshal(data, &cfg) == nil && strings.TrimSpace(cfg.PrimaryAPIKey) != "" {
			return true
		}
	}
	if data, err := os.ReadFile(filepath.Join(scopeDir, ".claude.json")); err == nil {
		var cfg struct {
			PrimaryAPIKey string `json:"primaryApiKey"`
			OAuthAccount  *struct {
				AccountUUID  string `json:"accountUuid"`
				EmailAddress string `json:"emailAddress"`
			} `json:"oauthAccount"`
		}
		if json.Unmarshal(data, &cfg) == nil {
			if strings.TrimSpace(cfg.PrimaryAPIKey) != "" {
				return true
			}
			if cfg.OAuthAccount != nil &&
				(strings.TrimSpace(cfg.OAuthAccount.AccountUUID) != "" ||
					strings.TrimSpace(cfg.OAuthAccount.EmailAddress) != "") {
				return true
			}
		}
	}
	if data, err := os.ReadFile(filepath.Join(scopeDir, ".claude", "settings.json")); err == nil {
		var cfg struct {
			APIKeyHelper string            `json:"apiKeyHelper"`
			Env          map[string]string `json:"env"`
		}
		if json.Unmarshal(data, &cfg) == nil {
			if strings.TrimSpace(cfg.APIKeyHelper) != "" ||
				strings.TrimSpace(cfg.Env["ANTHROPIC_API_KEY"]) != "" ||
				strings.TrimSpace(cfg.Env["ANTHROPIC_AUTH_TOKEN"]) != "" {
				return true
			}
		}
	}
	return false
}

func hasCodexAuth(scopeDir string) bool {
	data, err := os.ReadFile(filepath.Join(scopeDir, ".codex", "auth.json"))
	if err != nil {
		return false
	}
	var cfg struct {
		APIKey string         `json:"OPENAI_API_KEY"`
		Tokens map[string]any `json:"tokens"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return false
	}
	return strings.TrimSpace(cfg.APIKey) != "" || hasNonEmptyStringValue(cfg.Tokens)
}

func hasOpenCodeAuth(scopeDir string) bool {
	dataDir := filepath.Join(scopeDir, ".local", "share", "opencode")
	if hasJSONCredentials(filepath.Join(dataDir, "auth.json")) {
		return true
	}
	return sqliteHasAnyRow(filepath.Join(dataDir, "opencode.db"), "credential", "account", "control_account")
}

func hasOMPAuth(homeDir string) bool {
	agentDir := filepath.Join(homeDir, ".omp", "agent")
	if sqliteHasAnyRow(filepath.Join(agentDir, "agent.db"), "auth_credentials") {
		return true
	}
	return hasJSONCredentials(filepath.Join(agentDir, "auth.json"))
}

func hasProviderAuth(providerID, scopeDir string) bool {
	switch providerID {
	case "agy":
		return hasACPAuthData(scopeDir)
	case "claude":
		return hasClaudeAuth(scopeDir)
	case "codex":
		return hasCodexAuth(scopeDir)
	case "opencode":
		return hasOpenCodeAuth(scopeDir)
	case "omp":
		return hasOMPAuth(scopeDir)
	default:
		return false
	}
}

func clearProviderAuthState(p providerDef, scopeDir string) error {
	var targets []string
	switch p.id {
	case "agy":
		targets = []string{
			filepath.Join(scopeDir, ".gemini"),
			filepath.Join(scopeDir, ".config", "antigravity"),
			filepath.Join(scopeDir, "Library", "Application Support", "antigravity"),
		}
	case "claude":
		targets = []string{
			filepath.Join(scopeDir, ".claude"),
			filepath.Join(scopeDir, ".claude.json"),
		}
	case "opencode":
		targets = []string{
			filepath.Join(scopeDir, ".config", "opencode"),
			filepath.Join(scopeDir, ".local", "share", "opencode"),
			filepath.Join(scopeDir, ".local", "state", "opencode"),
		}
	default:
		targets = []string{filepath.Join(scopeDir, p.stateSubdir)}
	}
	for _, target := range targets {
		if err := os.RemoveAll(target); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	out := make([]ProviderInfo, 0, len(knownProviders))
	for _, p := range knownProviders {
		_, err := pty.LookupCLI(p.cmd)
		out = append(out, ProviderInfo{
			ID:         p.id,
			Name:       p.name,
			Command:    p.cmd,
			LaunchCmd:  p.launchCmd,
			Kind:       p.kind,
			Category:   p.category,
			Mark:       p.mark,
			InstallCmd: p.installCmd,
			Installed:  err == nil,
		})
	}
	if cps, err := s.store.ListCustomProviders(r.Context()); err == nil {
		for _, cp := range cps {
			mark := "AP"
			if name := strings.TrimSpace(cp.Name); len(name) >= 2 {
				mark = strings.ToUpper(name[:2])
			}
			launchCmd := pty.OpenAIAPICommandPrefix + cp.ID
			category := cp.Category
			if category != "other" {
				category = "custom"
			}
			out = append(out, ProviderInfo{
				ID:        "custom:" + cp.ID,
				Name:      cp.Name,
				Command:   launchCmd,
				LaunchCmd: launchCmd,
				Kind:      "acp",
				Category:  category,
				Mark:      mark,
				Installed: true,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string][]ProviderInfo{"providers": out})
}

func (s *Server) handleListAccounts(w http.ResponseWriter, _ *http.Request) {
	out := make([]ProviderAccount, 0, len(knownProviders))
	for _, p := range knownProviders {
		scopeDir := s.accountScopeDir(p)
		_, lookErr := pty.LookupCLI(p.cmd)
		_, loginActiveErr := s.ptyMgr.Get(accountLoginSessionID(p.id))
		_, installActiveErr := s.ptyMgr.Get(accountInstallSessionID(p.id))
		auth := false
		if p.id == "omp" {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				auth = hasProviderAuth(p.id, home)
			}
		} else {
			auth = hasProviderAuth(p.id, scopeDir)
		}
		out = append(out, ProviderAccount{
			ID:             p.id,
			Name:           p.name,
			Command:        p.cmd,
			Category:       p.category,
			Mark:           p.mark,
			GlobalConfig:   p.globalConfig,
			ScopeDir:       scopeDir,
			LoginCmd:       p.loginCmd,
			LoginLabel:     p.loginLabel,
			InstallCmd:     p.installCmd,
			Installed:      lookErr == nil,
			Authenticated:  auth,
			LoginRunning:   loginActiveErr == nil,
			InstallRunning: installActiveErr == nil,
		})
	}
	writeJSON(w, http.StatusOK, map[string][]ProviderAccount{"accounts": out})
}

func (s *Server) handleAccountLogin(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "provider")
	p, ok := findProvider(id)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown provider")
		return
	}
	if _, err := pty.LookupCLI(p.cmd); err != nil {
		writeError(w, http.StatusNotFound, p.cmd+" CLI not found on PATH")
		return
	}
	scopeDir := s.accountScopeDir(p)
	if err := os.MkdirAll(scopeDir, 0o700); err != nil {
		writeError(w, http.StatusInternalServerError, "create account scope: "+err.Error())
		return
	}
	sessionID := accountLoginSessionID(p.id)
	_ = s.ptyMgr.Stop(sessionID)
	var env []string
	if p.id != "omp" {
		env = pty.ACPEnv(scopeDir)
	}
	if _, err := s.ptyMgr.StartWithEnv(sessionID, scopeDir, p.loginCmd, env, nil); err != nil {
		writeError(w, http.StatusInternalServerError, "start login: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"provider":   p.id,
		"session_id": sessionID,
		"scope_dir":  scopeDir,
		"login_cmd":  p.loginCmd,
	})
}

func (s *Server) handleAccountInstall(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "provider")
	p, ok := findProvider(id)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown provider")
		return
	}
	if p.installCmd == "" {
		writeError(w, http.StatusBadRequest, "no built-in installer for "+p.id)
		return
	}
	installCmd := p.installCmd
	if p.id == "codex" {
		if _, err := pty.LookupCLI("npm"); err != nil {
			if _, bunErr := pty.LookupCLI("bun"); bunErr == nil {
				installCmd = "bun add -g @openai/codex"
			}
		}
	}
	workDir, err := os.UserHomeDir()
	if err != nil || workDir == "" {
		workDir = "."
	}
	sessionID := accountInstallSessionID(p.id)
	_ = s.ptyMgr.Stop(sessionID)
	if _, err := s.ptyMgr.Start(sessionID, workDir, installCmd, nil); err != nil {
		writeError(w, http.StatusInternalServerError, "start installer: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"provider":    p.id,
		"session_id":  sessionID,
		"install_cmd": installCmd,
	})
}

func (s *Server) handleAccountLogout(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "provider")
	p, ok := findProvider(id)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown provider")
		return
	}
	if p.id == "omp" {
		writeError(w, http.StatusBadRequest, "omp uses global ~/.omp credentials; manage login directly in omp")
		return
	}
	_ = s.ptyMgr.Stop(accountLoginSessionID(p.id))
	if err := clearProviderAuthState(p, s.accountScopeDir(p)); err != nil {
		writeError(w, http.StatusInternalServerError, "clear isolated account state: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "logged_out", "provider": p.id})
}

func (s *Server) handleWorkspaceBranches(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ws, err := s.store.GetWorkspace(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	targetDir, _, err := resolveRepoSubpath(ws.RepoPath, r.URL.Query().Get("subpath"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "branch", "--format=%(refname:short)")
	cmd.Dir = targetDir
	out, err := cmd.Output()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string][]string{"branches": {"HEAD"}})
		return
	}

	branches := []string{"HEAD"}
	seen := map[string]bool{"HEAD": true}
	for _, line := range strings.Split(string(out), "\n") {
		b := strings.TrimSpace(line)
		if b != "" && !seen[b] {
			seen[b] = true
			branches = append(branches, b)
		}
	}
	writeJSON(w, http.StatusOK, map[string][]string{"branches": branches})
}

type WorkspaceRepoInfo struct {
	Name   string `json:"name"`
	Branch string `json:"branch"`
}

func (s *Server) handleWorkspaceRepos(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ws, err := s.store.GetWorkspace(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	repos := make([]WorkspaceRepoInfo, 0)
	if ws.ID == db.ResearchWorkspaceID {
		writeJSON(w, http.StatusOK, map[string][]WorkspaceRepoInfo{"repos": repos})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	if git.ValidateRepo(ctx, ws.RepoPath) == nil {
		branch, _ := git.CurrentBranch(ctx, ws.RepoPath)
		repos = append(repos, WorkspaceRepoInfo{
			Name:   filepath.Base(ws.RepoPath),
			Branch: branch,
		})
	} else {
		for _, sub := range git.DiscoverSubRepos(ctx, ws.RepoPath) {
			branch, _ := git.CurrentBranch(ctx, filepath.Join(ws.RepoPath, sub))
			repos = append(repos, WorkspaceRepoInfo{
				Name:   sub,
				Branch: branch,
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string][]WorkspaceRepoInfo{"repos": repos})
}

type ShellInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDefault bool   `json:"is_default"`
}

func detectShells() []ShellInfo {
	envShell := strings.TrimSpace(os.Getenv("SHELL"))
	envShellBase := ""
	if envShell != "" {
		envShellBase = filepath.Base(envShell)
	}

	candidates := make([]string, 0, 8)
	if envShell != "" {
		candidates = append(candidates, envShell)
	}
	if data, err := os.ReadFile("/etc/shells"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			candidates = append(candidates, line)
		}
	}
	fallbacks := []string{"bash", "zsh", "fish", "sh"}
	if runtime.GOOS == "windows" {
		if comspec := strings.TrimSpace(os.Getenv("COMSPEC")); comspec != "" {
			candidates = append(candidates, comspec)
		}
		fallbacks = []string{"pwsh", "powershell", "cmd"}
	}
	for _, fallback := range fallbacks {
		if p, err := exec.LookPath(fallback); err == nil {
			candidates = append(candidates, p)
		}
	}

	seen := make(map[string]bool)
	shells := make([]ShellInfo, 0, 6)
	hasDefault := false
	for _, c := range candidates {
		base := filepath.Base(c)
		if base == "" || base == "rbash" || base == "nologin" || base == "false" || seen[base] {
			continue
		}
		info, err := os.Stat(c)
		if err != nil || info.IsDir() || (runtime.GOOS != "windows" && info.Mode()&0o111 == 0) {
			continue
		}
		seen[base] = true
		isDef := envShellBase != "" && base == envShellBase
		if isDef {
			hasDefault = true
		}
		shells = append(shells, ShellInfo{
			ID:        base,
			Name:      base,
			Path:      c,
			IsDefault: isDef,
		})
	}
	if !hasDefault && len(shells) > 0 {
		for _, pref := range []string{"bash", "zsh", "fish", "sh"} {
			for i := range shells {
				if shells[i].ID == pref {
					shells[i].IsDefault = true
					hasDefault = true
					break
				}
			}
			if hasDefault {
				break
			}
		}
		if !hasDefault {
			shells[0].IsDefault = true
		}
	}
	return shells
}

func (s *Server) handleListShells(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string][]ShellInfo{"shells": detectShells()})
}

const maxShellsPerSession = 10

type SessionShell struct {
	ShellID string `json:"shell_id"`
	Shell   string `json:"shell"`
	Path    string `json:"path"`
}

func isSessionShellID(sessionID, shellID string) bool {
	if sessionID == "" || shellID == "" {
		return false
	}
	return shellID == "shell-"+sessionID || strings.HasPrefix(shellID, "shell-"+sessionID+"-")
}

func (s *Server) stopSessionShells(sessionID string) {
	_ = s.ptyMgr.Stop("shell-" + sessionID)
	s.ptyMgr.StopByPrefix("shell-" + sessionID + "-")
}

func (s *Server) listSessionShells(sessionID string) []SessionShell {
	procs := s.ptyMgr.ListByPrefix("shell-" + sessionID + "-")
	if legacy, err := s.ptyMgr.Get("shell-" + sessionID); err == nil && legacy != nil {
		// Include legacy single-shell ID if present.
		for _, p := range s.ptyMgr.ListByPrefix("shell-" + sessionID) {
			if p.ID == "shell-"+sessionID {
				procs = append([]pty.ProcessInfo{p}, procs...)
				break
			}
		}
	}
	out := make([]SessionShell, 0, len(procs))
	for _, p := range procs {
		name := filepath.Base(strings.TrimSpace(p.Command))
		if name == "" || name == "." || name == "/" {
			name = "sh"
		}
		out = append(out, SessionShell{
			ShellID: p.ID,
			Shell:   name,
			Path:    p.Command,
		})
	}
	return out
}

func (s *Server) handleSessionShellList(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := s.store.GetSession(r.Context(), id); errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string][]SessionShell{"shells": s.listSessionShells(id)})
}

func (s *Server) handleSessionShellStop(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	shellID := chi.URLParam(r, "shellId")
	if _, err := s.store.GetSession(r.Context(), id); errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !isSessionShellID(id, shellID) {
		writeError(w, http.StatusBadRequest, "invalid shell id for session")
		return
	}
	_ = s.ptyMgr.Stop(shellID)
	w.WriteHeader(http.StatusNoContent)
}

type startShellRequest struct {
	Shell   string `json:"shell"`
	ShellID string `json:"shell_id"`
	New     bool   `json:"new"`
	Restart bool   `json:"restart"`
}

func (s *Server) handleSessionShellStart(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	root, ok := s.sessionWorktree(w, r)
	if !ok {
		return
	}

	var req startShellRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
	}

	shells := detectShells()
	var chosen *ShellInfo
	want := strings.TrimSpace(req.Shell)
	if want != "" {
		for i := range shells {
			if shells[i].ID == want || shells[i].Path == want {
				chosen = &shells[i]
				break
			}
		}
		if chosen == nil {
			writeError(w, http.StatusBadRequest, "shell not found on this machine: "+want)
			return
		}
	} else {
		for i := range shells {
			if shells[i].IsDefault {
				chosen = &shells[i]
				break
			}
		}
	}
	shellPath := "sh"
	shellName := "sh"
	if chosen != nil {
		shellPath = chosen.Path
		shellName = chosen.ID
	}

	existing := s.listSessionShells(id)
	shellID := strings.TrimSpace(req.ShellID)
	if shellID != "" {
		if !isSessionShellID(id, shellID) {
			writeError(w, http.StatusBadRequest, "invalid shell id for session")
			return
		}
		if req.Restart {
			_ = s.ptyMgr.Stop(shellID)
		} else {
			for _, cur := range existing {
				if cur.ShellID == shellID {
					writeJSON(w, http.StatusOK, cur)
					return
				}
			}
			if len(existing) >= maxShellsPerSession {
				writeError(w, http.StatusTooManyRequests, "maximum number of terminals reached for this session")
				return
			}
		}
	} else if req.New {
		if len(existing) >= maxShellsPerSession {
			writeError(w, http.StatusTooManyRequests, "maximum number of terminals reached for this session")
			return
		}
		shellID = "shell-" + id + "-" + newID()
	} else if len(existing) > 0 {
		if !req.Restart {
			writeJSON(w, http.StatusOK, existing[0])
			return
		}
		shellID = existing[0].ShellID
		_ = s.ptyMgr.Stop(shellID)
	} else {
		shellID = "shell-" + id + "-" + newID()
	}

	if _, err := s.ptyMgr.Start(shellID, root, shellPath, func(int, error) {}); err != nil {
		writeError(w, http.StatusInternalServerError, "start shell: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, SessionShell{
		ShellID: shellID,
		Shell:   shellName,
		Path:    shellPath,
	})
}

type createPRRequest struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

func detectPRProvider(remoteURL string) string {
	raw := strings.TrimSpace(remoteURL)
	if raw == "" {
		return "github"
	}
	var host string
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		host = u.Hostname()
	} else if strings.Contains(raw, ":") && !strings.Contains(raw, "://") {
		// SCP-like SSH syntax: git@gitlab.com:group/repo.git
		left, _, _ := strings.Cut(raw, ":")
		if _, after, ok := strings.Cut(left, "@"); ok {
			host = after
		} else {
			host = left
		}
	}
	if strings.Contains(strings.ToLower(host), "gitlab") {
		return "gitlab"
	}
	return "github"
}

func sessionPRProvider(ctx context.Context, dir string) string {
	out, err := runGitIn(ctx, dir, "remote", "get-url", "origin")
	if err != nil {
		return "github"
	}
	return detectPRProvider(string(out))
}

func extractPRURL(out string) string {
	fields := strings.Fields(out)
	for i := len(fields) - 1; i >= 0; i-- {
		if strings.HasPrefix(fields[i], "https://") || strings.HasPrefix(fields[i], "http://") {
			return fields[i]
		}
	}
	return strings.TrimSpace(out)
}

func (s *Server) handleGHStatus(w http.ResponseWriter, r *http.Request) {
	provider := "github"
	if sid := strings.TrimSpace(r.URL.Query().Get("session_id")); sid != "" {
		if sess, err := s.store.GetSession(r.Context(), sid); err == nil &&
			sess.WorkspaceID != db.ResearchWorkspaceID &&
			git.ValidateRepo(r.Context(), sess.WorktreePath) == nil {
			provider = sessionPRProvider(r.Context(), sess.WorktreePath)
		}
	}
	cli := "gh"
	if provider == "gitlab" {
		cli = "glab"
	}
	if _, err := exec.LookPath(cli); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"installed":     false,
			"authenticated": false,
			"provider":      provider,
			"cli":           cli,
		})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	err := exec.CommandContext(ctx, cli, "auth", "status").Run()
	writeJSON(w, http.StatusOK, map[string]any{
		"installed":     true,
		"authenticated": err == nil,
		"provider":      provider,
		"cli":           cli,
	})
}

func (s *Server) handleSessionCreatePR(w http.ResponseWriter, r *http.Request) {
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
		writeError(w, http.StatusBadRequest, "not a git repository")
		return
	}

	provider := sessionPRProvider(r.Context(), sess.WorktreePath)
	cli := "gh"
	if provider == "gitlab" {
		cli = "glab"
	}
	if _, err := exec.LookPath(cli); err != nil {
		if provider == "gitlab" {
			writeError(w, http.StatusFailedDependency, "GitLab CLI (glab) is not installed on PATH")
		} else {
			writeError(w, http.StatusFailedDependency, "GitHub CLI (gh) is not installed on PATH")
		}
		return
	}

	var req createPRRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
	}
	s.resolveSessionBranch(r.Context(), &sess)

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = sess.Title
	}
	if title == "" {
		title = sess.BranchName
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	// Stage and commit any uncommitted worktree changes first.
	if status, _ := git.Status(ctx, sess.WorktreePath); strings.TrimSpace(status) != "" {
		if out, err := runGitIn(ctx, sess.WorktreePath, "add", "-A"); err != nil {
			writeError(w, http.StatusConflict, "git add failed: "+strings.TrimSpace(string(out)))
			return
		}
		if out, err := runGitIn(ctx, sess.WorktreePath, "commit", "-m", title); err != nil {
			writeError(w, http.StatusConflict, "git commit failed: "+strings.TrimSpace(string(out)))
			return
		}
	}

	if out, err := runGitIn(ctx, sess.WorktreePath, "push", "-u", "origin", sess.BranchName); err != nil {
		writeError(w, http.StatusConflict, "git push failed: "+strings.TrimSpace(string(out)))
		return
	}

	var args []string
	if provider == "gitlab" {
		args = []string{"mr", "create", "--title=" + title, "--description=" + req.Body, "--yes", "--no-editor"}
	} else {
		args = []string{"pr", "create", "--title=" + title, "--body=" + req.Body}
	}
	cmd := exec.CommandContext(ctx, cli, args...)
	cmd.Dir = sess.WorktreePath
	out, err := cmd.CombinedOutput()
	if err != nil {
		label := "gh pr create"
		if provider == "gitlab" {
			label = "glab mr create"
		}
		writeError(w, http.StatusConflict, label+" failed: "+strings.TrimSpace(string(out)))
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status":   "created",
		"url":      extractPRURL(string(out)),
		"provider": provider,
	})
}

func (s *Server) handleSessionGeneratePRTitle(w http.ResponseWriter, r *http.Request) {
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

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	statusOut, _ := runGitIn(ctx, sess.WorktreePath, "status", "--short")
	diffOut, _ := runGitIn(ctx, sess.WorktreePath, "diff", "HEAD")
	if strings.TrimSpace(string(diffOut)) == "" {
		diffOut, _ = runGitIn(ctx, sess.WorktreePath, "diff")
	}
	logOut, _ := runGitIn(ctx, sess.WorktreePath, "log", "-n", "5", "--oneline")

	statusStr := strings.TrimSpace(string(statusOut))
	diffStr := strings.TrimSpace(string(diffOut))
	logStr := strings.TrimSpace(string(logOut))

	if statusStr == "" && diffStr == "" && logStr == "" {
		writeError(w, http.StatusBadRequest, "no changes found to summarize")
		return
	}

	const maxDiffBytes = 12000
	if len(diffStr) > maxDiffBytes {
		diffStr = diffStr[:maxDiffBytes] + "\n... (truncated)"
	}

	var b strings.Builder
	b.WriteString("Generate a single concise, clean Conventional Commit / Pull Request title ")
	b.WriteString("(e.g. \"feat: ...\", \"fix: ...\", \"refactor: ...\", \"chore: ...\") summarizing the changes below.\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Output ONLY the single-line title text.\n")
	b.WriteString("- Maximum 72 characters.\n")
	b.WriteString("- No quotes, no backticks, no markdown, no explanation, no trailing period.\n")
	b.WriteString("- Write in English.\n\n")
	if sess.Title != "" {
		b.WriteString("Session context: " + sess.Title + "\n")
	}
	if statusStr != "" {
		b.WriteString("\nGit status:\n" + statusStr + "\n")
	}
	if diffStr != "" {
		b.WriteString("\nGit diff:\n" + diffStr + "\n")
	} else if logStr != "" {
		b.WriteString("\nRecent commits:\n" + logStr + "\n")
	}

	cmd := sess.AgentCommand
	if !pty.IsACPCommand(cmd) {
		cmd = "agy acp"
	}

	raw, err := s.acpMgr.GenerateText(ctx, sess.WorktreePath, cmd, b.String())
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to generate title: "+err.Error())
		return
	}

	title := cleanGeneratedTitle(raw, 72)
	if title == "" {
		writeError(w, http.StatusBadGateway, "AI returned an empty title")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"title": title,
	})
}

func cleanGeneratedTitle(raw string, maxLen int) string {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		line = strings.Trim(line, "`\"'")
		line = strings.TrimPrefix(line, "- ")
		line = strings.TrimSuffix(line, ".")
		line = strings.TrimSpace(line)
		if line != "" {
			if maxLen > 0 {
				if runes := []rune(line); len(runes) > maxLen {
					line = strings.TrimSpace(string(runes[:maxLen]))
				}
			}
			return line
		}
	}
	return ""
}

func runGitIn(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	return cmd.CombinedOutput()
}
