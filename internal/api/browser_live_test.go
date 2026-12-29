package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gorilla/websocket"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func TestRewriteBrowserMCPForLive(t *testing.T) {
	in := []pty.MCPServer{
		{
			Name: "playwright",
			Args: []string{"-y", "@playwright/mcp@latest", "--headless"},
		},
		{
			Name: "chrome-devtools",
			Args: []string{"-y", "chrome-devtools-mcp@latest"},
		},
		{
			Name: "other",
			Args: []string{"-y", "some-other-mcp"},
		},
	}

	got := rewriteBrowserMCPForLive(in, "http://127.0.0.1:9222")

	wantPW := []string{"-y", "@playwright/mcp@latest", "--cdp-endpoint", "http://127.0.0.1:9222"}
	if !reflect.DeepEqual(got[0].Args, wantPW) {
		t.Fatalf("playwright args = %v, want %v", got[0].Args, wantPW)
	}
	wantCD := []string{"-y", "chrome-devtools-mcp@latest", "--browserUrl", "http://127.0.0.1:9222"}
	if !reflect.DeepEqual(got[1].Args, wantCD) {
		t.Fatalf("chrome-devtools args = %v, want %v", got[1].Args, wantCD)
	}
	if !reflect.DeepEqual(got[2].Args, in[2].Args) {
		t.Fatalf("other args mutated = %v, want %v", got[2].Args, in[2].Args)
	}

	// Must not mutate input slice args.
	if !reflect.DeepEqual(in[0].Args, []string{"-y", "@playwright/mcp@latest", "--headless"}) {
		t.Fatalf("input playwright args were mutated: %v", in[0].Args)
	}

	// Empty cdpURL leaves servers unchanged.
	unchanged := rewriteBrowserMCPForLive(in, "")
	if !reflect.DeepEqual(unchanged, in) {
		t.Fatalf("empty cdpURL should not modify servers")
	}
}

func TestNormalizeLiveURL(t *testing.T) {
	cases := map[string]string{
		"":                    "about:blank",
		"5174":                "http://localhost:5174",
		":3000":               "http://localhost:3000",
		"localhost:8080/app":  "http://localhost:8080/app",
		"https://example.com": "https://example.com",
		"javascript:alert(1)": "",
	}
	for in, want := range cases {
		if got := normalizeLiveURL(in); got != want {
			t.Errorf("normalizeLiveURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLiveBrowserStatusAndStopIdle(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	srv := New(store, pty.NewManager(), nil)
	t.Cleanup(srv.Close)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/browser/live/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status code = %d, want 200", rec.Code)
	}
	var st liveBrowserStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if st.Running {
		t.Fatalf("expected idle browser to have running=false")
	}

	recStop := httptest.NewRecorder()
	srv.ServeHTTP(recStop, newLocalRequest(http.MethodPost, "/api/browser/live/stop", nil))
	if recStop.Code != http.StatusOK {
		t.Fatalf("stop code = %d, want 200", recStop.Code)
	}
}

func TestLiveBrowserCursorPubSub(t *testing.T) {
	m := newLiveBrowserManager()
	ch, unsub := m.subscribeCursor()
	defer unsub()

	want := liveCursorEvent{X: 120, Y: 240, VW: 1280, VH: 800, Action: "click", Label: "Submit"}
	m.emitCursor(want)

	got, ok := <-ch
	if !ok {
		t.Fatalf("expected cursor event, channel closed")
	}
	if got != want {
		t.Fatalf("got cursor event %+v, want %+v", got, want)
	}
	if x, y := m.lastCursorPos(); x != 120 || y != 240 {
		t.Fatalf("lastCursorPos = (%v,%v), want (120,240)", x, y)
	}
	if vw, vh := m.lastViewport(); vw != 1280 || vh != 800 {
		t.Fatalf("lastViewport = (%d,%d), want (1280,800)", vw, vh)
	}
	m.emitCursor(liveCursorEvent{X: 50, Y: 60, VW: 390, VH: 800, Action: "move"})
	<-ch
	if vw, vh := m.lastViewport(); vw != 390 || vh != 800 {
		t.Fatalf("lastViewport after resize = (%d,%d), want (390,800)", vw, vh)
	}

	unsub()
	// Emitting after unsubscribe must not panic or block.
	m.emitCursor(liveCursorEvent{X: 10, Y: 20, VW: 1280, VH: 800, Action: "move"})
	// Calling unsub twice must be safe.
	unsub()
}

func TestLiveBrowserCursorHelpers(t *testing.T) {
	if !isTypableElement("textarea", "") || !isTypableElement("input", "text") || !isTypableElement("input", "password") {
		t.Fatalf("expected textarea and text/password input to be typable")
	}
	if isTypableElement("select", "") || isTypableElement("input", "checkbox") || isTypableElement("input", "date") {
		t.Fatalf("expected select/checkbox/date not to be typable")
	}
	if got := cursorLabel("Click", "Submit"); got != "Click “Submit”" {
		t.Fatalf("cursorLabel = %q", got)
	}
	if got := cursorLabel("Hover", ""); got != "Hover" {
		t.Fatalf("cursorLabel empty = %q", got)
	}
}

type mockCDPRequest struct {
	ID     int            `json:"id"`
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

func newMockCDPServer(t *testing.T, handler func(req mockCDPRequest) (any, *map[string]any)) (*liveBrowserManager, *atomic.Int32) {
	t.Helper()
	var wsConns atomic.Int32
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json/list":
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]cdpTarget{
				{ID: "page-1", Type: "page", URL: "http://127.0.0.1/", WebSocketDebuggerURL: wsURL},
			})
		case "/ws":
			wsConns.Add(1)
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			for {
				var req mockCDPRequest
				if err := conn.ReadJSON(&req); err != nil {
					return
				}
				res, errObj := handler(req)
				resp := map[string]any{"id": req.ID}
				if errObj != nil {
					resp["error"] = *errObj
				} else {
					resp["result"] = res
				}
				if err := conn.WriteJSON(resp); err != nil {
					return
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	m := newLiveBrowserManager()
	m.mu.Lock()
	m.cmd = &exec.Cmd{}
	m.cdpURL = srv.URL
	m.currentURL = "http://127.0.0.1/initial"
	m.mu.Unlock()
	return m, &wsConns
}

func TestLiveBrowserNavigateMockCDP(t *testing.T) {
	m, _ := newMockCDPServer(t, func(req mockCDPRequest) (any, *map[string]any) {
		if req.Method == "Page.navigate" {
			u, _ := req.Params["url"].(string)
			if strings.Contains(u, "bad.local") {
				return map[string]any{"errorText": "net::ERR_NAME_NOT_RESOLVED"}, nil
			}
			return map[string]any{"frameId": "1"}, nil
		}
		return map[string]any{}, nil
	})

	if err := m.Navigate(context.Background(), "http://example.com/ok"); err != nil {
		t.Fatalf("Navigate success failed: %v", err)
	}
	if got := m.Status().CurrentURL; got != "http://example.com/ok" {
		t.Fatalf("CurrentURL = %q, want %q", got, "http://example.com/ok")
	}

	err := m.Navigate(context.Background(), "http://bad.local/fail")
	if err == nil || !strings.Contains(err.Error(), "ERR_NAME_NOT_RESOLVED") {
		t.Fatalf("expected errorText error, got %v", err)
	}
	if got := m.Status().CurrentURL; got != "http://example.com/ok" {
		t.Fatalf("CurrentURL was overwritten on failed navigate: got %q", got)
	}
}

func TestLiveBrowserPressKeyEnterMockCDP(t *testing.T) {
	var mu sync.Mutex
	var events []map[string]any
	m, _ := newMockCDPServer(t, func(req mockCDPRequest) (any, *map[string]any) {
		if req.Method == "Input.dispatchKeyEvent" {
			cp := make(map[string]any, len(req.Params))
			for k, v := range req.Params {
				cp[k] = v
			}
			mu.Lock()
			events = append(events, cp)
			mu.Unlock()
		}
		return map[string]any{}, nil
	})

	if err := m.PressKey(context.Background(), "Enter", ""); err != nil {
		t.Fatalf("PressKey failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 {
		t.Fatalf("got %d key events, want 2", len(events))
	}
	down, up := events[0], events[1]
	if down["type"] != "keyDown" || down["code"] != "Enter" || down["windowsVirtualKeyCode"] != float64(13) || down["text"] != "\r" {
		t.Fatalf("unexpected keyDown payload: %+v", down)
	}
	if up["type"] != "keyUp" || up["code"] != "Enter" || up["windowsVirtualKeyCode"] != float64(13) {
		t.Fatalf("unexpected keyUp payload: %+v", up)
	}
}

func TestLiveBrowserWaitForReusesSingleWebSocket(t *testing.T) {
	var polls atomic.Int32
	m, wsConns := newMockCDPServer(t, func(req mockCDPRequest) (any, *map[string]any) {
		if req.Method == "Runtime.evaluate" {
			found := polls.Add(1) >= 3
			return map[string]any{
				"result": map[string]any{"type": "boolean", "value": found},
			}, nil
		}
		return map[string]any{}, nil
	})

	res, err := m.WaitFor(context.Background(), "#ready", "", 3000)
	if err != nil {
		t.Fatalf("WaitFor failed: %v", err)
	}
	if mRes, ok := res.(map[string]any); !ok || mRes["found"] != true {
		t.Fatalf("unexpected WaitFor result: %+v", res)
	}
	if got := polls.Load(); got != 3 {
		t.Fatalf("polls = %d, want 3", got)
	}
	if got := wsConns.Load(); got != 1 {
		t.Fatalf("wsConns = %d, want 1", got)
	}
}

func TestLiveBrowserEvalTruncatesLargeOutput(t *testing.T) {
	big := strings.Repeat("a", maxEvalOutputBytes+500)
	m, _ := newMockCDPServer(t, func(req mockCDPRequest) (any, *map[string]any) {
		return map[string]any{
			"result": map[string]any{"type": "string", "value": big},
		}, nil
	})

	res, err := m.Eval(context.Background(), "big()")
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	s, ok := res.(string)
	if !ok {
		t.Fatalf("expected string result, got %T", res)
	}
	const suffix = "\n... [truncated]"
	if !strings.HasSuffix(s, suffix) {
		t.Fatalf("expected truncated suffix")
	}
	if len(s) != maxEvalOutputBytes+len(suffix) {
		t.Fatalf("len(s) = %d, want %d", len(s), maxEvalOutputBytes+len(suffix))
	}
}

func TestLiveBrowserSetViewportClampAndValidate(t *testing.T) {
	var mu sync.Mutex
	var gotW, gotH float64
	m, _ := newMockCDPServer(t, func(req mockCDPRequest) (any, *map[string]any) {
		if req.Method == "Emulation.setDeviceMetricsOverride" {
			mu.Lock()
			gotW, _ = req.Params["width"].(float64)
			gotH, _ = req.Params["height"].(float64)
			mu.Unlock()
		}
		return map[string]any{}, nil
	})

	if err := m.SetViewport(context.Background(), 0, 800); err == nil {
		t.Fatalf("expected error for non-positive width")
	}
	if err := m.SetViewport(context.Background(), 50, 9999); err != nil {
		t.Fatalf("SetViewport clamp failed: %v", err)
	}
	mu.Lock()
	w, h := gotW, gotH
	mu.Unlock()
	if w != 160 || h != 2160 {
		t.Fatalf("clamped viewport = (%v, %v), want (160, 2160)", w, h)
	}
	if vw, vh := m.lastViewport(); vw != 160 || vh != 2160 {
		t.Fatalf("lastViewport = (%d, %d), want (160, 2160)", vw, vh)
	}
}
