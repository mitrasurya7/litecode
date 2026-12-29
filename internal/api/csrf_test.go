package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func newTestCSRFServer(t *testing.T) *Server {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	srv := New(store, pty.NewManager(), nil)
	t.Cleanup(srv.Close)
	return srv
}

func TestSecFetchSiteGuard(t *testing.T) {
	srv := newTestCSRFServer(t)

	for _, tc := range []struct {
		secSite string
		want    int
	}{
		{"cross-site", http.StatusForbidden},
		{"same-site", http.StatusForbidden},
		{"same-origin", http.StatusOK},
		{"none", http.StatusOK},
		{"", http.StatusOK},
	} {
		req := newLocalRequest(http.MethodGet, "/api/health", nil)
		if tc.secSite != "" {
			req.Header.Set("Sec-Fetch-Site", tc.secSite)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("Sec-Fetch-Site=%q: got %d, want %d", tc.secSite, rec.Code, tc.want)
		}
	}
}

func TestTopLevelSPANavigationCrossSiteAllowed(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	spa := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html>ok</html>"))
	})
	srv := New(store, pty.NewManager(), spa)
	t.Cleanup(srv.Close)

	for _, tc := range []struct {
		name    string
		method  string
		path    string
		secSite string
		secMode string
		secDest string
		origin  string
		want    int
	}{
		{"wails redirect GET /", http.MethodGet, "/", "cross-site", "navigate", "document", "", http.StatusOK},
		{"wails redirect HEAD /", http.MethodHead, "/", "cross-site", "navigate", "document", "", http.StatusOK},
		{"iframe blocked", http.MethodGet, "/", "cross-site", "navigate", "iframe", "", http.StatusForbidden},
		{"non-navigate blocked", http.MethodGet, "/", "cross-site", "cors", "empty", "", http.StatusForbidden},
		{"api navigate blocked", http.MethodGet, "/api/health", "cross-site", "navigate", "document", "", http.StatusForbidden},
		{"POST navigate blocked", http.MethodPost, "/", "cross-site", "navigate", "document", "", http.StatusForbidden},
		{"evil origin blocked", http.MethodGet, "/", "cross-site", "navigate", "document", "https://evil.example", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := newLocalRequest(tc.method, tc.path, nil)
			req.Header.Set("Sec-Fetch-Site", tc.secSite)
			req.Header.Set("Sec-Fetch-Mode", tc.secMode)
			req.Header.Set("Sec-Fetch-Dest", tc.secDest)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("%s: got %d, want %d (body=%s)", tc.name, rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestCSRFEndpointWithoutEnforcement(t *testing.T) {
	srv := newTestCSRFServer(t)

	// /api/auth/csrf works even when EnableLoopbackAuth was not called.
	req := newLocalRequest(http.MethodGet, "/api/auth/csrf", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/auth/csrf: got %d, want 200", rec.Code)
	}
	var payload struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || len(payload.CSRFToken) != 64 {
		t.Fatalf("unexpected csrf payload: %s (err=%v)", rec.Body.String(), err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != bootCookieName || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected HttpOnly SameSite=Strict %s cookie, got %+v", bootCookieName, cookies)
	}

	// Without EnableLoopbackAuth, mutating loopback requests remain allowed for test compatibility.
	putReq := newLocalRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"theme":"dark"}`))
	putRec := httptest.NewRecorder()
	srv.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings without EnableLoopbackAuth: got %d, want 200", putRec.Code)
	}
}

func TestLoopbackCSRFAndRuntimeToken(t *testing.T) {
	srv := newTestCSRFServer(t)
	runtimeDir := filepath.Join(t.TempDir(), "runtime")
	if err := srv.EnableLoopbackAuth(runtimeDir); err != nil {
		t.Fatalf("EnableLoopbackAuth: %v", err)
	}

	// 1. runtime.token exists with 0600 permissions.
	tokPath := filepath.Join(runtimeDir, runtimeTokenFilename)
	st, err := os.Stat(tokPath)
	if err != nil {
		t.Fatalf("stat runtime.token: %v", err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("runtime.token mode = %o, want 0600", st.Mode().Perm())
	}
	rawTok, err := os.ReadFile(tokPath)
	if err != nil {
		t.Fatalf("read runtime.token: %v", err)
	}
	localTok := strings.TrimSpace(string(rawTok))
	if len(localTok) != 64 {
		t.Fatalf("unexpected runtime.token length: %d", len(localTok))
	}

	// 2. SPA GET / sets __lc_boot cookie.
	spaReq := newLocalRequest(http.MethodGet, "/", nil)
	spaRec := httptest.NewRecorder()
	srv.ServeHTTP(spaRec, spaReq)
	if spaRec.Code != http.StatusOK {
		t.Fatalf("GET /: got %d", spaRec.Code)
	}
	var bootCookie *http.Cookie
	for _, c := range spaRec.Result().Cookies() {
		if c.Name == bootCookieName {
			bootCookie = c
		}
	}
	if bootCookie == nil || !bootCookie.HttpOnly || bootCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected %s cookie on SPA GET, got %+v", bootCookieName, spaRec.Result().Cookies())
	}

	// 3. Mutating loopback request without CSRF/local token -> 403 {"error":"csrf token required"}.
	noAuthReq := newLocalRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"theme":"dark"}`))
	noAuthRec := httptest.NewRecorder()
	srv.ServeHTTP(noAuthRec, noAuthReq)
	if noAuthRec.Code != http.StatusForbidden || !strings.Contains(noAuthRec.Body.String(), "csrf token required") {
		t.Fatalf("expected 403 csrf token required, got %d: %s", noAuthRec.Code, noAuthRec.Body.String())
	}

	// 4. Fetch CSRF token and retry with cookie + X-LiteCode-CSRF -> 200 OK.
	csrfReq := newLocalRequest(http.MethodGet, "/api/auth/csrf", nil)
	csrfRec := httptest.NewRecorder()
	srv.ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusOK {
		t.Fatalf("GET /api/auth/csrf: got %d", csrfRec.Code)
	}
	var csrfPayload struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.Unmarshal(csrfRec.Body.Bytes(), &csrfPayload)
	csrfCookies := csrfRec.Result().Cookies()
	if len(csrfCookies) == 0 {
		t.Fatal("missing boot cookie from /api/auth/csrf")
	}

	// Cookie alone without header -> 403.
	cookieOnlyReq := newLocalRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"theme":"dark"}`))
	cookieOnlyReq.AddCookie(csrfCookies[0])
	cookieOnlyRec := httptest.NewRecorder()
	srv.ServeHTTP(cookieOnlyRec, cookieOnlyReq)
	if cookieOnlyRec.Code != http.StatusForbidden {
		t.Fatalf("cookie only: got %d, want 403", cookieOnlyRec.Code)
	}

	// Both cookie + X-LiteCode-CSRF -> 200 OK.
	okReq := newLocalRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"theme":"dark"}`))
	okReq.AddCookie(csrfCookies[0])
	okReq.Header.Set(csrfHeaderName, csrfPayload.CSRFToken)
	okRec := httptest.NewRecorder()
	srv.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("cookie + csrf header: got %d: %s", okRec.Code, okRec.Body.String())
	}

	// 5. CLI local runtime token header bypasses CSRF cookie/header.
	cliReq := newLocalRequest(http.MethodPost, "/api/remote/token", bytes.NewBufferString(`{}`))
	cliReq.Header.Set(localTokenHeaderName, localTok)
	cliRec := httptest.NewRecorder()
	srv.ServeHTTP(cliRec, cliReq)
	if cliRec.Code != http.StatusOK {
		t.Fatalf("POST /api/remote/token with local runtime token: got %d: %s", cliRec.Code, cliRec.Body.String())
	}
	var pairing RemotePairingInfo
	_ = json.Unmarshal(cliRec.Body.Bytes(), &pairing)

	// 6. Valid Bearer token on loopback also bypasses CSRF cookie/header.
	bearerReq := newLocalRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"theme":"light"}`))
	bearerReq.Header.Set("Authorization", "Bearer "+pairing.Token)
	bearerRec := httptest.NewRecorder()
	srv.ServeHTTP(bearerRec, bearerReq)
	if bearerRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings with bearer token: got %d: %s", bearerRec.Code, bearerRec.Body.String())
	}

	// 7. /api/mcp/litecode is exempt from CSRF gate (reaches MCP token check -> 401, not 403).
	mcpReq := newLocalRequest(http.MethodPost, "/api/mcp/litecode", bytes.NewBufferString(`{}`))
	mcpRec := httptest.NewRecorder()
	srv.ServeHTTP(mcpRec, mcpReq)
	if mcpRec.Code == http.StatusForbidden {
		t.Fatalf("expected /api/mcp/litecode to be exempt from CSRF 403, got 403: %s", mcpRec.Body.String())
	}
}
