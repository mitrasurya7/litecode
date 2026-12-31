package api

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func TestCustomProvidersCRUDAndTest(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	srv := New(store, pty.NewManager(), nil)

	// Mock OpenAI-compatible /models server.
	var gotAuth string
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o-mini"},{"id":"gpt-4.1"}]}`))
	}))
	defer mockAPI.Close()

	// Reject non-http(s) base URL.
	badBody := `{"name":"Bad","base_url":"ftp://example.com","model":"x"}`
	req := newLocalRequest(http.MethodPost, "/api/custom-providers", strings.NewReader(badBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad base_url, got %d: %s", rec.Code, rec.Body.String())
	}

	// Create valid provider with secret API key.
	secret := "sk-super-secret-1234"
	createBody, _ := json.Marshal(map[string]string{
		"name":     "Local Mock",
		"base_url": mockAPI.URL + "/v1/",
		"api_key":  secret,
		"model":    "gpt-4o-mini",
	})
	req = newLocalRequest(http.MethodPost, "/api/custom-providers", bytes.NewReader(createBody))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("raw api_key leaked in create response: %s", rec.Body.String())
	}
	var created customProviderView
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal created: %v", err)
	}
	if !created.HasAPIKey || created.APIKeyHint != "sk-••••1234" {
		t.Fatalf("unexpected api key view: %+v", created)
	}
	if created.Category != "custom" {
		t.Fatalf("expected default category 'custom', got %q", created.Category)
	}
	if strings.HasSuffix(created.BaseURL, "/") {
		t.Fatalf("expected trailing slash trimmed, got %q", created.BaseURL)
	}

	// Reject invalid category.
	badCatBody := `{"name":"BadCat","base_url":"https://example.com/v1","category":"unknown"}`
	req = newLocalRequest(http.MethodPost, "/api/custom-providers", strings.NewReader(badCatBody))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid category, got %d: %s", rec.Code, rec.Body.String())
	}

	// Update category to 'other' while keeping existing API key.
	updateBody, _ := json.Marshal(map[string]string{
		"name":     "Local Mock",
		"base_url": mockAPI.URL + "/v1",
		"category": "other",
	})
	req = newLocalRequest(http.MethodPut, "/api/custom-providers/"+created.ID, bytes.NewReader(updateBody))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on update, got %d: %s", rec.Code, rec.Body.String())
	}
	var updated customProviderView
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal updated: %v", err)
	}
	if updated.Category != "other" || !updated.HasAPIKey {
		t.Fatalf("expected category 'other' and preserved api key, got %+v", updated)
	}

	// Test endpoint connection.
	req = newLocalRequest(http.MethodPost, "/api/custom-providers/"+created.ID+"/test", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on test, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotAuth != "Bearer "+secret {
		t.Fatalf("expected Bearer auth header, got %q", gotAuth)
	}
	var testRes struct {
		OK     bool     `json:"ok"`
		Models []string `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &testRes); err != nil {
		t.Fatalf("unmarshal test result: %v", err)
	}
	if !testRes.OK || len(testRes.Models) != 2 {
		t.Fatalf("unexpected test result: %+v", testRes)
	}

	// List must not leak secret.
	req = newLocalRequest(http.MethodGet, "/api/custom-providers", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on list, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("raw api_key leaked in list response: %s", rec.Body.String())
	}

	// Delete provider.
	req = newLocalRequest(http.MethodDelete, "/api/custom-providers/"+created.ID, nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on delete, got %d", rec.Code)
	}

	// Auto-fetch models before saving (using mock server).
	fetchBody, _ := json.Marshal(map[string]string{
		"base_url": mockAPI.URL + "/v1",
		"api_key":  secret,
	})
	req = newLocalRequest(http.MethodPost, "/api/custom-providers/fetch-models", bytes.NewReader(fetchBody))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on fetch-models, got %d: %s", rec.Code, rec.Body.String())
	}
	var fetchRes fetchModelsResult
	if err := json.Unmarshal(rec.Body.Bytes(), &fetchRes); err != nil {
		t.Fatalf("unmarshal fetch-models: %v", err)
	}
	if !fetchRes.OK || len(fetchRes.Models) != 2 || fetchRes.Models[0] != "gpt-4.1" {
		t.Fatalf("unexpected sorted fetch-models result: %+v", fetchRes)
	}
}

func TestProviderInstallMetadataAndValidation(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	srv := New(store, pty.NewManager(), nil)

	// /api/accounts exposes install_cmd for claude, codex, opencode, and omp (not agy).
	req := newLocalRequest(http.MethodGet, "/api/accounts", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/accounts, got %d: %s", rec.Code, rec.Body.String())
	}
	var accRes struct {
		Accounts []ProviderAccount `json:"accounts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &accRes); err != nil {
		t.Fatalf("unmarshal accounts: %v", err)
	}
	byID := map[string]ProviderAccount{}
	for _, a := range accRes.Accounts {
		byID[a.ID] = a
	}
	for _, id := range []string{"claude", "codex", "opencode", "omp"} {
		if byID[id].InstallCmd == "" {
			t.Fatalf("expected install_cmd for %s, got empty", id)
		}
	}
	if byID["agy"].InstallCmd != "" {
		t.Fatalf("expected empty install_cmd for agy, got %q", byID["agy"].InstallCmd)
	}

	// /api/providers exposes dynamic launch metadata (kind, launch_cmd, mark) so UI doesn't hardcode CLI providers.
	req = newLocalRequest(http.MethodGet, "/api/providers", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/providers, got %d: %s", rec.Code, rec.Body.String())
	}
	var provRes struct {
		Providers []ProviderInfo `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &provRes); err != nil {
		t.Fatalf("unmarshal providers: %v", err)
	}
	provByID := map[string]ProviderInfo{}
	for _, p := range provRes.Providers {
		provByID[p.ID] = p
	}
	if provByID["codex"].Kind != "acp" || provByID["codex"].LaunchCmd != "codex app-server --stdio" || provByID["codex"].Mark != "Cx" {
		t.Fatalf("unexpected codex provider info: %+v", provByID["codex"])
	}
	if provByID["claude"].Kind != "acp" || !strings.Contains(provByID["claude"].LaunchCmd, "stream-json") || provByID["claude"].Mark != "Cl" {
		t.Fatalf("unexpected claude provider info: %+v", provByID["claude"])
	}
	if provByID["opencode"].Kind != "acp" || provByID["opencode"].LaunchCmd != "opencode acp" || provByID["opencode"].Mark != "Oc" || provByID["opencode"].Category != "community" {
		t.Fatalf("unexpected opencode provider info: %+v", provByID["opencode"])
	}
	if provByID["omp"].Kind != "acp" || provByID["omp"].LaunchCmd != "omp --mode=acp" || provByID["omp"].Category != "official" {
		t.Fatalf("unexpected omp provider info: %+v", provByID["omp"])
	}
	if byID["agy"].Category != "official" || byID["codex"].Category != "official" || byID["claude"].Category != "official" || byID["opencode"].Category != "community" {
		t.Fatalf("unexpected account categories: %+v", byID)
	}

	// Unknown provider -> 404.
	req = newLocalRequest(http.MethodPost, "/api/accounts/nonexistent/install", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown provider, got %d", rec.Code)
	}

	// Provider without built-in installer (agy) -> 400.
	req = newLocalRequest(http.MethodPost, "/api/accounts/agy/install", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for agy install, got %d", rec.Code)
	}
}

func TestGHStatusEndpoint(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	srv := New(store, pty.NewManager(), nil)

	req := newLocalRequest(http.MethodGet, "/api/gh/status", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/gh/status, got %d: %s", rec.Code, rec.Body.String())
	}
	var res struct {
		Installed     *bool `json:"installed"`
		Authenticated *bool `json:"authenticated"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal gh status: %v", err)
	}
	if res.Installed == nil || res.Authenticated == nil {
		t.Fatalf("expected installed and authenticated booleans, got %s", rec.Body.String())
	}
}

func TestDetectPRProviderAndExtractURL(t *testing.T) {
	cases := []struct {
		remote string
		want   string
	}{
		{"https://github.com/org/repo.git", "github"},
		{"git@github.com:org/repo.git", "github"},
		{"https://gitlab.com/org/repo.git", "gitlab"},
		{"git@gitlab.com:org/repo.git", "gitlab"},
		{"https://gitlab.company.internal/team/service.git", "gitlab"},
		{"ssh://git@gitlab.company.internal:2222/team/service.git", "gitlab"},
		{"", "github"},
	}
	for _, tc := range cases {
		if got := detectPRProvider(tc.remote); got != tc.want {
			t.Errorf("detectPRProvider(%q) = %q, want %q", tc.remote, got, tc.want)
		}
	}

	if got := extractPRURL("https://github.com/org/repo/pull/42\n"); got != "https://github.com/org/repo/pull/42" {
		t.Errorf("unexpected gh url: %q", got)
	}
	glabOut := "Creating merge request for feat/x into main\n!12 Add GitLab\n  https://gitlab.com/org/repo/-/merge_requests/12\n"
	if got := extractPRURL(glabOut); got != "https://gitlab.com/org/repo/-/merge_requests/12" {
		t.Errorf("unexpected glab url: %q", got)
	}
}

func TestReadCodexModelsCache(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "models_cache.json")
	payload := `{
		"models": [
			{
				"slug": "gpt-6-luna",
				"display_name": "GPT-6-Luna",
				"description": "Fast",
				"visibility": "list",
				"supported_reasoning_levels": [
					{"effort": "low", "description": "Light"},
					{"effort": "xhigh", "description": "Extra"}
				]
			},
			{
				"slug": "gpt-hidden",
				"display_name": "Hidden",
				"visibility": "hide"
			}
		]
	}`
	if err := os.WriteFile(p, []byte(payload), 0o600); err != nil {
		t.Fatalf("write cache: %v", err)
	}
	got := readCodexModelsCache(p)
	if len(got) != 2 {
		t.Fatalf("expected 2 visible model variants, got %d: %+v", len(got), got)
	}
	if got[0].ID != "gpt-6-luna::low" || got[0].Name != "GPT-6-Luna (Low)" {
		t.Fatalf("unexpected first option: %+v", got[0])
	}
	if got[1].ID != "gpt-6-luna::xhigh" || got[1].Name != "GPT-6-Luna (XHigh)" {
		t.Fatalf("unexpected second option: %+v", got[1])
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func execTestSQLite(t *testing.T, dbPath string, stmts ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", dbPath, err)
	}
	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite %s: %v", dbPath, err)
	}
	defer conn.Close()
	for _, stmt := range stmts {
		if _, err := conn.Exec(stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}
}

func TestProviderAuthDetectionIgnoresNoiseAndDetectsCredentials(t *testing.T) {
	t.Run("claude", func(t *testing.T) {
		dir := t.TempDir()
		if hasClaudeAuth(dir) {
			t.Fatal("empty dir should not be authenticated")
		}
		// Unauthenticated CLI noise created on startup/failed login.
		writeTestFile(t, filepath.Join(dir, ".claude", ".last-cleanup"), "1798358400")
		writeTestFile(t, filepath.Join(dir, ".claude", "backups", "b1"), "{}")
		writeTestFile(t, filepath.Join(dir, ".claude", "sessions", "s1"), "")
		writeTestFile(t, filepath.Join(dir, ".claude", ".credentials.json"), `{}`)
		writeTestFile(t, filepath.Join(dir, ".claude", "settings.json"), `{"permissions":{"allow":[]}}`)
		writeTestFile(t, filepath.Join(dir, ".claude.json"), `{"machineID":"abc","userID":"123"}`)
		if hasClaudeAuth(dir) {
			t.Fatal("claude runtime/noise files should not count as authenticated")
		}

		// OAuth credentials file.
		writeTestFile(t, filepath.Join(dir, ".claude", ".credentials.json"), `{"claudeAiOauth":{"accessToken":"tok"}}`)
		if !hasClaudeAuth(dir) {
			t.Fatal("expected authenticated with .credentials.json token")
		}

		// API key in config.json.
		d2 := t.TempDir()
		writeTestFile(t, filepath.Join(d2, ".claude", "config.json"), `{"primaryApiKey":"sk-ant-123"}`)
		if !hasClaudeAuth(d2) {
			t.Fatal("expected authenticated with primaryApiKey in config.json")
		}

		// oauthAccount in .claude.json.
		d3 := t.TempDir()
		writeTestFile(t, filepath.Join(d3, ".claude.json"), `{"oauthAccount":{"accountUuid":"u-1","emailAddress":"a@b.c"}}`)
		if !hasClaudeAuth(d3) {
			t.Fatal("expected authenticated with oauthAccount in .claude.json")
		}

		// apiKeyHelper in settings.json.
		d4 := t.TempDir()
		writeTestFile(t, filepath.Join(d4, ".claude", "settings.json"), `{"apiKeyHelper":"/usr/bin/key-helper"}`)
		if !hasClaudeAuth(d4) {
			t.Fatal("expected authenticated with apiKeyHelper in settings.json")
		}
	})

	t.Run("codex", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, ".codex", "config.toml"), "model = \"gpt-5\"\n")
		writeTestFile(t, filepath.Join(dir, ".codex", "auth.json"), `{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"tokens":null}`)
		if hasCodexAuth(dir) {
			t.Fatal("codex without token or api key should not be authenticated")
		}
		writeTestFile(t, filepath.Join(dir, ".codex", "auth.json"), `{"auth_mode":"chatgpt","tokens":{"access_token":"jwt"}}`)
		if !hasCodexAuth(dir) {
			t.Fatal("expected codex authenticated with tokens")
		}
		d2 := t.TempDir()
		writeTestFile(t, filepath.Join(d2, ".codex", "auth.json"), `{"OPENAI_API_KEY":"sk-123"}`)
		if !hasCodexAuth(d2) {
			t.Fatal("expected codex authenticated with OPENAI_API_KEY")
		}
	})

	t.Run("opencode", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, ".config", "opencode", "service.json"), `{"port":1234}`)
		dbPath := filepath.Join(dir, ".local", "share", "opencode", "opencode.db")
		execTestSQLite(t, dbPath,
			`PRAGMA journal_mode=WAL;`,
			`CREATE TABLE credential (id TEXT PRIMARY KEY);`,
			`CREATE TABLE account (id TEXT PRIMARY KEY);`,
			`CREATE TABLE control_account (id TEXT PRIMARY KEY);`,
		)
		if hasOpenCodeAuth(dir) {
			t.Fatal("opencode with service.json and 0 credential rows should not be authenticated")
		}
		execTestSQLite(t, dbPath, `INSERT INTO credential (id) VALUES ('c1');`)
		if !hasOpenCodeAuth(dir) {
			t.Fatal("expected opencode authenticated with credential row in opencode.db")
		}
		d2 := t.TempDir()
		writeTestFile(t, filepath.Join(d2, ".local", "share", "opencode", "auth.json"), `{"anthropic":{"type":"api","key":"sk-1"}}`)
		if !hasOpenCodeAuth(d2) {
			t.Fatal("expected opencode authenticated with legacy auth.json")
		}
	})

	t.Run("omp", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, ".omp", "install-id"), "abc")
		dbPath := filepath.Join(dir, ".omp", "agent", "agent.db")
		execTestSQLite(t, dbPath,
			`PRAGMA journal_mode=WAL;`,
			`CREATE TABLE auth_credentials (id TEXT PRIMARY KEY);`,
		)
		if hasOMPAuth(dir) {
			t.Fatal("omp with 0 auth_credentials rows should not be authenticated")
		}
		execTestSQLite(t, dbPath, `INSERT INTO auth_credentials (id) VALUES ('cred-1');`)
		if !hasOMPAuth(dir) {
			t.Fatal("expected omp authenticated with auth_credentials row")
		}
	})

	t.Run("agy", func(t *testing.T) {
		dir := t.TempDir()
		// Unauthenticated agy startup files.
		writeTestFile(t, filepath.Join(dir, ".gemini", "antigravity-cli", "jetski_state.pbtxt"), "installation_uuid: \"123\"\n")
		writeTestFile(t, filepath.Join(dir, ".gemini", "antigravity-cli", "cache", "onboarding.json"), `{"onboardingComplete":false}`)
		writeTestFile(t, filepath.Join(dir, ".gemini", "antigravity-cli", "builtin", "keep.txt"), "ok")
		if hasACPAuthData(dir) {
			t.Fatal("agy runtime/onboarding files should not count as authenticated")
		}
		writeTestFile(t, filepath.Join(dir, ".gemini", "antigravity-cli", "cache", "acp-auth-state.json"), `{"methodId":"google"}`)
		if !hasACPAuthData(dir) {
			t.Fatal("expected agy authenticated with acp-auth-state.json")
		}
		d2 := t.TempDir()
		writeTestFile(t, filepath.Join(d2, ".config", "antigravity", "credential-user-scope"), "scope-123\n")
		if !hasACPAuthData(d2) {
			t.Fatal("expected agy authenticated with credential-user-scope")
		}
	})
}

func TestAccountLogoutClearsAllProviderAuthFiles(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	root := t.TempDir()
	srv := New(store, pty.NewManager(), nil)
	srv.acpMgr.SetHome(filepath.Join(root, "acp-home"))

	// Seed auth for agy, claude, codex, opencode.
	agyHome := filepath.Join(root, "acp-home")
	writeTestFile(t, filepath.Join(agyHome, ".gemini", "antigravity-cli", "cache", "acp-auth-state.json"), `{"methodId":"google"}`)
	writeTestFile(t, filepath.Join(agyHome, ".config", "antigravity", "credential-user-scope"), "scope-1")

	claudeHome := filepath.Join(root, "accounts", "claude")
	writeTestFile(t, filepath.Join(claudeHome, ".claude", ".credentials.json"), `{"claudeAiOauth":{"accessToken":"tok"}}`)
	writeTestFile(t, filepath.Join(claudeHome, ".claude.json"), `{"oauthAccount":{"accountUuid":"u-1"}}`)

	codexHome := filepath.Join(root, "accounts", "codex")
	writeTestFile(t, filepath.Join(codexHome, ".codex", "auth.json"), `{"OPENAI_API_KEY":"sk-1"}`)

	opencodeHome := filepath.Join(root, "accounts", "opencode")
	writeTestFile(t, filepath.Join(opencodeHome, ".config", "opencode", "service.json"), `{}`)
	writeTestFile(t, filepath.Join(opencodeHome, ".local", "state", "opencode", "service.json"), `{}`)
	execTestSQLite(t, filepath.Join(opencodeHome, ".local", "share", "opencode", "opencode.db"),
		`CREATE TABLE credential (id TEXT PRIMARY KEY);`,
		`INSERT INTO credential (id) VALUES ('c1');`,
	)

	getAuthMap := func() map[string]bool {
		req := newLocalRequest(http.MethodGet, "/api/accounts", nil)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/accounts: %d %s", rec.Code, rec.Body.String())
		}
		var res struct {
			Accounts []ProviderAccount `json:"accounts"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal accounts: %v", err)
		}
		out := make(map[string]bool, len(res.Accounts))
		for _, a := range res.Accounts {
			out[a.ID] = a.Authenticated
		}
		return out
	}

	before := getAuthMap()
	for _, id := range []string{"agy", "claude", "codex", "opencode"} {
		if !before[id] {
			t.Fatalf("expected %s authenticated before logout", id)
		}
	}

	for _, id := range []string{"agy", "claude", "codex", "opencode"} {
		req := newLocalRequest(http.MethodPost, "/api/accounts/"+id+"/logout", nil)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/accounts/%s/logout: %d %s", id, rec.Code, rec.Body.String())
		}
	}

	after := getAuthMap()
	for _, id := range []string{"agy", "claude", "codex", "opencode"} {
		if after[id] {
			t.Fatalf("expected %s unauthenticated after logout", id)
		}
	}
	if _, err := os.Stat(filepath.Join(claudeHome, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("expected claude .claude.json removed on logout, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(agyHome, ".config", "antigravity")); !os.IsNotExist(err) {
		t.Fatalf("expected agy .config/antigravity removed on logout, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(opencodeHome, ".local", "share", "opencode")); !os.IsNotExist(err) {
		t.Fatalf("expected opencode .local/share/opencode removed on logout, err=%v", err)
	}
}
