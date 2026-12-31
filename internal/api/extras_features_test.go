package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func TestPromptTemplatesCRUDAndUsageSummary(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	srv := New(store, pty.NewManager(), nil)
	router := srv.router

	// 1. Prompt Templates CRUD
	createBody, _ := json.Marshal(map[string]string{
		"title":   "review-pr",
		"content": "Review the diff carefully for bugs and race conditions.",
	})
	req := newLocalRequest(http.MethodPost, "/api/prompt-templates", bytes.NewReader(createBody))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 create template, got %d: %s", rec.Code, rec.Body.String())
	}
	var tpl db.PromptTemplate
	if err := json.Unmarshal(rec.Body.Bytes(), &tpl); err != nil {
		t.Fatalf("unmarshal template: %v", err)
	}

	req = newLocalRequest(http.MethodGet, "/api/prompt-templates", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 list templates, got %d", rec.Code)
	}
	var list []db.PromptTemplate
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].ID != tpl.ID {
		t.Fatalf("unexpected template list: %+v err=%v", list, err)
	}

	updBody, _ := json.Marshal(map[string]string{
		"title":   "review-diff",
		"content": "Check edge cases.",
	})
	req = newLocalRequest(http.MethodPut, "/api/prompt-templates/"+tpl.ID, bytes.NewReader(updBody))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 update template, got %d: %s", rec.Code, rec.Body.String())
	}

	req = newLocalRequest(http.MethodDelete, "/api/prompt-templates/"+tpl.ID, nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 delete template, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Session & Workspace Usage Summary
	repoDir := t.TempDir()
	ws, err := store.CreateWorkspace(t.Context(), db.Workspace{
		ID:       "ws-usage",
		Name:     "Usage Repo",
		RepoPath: repoDir,
	})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	sess, err := store.CreateSession(t.Context(), db.Session{
		ID:           "sess-usage",
		WorkspaceID:  ws.ID,
		Title:        "Usage Test",
		BranchName:   "litecode/usage",
		WorktreePath: repoDir,
		AgentCommand: "echo noop",
		ModelID:      "gemini-test",
		Status:       "idle",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if err := store.RecordSessionUsage(t.Context(), db.SessionUsage{
		SessionID:    sess.ID,
		WorkspaceID:  ws.ID,
		ModelID:      "gemini-test",
		InputTokens:  1000,
		OutputTokens: 250,
		CachedTokens: 100,
		TotalTokens:  1250,
	}); err != nil {
		t.Fatalf("record usage: %v", err)
	}

	req = newLocalRequest(http.MethodGet, "/api/workspaces/"+ws.ID+"/usage", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 workspace usage, got %d: %s", rec.Code, rec.Body.String())
	}
	var sum db.UsageSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatalf("unmarshal usage: %v", err)
	}
	if sum.TotalTokens != 1250 || sum.Turns != 1 || sum.Sessions != 1 || len(sum.ByModel) != 1 {
		t.Fatalf("unexpected usage summary: %+v", sum)
	}

	// 2b. Global Usage Overview with period filter + reset
	for _, p := range []string{"day", "month", "year", "all"} {
		req = newLocalRequest(http.MethodGet, "/api/usage?period="+p, nil)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 usage overview (%s), got %d: %s", p, rec.Code, rec.Body.String())
		}
		var ov db.UsageOverview
		if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil {
			t.Fatalf("unmarshal overview: %v", err)
		}
		if ov.Period != p || ov.TotalTokens != 1250 || len(ov.ByWorkspace) != 1 || ov.ByWorkspace[0].WorkspaceName != "Usage Repo" {
			t.Fatalf("unexpected usage overview (%s): %+v", p, ov)
		}
	}

	req = newLocalRequest(http.MethodGet, "/api/usage?period=invalid", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid period, got %d", rec.Code)
	}

	req = newLocalRequest(http.MethodDelete, "/api/workspaces/"+ws.ID+"/usage", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 reset workspace usage, got %d: %s", rec.Code, rec.Body.String())
	}

	req = newLocalRequest(http.MethodGet, "/api/usage?period=all", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var afterReset db.UsageOverview
	if err := json.Unmarshal(rec.Body.Bytes(), &afterReset); err != nil {
		t.Fatalf("unmarshal after reset: %v", err)
	}
	if afterReset.TotalTokens != 0 || len(afterReset.ByWorkspace) != 0 {
		t.Fatalf("expected 0 after reset, got %+v", afterReset)
	}

	// 3. PR CI check status normalization
	if got := normalizeCheckStatus("COMPLETED", "FAILURE"); got != "failing" {
		t.Fatalf("expected failing, got %q", got)
	}
	if got := normalizeCheckStatus("COMPLETED", "SUCCESS"); got != "passing" {
		t.Fatalf("expected passing, got %q", got)
	}
	if got := computeOverallCI([]PRCheckItem{{Name: "a", Status: "passing"}, {Name: "b", Status: "failing"}}); got != "failing" {
		t.Fatalf("expected overall failing, got %q", got)
	}
}
