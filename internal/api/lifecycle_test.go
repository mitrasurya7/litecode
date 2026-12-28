package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func newLifecycleTestServer(t *testing.T) (*Server, *httptest.Server, string) {
	t.Helper()
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ptyMgr := pty.NewManager()
	t.Cleanup(ptyMgr.CloseAll)

	apiSrv := New(store, ptyMgr, nil)
	t.Cleanup(apiSrv.Close)

	httpSrv := httptest.NewServer(apiSrv)
	t.Cleanup(httpSrv.Close)

	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/api/lifecycle"
	return apiSrv, httpSrv, wsURL
}

func dialLifecycle(t *testing.T, wsURL string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", wsURL, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestLifecycleAutoExitAfterLastClientCloses(t *testing.T) {
	apiSrv, _, wsURL := newLifecycleTestServer(t)

	exited := make(chan struct{}, 1)
	apiSrv.EnableAutoExit(60*time.Millisecond, 2*time.Second, func() {
		exited <- struct{}{}
	})

	conn := dialLifecycle(t, wsURL)
	_ = conn.Close()

	select {
	case <-exited:
	case <-time.After(1 * time.Second):
		t.Fatal("expected auto-exit callback after last client closed")
	}
}

func TestLifecycleReloadWithinGraceCancelsAutoExit(t *testing.T) {
	apiSrv, _, wsURL := newLifecycleTestServer(t)

	exited := make(chan struct{}, 1)
	apiSrv.EnableAutoExit(180*time.Millisecond, 2*time.Second, func() {
		exited <- struct{}{}
	})

	conn1 := dialLifecycle(t, wsURL)
	_ = conn1.Close()

	// Simulate a fast browser page reload reconnecting within the grace period.
	time.Sleep(40 * time.Millisecond)
	conn2 := dialLifecycle(t, wsURL)

	select {
	case <-exited:
		t.Fatal("auto-exit should be cancelled when a client reconnects within grace period")
	case <-time.After(260 * time.Millisecond):
	}

	// Closing the reloaded window must now trigger auto-exit.
	_ = conn2.Close()
	select {
	case <-exited:
	case <-time.After(1 * time.Second):
		t.Fatal("expected auto-exit callback after reloaded client closed")
	}
}

func TestLifecycleMultipleWindowsStayAliveUntilLastCloses(t *testing.T) {
	apiSrv, _, wsURL := newLifecycleTestServer(t)

	exited := make(chan struct{}, 1)
	apiSrv.EnableAutoExit(60*time.Millisecond, 2*time.Second, func() {
		exited <- struct{}{}
	})

	conn1 := dialLifecycle(t, wsURL)
	conn2 := dialLifecycle(t, wsURL)

	_ = conn1.Close()
	select {
	case <-exited:
		t.Fatal("auto-exit must not trigger while another GUI window is still open")
	case <-time.After(150 * time.Millisecond):
	}

	_ = conn2.Close()
	select {
	case <-exited:
	case <-time.After(1 * time.Second):
		t.Fatal("expected auto-exit callback once all GUI windows closed")
	}
}

func TestLifecycleStartupTimeoutTriggersAutoExit(t *testing.T) {
	apiSrv, _, _ := newLifecycleTestServer(t)

	exited := make(chan struct{}, 1)
	apiSrv.EnableAutoExit(60*time.Millisecond, 80*time.Millisecond, func() {
		exited <- struct{}{}
	})

	select {
	case <-exited:
	case <-time.After(1 * time.Second):
		t.Fatal("expected startup timeout to trigger auto-exit when no client connects")
	}
}

func TestLifecycleCloseCancelsPendingExitAndHealthIdentifiesService(t *testing.T) {
	apiSrv, httpSrv, wsURL := newLifecycleTestServer(t)

	resp, err := http.Get(httpSrv.URL + "/api/health")
	if err != nil {
		t.Fatalf("GET /api/health: %v", err)
	}
	defer resp.Body.Close()
	var health map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if health["status"] != "ok" || health["service"] != "litecode" {
		t.Fatalf("unexpected health payload: %+v", health)
	}

	exited := make(chan struct{}, 1)
	apiSrv.EnableAutoExit(150*time.Millisecond, 2*time.Second, func() {
		exited <- struct{}{}
	})

	conn := dialLifecycle(t, wsURL)
	_ = conn.Close()

	// Explicit server Close should cancel pending exit timer without firing onExit.
	time.Sleep(20 * time.Millisecond)
	apiSrv.Close()

	select {
	case <-exited:
		t.Fatal("expected Server.Close to cancel pending auto-exit callback")
	case <-time.After(220 * time.Millisecond):
	}
}

func TestLifecycleCloseConfirmAndQuitEndpoint(t *testing.T) {
	apiSrv, httpSrv, wsURL := newLifecycleTestServer(t)

	if apiSrv.RequestCloseConfirm(2) {
		t.Fatal("expected RequestCloseConfirm to return false with no connected clients")
	}

	conn := dialLifecycle(t, wsURL)
	if !apiSrv.RequestCloseConfirm(3) {
		t.Fatal("expected RequestCloseConfirm to deliver to connected local client")
	}

	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read close_confirm: %v", err)
	}
	var msg struct {
		Type  string `json:"type"`
		Count int    `json:"count"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("unmarshal close_confirm: %v", err)
	}
	if msg.Type != "close_confirm" || msg.Count != 3 {
		t.Fatalf("unexpected close_confirm payload: %+v", msg)
	}

	// Without a quit handler (headless server), POST /api/app/quit returns 404.
	resp, err := http.Post(httpSrv.URL+"/api/app/quit", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /api/app/quit: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when quit handler unset, got %d", resp.StatusCode)
	}

	quitCalled := make(chan struct{}, 1)
	apiSrv.SetQuitHandler(func() {
		quitCalled <- struct{}{}
	})
	resp, err = http.Post(httpSrv.URL+"/api/app/quit", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /api/app/quit with handler: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 when quit handler set, got %d", resp.StatusCode)
	}
	select {
	case <-quitCalled:
	case <-time.After(time.Second):
		t.Fatal("expected quit handler to be invoked")
	}
}
