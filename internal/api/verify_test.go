package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func TestWorkspaceVerifyCommandAndSessionVerify(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	srv := New(store, pty.NewManager(), nil)
	router := srv.router
	repoDir := t.TempDir()

	ws, err := store.CreateWorkspace(t.Context(), db.Workspace{
		ID:       "ws-verify",
		Name:     "Verify Repo",
		RepoPath: repoDir,
	})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	sess, err := store.CreateSession(t.Context(), db.Session{
		ID:           "sess-verify",
		WorkspaceID:  ws.ID,
		Title:        "Verify Test",
		BranchName:   "litecode/verify",
		WorktreePath: repoDir,
		AgentCommand: "echo noop",
		Status:       "idle",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// 1. Verify fails with 400 when no verify_command is configured.
	req := newLocalRequest(http.MethodPost, "/api/sessions/"+sess.ID+"/verify", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without verify_command, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Patch workspace verify_command.
	body, _ := json.Marshal(map[string]string{"verify_command": "echo verify-ok"})
	req = newLocalRequest(http.MethodPatch, "/api/workspaces/"+ws.ID, bytes.NewReader(body))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PATCH workspace, got %d: %s", rec.Code, rec.Body.String())
	}
	var updated db.Workspace
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal workspace: %v", err)
	}
	if updated.VerifyCommand != "echo verify-ok" {
		t.Fatalf("expected verify_command=echo verify-ok, got %q", updated.VerifyCommand)
	}

	// 3. Passing verify returns 200 OK with ok=true and output.
	req = newLocalRequest(http.MethodPost, "/api/sessions/"+sess.ID+"/verify", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on verify pass, got %d: %s", rec.Code, rec.Body.String())
	}
	var res VerifyResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal verify result: %v", err)
	}
	if !res.OK || res.ExitCode != 0 || !strings.Contains(res.Output, "verify-ok") {
		t.Fatalf("unexpected pass result: %+v", res)
	}

	// 4. Failing override command returns 200 OK with ok=false and non-zero exit_code.
	failBody, _ := json.Marshal(map[string]string{"command": "echo boom && exit 7"})
	req = newLocalRequest(http.MethodPost, "/api/sessions/"+sess.ID+"/verify", bytes.NewReader(failBody))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on verify fail, got %d: %s", rec.Code, rec.Body.String())
	}
	var failRes VerifyResult
	if err := json.Unmarshal(rec.Body.Bytes(), &failRes); err != nil {
		t.Fatalf("unmarshal fail result: %v", err)
	}
	if failRes.OK || failRes.ExitCode != 7 || !strings.Contains(failRes.Output, "boom") {
		t.Fatalf("unexpected fail result: %+v", failRes)
	}
}
