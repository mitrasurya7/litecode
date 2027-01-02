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
		"agent_command": testSleepCmd(10),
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
		"agent_command": "echo from subagent> sub.txt && " + testSleepCmd(10),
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
		"agent_command": testSleepCmd(10),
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

func TestMultiRepoSubfolderWorktreeAndSubagentSpawn(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	srv := httptest.NewServer(New(store, ptyMgr, nil))
	defer srv.Close()

	// Create non-git parent containing two git sub-repos: web/ and api/
	parentDir := t.TempDir()
	webDir := filepath.Join(parentDir, "web")
	apiDir := filepath.Join(parentDir, "api")
	for _, dir := range []string{webDir, apiDir} {
		src := initRepo(t)
		if err := os.Rename(src, dir); err != nil {
			t.Fatalf("move init repo to %s: %v", dir, err)
		}
	}

	// 1. Register parent workspace — should detect is_git_repo=false and sub_repos=["api","web"]
	body, _ := json.Marshal(map[string]string{
		"name":      "polyrepo",
		"repo_path": parentDir,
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

	if ws.IsGitRepo {
		t.Fatalf("expected parent workspace is_git_repo=false")
	}
	if len(ws.SubRepos) != 2 || ws.SubRepos[0] != "api" || ws.SubRepos[1] != "web" {
		t.Fatalf("expected sub_repos=[api web], got %v", ws.SubRepos)
	}

	// 2. Create root planning session (non-git parent, no worktree)
	rootReq, _ := json.Marshal(map[string]any{
		"workspace_id":  ws.ID,
		"title":         "Plan cross-repo feature",
		"agent_command": testSleepCmd(10),
		"use_worktree":  false,
	})
	resp, err = http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(rootReq))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions root: status=%v err=%v", resp.StatusCode, err)
	}
	var rootSess db.Session
	_ = json.NewDecoder(resp.Body).Decode(&rootSess)
	resp.Body.Close()

	// 3. Spawn isolated worktree sub-agent targeting subfolder "web"
	subReq, _ := json.Marshal(map[string]any{
		"role":          "web",
		"repo_subpath":  "web",
		"title":         "Update web UI",
		"agent_command": "echo hello web> ui.txt && " + testSleepCmd(10),
		"use_worktree":  true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions/"+rootSess.ID+"/subagents", "application/json", bytes.NewReader(subReq))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /subagents web: status=%v err=%v", resp.StatusCode, err)
	}
	var webSub db.Session
	_ = json.NewDecoder(resp.Body).Decode(&webSub)
	resp.Body.Close()

	if webSub.RepoSubpath != "web" {
		t.Fatalf("expected repo_subpath=web, got %q", webSub.RepoSubpath)
	}
	if !strings.HasPrefix(webSub.WorktreePath, filepath.Join(parentDir, ".litecode", "worktrees")) {
		t.Fatalf("expected worktree under parent .litecode/worktrees, got %q", webSub.WorktreePath)
	}

	// Wait for ui.txt in isolated worktree
	uiFile := filepath.Join(webSub.WorktreePath, "ui.txt")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(uiFile); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 4. Merge web sub-agent — should merge into parentDir/web (not parentDir) and clean worktree
	mergeReq, _ := json.Marshal(map[string]any{"cleanup": true})
	resp, err = http.Post(srv.URL+"/api/sessions/"+webSub.ID+"/merge", "application/json", bytes.NewReader(mergeReq))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /merge web sub-agent: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	if _, err := os.Stat(filepath.Join(webDir, "ui.txt")); err != nil {
		t.Fatalf("expected ui.txt merged into web repo, got err=%v", err)
	}
	if _, err := os.Stat(webSub.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected web sub-agent worktree removed after merge cleanup")
	}

	// 5. Reject path traversal in repo_subpath
	badReq, _ := json.Marshal(map[string]any{
		"workspace_id":  ws.ID,
		"repo_subpath":  "../outside",
		"agent_command": testSleepCmd(1),
	})
	resp, err = http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(badReq))
	if err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid repo_subpath, got status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()
}

func TestSubagentDuplicateGuardAndOverride(t *testing.T) {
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
	wsBody, _ := json.Marshal(map[string]string{"name": "dedup-demo", "repo_path": repoDir})
	resp, err := http.Post(srv.URL+"/api/workspaces", "application/json", bytes.NewReader(wsBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/workspaces: status=%v err=%v", resp.StatusCode, err)
	}
	var ws db.Workspace
	_ = json.NewDecoder(resp.Body).Decode(&ws)
	resp.Body.Close()

	parentReq, _ := json.Marshal(map[string]any{
		"workspace_id":  ws.ID,
		"title":         "Parent",
		"agent_command": testSleepCmd(10),
		"use_worktree":  true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(parentReq))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions: status=%v err=%v", resp.StatusCode, err)
	}
	var parent db.Session
	_ = json.NewDecoder(resp.Body).Decode(&parent)
	resp.Body.Close()

	// 1. First sub-agent succeeds
	subReq, _ := json.Marshal(map[string]any{
		"title":         "Refactor auth",
		"agent_command": testSleepCmd(10),
		"use_worktree":  true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions/"+parent.ID+"/subagents", "application/json", bytes.NewReader(subReq))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /subagents #1: status=%v err=%v", resp.StatusCode, err)
	}
	var first db.Session
	_ = json.NewDecoder(resp.Body).Decode(&first)
	resp.Body.Close()

	// 2. Duplicate active sub-agent (case-insensitive title, same repo) is rejected with 409 Conflict
	dupReq, _ := json.Marshal(map[string]any{
		"title":         "refactor auth",
		"agent_command": testSleepCmd(10),
		"use_worktree":  true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions/"+parent.ID+"/subagents", "application/json", bytes.NewReader(dupReq))
	if err != nil || resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for duplicate active sub-agent, got status=%v err=%v", resp.StatusCode, err)
	}
	var errBody map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&errBody)
	resp.Body.Close()
	if !strings.Contains(errBody["error"], first.ID) {
		t.Fatalf("expected conflict error to reference existing id %s, got %q", first.ID, errBody["error"])
	}

	// 3. Different title succeeds
	otherReq, _ := json.Marshal(map[string]any{
		"title":         "Write tests",
		"agent_command": testSleepCmd(10),
		"use_worktree":  true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions/"+parent.ID+"/subagents", "application/json", bytes.NewReader(otherReq))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /subagents different title: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	// 4. Explicit allow_duplicate=true bypasses the guard
	forceReq, _ := json.Marshal(map[string]any{
		"title":           "Refactor auth",
		"agent_command":   testSleepCmd(10),
		"use_worktree":    true,
		"allow_duplicate": true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions/"+parent.ID+"/subagents", "application/json", bytes.NewReader(forceReq))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /subagents allow_duplicate: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()
}
