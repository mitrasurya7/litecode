package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func newReliabilityTestServer(t *testing.T) (*Server, *db.Store, db.Workspace) {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	srv := New(store, pty.NewManager(), http.NotFoundHandler())
	ws, err := store.CreateWorkspace(context.Background(), db.Workspace{
		ID:       "ws-rel",
		Name:     "rel",
		RepoPath: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	return srv, store, ws
}

func newLocalGet(target string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:27480"+target, nil)
	req.RemoteAddr = "127.0.0.1:12345"
	return req
}

func TestSessionEventsPaginationAndLegacy(t *testing.T) {
	srv, store, ws := newReliabilityTestServer(t)
	ctx := context.Background()
	sess, err := store.CreateSession(ctx, db.Session{
		ID:           "s-page",
		WorkspaceID:  ws.ID,
		Title:        "Pagination Test",
		WorktreePath: ws.RepoPath,
		AgentCommand: "agy",
		Status:       "idle",
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	for _, msg := range []string{"one", "two", "three", "four", "five"} {
		if err := store.AppendSessionEvent(ctx, sess.ID, `{"type":"user","text":"`+msg+`"}`); err != nil {
			t.Fatalf("AppendSessionEvent: %v", err)
		}
	}

	// Legacy array response.
	req := newLocalGet("/api/sessions/"+sess.ID+"/events")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var legacy []json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &legacy); err != nil {
		t.Fatalf("unmarshal legacy: %v", err)
	}
	if len(legacy) != 5 {
		t.Fatalf("legacy len = %d, want 5", len(legacy))
	}

	// Paged latest 2 events.
	req = newLocalGet("/api/sessions/"+sess.ID+"/events?paged=1&limit=2")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("paged status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var page struct {
		Events       []struct{ ID int64 } `json:"events"`
		NextBeforeID int64                `json:"next_before_id"`
		LastID       int64                `json:"last_id"`
		HasMore      bool                 `json:"has_more"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("unmarshal page: %v", err)
	}
	if len(page.Events) != 2 || !page.HasMore || page.NextBeforeID <= 0 {
		t.Fatalf("unexpected page: %+v", page)
	}

	// Fetch older page via before_id.
	req = newLocalGet("/api/sessions/"+sess.ID+"/events?before_id="+strconv.FormatInt(page.NextBeforeID, 10)+"&limit=2")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("older page status = %d", rec.Code)
	}
	var older struct {
		Events  []struct{ ID int64 } `json:"events"`
		HasMore bool                 `json:"has_more"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &older); err != nil {
		t.Fatalf("unmarshal older: %v", err)
	}
	if len(older.Events) != 2 || !older.HasMore {
		t.Fatalf("unexpected older page: %+v", older)
	}
	if older.Events[1].ID >= page.Events[0].ID {
		t.Fatalf("expected strictly older IDs: older=%d page=%d", older.Events[1].ID, page.Events[0].ID)
	}
}

func TestSessionExportMarkdownAndJSON(t *testing.T) {
	srv, store, ws := newReliabilityTestServer(t)
	ctx := context.Background()
	sess, err := store.CreateSession(ctx, db.Session{
		ID:           "s-exp",
		WorkspaceID:  ws.ID,
		Title:        "Export Demo",
		BranchName:   "main",
		WorktreePath: ws.RepoPath,
		AgentCommand: "agy",
		Status:       "completed",
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	_ = store.AppendSessionEvent(ctx, sess.ID, `{"type":"user","text":"hello world"}`)
	_ = store.AppendSessionEvent(ctx, sess.ID, `{"type":"assistant_chunk","text":"hi there"}`)
	_ = store.AppendSessionEvent(ctx, sess.ID, `{"type":"tool_call","title":"Read file","status":"completed"}`)

	// Markdown export.
	req := newLocalGet("/api/sessions/"+sess.ID+"/export?format=md")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("md status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"# Export Demo", "## User", "hello world", "## Assistant", "hi there", "Read file"} {
		if !strings.Contains(body, want) {
			t.Fatalf("md export missing %q in:\n%s", want, body)
		}
	}

	// JSON export.
	req = newLocalGet("/api/sessions/"+sess.ID+"/export?format=json")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("json status = %d", rec.Code)
	}
	var payload struct {
		Session db.Session        `json:"session"`
		Events  []json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal json export: %v", err)
	}
	if payload.Session.ID != sess.ID || len(payload.Events) != 3 {
		t.Fatalf("unexpected json export: id=%s len=%d", payload.Session.ID, len(payload.Events))
	}

	// Invalid format.
	req = newLocalGet("/api/sessions/"+sess.ID+"/export?format=pdf")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid format status = %d, want 400", rec.Code)
	}
}

func TestQuotasAndOrphanAttachmentCleanup(t *testing.T) {
	srv, store, ws := newReliabilityTestServer(t)
	ctx := context.Background()

	t.Setenv("LITECODE_MAX_CONCURRENT_SESSIONS", "1")
	t.Setenv("LITECODE_MAX_SUBAGENT_DEPTH", "1")

	root, err := store.CreateSession(ctx, db.Session{
		ID:           "s-root",
		WorkspaceID:  ws.ID,
		WorktreePath: ws.RepoPath,
		AgentCommand: "agy",
		Status:       "running",
	})
	if err != nil {
		t.Fatalf("CreateSession root: %v", err)
	}
	if status, err := srv.checkConcurrencyQuota(ctx); err == nil || status != http.StatusTooManyRequests {
		t.Fatalf("expected 429 concurrency quota, got status=%d err=%v", status, err)
	}

	child, err := store.CreateSession(ctx, db.Session{
		ID:              "s-child",
		WorkspaceID:     ws.ID,
		ParentSessionID: root.ID,
		WorktreePath:    ws.RepoPath,
		AgentCommand:    "agy",
		Status:          "idle",
	})
	if err != nil {
		t.Fatalf("CreateSession child: %v", err)
	}
	if status, err := srv.checkSubagentDepthQuota(ctx, child.ID); err == nil || status != http.StatusTooManyRequests {
		t.Fatalf("expected 429 subagent depth quota, got status=%d err=%v", status, err)
	}

	// Attachment cleanup: keep referenced & recent files, delete old orphan.
	attDir := srv.attachmentsDir()
	if err := os.MkdirAll(attDir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	oldTime := time.Now().Add(-1 * time.Hour)
	refFile := filepath.Join(attDir, "keep-ref.png")
	orphanFile := filepath.Join(attDir, "drop-old.png")
	recentFile := filepath.Join(attDir, "keep-new.png")
	for _, f := range []string{refFile, orphanFile, recentFile} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatalf("WriteFile %s: %v", f, err)
		}
	}
	_ = os.Chtimes(refFile, oldTime, oldTime)
	_ = os.Chtimes(orphanFile, oldTime, oldTime)
	_ = store.AppendSessionEvent(ctx, root.ID, `{"type":"user","text":"see /api/attachments/keep-ref.png"}`)

	removed := srv.cleanupOrphanAttachments(ctx, 10*time.Minute)
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(orphanFile); !os.IsNotExist(err) {
		t.Fatalf("expected orphan file to be removed")
	}
	if _, err := os.Stat(refFile); err != nil {
		t.Fatalf("expected referenced file to remain: %v", err)
	}
	if _, err := os.Stat(recentFile); err != nil {
		t.Fatalf("expected recent file to remain: %v", err)
	}
}
