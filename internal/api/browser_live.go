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

type liveBrowserManager struct {
	mu         sync.Mutex
	cmd        *exec.Cmd
	profileDir string
	cdpPort    string
	cdpURL     string
	binaryPath string
	currentURL string
	lastErr    string
}

func newLiveBrowserManager() *liveBrowserManager {
	return &liveBrowserManager{}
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

func (m *liveBrowserManager) Start(initialURL string) (liveBrowserStatus, error) {
	m.mu.Lock()
	if m.cmd != nil && m.cdpURL != "" {
		st := liveBrowserStatus{
			Running:    true,
			CDPURL:     m.cdpURL,
			CurrentURL: m.currentURL,
			BinaryPath: m.binaryPath,
		}
		m.mu.Unlock()
		if initialURL != "" && initialURL != "about:blank" {
			if err := m.Navigate(initialURL); err == nil {
				st.CurrentURL = initialURL
			}
		}
		return st, nil
	}
	m.lastErr = ""
	m.mu.Unlock()

	bin := findLiveChromeBinary()
	if bin == "" {
		err := errors.New("no Chrome/Chromium binary found (install Chromium in Settings → MCP Servers)")
		m.mu.Lock()
		m.lastErr = err.Error()
		m.mu.Unlock()
		return m.Status(), err
	}

	profileDir, err := os.MkdirTemp("", "litecode-live-browser-*")
	if err != nil {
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
		_ = os.RemoveAll(profileDir)
		return m.Status(), err
	}

	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(profileDir)
		m.mu.Lock()
		m.lastErr = err.Error()
		m.mu.Unlock()
		return m.Status(), err
	}

	portCh := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			line := scanner.Text()
			if match := devToolsWSRegex.FindStringSubmatch(line); len(match) >= 3 {
				select {
				case portCh <- match[2]:
				default:
				}
			}
		}
	}()

	var port string
	select {
	case port = <-portCh:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = os.RemoveAll(profileDir)
		err := errors.New("timed out waiting for headless Chromium DevTools port")
		m.mu.Lock()
		m.lastErr = err.Error()
		m.mu.Unlock()
		return m.Status(), err
	}

	cdpURL := "http://127.0.0.1:" + port

	m.mu.Lock()
	m.cmd = cmd
	m.profileDir = profileDir
	m.cdpPort = port
	m.cdpURL = cdpURL
	m.binaryPath = bin
	m.currentURL = startURL
	m.lastErr = ""
	st := liveBrowserStatus{
		Running:    true,
		CDPURL:     cdpURL,
		CurrentURL: startURL,
		BinaryPath: bin,
	}
	m.mu.Unlock()

	go func(c *exec.Cmd, dir string) {
		_ = c.Wait()
		m.mu.Lock()
		if m.cmd == c {
			m.cmd = nil
			m.cdpPort = ""
			m.cdpURL = ""
			m.currentURL = ""
			m.profileDir = ""
		}
		m.mu.Unlock()
		_ = os.RemoveAll(dir)
	}(cmd, profileDir)

	return st, nil
}

func (m *liveBrowserManager) setCurrentURL(u string) {
	m.mu.Lock()
	m.currentURL = u
	m.mu.Unlock()
}

func (m *liveBrowserManager) Stop() liveBrowserStatus {
	m.mu.Lock()
	cmd := m.cmd
	dir := m.profileDir
	m.cmd = nil
	m.cdpPort = ""
	m.cdpURL = ""
	m.currentURL = ""
	m.profileDir = ""
	m.lastErr = ""
	m.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if dir != "" {
		go func() {
			time.Sleep(300 * time.Millisecond)
			_ = os.RemoveAll(dir)
		}()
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
	for i := range targets {
		if targets[i].Type == "page" && targets[i].WebSocketDebuggerURL != "" {
			return &targets[i], nil
		}
	}
	return nil, errors.New("no active page target found in headless Chromium")
}

func (m *liveBrowserManager) Navigate(rawURL string) error {
	targetURL := normalizeLiveURL(rawURL)
	if targetURL == "" {
		return errors.New("invalid URL (use http:// or https://)")
	}
	cdpURL := m.CDPURL()
	if cdpURL == "" {
		return errors.New("live browser is not running")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target, err := fetchCDPPageTarget(ctx, cdpURL)
	if err != nil {
		return err
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, target.WebSocketDebuggerURL, nil)
	if err != nil {
		return err
	}
	defer conn.Close()

	msg := map[string]any{
		"id":     1,
		"method": "Page.navigate",
		"params": map[string]any{"url": targetURL},
	}
	if err := conn.WriteJSON(msg); err != nil {
		return err
	}

	m.mu.Lock()
	m.currentURL = targetURL
	m.mu.Unlock()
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
	if err := s.liveBrowser.Navigate(req.URL); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.liveBrowser.Status())
}

type liveStreamMessage struct {
	Type    string `json:"type"`
	Data    string `json:"data,omitempty"`
	URL     string `json:"url,omitempty"`
	Message string `json:"message,omitempty"`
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

	if err := writeCDP(map[string]any{"id": 1, "method": "Page.enable"}); err != nil {
		_ = ws.WriteJSON(liveStreamMessage{Type: "error", Message: err.Error()})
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
		_ = ws.WriteJSON(liveStreamMessage{Type: "error", Message: err.Error()})
		return
	}

	if target.URL != "" {
		_ = ws.WriteJSON(liveStreamMessage{Type: "url", URL: target.URL})
	}

	// Detect client disconnect so we stop screencast promptly.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				_ = cdpConn.Close()
				return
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
				_ = ws.WriteJSON(liveStreamMessage{Type: "stopped"})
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
			_ = ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := ws.WriteJSON(liveStreamMessage{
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
				_ = ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
				_ = ws.WriteJSON(liveStreamMessage{Type: "url", URL: p.Frame.URL})
			}
		}
	}
}
