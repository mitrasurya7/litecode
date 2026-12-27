package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func newTestRemoteServer(t *testing.T) (*Server, *db.Store) {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	srv := New(store, pty.NewManager(), nil)
	t.Cleanup(srv.Close)
	return srv, store
}

func TestRemoteAuthFlowAndBoundaries(t *testing.T) {
	srv, store := newTestRemoteServer(t)

	// 1. Before enabling remote auth, non-local requests get 403 Forbidden.
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Host = "laptop.tail1234.ts.net"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 before token enabled, got %d", rec.Code)
	}

	// 2. Invalid URL rejected on token generation.
	badBody := bytes.NewBufferString(`{"url":"javascript:alert(1)"}`)
	badReq := newLocalRequest(http.MethodPost, "/api/remote/token", badBody)
	badRec := httptest.NewRecorder()
	srv.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid url, got %d", badRec.Code)
	}

	// 3. Generate token locally with public URL.
	genReq := newLocalRequest(http.MethodPost, "/api/remote/token", bytes.NewBufferString(`{"url":"https://laptop.tail1234.ts.net/"}`))
	genRec := httptest.NewRecorder()
	srv.ServeHTTP(genRec, genReq)
	if genRec.Code != http.StatusOK {
		t.Fatalf("expected 200 generating token, got %d: %s", genRec.Code, genRec.Body.String())
	}
	var info RemotePairingInfo
	if err := json.Unmarshal(genRec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode pairing info: %v", err)
	}
	if !info.Enabled || info.Source != "db" || len(info.Token) != 64 {
		t.Fatalf("unexpected pairing info: %+v", info)
	}
	if info.URL != "https://laptop.tail1234.ts.net" {
		t.Fatalf("expected normalized URL without trailing slash, got %q", info.URL)
	}
	if !strings.Contains(info.QRPayload, info.Token) || !strings.Contains(info.QRPayload, info.URL) {
		t.Fatalf("unexpected qr_payload: %s", info.QRPayload)
	}

	// 4. Remote request without token -> 401 Unauthorized.
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	unauthReq.Host = "laptop.tail1234.ts.net"
	unauthRec := httptest.NewRecorder()
	srv.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", unauthRec.Code)
	}
	if unauthRec.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("expected WWW-Authenticate header on 401")
	}

	// 5. Remote request with wrong token -> 401 Unauthorized.
	wrongReq := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	wrongReq.Host = "laptop.tail1234.ts.net"
	wrongReq.Header.Set("Authorization", "Bearer wrong-token")
	wrongRec := httptest.NewRecorder()
	srv.ServeHTTP(wrongRec, wrongReq)
	if wrongRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong token, got %d", wrongRec.Code)
	}

	// 6. Remote request with valid Bearer token -> 200 OK.
	okReq := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	okReq.Host = "laptop.tail1234.ts.net"
	okReq.Header.Set("Authorization", "Bearer "+info.Token)
	okRec := httptest.NewRecorder()
	srv.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid bearer token, got %d", okRec.Code)
	}

	// 7. Proxied request claiming loopback Host MUST NOT bypass auth.
	proxiedNoAuth := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	proxiedNoAuth.Host = "127.0.0.1:27480"
	proxiedNoAuth.RemoteAddr = "127.0.0.1:54321"
	proxiedNoAuth.Header.Set("X-Forwarded-For", "100.64.0.2")
	proxiedRec := httptest.NewRecorder()
	srv.ServeHTTP(proxiedRec, proxiedNoAuth)
	if proxiedRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for proxied request without token, got %d", proxiedRec.Code)
	}

	// 7b. LAN client spoofing loopback Host MUST NOT bypass auth or access localOnly routes.
	spoofedReq := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	spoofedReq.Host = "127.0.0.1:27480"
	spoofedReq.RemoteAddr = "192.168.1.50:54321"
	spoofedRec := httptest.NewRecorder()
	srv.ServeHTTP(spoofedRec, spoofedReq)
	if spoofedRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for LAN request spoofing loopback Host, got %d", spoofedRec.Code)
	}

	// 7c. LAN client with valid Bearer token is allowed on regular API endpoints.
	lanOKReq := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	lanOKReq.Host = "192.168.1.10:27480"
	lanOKReq.RemoteAddr = "192.168.1.50:54321"
	lanOKReq.Header.Set("Authorization", "Bearer "+info.Token)
	lanOKRec := httptest.NewRecorder()
	srv.ServeHTTP(lanOKRec, lanOKReq)
	if lanOKRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for LAN request with valid bearer token, got %d", lanOKRec.Code)
	}

	// 8. /api/remote/* endpoints MUST remain local-only even with valid remote Bearer token.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/remote/pairing"},
		{http.MethodPost, "/api/remote/token"},
		{http.MethodDelete, "/api/remote/token"},
		{http.MethodPost, "/api/remote/tailscale"},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Host = "laptop.tail1234.ts.net"
		r.Header.Set("Authorization", "Bearer "+info.Token)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s with remote bearer token: got %d, want 403", tc.method, tc.path, w.Code)
		}
	}

	// 9. Generic /api/settings MUST NOT leak or allow overwriting internal "_" keys.
	getSetReq := newLocalRequest(http.MethodGet, "/api/settings", nil)
	getSetRec := httptest.NewRecorder()
	srv.ServeHTTP(getSetRec, getSetReq)
	if getSetRec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings: got %d", getSetRec.Code)
	}
	if strings.Contains(getSetRec.Body.String(), settingRemoteToken) || strings.Contains(getSetRec.Body.String(), info.Token) {
		t.Fatalf("GET /api/settings leaked internal remote token: %s", getSetRec.Body.String())
	}

	putSetReq := newLocalRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"_remote_auth_token":"hijacked"}`))
	putSetRec := httptest.NewRecorder()
	srv.ServeHTTP(putSetRec, putSetReq)
	if putSetRec.Code != http.StatusBadRequest {
		t.Fatalf("PUT /api/settings with internal key: got %d, want 400", putSetRec.Code)
	}

	// 10. Restarting Server reloads persisted token from SQLite automatically.
	restarted := New(store, pty.NewManager(), nil)
	defer restarted.Close()
	okReq2 := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	okReq2.Host = "laptop.tail1234.ts.net"
	okReq2.Header.Set("Authorization", "Bearer "+info.Token)
	okRec2 := httptest.NewRecorder()
	restarted.ServeHTTP(okRec2, okReq2)
	if okRec2.Code != http.StatusOK {
		t.Fatalf("restarted server rejected persisted token: got %d", okRec2.Code)
	}

	// 11. Revoking token via DELETE /api/remote/token immediately disables remote access.
	delReq := newLocalRequest(http.MethodDelete, "/api/remote/token", nil)
	delRec := httptest.NewRecorder()
	srv.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/remote/token: got %d", delRec.Code)
	}
	revokedReq := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	revokedReq.Host = "laptop.tail1234.ts.net"
	revokedReq.Header.Set("Authorization", "Bearer "+info.Token)
	revokedRec := httptest.NewRecorder()
	srv.ServeHTTP(revokedRec, revokedReq)
	if revokedRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after token revocation, got %d", revokedRec.Code)
	}
}

func TestRemoteTokenFlagOverride(t *testing.T) {
	srv, store := newTestRemoteServer(t)
	srv.SetRemoteToken("flag-secret-token")

	// Valid with flag token.
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Host = "laptop.tail1234.ts.net"
	req.Header.Set("Authorization", "Bearer flag-secret-token")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with flag token, got %d", rec.Code)
	}

	// POST / DELETE return 409 Conflict when managed by flag.
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		r := newLocalRequest(method, "/api/remote/token", nil)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != http.StatusConflict {
			t.Fatalf("%s /api/remote/token under flag override: got %d, want 409", method, w.Code)
		}
	}

	// EnsureRemotePairing respects overrideToken without mutating DB token.
	info, err := EnsureRemotePairing(context.Background(), store, "flag-secret-token", "https://my.ts.net")
	if err != nil {
		t.Fatalf("EnsureRemotePairing: %v", err)
	}
	if info.Source != "flag" || info.Token != "flag-secret-token" || info.URL != "https://my.ts.net" {
		t.Fatalf("unexpected pairing info: %+v", info)
	}
}
