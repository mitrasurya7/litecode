package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"

	"litecode/internal/pty"
)

type liveBrowserStatus struct {
	Running    bool   `json:"running"`
	CDPURL     string `json:"cdp_url,omitempty"`
	CurrentURL string `json:"current_url,omitempty"`
	BinaryPath string `json:"binary_path,omitempty"`
	Error      string `json:"error,omitempty"`
}

type browserConsoleEntry struct {
	Level     string `json:"level"`
	Text      string `json:"text"`
	Timestamp int64  `json:"timestamp"`
}

type browserNetworkError struct {
	URL        string `json:"url"`
	Method     string `json:"method,omitempty"`
	Status     int    `json:"status,omitempty"`
	StatusText string `json:"status_text,omitempty"`
	ErrorText  string `json:"error_text,omitempty"`
	Timestamp  int64  `json:"timestamp"`
}

type liveCursorEvent struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	VW     int     `json:"vw"`
	VH     int     `json:"vh"`
	Action string  `json:"action"` // "move" | "click" | "fill" | "scroll"
	Label  string  `json:"label,omitempty"`
}

type liveBrowserManager struct {
	startMu       sync.Mutex
	actionMu      sync.Mutex
	mu            sync.Mutex
	cmd           *exec.Cmd
	exited        chan struct{}
	profileDir    string
	cdpPort       string
	cdpURL        string
	binaryPath    string
	currentURL    string
	lastErr       string
	monitorCancel context.CancelFunc
	consoleLogs   []browserConsoleEntry
	networkErrors []browserNetworkError
	cursorX       float64
	cursorY       float64
	cursorVW      int
	cursorVH      int
	cursorSubs    map[chan liveCursorEvent]struct{}
}

func newLiveBrowserManager() *liveBrowserManager {
	return &liveBrowserManager{
		cursorX:    640,
		cursorY:    400,
		cursorVW:   1280,
		cursorVH:   800,
		cursorSubs: make(map[chan liveCursorEvent]struct{}),
	}
}

func (m *liveBrowserManager) subscribeCursor() (<-chan liveCursorEvent, func()) {
	ch := make(chan liveCursorEvent, 32)
	m.mu.Lock()
	if m.cursorSubs == nil {
		m.cursorSubs = make(map[chan liveCursorEvent]struct{})
	}
	m.cursorSubs[ch] = struct{}{}
	m.mu.Unlock()
	unsubscribe := func() {
		m.mu.Lock()
		if _, ok := m.cursorSubs[ch]; ok {
			delete(m.cursorSubs, ch)
			close(ch)
		}
		m.mu.Unlock()
	}
	return ch, unsubscribe
}

func (m *liveBrowserManager) emitCursor(ev liveCursorEvent) {
	m.mu.Lock()
	m.cursorX = ev.X
	m.cursorY = ev.Y
	if ev.VW > 0 {
		m.cursorVW = ev.VW
	}
	if ev.VH > 0 {
		m.cursorVH = ev.VH
	}
	for ch := range m.cursorSubs {
		select {
		case ch <- ev:
		default:
		}
	}
	m.mu.Unlock()
}

func (m *liveBrowserManager) lastCursorPos() (float64, float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cursorX, m.cursorY
}

func (m *liveBrowserManager) lastViewport() (int, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	vw, vh := m.cursorVW, m.cursorVH
	if vw <= 0 {
		vw = 1280
	}
	if vh <= 0 {
		vh = 800
	}
	return vw, vh
}

func (m *liveBrowserManager) currentCursor() liveCursorEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	vw, vh := m.cursorVW, m.cursorVH
	if vw <= 0 {
		vw = 1280
	}
	if vh <= 0 {
		vh = 800
	}
	return liveCursorEvent{
		X:      m.cursorX,
		Y:      m.cursorY,
		VW:     vw,
		VH:     vh,
		Action: "move",
	}
}

func (m *liveBrowserManager) Status() liveBrowserStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return liveBrowserStatus{
		Running:    m.cmd != nil && m.cdpURL != "",
		CDPURL:     m.cdpURL,
		CurrentURL: m.currentURL,
		BinaryPath: m.binaryPath,
		Error:      m.lastErr,
	}
}

func (m *liveBrowserManager) CDPURL() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd == nil {
		return ""
	}
	return m.cdpURL
}

func findPlaywrightChromeBinary() string {
	dir := strings.TrimSpace(os.Getenv("PLAYWRIGHT_BROWSERS_PATH"))
	if dir == "" {
		cacheDir, err := os.UserCacheDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(cacheDir, "ms-playwright")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "chromium-") {
			continue
		}
		candidates := []string{
			filepath.Join(dir, e.Name(), "chrome-linux64", "chrome"),
			filepath.Join(dir, e.Name(), "chrome-linux", "chrome"),
			filepath.Join(dir, e.Name(), "chrome-win", "chrome.exe"),
			filepath.Join(dir, e.Name(), "chrome-win64", "chrome.exe"),
		}
		for _, c := range candidates {
			if info, err := os.Stat(c); err == nil && !info.IsDir() {
				return c
			}
		}
	}
	return ""
}

func findLiveChromeBinary() string {
	if p := findPlaywrightChromeBinary(); p != "" {
		return p
	}
	return findSystemChrome()
}

var devToolsWSRegex = regexp.MustCompile(`DevTools listening on (ws://127\.0\.0\.1:(\d+)/[^\s]+)`)

func normalizeLiveURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "about:blank"
	}
	if !strings.Contains(raw, "://") {
		if strings.HasPrefix(raw, ":") {
			raw = "http://localhost" + raw
		} else if isDigitsOnly(raw) {
			raw = "http://localhost:" + raw
		} else {
			raw = "http://" + raw
		}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

func isDigitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func persistentBrowserProfileDir() string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		dir := filepath.Join(home, ".litecode", "live-browser-profile")
		if os.MkdirAll(dir, 0o700) == nil {
			return dir
		}
	}
	dir, _ := os.MkdirTemp("", "litecode-live-browser-*")
	return dir
}

func (m *liveBrowserManager) Start(initialURL string) (liveBrowserStatus, error) {
	m.startMu.Lock()
	defer m.startMu.Unlock()

	m.mu.Lock()
	if m.cmd != nil && m.cdpURL != "" {
		m.mu.Unlock()
		if initialURL != "" && initialURL != "about:blank" {
			if err := m.Navigate(context.Background(), initialURL); err != nil {
				return m.Status(), err
			}
		}
		return m.Status(), nil
	}
	m.lastErr = ""
	m.consoleLogs = nil
	m.networkErrors = nil
	m.mu.Unlock()

	bin := findLiveChromeBinary()
	if bin == "" {
		err := errors.New("no Chrome/Chromium binary found (install Chromium in Settings → MCP Servers)")
		m.mu.Lock()
		m.lastErr = err.Error()
		m.mu.Unlock()
		return m.Status(), err
	}

	profileDir := persistentBrowserProfileDir()
	if profileDir == "" {
		err := errors.New("failed to prepare browser profile directory")
		m.mu.Lock()
		m.lastErr = err.Error()
		m.mu.Unlock()
		return m.Status(), err
	}

	startURL := normalizeLiveURL(initialURL)
	if startURL == "" {
		startURL = "about:blank"
	}

	args := []string{
		"--headless=new",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-dev-shm-usage",
		"--password-store=basic",
		"--use-mock-keychain",
		"--remote-debugging-address=127.0.0.1",
		"--remote-debugging-port=0",
		"--window-size=1280,800",
		"--user-data-dir=" + profileDir,
		startURL,
	}

	cmd := exec.Command(bin, args...)
	cmd.Env = pty.EnrichPATH(os.Environ())
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return m.Status(), err
	}

	if err := cmd.Start(); err != nil {
		m.mu.Lock()
		m.lastErr = err.Error()
		m.mu.Unlock()
		return m.Status(), err
	}

	portCh := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if match := devToolsWSRegex.FindStringSubmatch(line); len(match) >= 3 {
				select {
				case portCh <- match[2]:
				default:
				}
				break
			}
		}
		_, _ = io.Copy(io.Discard, stderr)
	}()

	var port string
	select {
	case port = <-portCh:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		err := errors.New("timed out waiting for headless Chromium DevTools port")
		m.mu.Lock()
		m.lastErr = err.Error()
		m.mu.Unlock()
		return m.Status(), err
	}

	cdpURL := "http://127.0.0.1:" + port
	monCtx, monCancel := context.WithCancel(context.Background())
	exited := make(chan struct{})

	m.mu.Lock()
	m.cmd = cmd
	m.exited = exited
	m.profileDir = profileDir
	m.cdpPort = port
	m.cdpURL = cdpURL
	m.binaryPath = bin
	m.currentURL = startURL
	m.lastErr = ""
	m.monitorCancel = monCancel
	st := liveBrowserStatus{
		Running:    true,
		CDPURL:     cdpURL,
		CurrentURL: startURL,
		BinaryPath: bin,
	}
	m.mu.Unlock()

	go m.runEventMonitor(monCtx, cdpURL)

	go func(c *exec.Cmd, cancel context.CancelFunc, done chan struct{}) {
		defer close(done)
		_ = c.Wait()
		cancel()
		m.mu.Lock()
		if m.cmd == c {
			m.cmd = nil
			m.exited = nil
			m.cdpPort = ""
			m.cdpURL = ""
			m.currentURL = ""
			m.profileDir = ""
			m.monitorCancel = nil
		}
		m.mu.Unlock()
	}(cmd, monCancel, exited)

	return st, nil
}

func (m *liveBrowserManager) setCurrentURL(u string) {
	m.mu.Lock()
	m.currentURL = u
	m.mu.Unlock()
}

func (m *liveBrowserManager) Stop() liveBrowserStatus {
	m.startMu.Lock()
	defer m.startMu.Unlock()

	m.mu.Lock()
	cmd := m.cmd
	exited := m.exited
	cancel := m.monitorCancel
	m.cmd = nil
	m.exited = nil
	m.cdpPort = ""
	m.cdpURL = ""
	m.currentURL = ""
	m.profileDir = ""
	m.lastErr = ""
	m.monitorCancel = nil
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		if exited != nil {
			select {
			case <-exited:
			case <-time.After(2 * time.Second):
			}
		}
	}
	return m.Status()
}

func (m *liveBrowserManager) Close() {
	_ = m.Stop()
}

type cdpTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

func fetchCDPPageTarget(ctx context.Context, cdpURL string) (*cdpTarget, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cdpURL+"/json/list", nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var targets []cdpTarget
	if err := json.Unmarshal(body, &targets); err != nil {
		return nil, err
	}
	var first *cdpTarget
	var lastNonBlank *cdpTarget
	for i := range targets {
		if targets[i].Type == "page" && targets[i].WebSocketDebuggerURL != "" {
			if first == nil {
				first = &targets[i]
			}
			if targets[i].URL != "" && targets[i].URL != "about:blank" {
				lastNonBlank = &targets[i]
			}
		}
	}
	if lastNonBlank != nil {
		return lastNonBlank, nil
	}
	if first != nil {
		return first, nil
	}
	return nil, errors.New("no active page target found in headless Chromium")
}

func (m *liveBrowserManager) appendConsole(level, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.consoleLogs = append(m.consoleLogs, browserConsoleEntry{
		Level:     level,
		Text:      text,
		Timestamp: time.Now().UnixMilli(),
	})
	if len(m.consoleLogs) > 100 {
		m.consoleLogs = m.consoleLogs[len(m.consoleLogs)-100:]
	}
}

func (m *liveBrowserManager) appendNetworkError(entry browserNetworkError) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry.Timestamp = time.Now().UnixMilli()
	m.networkErrors = append(m.networkErrors, entry)
	if len(m.networkErrors) > 100 {
		m.networkErrors = m.networkErrors[len(m.networkErrors)-100:]
	}
}

func (m *liveBrowserManager) ConsoleLogs() []browserConsoleEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]browserConsoleEntry, len(m.consoleLogs))
	copy(out, m.consoleLogs)
	return out
}

func (m *liveBrowserManager) NetworkErrors() []browserNetworkError {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]browserNetworkError, len(m.networkErrors))
	copy(out, m.networkErrors)
	return out
}

func (m *liveBrowserManager) runEventMonitor(ctx context.Context, cdpURL string) {
	var target *cdpTarget
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		target, err = fetchCDPPageTarget(ctx, cdpURL)
		if err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
	if err != nil || target == nil {
		return
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, target.WebSocketDebuggerURL, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	_ = conn.WriteJSON(map[string]any{"id": 1, "method": "Runtime.enable"})
	_ = conn.WriteJSON(map[string]any{"id": 2, "method": "Network.enable"})
	_ = conn.WriteJSON(map[string]any{"id": 3, "method": "Page.enable"})

	type trackedRequest struct {
		url    string
		method string
	}
	requests := make(map[string]trackedRequest)
	var reqOrder []string

	for {
		var ev struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := conn.ReadJSON(&ev); err != nil {
			return
		}
		switch ev.Method {
		case "Page.frameNavigated":
			var p struct {
				Frame struct {
					ParentID string `json:"parentId"`
					URL      string `json:"url"`
				} `json:"frame"`
			}
			if json.Unmarshal(ev.Params, &p) == nil && p.Frame.ParentID == "" && p.Frame.URL != "" {
				m.setCurrentURL(p.Frame.URL)
			}
		case "Runtime.consoleAPICalled":
			var p struct {
				Type string `json:"type"`
				Args []struct {
					Value       any    `json:"value"`
					Description string `json:"description"`
				} `json:"args"`
			}
			if json.Unmarshal(ev.Params, &p) == nil {
				var parts []string
				for _, a := range p.Args {
					if a.Description != "" {
						parts = append(parts, a.Description)
					} else if a.Value != nil {
						parts = append(parts, fmt.Sprintf("%v", a.Value))
					}
				}
				m.appendConsole(p.Type, strings.Join(parts, " "))
			}
		case "Runtime.exceptionThrown":
			var p struct {
				ExceptionDetails struct {
					Text string `json:"text"`
				} `json:"exceptionDetails"`
			}
			if json.Unmarshal(ev.Params, &p) == nil {
				m.appendConsole("exception", p.ExceptionDetails.Text)
			}
		case "Network.requestWillBeSent":
			var p struct {
				RequestID string `json:"requestId"`
				Request   struct {
					URL    string `json:"url"`
					Method string `json:"method"`
				} `json:"request"`
			}
			if json.Unmarshal(ev.Params, &p) == nil && p.RequestID != "" {
				if _, exists := requests[p.RequestID]; !exists {
					if len(reqOrder) >= 200 {
						delete(requests, reqOrder[0])
						reqOrder = reqOrder[1:]
					}
					reqOrder = append(reqOrder, p.RequestID)
				}
				requests[p.RequestID] = trackedRequest{url: p.Request.URL, method: p.Request.Method}
			}
		case "Network.responseReceived":
			var p struct {
				Response struct {
					URL        string `json:"url"`
					Status     int    `json:"status"`
					StatusText string `json:"statusText"`
				} `json:"response"`
			}
			if json.Unmarshal(ev.Params, &p) == nil && p.Response.Status >= 400 {
				m.appendNetworkError(browserNetworkError{
					URL:        p.Response.URL,
					Status:     p.Response.Status,
					StatusText: p.Response.StatusText,
				})
			}
		case "Network.loadingFailed":
			var p struct {
				RequestID string `json:"requestId"`
				ErrorText string `json:"errorText"`
			}
			if json.Unmarshal(ev.Params, &p) == nil && p.ErrorText != "" {
				info := requests[p.RequestID]
				delete(requests, p.RequestID)
				m.appendNetworkError(browserNetworkError{
					URL:       info.url,
					Method:    info.method,
					ErrorText: p.ErrorText,
				})
			}
		}
	}
}

func (m *liveBrowserManager) callCDP(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
	}
	cdpURL := m.CDPURL()
	if cdpURL == "" {
		return nil, errors.New("live browser is not running")
	}
	target, err := fetchCDPPageTarget(ctx, cdpURL)
	if err != nil {
		return nil, err
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, target.WebSocketDebuggerURL, nil)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetWriteDeadline(deadline)
		_ = conn.SetReadDeadline(deadline)
	}
	if params == nil {
		params = map[string]any{}
	}
	if err := conn.WriteJSON(map[string]any{
		"id":     1,
		"method": method,
		"params": params,
	}); err != nil {
		return nil, err
	}

	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			return nil, err
		}
		var resp struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(payload, &resp) != nil || resp.ID != 1 {
			continue
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("cdp %s (%d): %s", method, resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

func (m *liveBrowserManager) Screenshot(ctx context.Context) (string, error) {
	m.actionMu.Lock()
	defer m.actionMu.Unlock()

	res, err := m.callCDP(ctx, "Page.captureScreenshot", map[string]any{"format": "png"})
	if err != nil {
		return "", err
	}
	var parsed struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(res, &parsed); err != nil {
		return "", err
	}
	if parsed.Data == "" {
		return "", errors.New("empty screenshot data")
	}
	return parsed.Data, nil
}

const maxEvalOutputBytes = 32768

func truncateEvalOutput(s string) string {
	if len(s) <= maxEvalOutputBytes {
		return s
	}
	cut := maxEvalOutputBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n... [truncated]"
}

func (m *liveBrowserManager) Eval(ctx context.Context, script string) (any, error) {
	res, err := m.callCDP(ctx, "Runtime.evaluate", map[string]any{
		"expression":    script,
		"returnByValue": true,
		"awaitPromise":  true,
	})
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Result struct {
			Type        string `json:"type"`
			Value       any    `json:"value"`
			Description string `json:"description"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(res, &parsed); err != nil {
		return nil, err
	}
	if parsed.ExceptionDetails != nil {
		return nil, fmt.Errorf("js exception: %s", parsed.ExceptionDetails.Text)
	}
	if parsed.Result.Value != nil {
		if s, ok := parsed.Result.Value.(string); ok {
			return truncateEvalOutput(s), nil
		}
		return parsed.Result.Value, nil
	}
	if parsed.Result.Description != "" {
		return truncateEvalOutput(parsed.Result.Description), nil
	}
	return map[string]any{"type": parsed.Result.Type}, nil
}

type keySpec struct {
	key  string
	code string
	vk   int
	text string
}

var specialKeySpecs = map[string]keySpec{
	"Enter":      {key: "Enter", code: "Enter", vk: 13, text: "\r"},
	"Tab":        {key: "Tab", code: "Tab", vk: 9},
	"Escape":     {key: "Escape", code: "Escape", vk: 27},
	"Backspace":  {key: "Backspace", code: "Backspace", vk: 8},
	"Delete":     {key: "Delete", code: "Delete", vk: 46},
	"ArrowUp":    {key: "ArrowUp", code: "ArrowUp", vk: 38},
	"ArrowDown":  {key: "ArrowDown", code: "ArrowDown", vk: 40},
	"ArrowLeft":  {key: "ArrowLeft", code: "ArrowLeft", vk: 37},
	"ArrowRight": {key: "ArrowRight", code: "ArrowRight", vk: 39},
	"Home":       {key: "Home", code: "Home", vk: 36},
	"End":        {key: "End", code: "End", vk: 35},
	"PageUp":     {key: "PageUp", code: "PageUp", vk: 33},
	"PageDown":   {key: "PageDown", code: "PageDown", vk: 34},
	"Space":      {key: " ", code: "Space", vk: 32, text: " "},
	" ":          {key: " ", code: "Space", vk: 32, text: " "},
}

func (m *liveBrowserManager) PressKey(ctx context.Context, key, selector string) error {
	m.actionMu.Lock()
	defer m.actionMu.Unlock()

	if selector != "" {
		selJSON, _ := json.Marshal(selector)
		if _, err := m.Eval(ctx, fmt.Sprintf(`(() => { const el = document.querySelector(%s); if (!el) throw new Error("element not found"); el.focus(); return true; })()`, string(selJSON))); err != nil {
			return err
		}
	}
	spec, isSpecial := specialKeySpecs[key]
	return m.withCDPConn(ctx, func(send func(int, string, map[string]any) (json.RawMessage, error)) error {
		id := 1
		for _, typ := range []string{"keyDown", "keyUp"} {
			params := map[string]any{
				"type": typ,
				"key":  key,
			}
			if isSpecial {
				params["key"] = spec.key
				params["code"] = spec.code
				params["windowsVirtualKeyCode"] = spec.vk
				if typ == "keyDown" && spec.text != "" {
					params["text"] = spec.text
				}
			}
			if _, err := send(id, "Input.dispatchKeyEvent", params); err != nil {
				return err
			}
			id++
		}
		return nil
	})
}

type elementRectInfo struct {
	X               float64
	Y               float64
	VW              int
	VH              int
	Tag             string
	InputType       string
	Label           string
	ContentEditable bool
}

func (m *liveBrowserManager) elementCenter(ctx context.Context, selector string) (*elementRectInfo, error) {
	selJSON, _ := json.Marshal(selector)
	res, err := m.Eval(ctx, fmt.Sprintf(`(() => {
		const el = document.querySelector(%s);
		if (!el) throw new Error("element not found: " + %s);
		el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
		const r = el.getBoundingClientRect();
		const st = window.getComputedStyle(el);
		if (r.width <= 0 || r.height <= 0 || st.visibility === "hidden" || st.display === "none") {
			throw new Error("element is not visible: " + %s);
		}
		return {
			x: r.left + r.width / 2,
			y: r.top + r.height / 2,
			vw: window.innerWidth || 1280,
			vh: window.innerHeight || 800,
			tag: el.tagName.toLowerCase(),
			inputType: (el.getAttribute("type") || "").toLowerCase(),
			contentEditable: !!el.isContentEditable,
			label: (el.innerText || el.value || el.getAttribute("aria-label") || el.getAttribute("placeholder") || "").trim().slice(0, 120)
		};
	})()`, string(selJSON), string(selJSON), string(selJSON)))
	if err != nil {
		return nil, err
	}
	raw, ok := res.(map[string]any)
	if !ok {
		return nil, errors.New("failed to compute element coordinates")
	}
	toFloat := func(v any) float64 {
		if f, ok := v.(float64); ok {
			return f
		}
		return 0
	}
	vw := int(toFloat(raw["vw"]))
	vh := int(toFloat(raw["vh"]))
	if vw <= 0 {
		vw = 1280
	}
	if vh <= 0 {
		vh = 800
	}
	tag, _ := raw["tag"].(string)
	inputType, _ := raw["inputType"].(string)
	label, _ := raw["label"].(string)
	contentEditable, _ := raw["contentEditable"].(bool)
	return &elementRectInfo{
		X:               toFloat(raw["x"]),
		Y:               toFloat(raw["y"]),
		VW:              vw,
		VH:              vh,
		Tag:             tag,
		InputType:       inputType,
		Label:           label,
		ContentEditable: contentEditable,
	}, nil
}

// withCDPConn opens a short-lived CDP WebSocket to the active page target.
func (m *liveBrowserManager) withCDPConn(ctx context.Context, fn func(send func(id int, method string, params map[string]any) (json.RawMessage, error)) error) error {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
	}
	cdpURL := m.CDPURL()
	if cdpURL == "" {
		return errors.New("live browser is not running")
	}
	target, err := fetchCDPPageTarget(ctx, cdpURL)
	if err != nil {
		return err
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, target.WebSocketDebuggerURL, nil)
	if err != nil {
		return err
	}
	defer conn.Close()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetWriteDeadline(deadline)
		_ = conn.SetReadDeadline(deadline)
	}
	send := func(id int, method string, params map[string]any) (json.RawMessage, error) {
		if params == nil {
			params = map[string]any{}
		}
		if err := conn.WriteJSON(map[string]any{
			"id":     id,
			"method": method,
			"params": params,
		}); err != nil {
			return nil, err
		}
		for {
			_, payload, err := conn.ReadMessage()
			if err != nil {
				return nil, err
			}
			var resp struct {
				ID     int             `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(payload, &resp) != nil || resp.ID != id {
				continue
			}
			if resp.Error != nil {
				return nil, fmt.Errorf("cdp %s (%d): %s", method, resp.Error.Code, resp.Error.Message)
			}
			return resp.Result, nil
		}
	}
	return fn(send)
}

func (m *liveBrowserManager) moveMouseSmooth(ctx context.Context, send func(int, string, map[string]any) (json.RawMessage, error), startID int, targetX, targetY float64, vw, vh int, label string) (int, error) {
	startX, startY := m.lastCursorPos()
	const steps = 6
	id := startID
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		// Ease-out quadratic for a more natural pointer deceleration.
		ease := 1 - (1-t)*(1-t)
		x := startX + (targetX-startX)*ease
		y := startY + (targetY-startY)*ease
		if _, err := send(id, "Input.dispatchMouseEvent", map[string]any{
			"type": "mouseMoved",
			"x":    x,
			"y":    y,
		}); err != nil {
			return id, err
		}
		id++
		m.emitCursor(liveCursorEvent{X: x, Y: y, VW: vw, VH: vh, Action: "move", Label: label})
		if i < steps {
			select {
			case <-ctx.Done():
				return id, ctx.Err()
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	return id, nil
}

func cursorLabel(verb, target string) string {
	target = strings.TrimSpace(target)
	if len(target) > 28 {
		target = target[:28] + "…"
	}
	if target == "" {
		return verb
	}
	return verb + " “" + target + "”"
}

func isTypableElement(tag, inputType string) bool {
	if tag == "textarea" {
		return true
	}
	if tag != "input" {
		return false
	}
	switch inputType {
	case "", "text", "search", "email", "url", "tel", "password", "number":
		return true
	default:
		return false
	}
}

func (m *liveBrowserManager) Click(ctx context.Context, selector string) (any, error) {
	m.actionMu.Lock()
	defer m.actionMu.Unlock()

	info, err := m.elementCenter(ctx, selector)
	if err != nil {
		return nil, err
	}
	clickLbl := cursorLabel("Click", info.Label)
	if err := m.withCDPConn(ctx, func(send func(int, string, map[string]any) (json.RawMessage, error)) error {
		id, err := m.moveMouseSmooth(ctx, send, 1, info.X, info.Y, info.VW, info.VH, clickLbl)
		if err != nil {
			return err
		}
		m.emitCursor(liveCursorEvent{X: info.X, Y: info.Y, VW: info.VW, VH: info.VH, Action: "click", Label: clickLbl})
		if _, err := send(id, "Input.dispatchMouseEvent", map[string]any{
			"type":       "mousePressed",
			"x":          info.X,
			"y":          info.Y,
			"button":     "left",
			"clickCount": 1,
		}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
		_, err = send(id+1, "Input.dispatchMouseEvent", map[string]any{
			"type":       "mouseReleased",
			"x":          info.X,
			"y":          info.Y,
			"button":     "left",
			"clickCount": 1,
		})
		return err
	}); err != nil {
		return nil, err
	}
	return map[string]any{"clicked": true, "tag": info.Tag, "text": info.Label}, nil
}

func (m *liveBrowserManager) Fill(ctx context.Context, selector, value string) (any, error) {
	m.actionMu.Lock()
	defer m.actionMu.Unlock()

	selJSON, _ := json.Marshal(selector)
	valJSON, _ := json.Marshal(value)
	info, infoErr := m.elementCenter(ctx, selector)
	if infoErr == nil {
		runes := []rune(value)
		canType := (isTypableElement(info.Tag, info.InputType) || info.ContentEditable) && len(runes) > 0 && len(runes) <= 120
		typeLbl := cursorLabel("Type", value)
		if info.InputType == "password" {
			typeLbl = "Typing password…"
		}
		err := m.withCDPConn(ctx, func(send func(int, string, map[string]any) (json.RawMessage, error)) error {
			id, err := m.moveMouseSmooth(ctx, send, 1, info.X, info.Y, info.VW, info.VH, cursorLabel("Focus", info.Label))
			if err != nil {
				return err
			}
			m.emitCursor(liveCursorEvent{X: info.X, Y: info.Y, VW: info.VW, VH: info.VH, Action: "click", Label: cursorLabel("Focus", info.Label)})
			if _, err := send(id, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": info.X, "y": info.Y, "button": "left", "clickCount": 1}); err != nil {
				return err
			}
			id++
			if _, err := send(id, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": info.X, "y": info.Y, "button": "left", "clickCount": 1}); err != nil {
				return err
			}
			id++
			m.emitCursor(liveCursorEvent{X: info.X, Y: info.Y, VW: info.VW, VH: info.VH, Action: "fill", Label: typeLbl})
			if !canType {
				return nil
			}
			// Clear current value before typing character-by-character on the same CDP connection.
			if _, err := send(id, "Runtime.evaluate", map[string]any{
				"expression": fmt.Sprintf(`(() => {
					const el = document.querySelector(%s);
					if (!el) throw new Error("element not found");
					el.focus();
					if (el.isContentEditable) {
						el.textContent = "";
					} else {
						const proto = el.tagName.toLowerCase() === "textarea" ? window.HTMLTextAreaElement.prototype : window.HTMLInputElement.prototype;
						const setter = proto && Object.getOwnPropertyDescriptor(proto, "value")?.set;
						if (setter) setter.call(el, "");
						else el.value = "";
					}
					el.dispatchEvent(new Event("input", { bubbles: true }));
					return true;
				})()`, string(selJSON)),
				"returnByValue": true,
			}); err != nil {
				return err
			}
			id++
			if _, err := send(id, "Input.insertText", map[string]any{"text": value}); err != nil {
				return err
			}
			id++
			_, _ = send(id, "Runtime.evaluate", map[string]any{
				"expression": fmt.Sprintf(`(() => {
					const el = document.querySelector(%s);
					if (el) el.dispatchEvent(new Event("change", { bubbles: true }));
					return true;
				})()`, string(selJSON)),
				"returnByValue": true,
			})
			return nil
		})
		if err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil && canType {
			return map[string]any{"filled": true, "typed": true, "value": value}, nil
		}
	}
	script := fmt.Sprintf(`(() => {
		const el = document.querySelector(%s);
		if (!el) throw new Error("element not found: " + %s);
		el.scrollIntoView({block: "center", inline: "center", behavior: "instant"});
		if (typeof el.focus === "function") el.focus();
		const tag = el.tagName.toLowerCase();
		const val = %s;
		if (el.isContentEditable) {
			el.textContent = val;
			el.dispatchEvent(new Event("input", { bubbles: true }));
			el.dispatchEvent(new Event("change", { bubbles: true }));
			return { filled: true, value: el.textContent };
		}
		if (tag === "input" && (el.type === "checkbox" || el.type === "radio")) {
			el.checked = val === "true" || val === "1" || val === "on";
			el.dispatchEvent(new Event("input", { bubbles: true }));
			el.dispatchEvent(new Event("change", { bubbles: true }));
			return { filled: true, checked: el.checked };
		}
		const proto = tag === "textarea" ? window.HTMLTextAreaElement.prototype : (tag === "select" ? window.HTMLSelectElement.prototype : window.HTMLInputElement.prototype);
		const setter = proto && Object.getOwnPropertyDescriptor(proto, "value")?.set;
		if (setter) setter.call(el, val);
		else el.value = val;
		el.dispatchEvent(new Event("input", { bubbles: true }));
		el.dispatchEvent(new Event("change", { bubbles: true }));
		return { filled: true, value: el.value };
	})()`, string(selJSON), string(selJSON), string(valJSON))
	return m.Eval(ctx, script)
}

func (m *liveBrowserManager) Snapshot(ctx context.Context) (any, error) {
	m.actionMu.Lock()
	defer m.actionMu.Unlock()

	script := `(() => {
		const cssPath = (el) => {
			if (el.id) return "#" + CSS.escape(el.id);
			const name = el.getAttribute("name");
			if (name) return el.tagName.toLowerCase() + '[name="' + name.replace(/"/g, '\\"') + '"]';
			const aria = el.getAttribute("aria-label");
			if (aria) return el.tagName.toLowerCase() + '[aria-label="' + aria.replace(/"/g, '\\"') + '"]';
			const parts = [];
			let cur = el;
			while (cur && cur.nodeType === 1 && parts.length < 4) {
				let seg = cur.tagName.toLowerCase();
				if (cur.parentElement) {
					const siblings = Array.from(cur.parentElement.children).filter(c => c.tagName === cur.tagName);
					if (siblings.length > 1) seg += ":nth-of-type(" + (siblings.indexOf(cur) + 1) + ")";
				}
				parts.unshift(seg);
				cur = cur.parentElement;
			}
			return parts.join(" > ");
		};
		const items = Array.from(document.querySelectorAll('input, textarea, select, button, a[href], [role="button"]'))
			.filter(el => {
				const r = el.getBoundingClientRect();
				const st = window.getComputedStyle(el);
				return r.width > 0 && r.height > 0 && st.visibility !== "hidden" && st.display !== "none";
			})
			.slice(0, 80)
			.map(el => ({
				selector: cssPath(el),
				tag: el.tagName.toLowerCase(),
				type: el.getAttribute("type") || "",
				label: (el.getAttribute("aria-label") || el.getAttribute("placeholder") || el.innerText || "").trim().slice(0, 80),
				value: "value" in el && el.type !== "password" ? String(el.value || "").slice(0, 80) : ""
			}));
		return {
			url: location.href,
			title: document.title,
			text: (document.body?.innerText || "").trim().slice(0, 2000),
			elements: items
		};
	})()`
	return m.Eval(ctx, script)
}

func (m *liveBrowserManager) WaitFor(ctx context.Context, selector, text string, timeoutMs int) (any, error) {
	if timeoutMs <= 0 {
		timeoutMs = 5000
	}
	if timeoutMs > 30000 {
		timeoutMs = 30000
	}
	deadline := time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeoutMs+2000)*time.Millisecond)
		defer cancel()
	}
	selJSON, _ := json.Marshal(selector)
	txtJSON, _ := json.Marshal(text)
	checkScript := fmt.Sprintf(`(() => {
		const sel = %s;
		const txt = %s;
		if (sel && !document.querySelector(sel)) return false;
		if (txt && !(document.body?.innerText || "").includes(txt)) return false;
		return true;
	})()`, string(selJSON), string(txtJSON))

	var found bool
	err := m.withCDPConn(ctx, func(send func(int, string, map[string]any) (json.RawMessage, error)) error {
		id := 1
		for {
			res, err := send(id, "Runtime.evaluate", map[string]any{
				"expression":    checkScript,
				"returnByValue": true,
			})
			id++
			if err == nil {
				var parsed struct {
					Result struct {
						Value any `json:"value"`
					} `json:"result"`
				}
				if json.Unmarshal(res, &parsed) == nil {
					if ok, isBool := parsed.Result.Value.(bool); isBool && ok {
						found = true
						return nil
					}
				}
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("timeout waiting for selector=%q text=%q", selector, text)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
	})
	if err != nil {
		return nil, err
	}
	if found {
		return map[string]any{"found": true, "selector": selector, "text": text}, nil
	}
	return nil, fmt.Errorf("timeout waiting for selector=%q text=%q", selector, text)
}

func (m *liveBrowserManager) Hover(ctx context.Context, selector string) (any, error) {
	m.actionMu.Lock()
	defer m.actionMu.Unlock()

	info, err := m.elementCenter(ctx, selector)
	if err != nil {
		return nil, err
	}
	if err := m.withCDPConn(ctx, func(send func(int, string, map[string]any) (json.RawMessage, error)) error {
		_, err := m.moveMouseSmooth(ctx, send, 1, info.X, info.Y, info.VW, info.VH, cursorLabel("Hover", info.Label))
		return err
	}); err != nil {
		return nil, err
	}
	return map[string]any{"hovered": true, "selector": selector}, nil
}

func (m *liveBrowserManager) Scroll(ctx context.Context, selector string, deltaX, deltaY float64) (any, error) {
	m.actionMu.Lock()
	defer m.actionMu.Unlock()

	if selector != "" {
		selJSON, _ := json.Marshal(selector)
		res, err := m.Eval(ctx, fmt.Sprintf(`(() => {
			const el = document.querySelector(%s);
			if (!el) throw new Error("element not found: " + %s);
			el.scrollIntoView({block: "center", inline: "center", behavior: "instant"});
			const r = el.getBoundingClientRect();
			return { scrolled: true, selector: %s, x: r.left + r.width / 2, y: r.top + r.height / 2, vw: window.innerWidth || 1280, vh: window.innerHeight || 800 };
		})()`, string(selJSON), string(selJSON), string(selJSON)))
		if err == nil {
			if raw, ok := res.(map[string]any); ok {
				toFloat := func(v any) float64 {
					if f, ok := v.(float64); ok {
						return f
					}
					return 0
				}
				vw, vh := int(toFloat(raw["vw"])), int(toFloat(raw["vh"]))
				if vw <= 0 {
					vw = 1280
				}
				if vh <= 0 {
					vh = 800
				}
				m.emitCursor(liveCursorEvent{X: toFloat(raw["x"]), Y: toFloat(raw["y"]), VW: vw, VH: vh, Action: "scroll", Label: "Scrolling…"})
			}
		}
		return res, err
	}
	if deltaY == 0 && deltaX == 0 {
		deltaY = 400
	}
	vw, vh := m.lastViewport()
	cx, cy := m.lastCursorPos()
	if cx < 1 || cx >= float64(vw) {
		cx = float64(vw) / 2
	}
	if cy < 1 || cy >= float64(vh) {
		cy = float64(vh) / 2
	}
	m.emitCursor(liveCursorEvent{X: cx, Y: cy, VW: vw, VH: vh, Action: "scroll", Label: "Scrolling…"})
	// Dispatch a real mouseWheel event at the cursor so inner overflow containers
	// (like dashboard panes) scroll just like a user, not only window.scrollBy.
	if _, err := m.callCDP(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type":   "mouseWheel",
		"x":      cx,
		"y":      cy,
		"deltaX": deltaX,
		"deltaY": deltaY,
	}); err != nil {
		return nil, err
	}
	return map[string]any{"scrolled": true, "x": cx, "y": cy, "deltaX": deltaX, "deltaY": deltaY}, nil
}

func clampViewport(width, height int) (int, int) {
	if width < 160 {
		width = 160
	} else if width > 3840 {
		width = 3840
	}
	if height < 160 {
		height = 160
	} else if height > 2160 {
		height = 2160
	}
	return width, height
}

func (m *liveBrowserManager) SetViewport(ctx context.Context, width, height int) error {
	m.actionMu.Lock()
	defer m.actionMu.Unlock()

	if width <= 0 || height <= 0 {
		return errors.New("width and height must be positive")
	}
	width, height = clampViewport(width, height)
	_, err := m.callCDP(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             width,
		"height":            height,
		"deviceScaleFactor": 1,
		"mobile":            width < 500,
	})
	if err == nil {
		m.mu.Lock()
		m.cursorVW = width
		m.cursorVH = height
		m.mu.Unlock()
	}
	return err
}

func (m *liveBrowserManager) Navigate(ctx context.Context, rawURL string) error {
	m.actionMu.Lock()
	defer m.actionMu.Unlock()

	targetURL := normalizeLiveURL(rawURL)
	if targetURL == "" {
		return errors.New("invalid URL (use http:// or https://)")
	}
	res, err := m.callCDP(ctx, "Page.navigate", map[string]any{
		"url": targetURL,
	})
	if err != nil {
		return err
	}
	var parsed struct {
		ErrorText string `json:"errorText"`
	}
	if err := json.Unmarshal(res, &parsed); err != nil {
		return err
	}
	if parsed.ErrorText != "" {
		return fmt.Errorf("navigation failed: %s", parsed.ErrorText)
	}

	m.mu.Lock()
	m.currentURL = targetURL
	m.mu.Unlock()

	// Briefly wait until the new document starts/finishes DOM parsing so immediate snapshot/click calls don't see an empty page.
	waitCtx, waitCancel := context.WithTimeout(ctx, 4*time.Second)
	defer waitCancel()
	_ = m.withCDPConn(waitCtx, func(send func(int, string, map[string]any) (json.RawMessage, error)) error {
		id := 1
		deadline := time.Now().Add(3500 * time.Millisecond)
		for {
			res, err := send(id, "Runtime.evaluate", map[string]any{
				"expression":    `document.readyState === "interactive" || document.readyState === "complete"`,
				"returnByValue": true,
			})
			id++
			if err == nil {
				var state struct {
					Result struct {
						Value bool `json:"value"`
					} `json:"result"`
				}
				if json.Unmarshal(res, &state) == nil && state.Result.Value {
					return nil
				}
			}
			if time.Now().After(deadline) {
				return nil
			}
			select {
			case <-waitCtx.Done():
				return waitCtx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
	return nil
}

// rewriteBrowserMCPForLive points Playwright / Chrome DevTools MCP servers at
// LiteCode's managed headless Chromium CDP endpoint so agent actions appear
// live in the built-in browser panel.
func rewriteBrowserMCPForLive(servers []pty.MCPServer, cdpURL string) []pty.MCPServer {
	if cdpURL == "" || len(servers) == 0 {
		return servers
	}
	out := make([]pty.MCPServer, len(servers))
	copy(out, servers)
	for i := range out {
		joined := strings.ToLower(strings.Join(out[i].Args, " "))
		name := strings.ToLower(out[i].Name)
		if strings.Contains(joined, "@playwright/mcp") || name == "playwright" {
			args := make([]string, 0, len(out[i].Args)+2)
			skipNext := false
			for _, a := range out[i].Args {
				if skipNext {
					skipNext = false
					continue
				}
				if a == "--headless" {
					continue
				}
				if a == "--cdp-endpoint" {
					skipNext = true
					continue
				}
				if strings.HasPrefix(a, "--cdp-endpoint=") {
					continue
				}
				args = append(args, a)
			}
			args = append(args, "--cdp-endpoint", cdpURL)
			out[i].Args = args
		} else if strings.Contains(joined, "chrome-devtools-mcp") || name == "chrome-devtools" {
			hasEndpoint := false
			for _, a := range out[i].Args {
				if a == "--browserUrl" || strings.HasPrefix(a, "--browserUrl=") ||
					a == "--browser-url" || strings.HasPrefix(a, "--browser-url=") {
					hasEndpoint = true
					break
				}
			}
			if !hasEndpoint {
				args := make([]string, 0, len(out[i].Args)+2)
				args = append(args, out[i].Args...)
				args = append(args, "--browserUrl", cdpURL)
				out[i].Args = args
			}
		}
	}
	return out
}

func (s *Server) handleLiveBrowserStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.liveBrowser.Status())
}

func (s *Server) handleLiveBrowserStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	_ = decodeJSON(w, r, &req)
	st, err := s.liveBrowser.Start(req.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleLiveBrowserStop(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.liveBrowser.Stop())
}

func (s *Server) handleLiveBrowserNavigate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if err := s.liveBrowser.Navigate(r.Context(), req.URL); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.liveBrowser.Status())
}

type liveStreamMessage struct {
	Type    string  `json:"type"`
	Data    string  `json:"data,omitempty"`
	URL     string  `json:"url,omitempty"`
	Message string  `json:"message,omitempty"`
	X       float64 `json:"x,omitempty"`
	Y       float64 `json:"y,omitempty"`
	VW      int     `json:"vw,omitempty"`
	VH      int     `json:"vh,omitempty"`
	Action  string  `json:"action,omitempty"`
	Label   string  `json:"label,omitempty"`
}

func (s *Server) handleLiveBrowserStream(w http.ResponseWriter, r *http.Request) {
	cdpURL := s.liveBrowser.CDPURL()
	if cdpURL == "" {
		writeError(w, http.StatusConflict, "live browser is not running")
		return
	}

	ws, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	target, err := fetchCDPPageTarget(ctx, cdpURL)
	cancel()
	if err != nil {
		_ = ws.WriteJSON(liveStreamMessage{Type: "error", Message: err.Error()})
		return
	}

	dialCtx, dialCancel := context.WithTimeout(r.Context(), 5*time.Second)
	cdpConn, _, err := websocket.DefaultDialer.DialContext(dialCtx, target.WebSocketDebuggerURL, nil)
	dialCancel()
	if err != nil {
		_ = ws.WriteJSON(liveStreamMessage{Type: "error", Message: fmt.Sprintf("failed to attach CDP: %v", err)})
		return
	}
	var cdpWriteMu sync.Mutex
	writeCDP := func(msg map[string]any) error {
		cdpWriteMu.Lock()
		defer cdpWriteMu.Unlock()
		return cdpConn.WriteJSON(msg)
	}
	defer func() {
		_ = writeCDP(map[string]any{"id": 99, "method": "Page.stopScreencast"})
		_ = cdpConn.Close()
	}()

	var wsWriteMu sync.Mutex
	writeWS := func(msg liveStreamMessage) error {
		wsWriteMu.Lock()
		defer wsWriteMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return ws.WriteJSON(msg)
	}

	if err := writeCDP(map[string]any{"id": 1, "method": "Page.enable"}); err != nil {
		_ = writeWS(liveStreamMessage{Type: "error", Message: err.Error()})
		return
	}
	if err := writeCDP(map[string]any{
		"id":     2,
		"method": "Page.startScreencast",
		"params": map[string]any{
			"format":        "jpeg",
			"quality":       65,
			"maxWidth":      1280,
			"maxHeight":     800,
			"everyNthFrame": 1,
		},
	}); err != nil {
		_ = writeWS(liveStreamMessage{Type: "error", Message: err.Error()})
		return
	}

	if target.URL != "" {
		_ = writeWS(liveStreamMessage{Type: "url", URL: target.URL})
	}
	cur := s.liveBrowser.currentCursor()
	_ = writeWS(liveStreamMessage{
		Type:   "cursor",
		X:      cur.X,
		Y:      cur.Y,
		VW:     cur.VW,
		VH:     cur.VH,
		Action: cur.Action,
	})

	cursorCh, unsubscribeCursor := s.liveBrowser.subscribeCursor()
	defer unsubscribeCursor()
	cursorDone := make(chan struct{})
	defer close(cursorDone)
	go func() {
		for {
			select {
			case <-cursorDone:
				return
			case ev, ok := <-cursorCh:
				if !ok {
					return
				}
				if err := writeWS(liveStreamMessage{
					Type:   "cursor",
					X:      ev.X,
					Y:      ev.Y,
					VW:     ev.VW,
					VH:     ev.VH,
					Action: ev.Action,
					Label:  ev.Label,
				}); err != nil {
					return
				}
			}
		}
	}()

	// Forward interactive input & viewport commands from UI to CDP, and detect disconnect.
	done := make(chan struct{})
	go func() {
		defer close(done)
		type liveClientMsg struct {
			Type      string  `json:"type"`
			EventType string  `json:"event_type,omitempty"`
			X         float64 `json:"x,omitempty"`
			Y         float64 `json:"y,omitempty"`
			DeltaX    float64 `json:"delta_x,omitempty"`
			DeltaY    float64 `json:"delta_y,omitempty"`
			Button    string  `json:"button,omitempty"`
			ClickCnt  int     `json:"click_count,omitempty"`
			Key       string  `json:"key,omitempty"`
			Text      string  `json:"text,omitempty"`
			Width     int     `json:"width,omitempty"`
			Height    int     `json:"height,omitempty"`
		}
		var reqID int64 = 100
		for {
			_, payload, err := ws.ReadMessage()
			if err != nil {
				_ = cdpConn.Close()
				return
			}
			var msg liveClientMsg
			if json.Unmarshal(payload, &msg) != nil {
				continue
			}
			reqID++
			switch msg.Type {
			case "mouse":
				evType := msg.EventType
				if evType == "" {
					evType = "mousePressed"
				}
				btn := msg.Button
				if btn == "" {
					btn = "left"
				}
				cnt := msg.ClickCnt
				if cnt <= 0 {
					cnt = 1
				}
				_ = writeCDP(map[string]any{
					"id":     reqID,
					"method": "Input.dispatchMouseEvent",
					"params": map[string]any{
						"type":       evType,
						"x":          msg.X,
						"y":          msg.Y,
						"button":     btn,
						"clickCount": cnt,
					},
				})
			case "wheel":
				_ = writeCDP(map[string]any{
					"id":     reqID,
					"method": "Input.dispatchMouseEvent",
					"params": map[string]any{
						"type":   "mouseWheel",
						"x":      msg.X,
						"y":      msg.Y,
						"deltaX": msg.DeltaX,
						"deltaY": msg.DeltaY,
					},
				})
			case "key":
				if msg.Key == "" {
					continue
				}
				spec, isSpecial := specialKeySpecs[msg.Key]
				for _, kType := range []string{"keyDown", "keyUp"} {
					reqID++
					params := map[string]any{
						"type": kType,
						"key":  msg.Key,
					}
					if isSpecial {
						params["key"] = spec.key
						params["code"] = spec.code
						params["windowsVirtualKeyCode"] = spec.vk
						if kType == "keyDown" && spec.text != "" {
							params["text"] = spec.text
						}
					}
					_ = writeCDP(map[string]any{
						"id":     reqID,
						"method": "Input.dispatchKeyEvent",
						"params": params,
					})
				}
			case "text":
				if msg.Text == "" {
					continue
				}
				_ = writeCDP(map[string]any{
					"id":     reqID,
					"method": "Input.insertText",
					"params": map[string]any{
						"text": msg.Text,
					},
				})
			case "viewport":
				if msg.Width > 0 && msg.Height > 0 {
					cw, ch := clampViewport(msg.Width, msg.Height)
					_ = writeCDP(map[string]any{
						"id":     reqID,
						"method": "Emulation.setDeviceMetricsOverride",
						"params": map[string]any{
							"width":             cw,
							"height":            ch,
							"deviceScaleFactor": 1,
							"mobile":            cw < 500,
						},
					})
					s.liveBrowser.mu.Lock()
					s.liveBrowser.cursorVW = cw
					s.liveBrowser.cursorVH = ch
					s.liveBrowser.mu.Unlock()
				}
			}
		}
	}()

	type cdpEvent struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	type screencastParams struct {
		Data      string `json:"data"`
		SessionID int    `json:"sessionId"`
	}
	type frameNavigatedParams struct {
		Frame struct {
			ParentID string `json:"parentId"`
			URL      string `json:"url"`
		} `json:"frame"`
	}

	for {
		var ev cdpEvent
		if err := cdpConn.ReadJSON(&ev); err != nil {
			select {
			case <-done:
			default:
				_ = writeWS(liveStreamMessage{Type: "stopped"})
			}
			return
		}
		switch ev.Method {
		case "Page.screencastFrame":
			var p screencastParams
			if err := json.Unmarshal(ev.Params, &p); err != nil {
				continue
			}
			_ = writeCDP(map[string]any{
				"id":     3,
				"method": "Page.screencastFrameAck",
				"params": map[string]any{"sessionId": p.SessionID},
			})
			if err := writeWS(liveStreamMessage{
				Type: "frame",
				Data: p.Data,
				URL:  s.liveBrowser.Status().CurrentURL,
			}); err != nil {
				return
			}
		case "Page.frameNavigated":
			var p frameNavigatedParams
			if err := json.Unmarshal(ev.Params, &p); err != nil {
				continue
			}
			if p.Frame.ParentID == "" && p.Frame.URL != "" {
				s.liveBrowser.setCurrentURL(p.Frame.URL)
				_ = writeWS(liveStreamMessage{Type: "url", URL: p.Frame.URL})
			}
		}
	}
}
