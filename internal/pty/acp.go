package pty

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxACPEvents           = 500
	defaultACPIdleTimeout  = 2 * time.Minute
	defaultMaxIdleACPProcs = 1
)

// ErrIdleClosed is passed to the exit handler when an idle ACP process is
// automatically shut down to free memory and connections.
var ErrIdleClosed = errors.New("acp session closed due to inactivity")

type ACPPermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind,omitempty"`
}

type ACPOption struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// MCPKeyValue matches the ACP session/new env/headers entry shape.
type MCPKeyValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MCPServer describes an MCP server passed to ACP agents in session/new.
type MCPServer struct {
	Name      string
	Transport string // "stdio", "http", or "sse"
	Command   string
	Args      []string
	Env       []MCPKeyValue
	URL       string
	Headers   []MCPKeyValue
}

func buildACPMCPServers(servers []MCPServer) []any {
	out := make([]any, 0, len(servers))
	for _, s := range servers {
		switch s.Transport {
		case "http", "sse":
			headers := s.Headers
			if headers == nil {
				headers = []MCPKeyValue{}
			}
			out = append(out, map[string]any{
				"type":    s.Transport,
				"name":    s.Name,
				"url":     s.URL,
				"headers": headers,
			})
		default:
			args := s.Args
			if args == nil {
				args = []string{}
			}
			env := s.Env
			if env == nil {
				env = []MCPKeyValue{}
			}
			out = append(out, map[string]any{
				"name":    s.Name,
				"command": s.Command,
				"args":    args,
				"env":     env,
			})
		}
	}
	return out
}

type ACPEvent struct {
	Seq                   int64                 `json:"seq,omitempty"`
	Type                  string                `json:"type"`
	ID                    string                `json:"id,omitempty"`
	Text                  string                `json:"text,omitempty"`
	Title                 string                `json:"title,omitempty"`
	Status                string                `json:"status,omitempty"`
	FromMark              string                `json:"from_mark,omitempty"`
	FromLabel             string                `json:"from_label,omitempty"`
	ToMark                string                `json:"to_mark,omitempty"`
	ToLabel               string                `json:"to_label,omitempty"`
	Options               []ACPPermissionOption `json:"options,omitempty"`
	RawID                 json.RawMessage       `json:"raw_id,omitempty"`
	Models                []ACPOption           `json:"models,omitempty"`
	CurrentModel          string                `json:"current_model,omitempty"`
	Modes                 []ACPOption           `json:"modes,omitempty"`
	CurrentMode           string                `json:"current_mode,omitempty"`
	CurrentPermissionMode string                `json:"current_permission_mode,omitempty"`
	InputTokens           int                   `json:"input_tokens,omitempty"`
	OutputTokens          int                   `json:"output_tokens,omitempty"`
	CachedTokens          int                   `json:"cached_tokens,omitempty"`
	TotalTokens           int                   `json:"total_tokens,omitempty"`
	ContextUsed           int                   `json:"context_used,omitempty"`
	ContextLimit          int                   `json:"context_limit,omitempty"`
}

const (
	PermissionApprovalRequired = "approval-required"
	PermissionAutoAcceptEdits  = "auto-accept-edits"
	PermissionAuto             = "auto"
	PermissionFullAccess       = "full-access"
)

func NormalizePermissionMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case PermissionAutoAcceptEdits:
		return PermissionAutoAcceptEdits
	case PermissionAuto:
		return PermissionAuto
	case PermissionFullAccess:
		return PermissionFullAccess
	default:
		return PermissionApprovalRequired
	}
}

type ACPProcess struct {
	id      string
	workDir string
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.ReadCloser
	stderr  io.ReadCloser

	writeMu sync.Mutex
	nextID  atomic.Int64

	pendingMu sync.Mutex
	pending   map[int64]chan rpcResponse

	sessionID             string
	pendingContextPrefix  string
	mcpServers            []MCPServer
	usesConfigOptions     bool
	codex                 bool
	claude                bool
	openai                bool
	openaiCfg             OpenAIProviderConfig
	openaiMCPServers      []MCPServer
	openaiMCP             *mcpToolSet
	openaiModel           string
	openaiMessages        []openAIMessage
	openaiTurnCancel      context.CancelFunc
	openaiPendingPerms    map[string]chan bool
	openaiHTTPClient      *http.Client
	openaiAttachmentsDir  string
	codexModel            string
	codexEffort           string
	codexTurnID           string
	codexTurnDone         chan codexTurnResult
	codexStreamedItems    map[string]bool
	codexPendingReqs      map[string]codexPendingReq
	claudeControlPending  map[string]chan claudeControlResp
	claudePendingPerms    map[string]claudePendingPerm
	claudeStreamedText    bool
	claudeStreamedThought bool
	claudeTurnEmittedText bool
	permissionMode        string
	initializing          atomic.Bool
	busy                  atomic.Bool

	mu                 sync.Mutex
	events             []ACPEvent
	pendingApprovals   map[string]string // rawID -> title
	injectedSkills     map[string]string // skillID -> contentHash already sent
	pendingAssistant   strings.Builder
	pendingThought     strings.Builder
	subscribers        map[chan ACPEvent]struct{}
	closed             bool
	done               chan struct{}
	onPersist          func(sessionID string, ev ACPEvent)
	idleTimeout        time.Duration
	idleTimer          *time.Timer
	lastActive         time.Time
	idleClosed         atomic.Bool
	suppressExit       atomic.Bool
	onIdleClose        func()
	onBecomeIdle       func()
}

type rpcResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type ACPManager struct {
	mu                sync.RWMutex
	procs             map[string]*ACPProcess
	acpHome           string
	idleTimeout       time.Duration
	maxIdle           int
	onPersist              func(sessionID string, ev ACPEvent)
	mcpServersProvider     func(sessionID string) []MCPServer
	customProviderResolver func(id string) (OpenAIProviderConfig, error)
	cachedModels           []ACPOption
	cachedModes          []ACPOption
	cachedCodexModels    []ACPOption
	cachedProviderModels map[string][]ACPOption
}

// DefaultACPHome returns LiteCode's isolated home directory for ACP servers
// so credentials/config never mix with the user's global ~/.gemini.
func DefaultACPHome() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".litecode", "acp-home")
	}
	return filepath.Join(home, ".litecode", "acp-home")
}

// defaultBrowserBin resolves the user's preferred desktop browser binary so
// xdg-open inside an isolated HOME/XDG_CONFIG_HOME still opens the existing
// browser instead of falling back to Firefox.
func defaultBrowserBin(origHome string) string {
	if origHome == "" {
		return ""
	}
	candidates := []string{
		filepath.Join(origHome, ".config", "mimeapps.list"),
		filepath.Join(origHome, ".local", "share", "applications", "mimeapps.list"),
	}
	desktopMap := map[string]string{
		"com.google.Chrome.desktop":    "google-chrome",
		"google-chrome.desktop":        "google-chrome",
		"google-chrome-stable.desktop": "google-chrome-stable",
		"chromium.desktop":             "chromium",
		"chromium-browser.desktop":     "chromium-browser",
		"brave-browser.desktop":        "brave-browser",
		"microsoft-edge.desktop":       "microsoft-edge",
		"vivaldi-stable.desktop":       "vivaldi",
		"firefox.desktop":              "firefox",
	}
	resolve := func(desktop string) string {
		desktop = strings.TrimSpace(strings.Split(desktop, ";")[0])
		if bin, ok := desktopMap[desktop]; ok {
			return bin
		}
		// xdg-settings commonly returns IDs such as com.google.Chrome.desktop,
		// which are not executable names.
		return ""
	}
	find := func(desktop string) string {
		if bin := resolve(desktop); bin != "" {
			if p, err := exec.LookPath(bin); err == nil {
				return p
			}
		}
		return ""
	}
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "x-scheme-handler/https=") &&
				!strings.HasPrefix(line, "x-scheme-handler/http=") {
				continue
			}
			_, val, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			if browser := find(val); browser != "" {
				return browser
			}
		}
	}
	if out, err := exec.Command("xdg-settings", "get", "default-web-browser").Output(); err == nil {
		if browser := find(string(out)); browser != "" {
			return browser
		}
	}
	return ""
}

// ACPEnv returns a child process environment scoped to acpHome while preserving
// the user's global git config and default browser if present.
func ACPEnv(acpHome string) []string {
	origHome, _ := os.UserHomeDir()
	gitConfigGlobal := ""
	if origHome != "" {
		candidate := filepath.Join(origHome, ".gitconfig")
		if _, err := os.Stat(candidate); err == nil {
			gitConfigGlobal = candidate
		}
	}

	hasBrowser := false
	env := make([]string, 0, len(os.Environ())+5)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "HOME=") ||
			strings.HasPrefix(kv, "CODEX_HOME=") ||
			strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") ||
			strings.HasPrefix(kv, "XDG_CONFIG_HOME=") ||
			strings.HasPrefix(kv, "XDG_DATA_HOME=") ||
			strings.HasPrefix(kv, "GIT_CONFIG_GLOBAL=") {
			continue
		}
		if strings.HasPrefix(kv, "BROWSER=") {
			hasBrowser = true
		}
		env = append(env, kv)
	}
	env = append(env,
		"HOME="+acpHome,
		"XDG_CONFIG_HOME="+filepath.Join(acpHome, ".config"),
		"XDG_DATA_HOME="+filepath.Join(acpHome, ".local", "share"),
	)
	if gitConfigGlobal != "" {
		env = append(env, "GIT_CONFIG_GLOBAL="+gitConfigGlobal)
	}
	if !hasBrowser {
		if browser := defaultBrowserBin(origHome); browser != "" {
			env = append(env, "BROWSER="+browser)
		}
	}
	return env
}

func NewACPManager() *ACPManager {
	return &ACPManager{
		procs:       make(map[string]*ACPProcess),
		acpHome:     DefaultACPHome(),
		idleTimeout: defaultACPIdleTimeout,
		maxIdle:     defaultMaxIdleACPProcs,
	}
}

// SetIdleTimeout configures how long an idle ACP process stays alive after a turn
// before being automatically closed. A non-positive duration disables auto-close.
func (m *ACPManager) SetIdleTimeout(d time.Duration) {
	m.mu.Lock()
	m.idleTimeout = d
	m.mu.Unlock()
}

// SetMaxIdle configures the maximum number of idle (non-working, no pending
// approvals) ACP processes kept warm in memory. Excess idle processes are
// evicted oldest-first when sessions start or finish a turn. Negative disables.
func (m *ACPManager) SetMaxIdle(n int) {
	m.mu.Lock()
	m.maxIdle = n
	m.mu.Unlock()
}

func (m *ACPManager) SetHome(dir string) {
	m.mu.Lock()
	m.acpHome = dir
	m.mu.Unlock()
}

func (m *ACPManager) Home() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.acpHome
}

func (m *ACPManager) SetPersistHandler(fn func(sessionID string, ev ACPEvent)) {
	m.mu.Lock()
	m.onPersist = fn
	m.mu.Unlock()
}

func (m *ACPManager) SetMCPServersProvider(fn func(sessionID string) []MCPServer) {
	m.mu.Lock()
	m.mcpServersProvider = fn
	m.mu.Unlock()
}

func (m *ACPManager) SetCustomProviderResolver(fn func(id string) (OpenAIProviderConfig, error)) {
	m.mu.Lock()
	m.customProviderResolver = fn
	m.mu.Unlock()
}

// PendingApprovalInfo summarizes pending manual approval requests for an ACP session.
type PendingApprovalInfo struct {
	Title string
	Count int
}

// WorkingSessions returns a snapshot map of ACP session IDs that are currently
// initializing or actively executing a prompt turn.
func (m *ACPManager) WorkingSessions() map[string]bool {
	m.mu.RLock()
	procs := make([]*ACPProcess, 0, len(m.procs))
	for _, p := range m.procs {
		procs = append(procs, p)
	}
	m.mu.RUnlock()

	out := make(map[string]bool, len(procs))
	for _, p := range procs {
		if p.IsWorking() {
			out[p.id] = true
		}
	}
	return out
}

// IsWorking reports whether the ACP process is still initializing or currently
// executing a prompt turn (as opposed to sitting idle waiting for user input).
func (p *ACPProcess) IsWorking() bool {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return false
	}
	return p.busy.Load() || p.initializing.Load()
}

// PendingApprovals returns a snapshot map of sessionID -> pending approval info.
func (m *ACPManager) PendingApprovals() map[string]PendingApprovalInfo {
	m.mu.RLock()
	procs := make([]*ACPProcess, 0, len(m.procs))
	for _, p := range m.procs {
		procs = append(procs, p)
	}
	m.mu.RUnlock()

	out := make(map[string]PendingApprovalInfo)
	for _, p := range procs {
		if title, count := p.PendingApproval(); count > 0 {
			out[p.id] = PendingApprovalInfo{Title: title, Count: count}
		}
	}
	return out
}

func (p *ACPProcess) PendingApproval() (string, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.pendingApprovals) == 0 {
		return "", 0
	}
	// Prefer the most recent matching permission_request event title.
	for i := len(p.events) - 1; i >= 0; i-- {
		ev := p.events[i]
		if ev.Type == "permission_request" && ev.Status == "" {
			key := strings.TrimSpace(string(ev.RawID))
			if title, ok := p.pendingApprovals[key]; ok {
				return title, len(p.pendingApprovals)
			}
		}
	}
	for _, title := range p.pendingApprovals {
		return title, len(p.pendingApprovals)
	}
	return "", 0
}
func (m *ACPManager) CachedMeta() (models []ACPOption, modes []ACPOption) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]ACPOption(nil), m.cachedModels...), append([]ACPOption(nil), m.cachedModes...)
}

func (m *ACPManager) CachedCodexModels() []ACPOption {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]ACPOption(nil), m.cachedCodexModels...)
}

func (m *ACPManager) cacheMeta(models, modes []ACPOption) {
	m.mu.Lock()
	if len(models) > 0 {
		m.cachedModels = append([]ACPOption(nil), models...)
	}
	if len(modes) > 0 {
		m.cachedModes = append([]ACPOption(nil), modes...)
	}
	m.mu.Unlock()
}

func (m *ACPManager) cacheCodexModels(models []ACPOption) {
	if len(models) == 0 {
		return
	}
	m.mu.Lock()
	m.cachedCodexModels = append([]ACPOption(nil), models...)
	m.mu.Unlock()
}

func (m *ACPManager) CachedProviderModels() map[string][]ACPOption {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string][]ACPOption, len(m.cachedProviderModels))
	for k, v := range m.cachedProviderModels {
		out[k] = append([]ACPOption(nil), v...)
	}
	return out
}

func (m *ACPManager) cacheProviderModels(providerID string, models []ACPOption) {
	if providerID == "" || len(models) == 0 {
		return
	}
	m.mu.Lock()
	if m.cachedProviderModels == nil {
		m.cachedProviderModels = make(map[string][]ACPOption)
	}
	m.cachedProviderModels[providerID] = append([]ACPOption(nil), models...)
	m.mu.Unlock()
}

type ACPStartOptions struct {
	InitialPrompt            string
	InitialModel             string
	InitialMode              string
	PermissionMode           string
	ContextPrefix            string
	InitialSkillFingerprints map[string]string
}

func IsACPCommand(command string) bool {
	if IsCodexAppServerCommand(command) || IsClaudeStreamCommand(command) || IsOpenAIAPICommand(command) {
		return true
	}
	fields := strings.Fields(strings.TrimSpace(command))
	for i, tok := range fields {
		if tok == "acp" || tok == "--mode=acp" {
			return true
		}
		if tok == "--mode" && i+1 < len(fields) && fields[i+1] == "acp" {
			return true
		}
	}
	return false
}

func isAgyCommand(fields []string) bool {
	return len(fields) > 0 && filepath.Base(fields[0]) == "agy"
}

func isOpenCodeCommand(fields []string) bool {
	return len(fields) > 0 && filepath.Base(fields[0]) == "opencode"
}

func (m *ACPManager) buildExecCmd(workDir string, fields []string) *exec.Cmd {
	bin := fields[0]
	if !filepath.IsAbs(bin) {
		if resolved, err := LookupCLI(bin); err == nil {
			bin = resolved
		}
	}
	cmdArgs := fields[1:]
	if sandboxEnv := strings.ToLower(strings.TrimSpace(os.Getenv("LITECODE_SANDBOX"))); sandboxEnv == "1" || sandboxEnv == "true" {
		if wrappedBin, wrappedArgs, err := WrapSandboxedCommand(SandboxConfig{
			Enabled:      true,
			WorktreePath: workDir,
			AllowNetwork: true,
		}, bin, cmdArgs...); err == nil {
			bin = wrappedBin
			cmdArgs = wrappedArgs
		}
	}
	cmd := exec.Command(bin, cmdArgs...)
	cmd.Dir = workDir
	setProcessGroup(cmd)
	if m.acpHome != "" {
		scopeDir := m.acpHome
		if isCodexCommand(fields) {
			scopeDir = filepath.Join(filepath.Dir(m.acpHome), "accounts", "codex")
		} else if isClaudeCommand(fields) {
			scopeDir = filepath.Join(filepath.Dir(m.acpHome), "accounts", "claude")
		} else if isOpenCodeCommand(fields) {
			scopeDir = filepath.Join(filepath.Dir(m.acpHome), "accounts", "opencode")
		}
		_ = os.MkdirAll(scopeDir, 0o700)
		cmd.Env = EnrichPATH(ACPEnv(scopeDir))
	} else {
		cmd.Env = EnrichPATH(os.Environ())
	}
	return cmd
}

func (m *ACPManager) Start(sessionID, workDir, command, initialPrompt string, onExit ExitHandler) (*ACPProcess, error) {
	return m.StartWithOptions(sessionID, workDir, command, ACPStartOptions{InitialPrompt: initialPrompt}, onExit)
}

func (m *ACPManager) StartWithOptions(sessionID, workDir, command string, opts ACPStartOptions, onExit ExitHandler) (*ACPProcess, error) {
	if IsOpenAIAPICommand(command) {
		return m.startOpenAISession(sessionID, workDir, command, opts, onExit)
	}
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 {
		return nil, errors.New("acp command is required")
	}

	m.mu.RLock()
	mcpProvider := m.mcpServersProvider
	m.mu.RUnlock()
	var mcpServers []MCPServer
	if mcpProvider != nil && !IsCodexAppServerCommand(command) && !IsClaudeStreamCommand(command) {
		mcpServers = mcpProvider(sessionID)
	}

	m.mu.Lock()
	if _, exists := m.procs[sessionID]; exists {
		m.mu.Unlock()
		return nil, fmt.Errorf("acp session %s already running", sessionID)
	}

	cmd := m.buildExecCmd(workDir, fields)
	codexMode := IsCodexAppServerCommand(command)
	claudeMode := IsClaudeStreamCommand(command)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("acp stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("acp stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("acp stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("start acp process: %w", err)
	}

	proc := &ACPProcess{
		id:             sessionID,
		workDir:        workDir,
		cmd:            cmd,
		stdin:          stdin,
		stdout:         stdout,
		stderr:         stderr,
		codex:          codexMode,
		claude:         claudeMode,
		permissionMode: NormalizePermissionMode(opts.PermissionMode),
		mcpServers:     mcpServers,
		pending:        make(map[int64]chan rpcResponse),
		subscribers:    make(map[chan ACPEvent]struct{}),
		done:           make(chan struct{}),
		onPersist:      m.onPersist,
		idleTimeout:    m.idleTimeout,
		lastActive:     time.Now(),
		onIdleClose:    func() { go func() { _ = m.Stop(sessionID) }() },
		onBecomeIdle:   func() { m.evictExcessIdle(sessionID, true) },
	}
	proc.initializing.Store(true)
	m.procs[sessionID] = proc
	m.mu.Unlock()

	m.evictExcessIdle(sessionID, true)

	go proc.readStderr()
	go m.readLoop(proc, onExit)

	go func() {
		defer proc.initializing.Store(false)
		initMsg := "Connecting to ACP server..."
		if proc.codex {
			initMsg = "Connecting to Codex server..."
		} else if proc.claude {
			initMsg = "Connecting to Claude Code..."
		}
		proc.emit(ACPEvent{Type: "status", Status: "initializing", Text: initMsg})
		var (
			models, modes []ACPOption
			err           error
		)
		if proc.codex {
			models, modes, err = proc.codexHandshake(false)
		} else if proc.claude {
			models, modes, err = proc.claudeHandshake(false)
		} else {
			models, modes, err = proc.handshake()
		}
		if err != nil {
			prefix := "ACP init failed: "
			if proc.codex {
				prefix = "Codex init failed: "
			} else if proc.claude {
				prefix = "Claude init failed: "
			}
			proc.emit(ACPEvent{Type: "error", Text: prefix + err.Error()})
			go func() { _ = m.Stop(sessionID) }()
			return
		}
		if isAgyCommand(fields) && (len(models) > 0 || len(modes) > 0) {
			m.cacheMeta(models, modes)
		} else if proc.codex && len(models) > 0 {
			m.cacheCodexModels(models)
		} else if len(models) > 0 {
			if proc.claude {
				m.cacheProviderModels("claude", models)
			} else if isOpenCodeCommand(fields) {
				m.cacheProviderModels("opencode", models)
			}
		}
		if mdl := strings.TrimSpace(opts.InitialModel); mdl != "" {
			if err := proc.SetModel(mdl); err != nil {
				proc.emit(ACPEvent{Type: "error", Text: "set model: " + err.Error()})
			}
		}
		if mode := strings.TrimSpace(opts.InitialMode); mode != "" && !proc.codex && !proc.claude {
			if err := proc.SetMode(mode); err != nil {
				proc.emit(ACPEvent{Type: "error", Text: "set mode: " + err.Error()})
			}
		}
		proc.emit(ACPEvent{Type: "meta", CurrentPermissionMode: proc.PermissionMode()})
		if p := strings.TrimSpace(opts.InitialPrompt); p != "" {
			proc.emit(ACPEvent{Type: "status", Status: "ready", Text: "Connected"})
			if err := proc.promptWithContext(p, opts.ContextPrefix); err != nil {
				proc.emit(ACPEvent{Type: "error", Text: "Failed to send prompt: " + err.Error()})
				proc.armIdleTimer()
			} else if len(opts.InitialSkillFingerprints) > 0 {
				proc.MarkSkillsInjected(opts.InitialSkillFingerprints)
			}
			proc.initializing.Store(false)
			return
		}
		if cp := strings.TrimSpace(opts.ContextPrefix); cp != "" {
			proc.mu.Lock()
			proc.pendingContextPrefix = cp
			proc.mu.Unlock()
		}
		proc.initializing.Store(false)
		proc.emit(ACPEvent{Type: "status", Status: "ready", Text: "Connected"})
		proc.armIdleTimer()
	}()

	return proc, nil
}

// GenerateText spawns a short-lived, non-persisted ACP process to run a single
// prompt and return the collected assistant text. The child process is always
// terminated before returning.
func (m *ACPManager) GenerateText(ctx context.Context, workDir, command, prompt string) (string, error) {
	return m.GenerateTextStream(ctx, workDir, command, "", prompt, nil)
}

// GenerateTextStream runs an ephemeral, non-persisted ACP query and streams assistant
// chunks to onChunk (if non-nil). Any accidental permission prompts are auto-cancelled
// so read-only /btw sidechats never mutate files or block waiting for approval.
func (m *ACPManager) GenerateTextStream(
	ctx context.Context,
	workDir, command, modelID, prompt string,
	onChunk func(string),
) (string, error) {
	if IsOpenAIAPICommand(command) {
		providerID := ParseOpenAIAPIProviderID(command)
		m.mu.RLock()
		resolver := m.customProviderResolver
		m.mu.RUnlock()
		if resolver == nil {
			return "", errors.New("custom provider resolver not configured")
		}
		cfg, err := resolver(providerID)
		if err != nil {
			return "", err
		}
		model := strings.TrimSpace(modelID)
		if model == "" {
			model = strings.TrimSpace(cfg.Model)
		}
		if model == "" {
			return "", errors.New("no model configured for custom provider")
		}
		tmp := &ACPProcess{
			workDir:          workDir,
			openai:           true,
			openaiCfg:        cfg,
			openaiModel:      model,
			openaiHTTPClient: &http.Client{},
			subscribers:      make(map[chan ACPEvent]struct{}),
		}
		if onChunk != nil {
			ch := make(chan ACPEvent, 64)
			tmp.subscribers[ch] = struct{}{}
			done := make(chan struct{})
			go func() {
				defer close(done)
				for ev := range ch {
					if ev.Type == "assistant_chunk" && ev.Text != "" {
						onChunk(ev.Text)
					}
				}
			}()
			text, _, _, err := tmp.openaiStreamChat(ctx, model, []openAIMessage{{Role: "user", Content: prompt}}, nil, true)
			close(ch)
			<-done
			return text, err
		}
		text, _, _, err := tmp.openaiStreamChat(ctx, model, []openAIMessage{{Role: "user", Content: prompt}}, nil, false)
		return text, err
	}
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 {
		return "", errors.New("acp command is required")
	}

	cmd := m.buildExecCmd(workDir, fields)
	codexMode := IsCodexAppServerCommand(command)
	claudeMode := IsClaudeStreamCommand(command)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", fmt.Errorf("acp stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("acp stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", fmt.Errorf("acp stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start acp process: %w", err)
	}

	proc := &ACPProcess{
		id:             fmt.Sprintf("ephemeral-%d", time.Now().UnixNano()),
		workDir:        workDir,
		cmd:            cmd,
		stdin:          stdin,
		stdout:         stdout,
		stderr:         stderr,
		codex:          codexMode,
		claude:         claudeMode,
		permissionMode: PermissionApprovalRequired,
		pending:        make(map[int64]chan rpcResponse),
		subscribers:    make(map[chan ACPEvent]struct{}),
		done:           make(chan struct{}),
		onPersist:      nil,
	}
	defer func() { _ = proc.Close() }()

	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		select {
		case <-ctx.Done():
			_ = proc.Close()
		case <-stopWatch:
		}
	}()

	go proc.readStderr()
	go m.readLoop(proc, nil)

	var initErr error
	if proc.codex {
		_, _, initErr = proc.codexHandshake(true)
	} else if proc.claude {
		_, _, initErr = proc.claudeHandshake(true)
	} else {
		_, _, initErr = proc.handshake()
	}
	if initErr != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("acp init failed: %w", initErr)
	}

	if mID := strings.TrimSpace(modelID); mID != "" {
		_ = proc.SetModel(mID)
	}

	proc.mu.Lock()
	sid := proc.sessionID
	proc.mu.Unlock()
	if sid == "" {
		return "", errors.New("acp session failed to initialize")
	}

	_, evCh, unsub := proc.Subscribe()
	defer unsub()

	var out strings.Builder
	collectDone := make(chan struct{})
	go func() {
		defer close(collectDone)
		for ev := range evCh {
			switch ev.Type {
			case "assistant_chunk":
				if ev.Text != "" {
					out.WriteString(ev.Text)
					if onChunk != nil {
						onChunk(ev.Text)
					}
				}
			case "permission_request":
				// Never block ephemeral sidechat calls waiting for tool approval.
				if ev.Status == "" && len(ev.RawID) > 0 {
					go func(raw json.RawMessage) {
						_ = proc.RespondPermission(raw, "")
					}(append(json.RawMessage(nil), ev.RawID...))
				}
			}
		}
	}()

	timeout := 60 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		if rem := time.Until(deadline); rem > 0 && rem < timeout {
			timeout = rem
		}
	}

	if proc.codex {
		err = proc.codexPromptTurn(prompt, true, timeout)
	} else if proc.claude {
		err = proc.claudePromptTurn(prompt, timeout)
	} else {
		_, err = proc.call("session/prompt", map[string]any{
			"sessionId": sid,
			"prompt": []map[string]string{
				{"type": "text", "text": prompt},
			},
		}, timeout)
	}
	_ = proc.Close()
	<-collectDone

	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

// SnapshotEvents returns a copy of buffered ACP events for read-only context inspection.
func (p *ACPProcess) SnapshotEvents() []ACPEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]ACPEvent, len(p.events))
	copy(out, p.events)
	return out
}

func (m *ACPManager) Get(sessionID string) (*ACPProcess, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.procs[sessionID]
	if !ok {
		return nil, ErrNotFound
	}
	return p, nil
}

func (m *ACPManager) Stop(sessionID string) error {
	m.mu.Lock()
	p, ok := m.procs[sessionID]
	if ok {
		delete(m.procs, sessionID)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	return p.Close()
}

// StopSilent terminates the ACP process without invoking its onExit handler
// (used when replacing a running session process during a provider switch).
func (m *ACPManager) StopSilent(sessionID string) error {
	m.mu.Lock()
	p, ok := m.procs[sessionID]
	if ok {
		delete(m.procs, sessionID)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	p.suppressExit.Store(true)
	return p.Close()
}

func (m *ACPManager) CloseAll() {
	m.mu.Lock()
	list := make([]*ACPProcess, 0, len(m.procs))
	for id, p := range m.procs {
		list = append(list, p)
		delete(m.procs, id)
	}
	m.mu.Unlock()
	for _, p := range list {
		_ = p.Close()
	}
}

func (p *ACPProcess) handshake() ([]ACPOption, []ACPOption, error) {
	initRes, err := p.call("initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo": map[string]string{
			"name":    "litecode",
			"version": "0.3.2",
		},
	}, 20*time.Second)
	if err != nil {
		return nil, nil, err
	}
	_ = initRes

	sessRes, err := p.call("session/new", map[string]any{
		"cwd":        p.workDir,
		"mcpServers": buildACPMCPServers(p.mcpServers),
	}, 20*time.Second)
	if err != nil {
		return nil, nil, err
	}
	var parsed struct {
		SessionID string `json:"sessionId"`
		Models    *struct {
			CurrentModelID  string `json:"currentModelId"`
			AvailableModels []struct {
				ModelID     string `json:"modelId"`
				ID          string `json:"id"`
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"availableModels"`
		} `json:"models"`
		Modes *struct {
			CurrentModeID  string `json:"currentModeId"`
			AvailableModes []struct {
				ID          string `json:"id"`
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"availableModes"`
		} `json:"modes"`
		ConfigOptions []struct {
			ID           string `json:"id"`
			Category     string `json:"category"`
			CurrentValue string `json:"currentValue"`
			Options      []struct {
				Value       string `json:"value"`
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"configOptions"`
	}
	if err := json.Unmarshal(sessRes, &parsed); err != nil {
		return nil, nil, fmt.Errorf("parse session/new: %w", err)
	}
	if parsed.SessionID == "" {
		return nil, nil, errors.New("session/new returned empty sessionId")
	}
	p.mu.Lock()
	p.sessionID = parsed.SessionID
	p.usesConfigOptions = parsed.Models == nil && len(parsed.ConfigOptions) > 0
	p.mu.Unlock()

	var outModels, outModes []ACPOption
	meta := ACPEvent{Type: "meta"}
	if parsed.Models != nil {
		meta.CurrentModel = parsed.Models.CurrentModelID
		for _, m := range parsed.Models.AvailableModels {
			id := m.ModelID
			if id == "" {
				id = m.ID
			}
			if id == "" {
				continue
			}
			name := m.Name
			if name == "" {
				name = id
			}
			outModels = append(outModels, ACPOption{
				ID:          id,
				Name:        name,
				Description: m.Description,
			})
		}
	}
	if parsed.Modes != nil {
		meta.CurrentMode = parsed.Modes.CurrentModeID
		for _, m := range parsed.Modes.AvailableModes {
			if m.ID == "" {
				continue
			}
			name := m.Name
			if name == "" {
				name = m.ID
			}
			outModes = append(outModes, ACPOption{
				ID:          m.ID,
				Name:        name,
				Description: m.Description,
			})
		}
	}
	for _, opt := range parsed.ConfigOptions {
		kind := opt.Category
		if kind == "" {
			kind = opt.ID
		}
		if kind == "model" && parsed.Models == nil {
			meta.CurrentModel = opt.CurrentValue
			for _, o := range opt.Options {
				if o.Value == "" {
					continue
				}
				name := o.Name
				if name == "" {
					name = o.Value
				}
				outModels = append(outModels, ACPOption{
					ID:          o.Value,
					Name:        name,
					Description: o.Description,
				})
			}
		} else if kind == "mode" && parsed.Modes == nil {
			meta.CurrentMode = opt.CurrentValue
			for _, o := range opt.Options {
				if o.Value == "" {
					continue
				}
				name := o.Name
				if name == "" {
					name = o.Value
				}
				outModes = append(outModes, ACPOption{
					ID:          o.Value,
					Name:        name,
					Description: o.Description,
				})
			}
		}
	}
	if len(outModels) > 0 || len(outModes) > 0 || meta.CurrentModel != "" || meta.CurrentMode != "" {
		meta.Models = outModels
		meta.Modes = outModes
		p.emit(meta)
	}
	return outModels, outModes, nil
}

func (p *ACPProcess) SetModel(modelID string) error {
	if p.openai {
		return p.openaiSetModel(modelID)
	}
	if p.codex {
		return p.codexSetModel(modelID)
	}
	if p.claude {
		return p.claudeSetModel(modelID)
	}
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return nil
	}
	p.mu.Lock()
	sid := p.sessionID
	useCfg := p.usesConfigOptions
	p.mu.Unlock()
	if sid == "" {
		return errors.New("ACP session is still initializing")
	}
	var err error
	if useCfg {
		_, err = p.call("session/set_config_option", map[string]string{
			"sessionId": sid,
			"configId":  "model",
			"value":     modelID,
		}, 15*time.Second)
	} else {
		_, err = p.call("session/set_model", map[string]string{
			"sessionId": sid,
			"modelId":   modelID,
		}, 15*time.Second)
	}
	if err != nil {
		return err
	}
	p.emit(ACPEvent{Type: "meta", CurrentModel: modelID})
	return nil
}

func (p *ACPProcess) SetMode(modeID string) error {
	if p.codex || p.claude || p.openai {
		return nil
	}
	modeID = strings.TrimSpace(modeID)
	if modeID == "" {
		return nil
	}
	p.mu.Lock()
	sid := p.sessionID
	p.mu.Unlock()
	if sid == "" {
		return errors.New("ACP session is still initializing")
	}
	if _, err := p.call("session/set_mode", map[string]string{
		"sessionId": sid,
		"modeId":    modeID,
	}, 15*time.Second); err != nil {
		return err
	}
	p.emit(ACPEvent{Type: "meta", CurrentMode: modeID})
	return nil
}

// WorkDir returns the session's working directory.
func (p *ACPProcess) WorkDir() string {
	return p.workDir
}

// ID returns the session identifier for this ACP process.
func (p *ACPProcess) ID() string {
	return p.id
}

// NeedsSkillInjection reports whether skillID with the given fingerprint
// has not yet been injected into this running ACP process.
func (p *ACPProcess) NeedsSkillInjection(skillID, fingerprint string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.injectedSkills == nil {
		return true
	}
	return p.injectedSkills[skillID] != fingerprint
}

// MarkSkillsInjected records skill fingerprints that have been sent to this process.
func (p *ACPProcess) MarkSkillsInjected(fingerprints map[string]string) {
	if len(fingerprints) == 0 {
		return
	}
	p.mu.Lock()
	if p.injectedSkills == nil {
		p.injectedSkills = make(map[string]string, len(fingerprints))
	}
	for k, v := range fingerprints {
		p.injectedSkills[k] = v
	}
	p.mu.Unlock()
}

func (p *ACPProcess) Prompt(text string) error {
	return p.promptWithContext(text, "")
}

func (p *ACPProcess) PromptWithContext(text, contextPrefix string) error {
	return p.promptWithContext(text, contextPrefix)
}

func (p *ACPProcess) promptWithContext(text, contextPrefix string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	p.mu.Lock()
	sid := p.sessionID
	closed := p.closed
	p.lastActive = time.Now()
	pendingPrefix := p.pendingContextPrefix
	if pendingPrefix != "" {
		p.pendingContextPrefix = ""
	}
	p.mu.Unlock()
	if pendingPrefix != "" {
		if strings.TrimSpace(contextPrefix) != "" {
			contextPrefix = strings.TrimRight(contextPrefix, "\n") + "\n\n" + pendingPrefix + "\n\n"
		} else {
			contextPrefix = pendingPrefix + "\n\n"
		}
	}
	if closed {
		return os.ErrClosed
	}
	if sid == "" {
		return errors.New("ACP session is still initializing")
	}

	p.stopIdleTimer()
	p.emit(ACPEvent{Type: "user", Text: text})
	p.busy.Store(true)
	p.emit(ACPEvent{Type: "status", Status: "thinking"})

	wireText := text
	if contextPrefix != "" {
		wireText = contextPrefix + text
	}

	go func() {
		defer p.busy.Store(false)
		if p.openai {
			if err := p.openaiPromptTurn(wireText, 10*time.Minute); err != nil && !errors.Is(err, os.ErrClosed) && !errors.Is(err, context.Canceled) {
				p.emit(ACPEvent{Type: "error", Text: err.Error()})
			}
		} else if p.codex {
			if err := p.codexPromptTurn(wireText, false, 10*time.Minute); err != nil && !errors.Is(err, os.ErrClosed) {
				p.emit(ACPEvent{Type: "error", Text: err.Error()})
			}
		} else if p.claude {
			if err := p.claudePromptTurn(wireText, 10*time.Minute); err != nil && !errors.Is(err, os.ErrClosed) {
				p.emit(ACPEvent{Type: "error", Text: err.Error()})
			}
		} else {
			res, err := p.call("session/prompt", map[string]any{
				"sessionId": sid,
				"prompt": []map[string]string{
					{"type": "text", "text": wireText},
				},
			}, 10*time.Minute)
			if err != nil {
				p.emit(ACPEvent{Type: "error", Text: err.Error()})
			} else if ev := parsePromptUsage(res); ev != nil {
				p.emit(*ev)
			}
		}
		p.busy.Store(false)
		p.emit(ACPEvent{Type: "turn_done"})
		p.emit(ACPEvent{Type: "status", Status: "ready"})
		p.armIdleTimer()
	}()

	return nil
}

func (p *ACPProcess) Cancel() error {
	if p.openai {
		return p.openaiCancel()
	}
	if p.codex {
		return p.codexCancel()
	}
	if p.claude {
		return p.claudeCancel()
	}
	p.mu.Lock()
	sid := p.sessionID
	p.mu.Unlock()
	if sid == "" {
		return nil
	}
	return p.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"method":  "session/cancel",
		"params": map[string]string{
			"sessionId": sid,
		},
	})
}

func (p *ACPProcess) RespondPermission(rawID json.RawMessage, optionID string) error {
	if len(rawID) == 0 {
		return errors.New("missing permission request id")
	}
	if p.openai {
		return p.openaiRespondPermission(rawID, optionID)
	}
	if p.codex {
		return p.codexRespondPermission(rawID, optionID)
	}
	if p.claude {
		return p.claudeRespondPermission(rawID, optionID)
	}
	var outcome map[string]any
	if optionID == "" {
		outcome = map[string]any{"outcome": "cancelled"}
	} else {
		outcome = map[string]any{"outcome": "selected", "optionId": optionID}
	}
	err := p.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(rawID),
		"result": map[string]any{
			"outcome": outcome,
		},
	})
	if err == nil {
		key := strings.TrimSpace(string(rawID))
		lowerOpt := strings.ToLower(strings.TrimSpace(optionID))
		label := "Allowed"
		if optionID == "" {
			label = "Cancelled"
		} else if strings.Contains(lowerOpt, "deny") || strings.Contains(lowerOpt, "reject") || strings.Contains(lowerOpt, "cancel") || strings.Contains(lowerOpt, "decline") {
			label = "Denied"
		}
		p.mu.Lock()
		delete(p.pendingApprovals, key)
		p.markPermissionResolvedLocked(rawID, label)
		p.mu.Unlock()
	}
	return err
}

func (p *ACPProcess) markPermissionResolvedLocked(rawID json.RawMessage, text string) {
	key := strings.TrimSpace(string(rawID))
	var s string
	if json.Unmarshal(rawID, &s) == nil {
		key = s
	}
	for i := len(p.events) - 1; i >= 0; i-- {
		if p.events[i].Type == "permission_request" &&
			p.events[i].Status == "" &&
			eventRawIDMatches(p.events[i].RawID, key) {
			p.events[i].Status = "resolved"
			p.events[i].Text = text
			break
		}
	}
	if p.onPersist != nil && len(rawID) > 0 {
		p.flushLocked()
		p.onPersist(p.id, ACPEvent{
			Type:   "permission_request",
			RawID:  append(json.RawMessage(nil), rawID...),
			Status: "resolved",
			Text:   text,
		})
	}
}

func (p *ACPProcess) call(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	id := p.nextID.Add(1)
	ch := make(chan rpcResponse, 1)

	p.pendingMu.Lock()
	p.pending[id] = ch
	p.pendingMu.Unlock()

	defer func() {
		p.pendingMu.Lock()
		delete(p.pending, id)
		p.pendingMu.Unlock()
	}()

	err := p.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return nil, err
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case resp, ok := <-ch:
		if !ok {
			return nil, os.ErrClosed
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("acp %s: %s (code %d)", method, resp.Error.Message, resp.Error.Code)
		}
		return resp.Result, nil
	case <-p.done:
		return nil, os.ErrClosed
	case <-timer.C:
		return nil, fmt.Errorf("acp %s timed out", method)
	}
}

func (p *ACPProcess) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_, err = p.stdin.Write(b)
	return err
}

func (p *ACPProcess) readStderr() {
	scanner := bufio.NewScanner(p.stderr)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" && strings.Contains(strings.ToLower(line), "error") {
			p.emit(ACPEvent{Type: "log", Text: line})
		}
	}
}

func (m *ACPManager) readLoop(p *ACPProcess, onExit ExitHandler) {
	defer close(p.done)

	scanner := bufio.NewScanner(p.stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		if p.claude {
			p.handleClaudeLine(line)
			continue
		}

		var msg rpcMessage
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			continue
		}

		// Response to our request.
		if msg.Method == "" && len(msg.ID) > 0 {
			var id int64
			if json.Unmarshal(msg.ID, &id) == nil {
				p.pendingMu.Lock()
				ch, ok := p.pending[id]
				p.pendingMu.Unlock()
				if ok {
					ch <- rpcResponse{Result: msg.Result, Error: msg.Error}
				}
			}
			continue
		}

		if p.codex {
			if msg.Method != "" && len(msg.ID) > 0 {
				p.handleCodexServerRequest(msg.ID, msg.Method, msg.Params)
				continue
			}
			if msg.Method != "" {
				p.handleCodexNotification(msg.Method, msg.Params)
				continue
			}
			continue
		}

		// Notification from agent.
		if msg.Method == "session/update" {
			p.handleSessionUpdate(msg.Params)
			continue
		}

		// Agent asking user for permission.
		if msg.Method == "session/request_permission" && len(msg.ID) > 0 {
			p.handlePermissionRequest(msg.ID, msg.Params)
			continue
		}
	}

	waitErr := p.cmd.Wait()
	exitCode := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}

	p.pendingMu.Lock()
	for id, ch := range p.pending {
		close(ch)
		delete(p.pending, id)
	}
	p.pendingMu.Unlock()

	p.stopIdleTimer()
	p.mu.Lock()
	p.flushLocked()
	p.pendingApprovals = nil
	for id, ch := range p.claudeControlPending {
		close(ch)
		delete(p.claudeControlPending, id)
	}
	p.closed = true
	for ch := range p.subscribers {
		close(ch)
		delete(p.subscribers, ch)
	}
	p.mu.Unlock()

	m.mu.Lock()
	if cur, ok := m.procs[p.id]; ok && cur == p {
		delete(m.procs, p.id)
	}
	m.mu.Unlock()

	if p.idleClosed.Load() {
		exitCode = 0
		waitErr = ErrIdleClosed
	}

	if onExit != nil && !p.suppressExit.Load() {
		onExit(exitCode, waitErr)
	}
}

type acpUsagePayload struct {
	InputTokens       int `json:"inputTokens"`
	InputTokensSnake  int `json:"input_tokens"`
	PromptTokens      int `json:"promptTokens"`
	OutputTokens      int `json:"outputTokens"`
	OutputTokensSnake int `json:"output_tokens"`
	CompletionTokens  int `json:"completionTokens"`
	ThoughtTokens     int `json:"thoughtTokens"`
	CachedReadTokens  int `json:"cachedReadTokens"`
	CachedTokens      int `json:"cached_tokens"`
	TotalTokens       int `json:"totalTokens"`
	TotalTokensSnake  int `json:"total_tokens"`
}

func (u acpUsagePayload) normalize() (inTok, outTok, cachedTok, totalTok int) {
	inTok = u.InputTokens
	if inTok == 0 {
		inTok = u.InputTokensSnake
	}
	if inTok == 0 {
		inTok = u.PromptTokens
	}
	outTok = u.OutputTokens
	if outTok == 0 {
		outTok = u.OutputTokensSnake
	}
	if outTok == 0 {
		outTok = u.CompletionTokens
	}
	if u.ThoughtTokens > 0 {
		outTok += u.ThoughtTokens
	}
	cachedTok = u.CachedReadTokens
	if cachedTok == 0 {
		cachedTok = u.CachedTokens
	}
	totalTok = u.TotalTokens
	if totalTok == 0 {
		totalTok = u.TotalTokensSnake
	}
	if totalTok == 0 && (inTok > 0 || outTok > 0) {
		totalTok = inTok + outTok
	}
	return inTok, outTok, cachedTok, totalTok
}

func parsePromptUsage(raw json.RawMessage) *ACPEvent {
	if len(raw) == 0 {
		return nil
	}
	var res struct {
		Usage *acpUsagePayload `json:"usage"`
		Meta  *struct {
			Usage *acpUsagePayload `json:"usage"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil
	}
	u := res.Usage
	if u == nil && res.Meta != nil {
		u = res.Meta.Usage
	}
	if u == nil {
		return nil
	}
	inTok, outTok, cachedTok, totalTok := u.normalize()
	if inTok == 0 && outTok == 0 && totalTok == 0 {
		return nil
	}
	return &ACPEvent{
		Type:         "usage",
		Status:       "turn",
		InputTokens:  inTok,
		OutputTokens: outTok,
		CachedTokens: cachedTok,
		TotalTokens:  totalTok,
	}
}

func (p *ACPProcess) handleSessionUpdate(params json.RawMessage) {
	var env struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
			ToolCallID    string `json:"toolCallId"`
			Title         string `json:"title"`
			Status        string `json:"status"`
			Used          int    `json:"used"`
			Size          int    `json:"size"`
			Usage         *acpUsagePayload `json:"usage"`
			Content       struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	if err := json.Unmarshal(params, &env); err != nil {
		return
	}
	u := env.Update
	switch u.SessionUpdate {
	case "agent_message_chunk":
		if u.Content.Text != "" {
			p.emit(ACPEvent{Type: "assistant_chunk", Text: u.Content.Text})
		}
	case "agent_thought_chunk":
		if u.Content.Text != "" {
			p.emit(ACPEvent{Type: "thought_chunk", Text: u.Content.Text})
		}
	case "tool_call", "tool_call_update":
		p.emit(ACPEvent{
			Type:   "tool_call",
			ID:     u.ToolCallID,
			Title:  u.Title,
			Status: u.Status,
		})
	case "usage_update":
		ev := ACPEvent{
			Type:         "usage",
			Status:       "snapshot",
			ContextUsed:  u.Used,
			ContextLimit: u.Size,
		}
		if u.Usage != nil {
			ev.InputTokens, ev.OutputTokens, ev.CachedTokens, ev.TotalTokens = u.Usage.normalize()
		}
		if ev.ContextUsed > 0 || ev.ContextLimit > 0 || ev.InputTokens > 0 || ev.OutputTokens > 0 || ev.TotalTokens > 0 {
			p.emit(ev)
		}
	}
}

func (p *ACPProcess) PermissionMode() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return NormalizePermissionMode(p.permissionMode)
}

func (p *ACPProcess) SetPermissionMode(mode string) {
	norm := NormalizePermissionMode(mode)
	p.mu.Lock()
	p.permissionMode = norm
	p.mu.Unlock()
	if p.claude {
		p.claudeSetPermissionMode(norm)
	}
	p.emit(ACPEvent{Type: "meta", CurrentPermissionMode: norm})
}

func (p *ACPProcess) handlePermissionRequest(rawID, params json.RawMessage) {
	var req struct {
		ToolCall struct {
			Title string `json:"title"`
			Kind  string `json:"kind"`
		} `json:"toolCall"`
		Options []ACPPermissionOption `json:"options"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return
	}
	title := req.ToolCall.Title
	if title == "" {
		title = "Tool permission required"
	}
	rawCopy := append(json.RawMessage(nil), rawID...)
	mode := p.PermissionMode()
	if shouldAutoApprove(mode, req.ToolCall.Kind, title) {
		if opt, ok := pickAllowOption(req.Options, mode); ok {
			if err := p.RespondPermission(rawCopy, opt.OptionID); err == nil {
				p.emit(ACPEvent{
					Type:    "permission_request",
					RawID:   rawCopy,
					Title:   title,
					Status:  "auto_approved",
					Text:    opt.Name,
					Options: req.Options,
				})
				return
			}
		}
	}
	key := strings.TrimSpace(string(rawCopy))
	p.stopIdleTimer()
	p.mu.Lock()
	if p.pendingApprovals == nil {
		p.pendingApprovals = make(map[string]string)
	}
	p.pendingApprovals[key] = title
	p.mu.Unlock()

	p.emit(ACPEvent{
		Type:    "permission_request",
		RawID:   rawCopy,
		Title:   title,
		Options: req.Options,
	})
}

func shouldAutoApprove(mode, toolKind, title string) bool {
	kind := strings.ToLower(strings.TrimSpace(toolKind))
	lower := strings.ToLower(title)

	switch NormalizePermissionMode(mode) {
	case PermissionFullAccess:
		return true
	case PermissionAutoAcceptEdits:
		if kind == "edit" {
			return true
		}
		if kind == "execute" || kind == "delete" || kind == "move" {
			return false
		}
		return isEditActionTitle(lower)
	case PermissionAuto:
		if kind == "read" || kind == "search" || kind == "edit" || kind == "think" || kind == "fetch" {
			return true
		}
		if isDangerousActionTitle(lower) {
			return false
		}
		if kind == "delete" {
			return false
		}
		return isEditActionTitle(lower) || isSafeActionTitle(lower)
	default:
		return false
	}
}

func isEditActionTitle(lower string) bool {
	if isDangerousActionTitle(lower) {
		return false
	}
	for _, blocked := range []string{"run ", "exec ", "shell", "bash", "command", "delete", "remove", "rm "} {
		if strings.Contains(lower, blocked) {
			return false
		}
	}
	for _, kw := range []string{"edit", "write", "create file", "patch", "modify", "update file", "replace", "apply diff"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func isSafeActionTitle(lower string) bool {
	for _, kw := range []string{"read", "view", "list", "search", "grep", "find", "glob", "inspect", "cat ", "ls ", "git status", "git diff", "git log"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func isDangerousActionTitle(lower string) bool {
	for _, kw := range []string{"rm -rf", "sudo ", "mkfs", "dd if=", "chmod 777", "git push --force", "git reset --hard", "drop table", "curl | sh", "wget | sh"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func pickAllowOption(options []ACPPermissionOption, mode string) (ACPPermissionOption, bool) {
	preferAlways := NormalizePermissionMode(mode) == PermissionFullAccess
	var allowOnce, allowAlways, allowFallback *ACPPermissionOption
	for i := range options {
		opt := &options[i]
		kind := strings.ToLower(opt.Kind)
		name := strings.ToLower(opt.Name)
		if strings.Contains(kind, "reject") || strings.Contains(kind, "deny") || strings.Contains(kind, "cancel") {
			continue
		}
		if strings.Contains(kind, "allow_always") {
			if allowAlways == nil {
				allowAlways = opt
			}
			continue
		}
		if strings.Contains(kind, "allow_once") {
			if allowOnce == nil {
				allowOnce = opt
			}
			continue
		}
		if strings.Contains(kind, "allow") {
			if allowFallback == nil {
				allowFallback = opt
			}
			continue
		}
		if allowFallback == nil &&
			!strings.Contains(name, "deny") &&
			!strings.Contains(name, "reject") &&
			!strings.Contains(name, "cancel") &&
			(strings.Contains(name, "allow") || strings.Contains(name, "approve") || strings.Contains(name, "accept") || strings.Contains(name, "yes")) {
			allowFallback = opt
		}
	}
	if preferAlways && allowAlways != nil {
		return *allowAlways, true
	}
	if allowOnce != nil {
		return *allowOnce, true
	}
	if allowAlways != nil {
		return *allowAlways, true
	}
	if allowFallback != nil {
		return *allowFallback, true
	}
	return ACPPermissionOption{}, false
}

func (p *ACPProcess) flushLocked() {
	if p.onPersist == nil {
		p.pendingAssistant.Reset()
		p.pendingThought.Reset()
		return
	}
	if p.pendingThought.Len() > 0 {
		p.onPersist(p.id, ACPEvent{Type: "thought_chunk", Text: p.pendingThought.String()})
		p.pendingThought.Reset()
	}
	if p.pendingAssistant.Len() > 0 {
		p.onPersist(p.id, ACPEvent{Type: "assistant_chunk", Text: p.pendingAssistant.String()})
		p.pendingAssistant.Reset()
	}
}

func (p *ACPProcess) emit(ev ACPEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.events = append(p.events, ev)
	if len(p.events) > maxACPEvents {
		p.events = append([]ACPEvent(nil), p.events[len(p.events)-maxACPEvents:]...)
	}

	if p.onPersist != nil {
		switch ev.Type {
		case "assistant_chunk":
			if p.pendingThought.Len() > 0 {
				p.onPersist(p.id, ACPEvent{Type: "thought_chunk", Text: p.pendingThought.String()})
				p.pendingThought.Reset()
			}
			p.pendingAssistant.WriteString(ev.Text)
		case "thought_chunk":
			if p.pendingAssistant.Len() > 0 {
				p.onPersist(p.id, ACPEvent{Type: "assistant_chunk", Text: p.pendingAssistant.String()})
				p.pendingAssistant.Reset()
			}
			p.pendingThought.WriteString(ev.Text)
		case "user", "tool_call", "permission_request", "error", "usage", "handoff":
			p.flushLocked()
			p.onPersist(p.id, ev)
		case "turn_done":
			p.flushLocked()
			p.onPersist(p.id, ev)
		}
	}

	for ch := range p.subscribers {
		select {
		case ch <- ev:
		default:
			// Drop slow consumer event rather than blocking reader loop.
		}
	}
}

func (p *ACPProcess) Subscribe() ([]ACPEvent, <-chan ACPEvent, func()) {
	return p.SubscribeWithHistory(nil)
}

// SubscribeWithHistory atomically flushes pending streamed chunks, optionally
// loads the full persisted event log (falling back to the bounded in-memory
// buffer when load returns nil/empty), and registers a live subscriber channel
// without missing or duplicating events.
func (p *ACPProcess) SubscribeWithHistory(load func() []ACPEvent) ([]ACPEvent, <-chan ACPEvent, func()) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.flushLocked()

	var snapshot []ACPEvent
	if load != nil {
		if persisted := load(); len(persisted) > 0 {
			resolved := make(map[string]string)
			var metaEvents []ACPEvent
			var lastStatus *ACPEvent
			for _, ev := range p.events {
				switch ev.Type {
				case "permission_request":
					if ev.Status == "resolved" || ev.Status == "auto_approved" {
						key := strings.TrimSpace(string(ev.RawID))
						if key != "" {
							resolved[key] = ev.Status + "\x00" + ev.Text
						}
					}
				case "meta":
					metaEvents = append(metaEvents, ev)
				case "status":
					e := ev
					lastStatus = &e
				}
			}
			snapshot = make([]ACPEvent, len(persisted), len(persisted)+len(metaEvents)+1)
			copy(snapshot, persisted)
			if len(resolved) > 0 {
				for i := range snapshot {
					if snapshot[i].Type == "permission_request" && snapshot[i].Status == "" {
						key := strings.TrimSpace(string(snapshot[i].RawID))
						if val, ok := resolved[key]; ok {
							parts := strings.SplitN(val, "\x00", 2)
							snapshot[i].Status = parts[0]
							if len(parts) > 1 {
								snapshot[i].Text = parts[1]
							}
						}
					}
				}
			}
			snapshot = append(snapshot, metaEvents...)
			if lastStatus != nil {
				snapshot = append(snapshot, *lastStatus)
			}
		}
	}
	if len(snapshot) == 0 {
		snapshot = append([]ACPEvent(nil), p.events...)
	}

	ch := make(chan ACPEvent, 64)
	if p.closed {
		close(ch)
		return snapshot, ch, func() {}
	}
	p.subscribers[ch] = struct{}{}

	unsubscribe := func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if _, ok := p.subscribers[ch]; ok {
			delete(p.subscribers, ch)
			close(ch)
		}
	}
	return snapshot, ch, unsubscribe
}

func (p *ACPProcess) stopIdleTimer() {
	p.mu.Lock()
	if p.idleTimer != nil {
		p.idleTimer.Stop()
		p.idleTimer = nil
	}
	p.mu.Unlock()
}

func (p *ACPProcess) armIdleTimer() {
	p.mu.Lock()
	p.lastActive = time.Now()
	closed := p.closed
	hasPending := len(p.pendingApprovals) > 0
	if !closed && !hasPending && p.idleTimeout > 0 && p.onIdleClose != nil {
		if p.idleTimer != nil {
			p.idleTimer.Stop()
		}
		p.idleTimer = time.AfterFunc(p.idleTimeout, func() {
			if p.IsWorking() {
				return
			}
			p.mu.Lock()
			skip := p.closed || len(p.pendingApprovals) > 0
			p.mu.Unlock()
			if skip {
				return
			}
			p.idleClosed.Store(true)
			p.onIdleClose()
		})
	}
	onBecomeIdle := p.onBecomeIdle
	p.mu.Unlock()

	if !closed && !hasPending && onBecomeIdle != nil {
		onBecomeIdle()
	}
}

func (m *ACPManager) evictExcessIdle(keepSessionID string, reserveSlot bool) {
	m.mu.RLock()
	maxIdle := m.maxIdle
	if maxIdle < 0 {
		m.mu.RUnlock()
		return
	}
	procs := make([]*ACPProcess, 0, len(m.procs))
	for _, p := range m.procs {
		procs = append(procs, p)
	}
	m.mu.RUnlock()

	type candidate struct {
		proc       *ACPProcess
		lastActive time.Time
	}
	candidates := make([]candidate, 0, len(procs))
	for _, p := range procs {
		if p.id == keepSessionID || p.IsWorking() {
			continue
		}
		p.mu.Lock()
		evictable := !p.closed && len(p.pendingApprovals) == 0
		la := p.lastActive
		p.mu.Unlock()
		if evictable {
			candidates = append(candidates, candidate{proc: p, lastActive: la})
		}
	}

	limit := maxIdle
	if reserveSlot && limit > 0 {
		limit--
	}
	if len(candidates) <= limit {
		return
	}

	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].lastActive.Equal(candidates[j].lastActive) {
			return candidates[i].lastActive.Before(candidates[j].lastActive)
		}
		return candidates[i].proc.id < candidates[j].proc.id
	})

	for _, c := range candidates[:len(candidates)-limit] {
		p := c.proc
		if p.IsWorking() {
			continue
		}
		p.mu.Lock()
		stillEvictable := !p.closed && len(p.pendingApprovals) == 0
		p.mu.Unlock()
		if !stillEvictable {
			continue
		}
		p.idleClosed.Store(true)
		m.mu.Lock()
		if cur, ok := m.procs[p.id]; ok && cur == p {
			delete(m.procs, p.id)
		}
		m.mu.Unlock()
		go func(proc *ACPProcess) {
			_ = proc.Close()
		}(p)
	}
}

func (p *ACPProcess) Close() error {
	p.stopIdleTimer()
	p.mu.Lock()
	alreadyClosed := p.closed
	isOpenAI := p.openai
	cancel := p.openaiTurnCancel
	pid := 0
	if p.cmd != nil && p.cmd.Process != nil {
		pid = p.cmd.Process.Pid
	}
	if isOpenAI && !alreadyClosed {
		p.closed = true
		p.pendingApprovals = nil
		for id, ch := range p.openaiPendingPerms {
			close(ch)
			delete(p.openaiPendingPerms, id)
		}
		for ch := range p.subscribers {
			close(ch)
			delete(p.subscribers, ch)
		}
	}
	p.mu.Unlock()

	if alreadyClosed {
		return nil
	}
	if isOpenAI {
		if cancel != nil {
			cancel()
		}
		p.mu.Lock()
		mcpSet := p.openaiMCP
		p.mu.Unlock()
		mcpSet.closeAll()
		close(p.done)
		return nil
	}

	_ = p.stdin.Close()
	if pid > 0 {
		terminateProcessGroup(pid, false)
	}

	select {
	case <-p.done:
	case <-time.After(2 * time.Second):
		if pid > 0 {
			killProcessGroup(pid)
		}
		<-p.done
	}
	return nil
}
