package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func TestValidateRemoteHostAndArgs(t *testing.T) {
	h := db.RemoteHost{
		Name:         "Prod VPS",
		Host:         "example.com",
		User:         "ubuntu",
		Port:         2222,
		IdentityFile: "/home/user/.ssh/id_ed25519",
	}
	args, err := buildSSHBaseArgs(h)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"-o BatchMode=yes", "-o ConnectTimeout=8", "-p 2222", "-i /home/user/.ssh/id_ed25519", "-- ubuntu@example.com"} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected %q in args %q", want, joined)
		}
	}

	// Reject flag-like host/user/identity_file to prevent option injection.
	bad := []db.RemoteHost{
		{Name: "bad", Host: "-oProxyCommand=id"},
		{Name: "bad", Host: "example.com", User: "-root"},
		{Name: "bad", Host: "example.com", IdentityFile: "-id"},
		{Name: "bad", Host: "example.com", Port: 70000},
		{Name: "bad\nname", Host: "example.com"},
	}
	for i, tc := range bad {
		if err := validateRemoteHost(&tc); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, tc)
		}
	}
}

func TestShellSingleQuote(t *testing.T) {
	got := shellSingleQuote("it's a $test `cmd`")
	want := `'it'"'"'s a $test ` + "`cmd`'"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestNormalizeRemoteOSArch(t *testing.T) {
	cases := []struct {
		in   string
		os   string
		arch string
	}{
		{"Linux x86_64", "linux", "amd64"},
		{"Linux aarch64", "linux", "arm64"},
		{"Darwin arm64", "darwin", "arm64"},
		{"Darwin x86_64", "darwin", "amd64"},
		{"FreeBSD amd64", "", "amd64"},
	}
	for _, tc := range cases {
		gotOS, gotArch := normalizeRemoteOSArch(tc.in)
		if gotOS != tc.os || gotArch != tc.arch {
			t.Errorf("normalizeRemoteOSArch(%q) = (%q,%q), want (%q,%q)", tc.in, gotOS, gotArch, tc.os, tc.arch)
		}
	}
}

func TestRemoteHostCRUDAndActiveContext(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	srv := New(store, ptyMgr, nil)
	defer srv.Close()

	// Create host
	body := `{"name":"Prod VPS","host":"vps.example.com","user":"deploy","port":2200}`
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:27480/api/remote/hosts", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var created RemoteHostView
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal created: %v", err)
	}
	if created.Active {
		t.Fatalf("expected new host to start inactive")
	}

	// Set active
	actReq := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:27480/api/remote/hosts/active", bytes.NewBufferString(`{"host_id":"`+created.ID+`"}`))
	actReq.RemoteAddr = "127.0.0.1:12345"
	actReq.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, actReq)
	if w.Code != http.StatusOK {
		t.Fatalf("set active status=%d body=%s", w.Code, w.Body.String())
	}

	// In T3 remote-daemon mode, local context prefix stays empty because sessions
	// proxy directly to the remote LiteCode instance.
	if prefix := srv.buildActiveSSHContextPrefix(context.Background()); prefix != "" {
		t.Errorf("expected empty prefix in T3 remote-daemon mode, got %q", prefix)
	}

	// Verify SSH tunnel args bind loopback-only forwarding with ExitOnForwardFailure.
	tArgs, err := buildSSHTunnelArgs(db.RemoteHost{
		Name:       "Prod VPS",
		Host:       "vps.example.com",
		User:       "deploy",
		Port:       2200,
		RemotePort: 27480,
	}, 45678)
	if err != nil {
		t.Fatalf("buildSSHTunnelArgs: %v", err)
	}
	joined := strings.Join(tArgs, " ")
	for _, want := range []string{"-N", "ExitOnForwardFailure=yes", "-L 127.0.0.1:45678:127.0.0.1:27480", "-p 2200", "-- deploy@vps.example.com"} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected %q in tunnel args %q", want, joined)
		}
	}

	// MCP list hosts should include active flag.
	out, isErr := srv.callLiteCodeMCPTool(context.Background(), "", "litecode_ssh_list_hosts", map[string]any{})
	if isErr {
		t.Fatalf("litecode_ssh_list_hosts failed: %+v", out)
	}
	if len(out) == 0 {
		t.Fatalf("expected non-empty MCP output")
	}
	rawText, _ := out[0]["text"].(string)
	var m map[string]any
	if err := json.Unmarshal([]byte(rawText), &m); err != nil {
		t.Fatalf("unmarshal MCP output %q: %v", rawText, err)
	}
	if m["active_host_id"] != created.ID {
		t.Fatalf("unexpected list output: %+v", m)
	}

	// Delete host should clear active host id.
	delReq := httptest.NewRequest(http.MethodDelete, "http://127.0.0.1:27480/api/remote/hosts/"+created.ID, nil)
	delReq.RemoteAddr = "127.0.0.1:12345"
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, delReq)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", w.Code, w.Body.String())
	}
	if got := srv.activeRemoteHostID(context.Background()); got != "" {
		t.Fatalf("expected active host cleared after delete, got %q", got)
	}
}

func TestRemoteReverseProxyNoForwardedHeaders(t *testing.T) {
	// Simulate a remote LiteCode server running on 127.0.0.1 with requestGuard + localOnly semantics.
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hasProxyHeaders(r) {
			writeError(w, http.StatusForbidden, "forbidden: non-local request")
			return
		}
		if !isDirectLocalRequest(r) {
			writeError(w, http.StatusForbidden, "forbidden: non-local request")
			return
		}
		gotAuth = r.Header.Get("Authorization")
		writeJSON(w, http.StatusOK, map[string]string{"path": r.URL.Path})
	}))
	defer upstream.Close()

	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	proxy := newRemoteReverseProxy(target, "/api/workspaces", "secret-tok")

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:27480/api/remote/hosts/h1/proxy/api/workspaces", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Origin", "http://127.0.0.1:27480")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("X-Forwarded-For", "10.0.0.1")
	req.Header.Set("X-Forwarded-Host", "evil.example")
	req.Header.Set("Forwarded", "for=10.0.0.1")
	w := httptest.NewRecorder()
	proxy.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from upstream, got %d: %s", w.Code, w.Body.String())
	}
	if gotAuth != "Bearer secret-tok" {
		t.Fatalf("expected Bearer secret-tok, got %q", gotAuth)
	}
}
