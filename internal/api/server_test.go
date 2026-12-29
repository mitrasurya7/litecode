package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"litecode/internal/db"
	"litecode/internal/git"
	"litecode/internal/pty"
)

func testSleepCmd(seconds int) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("ping -n %d 127.0.0.1 >nul", seconds+1)
	}
	return fmt.Sprintf("sleep %d", seconds)
}

func testShellCmd() string {
	if runtime.GOOS == "windows" {
		return "cmd"
	}
	return "sh"
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@litecode.local")
	runGit("config", "user.name", "LiteCode Test")
	runGit("config", "core.autocrlf", "false")
	if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "init")
	return dir
}

func TestEndToEndWorkspaceSessionStreamDiffMergeDelete(t *testing.T) {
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
		"name":      "demo",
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

	// 2. Create session that edits app.txt inside its worktree and prints a marker
	sessReq, _ := json.Marshal(map[string]any{
		"workspace_id":  ws.ID,
		"title":         "update app.txt",
		"agent_command": "(echo v2)>> app.txt && echo AGENT_DONE && " + testSleepCmd(5),
		"use_worktree":  true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(sessReq))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions: status=%v err=%v", resp.StatusCode, err)
	}
	var sess db.Session
	if err := json.NewDecoder(resp.Body).Decode(&sess); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	resp.Body.Close()

	// 3. Stream PTY output via WebSocket
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/sessions/" + sess.ID + "/stream"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}

	var output strings.Builder
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for !strings.Contains(output.String(), "AGENT_DONE") {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("ws read: %v (output=%q)", err, output.String())
		}
		output.Write(msg)
	}
	conn.Close()

	// 4. Inspect diff
	resp, err = http.Get(srv.URL + "/api/sessions/" + sess.ID + "/diff")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET diff: status=%v err=%v", resp.StatusCode, err)
	}
	var diffResp map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&diffResp)
	resp.Body.Close()
	if !strings.Contains(diffResp["diff"], "+v2") {
		t.Fatalf("expected +v2 in diff, got %q", diffResp["diff"])
	}

	// 5. Merge changes into main repo
	resp, err = http.Post(srv.URL+"/api/sessions/"+sess.ID+"/merge", "application/json", bytes.NewBufferString(`{"message":"apply v2"}`))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST merge: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	merged, err := os.ReadFile(filepath.Join(repoDir, "app.txt"))
	if err != nil || strings.ReplaceAll(string(merged), "\r\n", "\n") != "v1\nv2\n" {
		t.Fatalf("expected merged file v1\\nv2\\n, got %q (err=%v)", string(merged), err)
	}

	// 6. Delete session and verify worktree cleanup
	delReq, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/sessions/"+sess.ID, nil)
	resp, err = http.DefaultClient.Do(delReq)
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE session: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	if _, err := os.Stat(sess.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree removed, err=%v", err)
	}
}

func TestMergeWithCleanupRemovesWorktreeAndSession(t *testing.T) {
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

	wsBody, _ := json.Marshal(map[string]string{"name": "demo", "repo_path": repoDir})
	resp, err := http.Post(srv.URL+"/api/workspaces", "application/json", bytes.NewReader(wsBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/workspaces: status=%v err=%v", resp.StatusCode, err)
	}
	var ws db.Workspace
	_ = json.NewDecoder(resp.Body).Decode(&ws)
	resp.Body.Close()

	sessBody, _ := json.Marshal(map[string]any{
		"workspace_id":  ws.ID,
		"title":         "cleanup test",
		"agent_command": "echo v3>> app.txt",
		"use_worktree":  true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(sessBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions: status=%v err=%v", resp.StatusCode, err)
	}
	var sess db.Session
	_ = json.NewDecoder(resp.Body).Decode(&sess)
	resp.Body.Close()

	// Wait briefly for the shell command to finish writing.
	time.Sleep(150 * time.Millisecond)

	resp, err = http.Post(
		srv.URL+"/api/sessions/"+sess.ID+"/merge",
		"application/json",
		bytes.NewBufferString(`{"message":"apply v3","cleanup":true}`),
	)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST merge cleanup: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	merged, err := os.ReadFile(filepath.Join(repoDir, "app.txt"))
	if err != nil || strings.ReplaceAll(string(merged), "\r\n", "\n") != "v1\nv3\n" {
		t.Fatalf("expected v1\\nv3\\n, got %q (err=%v)", string(merged), err)
	}
	if _, err := os.Stat(sess.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree removed after merge cleanup, err=%v", err)
	}
	resp, err = http.Get(srv.URL + "/api/sessions/" + sess.ID)
	if err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after merge cleanup, got status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()
}

func TestParallelSessionsAcrossWorkspaces(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	srv := httptest.NewServer(New(store, ptyMgr, nil))
	defer srv.Close()

	createWS := func(name string) db.Workspace {
		t.Helper()
		repoDir := initRepo(t)
		body, _ := json.Marshal(map[string]string{"name": name, "repo_path": repoDir})
		resp, err := http.Post(srv.URL+"/api/workspaces", "application/json", bytes.NewReader(body))
		if err != nil || resp.StatusCode != http.StatusCreated {
			t.Fatalf("POST /api/workspaces %s: status=%v err=%v", name, resp.StatusCode, err)
		}
		defer resp.Body.Close()
		var ws db.Workspace
		_ = json.NewDecoder(resp.Body).Decode(&ws)
		return ws
	}

	ws1 := createWS("repo-a")
	ws2 := createWS("repo-b")

	type job struct {
		wsID   string
		marker string
	}
	jobs := []job{
		{ws1.ID, "JOB_A1"},
		{ws1.ID, "JOB_A2"},
		{ws2.ID, "JOB_B1"},
	}

	errCh := make(chan error, len(jobs))
	for _, j := range jobs {
		go func(j job) {
			body, _ := json.Marshal(map[string]any{
				"workspace_id":  j.wsID,
				"title":         j.marker,
				"agent_command": "echo " + j.marker + " && " + testSleepCmd(1),
				"use_worktree":  true,
			})
			resp, err := http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(body))
			if err != nil {
				errCh <- err
				return
			}
			var sess db.Session
			_ = json.NewDecoder(resp.Body).Decode(&sess)
			resp.Body.Close()
			if resp.StatusCode != http.StatusCreated {
				errCh <- http.ErrAbortHandler
				return
			}

			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/sessions/" + sess.ID + "/stream"
			conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
			if err != nil {
				errCh <- err
				return
			}
			defer conn.Close()

			var out strings.Builder
			_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
			for !strings.Contains(out.String(), j.marker) {
				_, msg, err := conn.ReadMessage()
				if err != nil {
					errCh <- err
					return
				}
				out.Write(msg)
			}

			delReq, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/sessions/"+sess.ID, nil)
			delResp, err := http.DefaultClient.Do(delReq)
			if err != nil {
				errCh <- err
				return
			}
			delResp.Body.Close()
			errCh <- nil
		}(j)
	}

	for range jobs {
		if err := <-errCh; err != nil {
			t.Fatalf("parallel session failed: %v", err)
		}
	}
}

func TestBuildAgentCommandQuoting(t *testing.T) {
	got := buildAgentCommand("agy --sandbox", "fix user's login bug")
	want := "agy --sandbox -i 'fix user'\"'\"'s login bug'"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if unchanged := buildAgentCommand("sh", "hello"); unchanged != "sh" {
		t.Fatalf("expected non-agy command unchanged, got %q", unchanged)
	}
	if gotCodex := buildAgentCommand("codex", "fix bug"); gotCodex != "codex 'fix bug'" {
		t.Fatalf("expected codex command with quoted prompt, got %q", gotCodex)
	}
	if gotClaude := buildAgentCommand("claude", "fix it's test"); gotClaude != "claude 'fix it'\"'\"'s test'" {
		t.Fatalf("expected claude command with quoted prompt, got %q", gotClaude)
	}
	if gotOpenCode := buildAgentCommand("opencode", "fix bug"); gotOpenCode != "opencode --prompt 'fix bug'" {
		t.Fatalf("expected opencode command with --prompt flag, got %q", gotOpenCode)
	}
	if p, ok := findProviderByCommand("/usr/local/bin/codex --model o3"); !ok || p.id != "codex" {
		t.Fatalf("expected codex provider match, got %+v ok=%v", p, ok)
	}
	if p, ok := findProviderByCommand("claude"); !ok || p.id != "claude" {
		t.Fatalf("expected claude provider match, got %+v ok=%v", p, ok)
	}
	if _, ok := findProviderByCommand("bash"); ok {
		t.Fatal("expected bash not to match any provider")
	}
}

func TestBuildResumeContextPreservesMultilineOrder(t *testing.T) {
	raw := []string{
		`{"type":"user","text":"halo"}`,
		`{"type":"assistant_chunk","text":"Halo!\n"}`,
		`{"type":"assistant_chunk","text":"Ada yang bisa dibantu?"}`,
		`{"type":"user","text":"kamu model apa"}`,
		`{"type":"assistant_chunk","text":"Saya Gemini."}`,
	}
	got := buildResumeContext(raw, 4000)
	wantSub := "User: halo\nAssistant: Halo!\nAda yang bisa dibantu?\nUser: kamu model apa\nAssistant: Saya Gemini."
	if !strings.Contains(got, wantSub) {
		t.Fatalf("unexpected resume context:\n%s", got)
	}
}

func TestCreateWorkspaceNonGitAndInitGit(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	srv := httptest.NewServer(New(store, ptyMgr, nil))
	defer srv.Close()

	plainDir := t.TempDir()

	// Without init_git -> 201 directly, does NOT initialize .git
	body, _ := json.Marshal(map[string]any{"name": "plain", "repo_path": plainDir})
	resp, err := http.Post(srv.URL+"/api/workspaces", "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/workspaces plain dir: status=%v err=%v", resp.StatusCode, err)
	}
	var plainWS db.Workspace
	if err := json.NewDecoder(resp.Body).Decode(&plainWS); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if plainWS.IsGitRepo {
		t.Fatalf("expected IsGitRepo=false for plain dir")
	}
	if _, err := os.Stat(filepath.Join(plainDir, ".git")); !os.IsNotExist(err) {
		t.Fatalf("expected no .git directory created, got err=%v", err)
	}

	// Local session works on non-git workspace
	useWorktreeFalse := false
	sessBody, _ := json.Marshal(createSessionRequest{
		WorkspaceID:  plainWS.ID,
		Title:        "plain local",
		AgentCommand: testShellCmd(),
		UseWorktree:  &useWorktreeFalse,
	})
	sessResp, err := http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(sessBody))
	if err != nil || sessResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions local on plain dir: status=%v err=%v", sessResp.StatusCode, err)
	}
	var plainSess db.Session
	if err := json.NewDecoder(sessResp.Body).Decode(&plainSess); err != nil {
		sessResp.Body.Close()
		t.Fatal(err)
	}
	sessResp.Body.Close()
	if plainSess.BranchName != "local" {
		t.Fatalf("expected BranchName=local for non-git session, got %q", plainSess.BranchName)
	}

	// Diff endpoint returns 200 with is_git_repo=false on non-git session
	diffResp, err := http.Get(srv.URL + "/api/sessions/" + plainSess.ID + "/diff")
	if err != nil || diffResp.StatusCode != http.StatusOK {
		t.Fatalf("GET diff on non-git session: status=%v err=%v", diffResp.StatusCode, err)
	}
	var diffPayload map[string]any
	if err := json.NewDecoder(diffResp.Body).Decode(&diffPayload); err != nil {
		diffResp.Body.Close()
		t.Fatal(err)
	}
	diffResp.Body.Close()
	if diffPayload["is_git_repo"] != false {
		t.Fatalf("expected is_git_repo=false, got %#v", diffPayload["is_git_repo"])
	}

	// Isolated worktree session is rejected on non-git workspace
	useWorktreeTrue := true
	wtBody, _ := json.Marshal(createSessionRequest{
		WorkspaceID:  plainWS.ID,
		Title:        "plain wt",
		AgentCommand: testShellCmd(),
		UseWorktree:  &useWorktreeTrue,
	})
	wtResp, err := http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(wtBody))
	if err != nil {
		t.Fatalf("POST /api/sessions worktree on plain dir: %v", err)
	}
	wtResp.Body.Close()
	if wtResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for worktree on non-git dir, got %d", wtResp.StatusCode)
	}

	// With explicit init_git -> 201 and valid HEAD
	gitInitDir := t.TempDir()
	body, _ = json.Marshal(map[string]any{"name": "plain-init", "repo_path": gitInitDir, "init_git": true})
	resp, err = http.Post(srv.URL+"/api/workspaces", "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/workspaces init_git: status=%v err=%v", resp.StatusCode, err)
	}
	var gitWS db.Workspace
	if err := json.NewDecoder(resp.Body).Decode(&gitWS); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if !gitWS.IsGitRepo {
		t.Fatalf("expected IsGitRepo=true after init_git")
	}
}

func TestLocalSessionSkipsWorktreeAndPreservesRepo(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	srv := httptest.NewServer(New(store, ptyMgr, nil))
	defer srv.Close()

	repoDir := t.TempDir()
	wsBody, _ := json.Marshal(map[string]any{"name": "local-test", "repo_path": repoDir, "init_git": true})
	wsResp, err := http.Post(srv.URL+"/api/workspaces", "application/json", bytes.NewReader(wsBody))
	if err != nil || wsResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/workspaces: status=%v err=%v", wsResp.StatusCode, err)
	}
	var ws db.Workspace
	if err := json.NewDecoder(wsResp.Body).Decode(&ws); err != nil {
		wsResp.Body.Close()
		t.Fatal(err)
	}
	wsResp.Body.Close()

	useWorktree := false
	sessBody, _ := json.Marshal(createSessionRequest{
		WorkspaceID:  ws.ID,
		Title:        "local session",
		AgentCommand: testShellCmd(),
		UseWorktree:  &useWorktree,
	})
	sessResp, err := http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(sessBody))
	if err != nil || sessResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions: status=%v err=%v", sessResp.StatusCode, err)
	}
	var sess db.Session
	if err := json.NewDecoder(sessResp.Body).Decode(&sess); err != nil {
		sessResp.Body.Close()
		t.Fatal(err)
	}
	sessResp.Body.Close()

	if filepath.Clean(sess.WorktreePath) != filepath.Clean(repoDir) {
		t.Fatalf("expected WorktreePath=%q, got %q", repoDir, sess.WorktreePath)
	}
	expectedBranch, err := git.CurrentBranch(t.Context(), repoDir)
	if err != nil || expectedBranch == "" {
		t.Fatalf("git.CurrentBranch: %q err=%v", expectedBranch, err)
	}
	if sess.BranchName != expectedBranch {
		t.Fatalf("expected BranchName=%q, got %q", expectedBranch, sess.BranchName)
	}
	if _, err := os.Stat(filepath.Join(repoDir, ".litecode", "worktrees", sess.ID)); !os.IsNotExist(err) {
		t.Fatalf("expected no isolated worktree dir, got err=%v", err)
	}

	// Merge must be rejected on local sessions.
	resp, err := http.Post(srv.URL+"/api/sessions/"+sess.ID+"/merge", "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatalf("POST merge: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 merging local session, got %d", resp.StatusCode)
	}

	// Deleting the local session must keep repoDir intact.
	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/sessions/"+sess.ID, nil)
	delResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("DELETE session: %v", err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 deleting local session, got %d", delResp.StatusCode)
	}
	if _, err := os.Stat(repoDir); err != nil {
		t.Fatalf("expected repoDir to remain intact after deleting local session: %v", err)
	}
}

func TestMultipleSessionShellsLifecycle(t *testing.T) {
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
	wsBody, _ := json.Marshal(map[string]string{"name": "shells", "repo_path": repoDir})
	wsResp, err := http.Post(srv.URL+"/api/workspaces", "application/json", bytes.NewReader(wsBody))
	if err != nil || wsResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/workspaces: status=%v err=%v", wsResp.StatusCode, err)
	}
	var ws db.Workspace
	_ = json.NewDecoder(wsResp.Body).Decode(&ws)
	wsResp.Body.Close()

	useWorktree := false
	sessBody, _ := json.Marshal(createSessionRequest{
		WorkspaceID:  ws.ID,
		Title:        "multi shell",
		AgentCommand: testShellCmd(),
		UseWorktree:  &useWorktree,
	})
	sessResp, err := http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(sessBody))
	if err != nil || sessResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions: status=%v err=%v", sessResp.StatusCode, err)
	}
	var sess db.Session
	_ = json.NewDecoder(sessResp.Body).Decode(&sess)
	sessResp.Body.Close()

	// Start two distinct shells for the same session.
	startShell := func(payload string) SessionShell {
		t.Helper()
		resp, err := http.Post(srv.URL+"/api/sessions/"+sess.ID+"/shell", "application/json", strings.NewReader(payload))
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("POST shell (%s): status=%v err=%v", payload, resp.StatusCode, err)
		}
		defer resp.Body.Close()
		var sh SessionShell
		if err := json.NewDecoder(resp.Body).Decode(&sh); err != nil {
			t.Fatalf("decode shell: %v", err)
		}
		return sh
	}

	sh1 := startShell(`{"new":true}`)
	sh2 := startShell(`{"new":true}`)
	if sh1.ShellID == "" || sh2.ShellID == "" || sh1.ShellID == sh2.ShellID {
		t.Fatalf("expected two distinct shell IDs, got %q and %q", sh1.ShellID, sh2.ShellID)
	}

	// List returns both shells.
	listShells := func() []SessionShell {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/sessions/" + sess.ID + "/shells")
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET shells: status=%v err=%v", resp.StatusCode, err)
		}
		defer resp.Body.Close()
		var body struct {
			Shells []SessionShell `json:"shells"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode shells: %v", err)
		}
		return body.Shells
	}

	if got := listShells(); len(got) != 2 {
		t.Fatalf("expected 2 shells, got %d (%+v)", len(got), got)
	}

	// Restarting sh1 in place keeps the same shell_id and leaves sh2 running.
	restarted := startShell(`{"shell_id":"` + sh1.ShellID + `","restart":true}`)
	if restarted.ShellID != sh1.ShellID {
		t.Fatalf("expected restarted shell_id %q, got %q", sh1.ShellID, restarted.ShellID)
	}
	if got := listShells(); len(got) != 2 {
		t.Fatalf("expected 2 shells after restart, got %d", len(got))
	}

	// Cross-session shell deletion must be rejected.
	badDel, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/sessions/"+sess.ID+"/shells/shell-other-123", nil)
	badResp, err := http.DefaultClient.Do(badDel)
	if err != nil {
		t.Fatalf("DELETE invalid shell: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid shell id, got %d", badResp.StatusCode)
	}

	// Deleting sh1 stops only sh1; sh2 stays alive.
	delSh1, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/sessions/"+sess.ID+"/shells/"+sh1.ShellID, nil)
	delSh1Resp, err := http.DefaultClient.Do(delSh1)
	if err != nil || delSh1Resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE sh1: status=%v err=%v", delSh1Resp.StatusCode, err)
	}
	delSh1Resp.Body.Close()

	got := listShells()
	if len(got) != 1 || got[0].ShellID != sh2.ShellID {
		t.Fatalf("expected only sh2 (%q) remaining, got %+v", sh2.ShellID, got)
	}

	// Deleting the session cleans up all remaining shells.
	delSess, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/sessions/"+sess.ID, nil)
	delSessResp, err := http.DefaultClient.Do(delSess)
	if err != nil || delSessResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE session: status=%v err=%v", delSessResp.StatusCode, err)
	}
	delSessResp.Body.Close()

	if _, err := ptyMgr.Get(sh2.ShellID); err != pty.ErrNotFound {
		t.Fatalf("expected sh2 stopped on session delete, got err=%v", err)
	}
}

func TestResearchSessionWithoutWorkspace(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	apiSrv := New(store, ptyMgr, nil)
	apiSrv.SetResearchDir(filepath.Join(t.TempDir(), "research"))
	srv := httptest.NewServer(apiSrv)
	defer srv.Close()

	// 1. Creating a research session with empty workspace_id succeeds with no projects registered.
	reqBody, _ := json.Marshal(map[string]any{
		"title":         "System design brainstorming",
		"agent_command": "echo RESEARCH_OK && " + testSleepCmd(5),
	})
	resp, err := http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(reqBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions (research): status=%v err=%v", resp.StatusCode, err)
	}
	var sess db.Session
	if err := json.NewDecoder(resp.Body).Decode(&sess); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	resp.Body.Close()

	if sess.WorkspaceID != db.ResearchWorkspaceID {
		t.Fatalf("expected workspace_id %q, got %q", db.ResearchWorkspaceID, sess.WorkspaceID)
	}
	if sess.BranchName != "research" {
		t.Fatalf("expected branch_name %q, got %q", "research", sess.BranchName)
	}

	// 2. Built-in research workspace is hidden from GET /api/workspaces.
	resp, err = http.Get(srv.URL + "/api/workspaces")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/workspaces: status=%v err=%v", resp.StatusCode, err)
	}
	var wss []db.Workspace
	if err := json.NewDecoder(resp.Body).Decode(&wss); err != nil {
		t.Fatalf("decode workspaces: %v", err)
	}
	resp.Body.Close()
	if len(wss) != 0 {
		t.Fatalf("expected 0 user workspaces, got %d (%+v)", len(wss), wss)
	}

	// 3. Built-in research workspace cannot be deleted.
	delWsReq, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/workspaces/"+db.ResearchWorkspaceID, nil)
	delWsResp, err := http.DefaultClient.Do(delWsReq)
	if err != nil {
		t.Fatalf("DELETE research workspace: %v", err)
	}
	delWsResp.Body.Close()
	if delWsResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting research workspace, got %d", delWsResp.StatusCode)
	}

	// 4. use_worktree is rejected for research threads.
	badReq, _ := json.Marshal(map[string]any{
		"workspace_id":  db.ResearchWorkspaceID,
		"agent_command": "echo hi",
		"use_worktree":  true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(badReq))
	if err != nil {
		t.Fatalf("POST research with worktree: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for research worktree, got %d", resp.StatusCode)
	}

	// 5. Diff reports is_git_repo=false and merge is rejected.
	resp, err = http.Get(srv.URL + "/api/sessions/" + sess.ID + "/diff")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET diff: status=%v err=%v", resp.StatusCode, err)
	}
	var diffBody map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&diffBody)
	resp.Body.Close()
	if isGit, _ := diffBody["is_git_repo"].(bool); isGit {
		t.Fatalf("expected is_git_repo=false, got %+v", diffBody)
	}

	resp, err = http.Post(srv.URL+"/api/sessions/"+sess.ID+"/merge", "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatalf("POST merge: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 merging research session, got %d", resp.StatusCode)
	}

	// 6. Deleting research session cleans up cleanly.
	delReq, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/sessions/"+sess.ID, nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE session: status=%v err=%v", delResp.StatusCode, err)
	}
	delResp.Body.Close()
}

func TestAppSettingsAndSessionModelEndpoints(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	h := New(store, ptyMgr, nil)
	h.researchDir = t.TempDir()
	defer h.Close()

	srv := httptest.NewServer(h)
	defer srv.Close()

	// PUT and GET /api/settings persist in SQLite.
	putReq, _ := http.NewRequest(
		http.MethodPut,
		srv.URL+"/api/settings",
		bytes.NewReader([]byte(`{"prefs":{"defaultModelId":"Gemini Neon (Low)"},"fav_models":["Gemini Neon (Low)"]}`)),
	)
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/settings: status=%v err=%v", putResp.StatusCode, err)
	}
	putResp.Body.Close()

	getResp, err := http.Get(srv.URL + "/api/settings")
	if err != nil || getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/settings: status=%v err=%v", getResp.StatusCode, err)
	}
	var settings struct {
		Prefs struct {
			DefaultModelID string `json:"defaultModelId"`
		} `json:"prefs"`
		FavModels []string `json:"fav_models"`
	}
	if err := json.NewDecoder(getResp.Body).Decode(&settings); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	getResp.Body.Close()
	if settings.Prefs.DefaultModelID != "Gemini Neon (Low)" || len(settings.FavModels) != 1 {
		t.Fatalf("unexpected settings response: %+v", settings)
	}

	// Invalid key must be rejected.
	badPut, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/settings", bytes.NewReader([]byte(`{"bad key!":1}`)))
	badPut.Header.Set("Content-Type", "application/json")
	badResp, err := http.DefaultClient.Do(badPut)
	if err != nil {
		t.Fatalf("PUT bad key: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid setting key, got %d", badResp.StatusCode)
	}

	// Session model_id persists on create and PATCH /api/sessions/{id}/model.
	createBody, _ := json.Marshal(map[string]any{
		"workspace_id":  db.ResearchWorkspaceID,
		"agent_command": "echo hi",
		"model_id":      "Gemini Neon (Medium)",
	})
	resp, err := http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(createBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions: status=%v err=%v", resp.StatusCode, err)
	}
	var sess db.Session
	_ = json.NewDecoder(resp.Body).Decode(&sess)
	resp.Body.Close()
	if sess.ModelID != "Gemini Neon (Medium)" {
		t.Fatalf("expected model_id on create, got %q", sess.ModelID)
	}

	patchReq, _ := http.NewRequest(
		http.MethodPatch,
		srv.URL+"/api/sessions/"+sess.ID+"/model",
		bytes.NewReader([]byte(`{"model_id":"Gemini Neon (Low)"}`)),
	)
	patchReq.Header.Set("Content-Type", "application/json")
	patchResp, err := http.DefaultClient.Do(patchReq)
	if err != nil || patchResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH session model: status=%v err=%v", patchResp.StatusCode, err)
	}
	var updated db.Session
	_ = json.NewDecoder(patchResp.Body).Decode(&updated)
	patchResp.Body.Close()
	if updated.ModelID != "Gemini Neon (Low)" {
		t.Fatalf("expected updated model_id, got %q", updated.ModelID)
	}

	// PATCH /api/sessions/{id}/title updates title and rejects empty title.
	titleReq, _ := http.NewRequest(
		http.MethodPatch,
		srv.URL+"/api/sessions/"+sess.ID+"/title",
		bytes.NewReader([]byte(`{"title":"Custom Thread Title"}`)),
	)
	titleReq.Header.Set("Content-Type", "application/json")
	titleResp, err := http.DefaultClient.Do(titleReq)
	if err != nil || titleResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH session title: status=%v err=%v", titleResp.StatusCode, err)
	}
	var titled db.Session
	_ = json.NewDecoder(titleResp.Body).Decode(&titled)
	titleResp.Body.Close()
	if titled.Title != "Custom Thread Title" {
		t.Fatalf("expected updated title, got %q", titled.Title)
	}

	emptyTitleReq, _ := http.NewRequest(
		http.MethodPatch,
		srv.URL+"/api/sessions/"+sess.ID+"/title",
		bytes.NewReader([]byte(`{"title":"   "}`)),
	)
	emptyTitleReq.Header.Set("Content-Type", "application/json")
	emptyTitleResp, err := http.DefaultClient.Do(emptyTitleReq)
	if err != nil {
		t.Fatalf("PATCH empty title: %v", err)
	}
	emptyTitleResp.Body.Close()
	if emptyTitleResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty title, got %d", emptyTitleResp.StatusCode)
	}

	// POST /api/sessions/{id}/stop terminates a running PTY session and sets status to idle.
	sleepBody, _ := json.Marshal(map[string]any{
		"workspace_id":  db.ResearchWorkspaceID,
		"agent_command": testSleepCmd(30),
	})
	sleepResp, err := http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(sleepBody))
	if err != nil || sleepResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST sleep session: status=%v err=%v", sleepResp.StatusCode, err)
	}
	var runningSess db.Session
	_ = json.NewDecoder(sleepResp.Body).Decode(&runningSess)
	sleepResp.Body.Close()

	stopResp, err := http.Post(srv.URL+"/api/sessions/"+runningSess.ID+"/stop", "application/json", nil)
	if err != nil || stopResp.StatusCode != http.StatusOK {
		t.Fatalf("POST stop session: status=%v err=%v", stopResp.StatusCode, err)
	}
	var stopped db.Session
	_ = json.NewDecoder(stopResp.Body).Decode(&stopped)
	stopResp.Body.Close()
	if stopped.Status != "idle" || stopped.IsWorking {
		t.Fatalf("expected idle & not working after stop, got status=%q is_working=%v", stopped.Status, stopped.IsWorking)
	}
}

func TestActiveWorkingSessionCount(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	apiSrv := New(store, ptyMgr, http.NotFoundHandler())
	defer apiSrv.Close()

	ctx := context.Background()
	if got := apiSrv.ActiveWorkingSessionCount(ctx); got != 0 {
		t.Fatalf("expected 0 active sessions initially, got %d", got)
	}

	if _, err := store.CreateWorkspace(ctx, db.Workspace{
		ID:       db.ResearchWorkspaceID,
		Name:     "Research",
		RepoPath: t.TempDir(),
	}); err != nil {
		t.Fatalf("create workspace: %v", err)
	}

	// Non-ACP running session is counted; idle ACP session is not.
	if _, err := store.CreateSession(ctx, db.Session{
		ID:           "pty-running",
		WorkspaceID:  db.ResearchWorkspaceID,
		AgentCommand: "sleep 30",
		Status:       "running",
	}); err != nil {
		t.Fatalf("create running pty session: %v", err)
	}
	if _, err := store.CreateSession(ctx, db.Session{
		ID:           "acp-idle",
		WorkspaceID:  db.ResearchWorkspaceID,
		AgentCommand: "agy acp",
		Status:       "running",
	}); err != nil {
		t.Fatalf("create idle acp session: %v", err)
	}
	if got := apiSrv.ActiveWorkingSessionCount(ctx); got != 1 {
		t.Fatalf("expected 1 active session, got %d", got)
	}

	if err := store.UpdateSessionStatus(ctx, "pty-running", "idle"); err != nil {
		t.Fatalf("mark pty session idle: %v", err)
	}
	if got := apiSrv.ActiveWorkingSessionCount(ctx); got != 0 {
		t.Fatalf("expected 0 active sessions after idle, got %d", got)
	}
}
