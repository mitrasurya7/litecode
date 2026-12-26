package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func TestMCPServersCRUDAndMasking(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	srv := New(store, pty.NewManager(), nil)

	// Invalid transport
	req := httptest.NewRequest(http.MethodPost, "/api/mcp-servers", bytes.NewBufferString(`{"name":"bad","transport":"ws","url":"ws://x"}`))
	rec := httptest.NewRecorder()
	srv.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid transport, got %d", rec.Code)
	}

	// Create stdio server with secret env
	createBody := `{
		"name": "github",
		"transport": "stdio",
		"command": "npx",
		"args": ["-y", "@modelcontextprotocol/server-github"],
		"env": [{"name": "GITHUB_TOKEN", "value": "ghp_supersecret"}]
	}`
	req = httptest.NewRequest(http.MethodPost, "/api/mcp-servers", bytes.NewBufferString(createBody))
	rec = httptest.NewRecorder()
	srv.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for stdio create, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "ghp_supersecret") {
		t.Fatalf("secret env value leaked in create response: %s", rec.Body.String())
	}
	var created mcpServerView
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal created: %v", err)
	}
	if !created.Enabled || len(created.EnvKeys) != 1 || created.EnvKeys[0] != "GITHUB_TOKEN" {
		t.Fatalf("unexpected created view: %+v", created)
	}

	// Create http server with secret header
	httpBody := `{
		"name": "remote",
		"transport": "http",
		"url": "https://example.com/mcp",
		"headers": [{"name": "Authorization", "value": "Bearer topsecret"}]
	}`
	req = httptest.NewRequest(http.MethodPost, "/api/mcp-servers", bytes.NewBufferString(httpBody))
	rec = httptest.NewRecorder()
	srv.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for http create, got %d: %s", rec.Code, rec.Body.String())
	}
	var httpCreated mcpServerView
	_ = json.Unmarshal(rec.Body.Bytes(), &httpCreated)

	// List must not leak secret values
	req = httptest.NewRequest(http.MethodGet, "/api/mcp-servers", nil)
	rec = httptest.NewRecorder()
	srv.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on list, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "ghp_supersecret") || strings.Contains(rec.Body.String(), "topsecret") {
		t.Fatalf("secret value leaked in list response: %s", rec.Body.String())
	}

	// Disable stdio server
	req = httptest.NewRequest(http.MethodPatch, "/api/mcp-servers/"+created.ID+"/toggle", bytes.NewBufferString(`{"enabled":false}`))
	rec = httptest.NewRecorder()
	srv.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on toggle, got %d", rec.Code)
	}

	// Enabled loader should only return the http server with its full header value
	enabled := loadEnabledACPMCPServers(srv.store)
	if len(enabled) != 1 || enabled[0].Name != "remote" {
		t.Fatalf("expected only remote enabled, got %+v", enabled)
	}
	if len(enabled[0].Headers) != 1 || enabled[0].Headers[0].Value != "Bearer topsecret" {
		t.Fatalf("expected full header passed to ACP, got %+v", enabled[0].Headers)
	}

	// Delete
	req = httptest.NewRequest(http.MethodDelete, "/api/mcp-servers/"+httpCreated.ID, nil)
	rec = httptest.NewRecorder()
	srv.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on delete, got %d", rec.Code)
	}
}
