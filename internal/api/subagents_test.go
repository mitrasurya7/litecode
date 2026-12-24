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
	"time"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func TestSubagentLifecycleMergeToParentAndCascadeCleanup(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	srv := httptest.NewServer(New(store, ptyMgr, nil))
	defer srv.Close()

	repoDir := initRepo(t)

	// 1. Register workspace
	body, _ := json.Marshal(map[string]string{
		"name":      "subagent-demo",
		"repo_path": repoDir,
	})
	resp, err := http.Post(srv.URL+"/api/workspaces", "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/workspaces: status=%v err=%v", resp.StatusCode, err)
	}
	var ws db.Workspace
	if err := json.NewDecoder(resp.Body).Decode(&ws); err != nil {
		t.Fatalf("decode workspace: %v", err)
	}
	resp.Body.Close()

	// 2. Create isolated parent session
	parentReq, _ := json.Marshal(map[string]any{
		"workspace_id":  ws.ID,
		"title":         "Parent feature",
		"agent_command": "sleep 10",
		"use_worktree":  true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(parentReq))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions: status=%v err=%v", resp.StatusCode, err)
	}
	var parent db.Session
	if err := json.NewDecoder(resp.Body).Decode(&parent); err != nil {
		t.Fatalf("decode parent: %v", err)
	}
	resp.Body.Close()

	// 3. Spawn isolated sub-agent that writes a new file inside its own worktree
	subReq, _ := json.Marshal(map[string]any{
		"role":          "Implementer",
		"title":         "Add subagent file",
		"agent_command": "echo 'from subagent' > sub.txt && sleep 10",
		"use_worktree":  true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions/"+parent.ID+"/subagents", "application/json", bytes.NewReader(subReq))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /subagents: status=%v err=%v", resp.StatusCode, err)
	}
	var sub db.Session
	if err := json.NewDecoder(resp.Body).Decode(&sub); err != nil {
		t.Fatalf("decode subagent: %v", err)
	}
	resp.Body.Close()

	if sub.ParentSessionID != parent.ID {
		t.Fatalf("expected parent_session_id=%s, got %s", parent.ID, sub.ParentSessionID)
	}
	if sub.Role != "Implementer" {
		t.Fatalf("expected role=Implementer, got %q", sub.Role)
	}
	if !strings.HasPrefix(sub.BranchName, "litecode/sub-") {
		t.Fatalf("expected sub-agent branch prefix, got %q", sub.BranchName)
	}

	// Wait briefly for sub.txt to be created in the sub-agent worktree.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(sub.WorktreePath, "sub.txt")); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(sub.WorktreePath, "sub.txt")); err != nil {
		t.Fatalf("expected sub.txt in sub-agent worktree: %v", err)
	}

	// 4. List sub-agents under parent
	resp, err = http.Get(srv.URL + "/api/sessions/" + parent.ID + "/subagents")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /subagents: status=%v err=%v", resp.StatusCode, err)
	}
	var listed []db.Session
	if err := json.NewDecoder(resp.Body).Decode(&listed); err != nil {
		t.Fatalf("decode subagents list: %v", err)
	}
	resp.Body.Close()
	if len(listed) != 1 || listed[0].ID != sub.ID {
		t.Fatalf("expected 1 subagent %s, got %+v", sub.ID, listed)
	}

	// 5. Merge sub-agent into parent branch (not directly into main repo!)
	resp, err = http.Post(
		srv.URL+"/api/sessions/"+sub.ID+"/merge",
		"application/json",
		bytes.NewBufferString(`{"message":"merge subagent into parent","cleanup":true}`),
	)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /merge subagent: status=%v err=%v", resp.StatusCode, err)
	}
	var mergeRes map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&mergeRes)
	resp.Body.Close()
	if mergeRes["merged_into"] != parent.BranchName {
		t.Fatalf("expected merged_into=%s, got %+v", parent.BranchName, mergeRes)
	}

	// Parent worktree must now contain sub.txt, while main repo must still be clean/untouched!
	if data, err := os.ReadFile(filepath.Join(parent.WorktreePath, "sub.txt")); err != nil || !strings.Contains(string(data), "from subagent") {
		t.Fatalf("expected sub.txt merged into parent worktree: data=%q err=%v", string(data), err)
	}
	if _, err := os.Stat(filepath.Join(repoDir, "sub.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected main repo untouched before parent merge, stat err=%v", err)
	}

	// 6. Spawn a second sub-agent and verify deleting parent cascades and removes child worktree.
	sub2Req, _ := json.Marshal(map[string]any{
		"role":          "Reviewer",
		"agent_command": "sleep 10",
		"use_worktree":  true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions/"+parent.ID+"/subagents", "application/json", bytes.NewReader(sub2Req))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /subagents #2: status=%v err=%v", resp.StatusCode, err)
	}
	var sub2 db.Session
	_ = json.NewDecoder(resp.Body).Decode(&sub2)
	resp.Body.Close()

	// Delete parent session
	delReq, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/sessions/"+parent.ID, nil)
	resp, err = http.DefaultClient.Do(delReq)
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE parent: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	if _, err := os.Stat(parent.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected parent worktree removed, got err=%v", err)
	}
	if _, err := os.Stat(sub2.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected child worktree removed on parent delete, got err=%v", err)
	}
}
