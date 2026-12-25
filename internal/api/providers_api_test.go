package api

import (
	"bytes"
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
	req := httptest.NewRequest(http.MethodPost, "/api/custom-providers", strings.NewReader(badBody))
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
	req = httptest.NewRequest(http.MethodPost, "/api/custom-providers", bytes.NewReader(createBody))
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
	if strings.HasSuffix(created.BaseURL, "/") {
		t.Fatalf("expected trailing slash trimmed, got %q", created.BaseURL)
	}

	// Test endpoint connection.
	req = httptest.NewRequest(http.MethodPost, "/api/custom-providers/"+created.ID+"/test", nil)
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
	req = httptest.NewRequest(http.MethodGet, "/api/custom-providers", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on list, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("raw api_key leaked in list response: %s", rec.Body.String())
	}

	// Delete provider.
	req = httptest.NewRequest(http.MethodDelete, "/api/custom-providers/"+created.ID, nil)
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
	req = httptest.NewRequest(http.MethodPost, "/api/custom-providers/fetch-models", bytes.NewReader(fetchBody))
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
	req := httptest.NewRequest(http.MethodGet, "/api/accounts", nil)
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
	req = httptest.NewRequest(http.MethodGet, "/api/providers", nil)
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
	if provByID["opencode"].Kind != "acp" || provByID["opencode"].LaunchCmd != "opencode acp" || provByID["opencode"].Mark != "Oc" {
		t.Fatalf("unexpected opencode provider info: %+v", provByID["opencode"])
	}
	if provByID["omp"].Kind != "acp" || provByID["omp"].LaunchCmd != "omp --mode=acp" {
		t.Fatalf("unexpected omp provider info: %+v", provByID["omp"])
	}

	// Unknown provider -> 404.
	req = httptest.NewRequest(http.MethodPost, "/api/accounts/nonexistent/install", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown provider, got %d", rec.Code)
	}

	// Provider without built-in installer (agy) -> 400.
	req = httptest.NewRequest(http.MethodPost, "/api/accounts/agy/install", nil)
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

	req := httptest.NewRequest(http.MethodGet, "/api/gh/status", nil)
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
