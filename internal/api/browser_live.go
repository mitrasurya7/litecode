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

type liveBrowserManager struct {
	startMu       sync.Mutex
	mu            sync.Mutex
	cmd           *exec.Cmd
	profileDir    string
	cdpPort       string
	cdpURL        string
	binaryPath    string
	currentURL    string
	lastErr       string
	monitorCancel context.CancelFunc
	consoleLogs   []browserConsoleEntry
	networkErrors []browserNetworkError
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
		err := errors.New("timed out waiting for headless Chromium DevTools port")
		m.mu.Lock()
		m.lastErr = err.Error()
		m.mu.Unlock()
		return m.Status(), err
	}

	cdpURL := "http://127.0.0.1:" + port
	monCtx, monCancel := context.WithCancel(context.Background())

	m.mu.Lock()
	m.cmd = cmd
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

	go func(c *exec.Cmd, cancel context.CancelFunc) {
		_ = c.Wait()
		cancel()
		m.mu.Lock()
		if m.cmd == c {
			m.cmd = nil
			m.cdpPort = ""
			m.cdpURL = ""
			m.currentURL = ""
			m.profileDir = ""
			m.monitorCancel = nil
		}
		m.mu.Unlock()
	}(cmd, monCancel)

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
	cancel := m.monitorCancel
	m.cmd = nil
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
	target, err := fetchCDPPageTarget(ctx, cdpURL)
	if err != nil {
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

	for {
		var ev struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := conn.ReadJSON(&ev); err != nil {
			return
		}
		switch ev.Method {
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
				ErrorText string `json:"errorText"`
			}
			if json.Unmarshal(ev.Params, &p) == nil && p.ErrorText != "" {
				m.appendNetworkError(browserNetworkError{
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
		return parsed.Result.Value, nil
	}
	if parsed.Result.Description != "" {
		return parsed.Result.Description, nil
	}
	return map[string]any{"type": parsed.Result.Type}, nil
}

func (m *liveBrowserManager) PressKey(ctx context.Context, key, selector string) error {
	if selector != "" {
		selJSON, _ := json.Marshal(selector)
		if _, err := m.Eval(ctx, fmt.Sprintf(`(() => { const el = document.querySelector(%s); if (!el) throw new Error("element not found"); el.focus(); return true; })()`, string(selJSON))); err != nil {
			return err
		}
	}
	for _, typ := range []string{"keyDown", "keyUp"} {
		if _, err := m.callCDP(ctx, "Input.dispatchKeyEvent", map[string]any{
			"type": typ,
			"key":  key,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (m *liveBrowserManager) Click(ctx context.Context, selector string) (any, error) {
	selJSON, _ := json.Marshal(selector)
	script := fmt.Sprintf(`(() => {
		const el = document.querySelector(%s);
		if (!el) throw new Error("element not found: " + %s);
		el.scrollIntoView({block: "center", inline: "center"});
		if (typeof el.focus === "function") el.focus();
		el.click();
		return { clicked: true, tag: el.tagName.toLowerCase(), text: (el.innerText || el.value || "").trim().slice(0, 120) };
	})()`, string(selJSON), string(selJSON))
	return m.Eval(ctx, script)
}

func (m *liveBrowserManager) Fill(ctx context.Context, selector, value string) (any, error) {
	selJSON, _ := json.Marshal(selector)
	valJSON, _ := json.Marshal(value)
	script := fmt.Sprintf(`(() => {
		const el = document.querySelector(%s);
		if (!el) throw new Error("element not found: " + %s);
		el.scrollIntoView({block: "center", inline: "center"});
		if (typeof el.focus === "function") el.focus();
		const tag = el.tagName.toLowerCase();
		const val = %s;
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
	selJSON, _ := json.Marshal(selector)
	txtJSON, _ := json.Marshal(text)
	for {
		checkScript := fmt.Sprintf(`(() => {
			const sel = %s;
			const txt = %s;
			if (sel && !document.querySelector(sel)) return false;
			if (txt && !(document.body?.innerText || "").includes(txt)) return false;
			return true;
		})()`, string(selJSON), string(txtJSON))
		res, err := m.Eval(ctx, checkScript)
		if err == nil {
			if ok, isBool := res.(bool); isBool && ok {
				return map[string]any{"found": true, "selector": selector, "text": text}, nil
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timeout waiting for selector=%q text=%q", selector, text)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (m *liveBrowserManager) Hover(ctx context.Context, selector string) (any, error) {
	selJSON, _ := json.Marshal(selector)
	res, err := m.Eval(ctx, fmt.Sprintf(`(() => {
		const el = document.querySelector(%s);
		if (!el) throw new Error("element not found: " + %s);
		el.scrollIntoView({block: "center", inline: "center"});
		const r = el.getBoundingClientRect();
		return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
	})()`, string(selJSON), string(selJSON)))
	if err != nil {
		return nil, err
	}
	coords, ok := res.(map[string]any)
	if !ok {
		return nil, errors.New("failed to compute element coordinates")
	}
	if _, err := m.callCDP(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved",
		"x":    coords["x"],
		"y":    coords["y"],
	}); err != nil {
		return nil, err
	}
	return map[string]any{"hovered": true, "selector": selector}, nil
}

func (m *liveBrowserManager) Scroll(ctx context.Context, selector string, deltaX, deltaY float64) (any, error) {
	if selector != "" {
		selJSON, _ := json.Marshal(selector)
		return m.Eval(ctx, fmt.Sprintf(`(() => {
			const el = document.querySelector(%s);
			if (!el) throw new Error("element not found: " + %s);
			el.scrollIntoView({block: "center", inline: "center"});
			return { scrolled: true, selector: %s };
		})()`, string(selJSON), string(selJSON), string(selJSON)))
	}
	if deltaY == 0 && deltaX == 0 {
		deltaY = 400
	}
	return m.Eval(ctx, fmt.Sprintf(`(() => {
		window.scrollBy(%v, %v);
		return { scrolled: true, x: window.scrollX, y: window.scrollY };
	})()`, deltaX, deltaY))
}

func (m *liveBrowserManager) SetViewport(ctx context.Context, width, height int) error {
	if width <= 0 || height <= 0 {
		return errors.New("width and height must be positive")
	}
	_, err := m.callCDP(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             width,
		"height":            height,
		"deviceScaleFactor": 1,
		"mobile":            width < 500,
	})
	return err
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
				for _, kType := range []string{"keyDown", "keyUp"} {
					reqID++
					_ = writeCDP(map[string]any{
						"id":     reqID,
						"method": "Input.dispatchKeyEvent",
						"params": map[string]any{
							"type": kType,
							"key":  msg.Key,
						},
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
					_ = writeCDP(map[string]any{
						"id":     reqID,
						"method": "Emulation.setDeviceMetricsOverride",
						"params": map[string]any{
							"width":             msg.Width,
							"height":            msg.Height,
							"deviceScaleFactor": 1,
							"mobile":            msg.Width < 500,
						},
					})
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
