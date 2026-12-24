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
