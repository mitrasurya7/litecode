package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func callTestLiteCodeMCP(t *testing.T, url, token, sessionID, method string, params any) (*http.Response, mcpRPCResponse) {
	t.Helper()
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
	}
	if params != nil {
		payload["params"] = params
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal rpc: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set(litecodeMCPTokenHeader, token)
	}
	if sessionID != "" {
		req.Header.Set(litecodeMCPSessionHeader, sessionID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do rpc %s: %v", method, err)
	}
	defer resp.Body.Close()
	var rpcResp mcpRPCResponse
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
			t.Fatalf("decode rpc %s: %v", method, err)
		}
	}
	return resp, rpcResp
}

func TestLiteCodeMCPServerLifecycleAndAuth(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	apiSrv := New(store, ptyMgr, nil)
	apiSrv.SetListenAddr("127.0.0.1:27480", 27480)
	srv := httptest.NewServer(apiSrv)
	defer srv.Close()

	mcpURL := srv.URL + "/api/mcp/litecode"

	// 1. Missing / wrong token is rejected.
	resp, _ := callTestLiteCodeMCP(t, mcpURL, "wrong-token", "", "initialize", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad token, got %d", resp.StatusCode)
	}

	// Verify built-in MCP server config generation.
	if _, ok := apiSrv.litecodeMCPServerConfig(acpLoginSessionID); ok {
		t.Fatal("expected acp-login session to skip built-in litecode MCP")
	}
	cfg, ok := apiSrv.litecodeMCPServerConfig("sess-123")
	if !ok || cfg.Name != "litecode" || cfg.Transport != "http" {
		t.Fatalf("unexpected litecode MCP config: ok=%v cfg=%+v", ok, cfg)
	}

	// 2. Initialize & tools/list succeed with valid token.
	resp, initRes := callTestLiteCodeMCP(t, mcpURL, apiSrv.mcpToken, "", "initialize", nil)
	if resp.StatusCode != http.StatusOK || initRes.Error != nil {
		t.Fatalf("initialize failed: status=%d err=%+v", resp.StatusCode, initRes.Error)
	}
	_, listRes := callTestLiteCodeMCP(t, mcpURL, apiSrv.mcpToken, "", "tools/list", nil)
	if listRes.Error != nil {
		t.Fatalf("tools/list failed: %+v", listRes.Error)
	}

	// 3. Create workspace & parent session.
	repoDir := initRepo(t)
	wsBody, _ := json.Marshal(map[string]string{"name": "mcp-demo", "repo_path": repoDir})
	wsResp, err := http.Post(srv.URL+"/api/workspaces", "application/json", bytes.NewReader(wsBody))
	if err != nil || wsResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/workspaces failed: %v", err)
	}
	var ws db.Workspace
	_ = json.NewDecoder(wsResp.Body).Decode(&ws)
	wsResp.Body.Close()

	parentReq, _ := json.Marshal(map[string]any{
		"workspace_id":  ws.ID,
		"title":         "Parent ACP",
		"agent_command": testSleepCmd(10),
		"use_worktree":  true,
	})
	pResp, err := http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(parentReq))
	if err != nil || pResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions failed: %v", err)
	}
	var parent db.Session
	_ = json.NewDecoder(pResp.Body).Decode(&parent)
	pResp.Body.Close()

	// 4. Spawn sub-agent via MCP tool.
	_, spawnRes := callTestLiteCodeMCP(t, mcpURL, apiSrv.mcpToken, parent.ID, "tools/call", map[string]any{
		"name": "litecode_spawn_subagent",
		"arguments": map[string]any{
			"title":         "Child via MCP",
			"role":          "Tester",
			"agent_command": testSleepCmd(10),
			"prompt":        "Run tests",
			"use_worktree":  true,
		},
	})
	if spawnRes.Error != nil {
		t.Fatalf("spawn via mcp failed: %+v", spawnRes.Error)
	}
	var toolOut struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	rawResult, _ := json.Marshal(spawnRes.Result)
	_ = json.Unmarshal(rawResult, &toolOut)
	if toolOut.IsError || len(toolOut.Content) == 0 {
		t.Fatalf("unexpected spawn tool output: %+v", toolOut)
	}
	var spawnedPayload struct {
		Subagent db.Session `json:"subagent"`
	}
	if err := json.Unmarshal([]byte(toolOut.Content[0].Text), &spawnedPayload); err != nil {
		t.Fatalf("unmarshal spawned subagent: %v", err)
	}
	child := spawnedPayload.Subagent
	if child.ParentSessionID != parent.ID {
		t.Fatalf("expected parent %s, got %s", parent.ID, child.ParentSessionID)
	}
	if _, err := os.Stat(child.WorktreePath); err != nil {
		t.Fatalf("expected child worktree to exist: %v", err)
	}

	// 5. Unrelated session cannot cancel/delete another session's child.
	_, unauthRes := callTestLiteCodeMCP(t, mcpURL, apiSrv.mcpToken, "other-session", "tools/call", map[string]any{
		"name": "litecode_cancel_subagent",
		"arguments": map[string]any{
			"session_id": child.ID,
			"delete":     true,
		},
	})
	rawUnauth, _ := json.Marshal(unauthRes.Result)
	_ = json.Unmarshal(rawUnauth, &toolOut)
	if !toolOut.IsError {
		t.Fatal("expected authorization error for unrelated caller session")
	}

	// 6. Parent cancels & deletes child via MCP; worktree must be cleaned up.
	_, cancelRes := callTestLiteCodeMCP(t, mcpURL, apiSrv.mcpToken, parent.ID, "tools/call", map[string]any{
		"name": "litecode_cancel_subagent",
		"arguments": map[string]any{
			"session_id": child.ID,
			"delete":     true,
		},
	})
	rawCancel, _ := json.Marshal(cancelRes.Result)
	_ = json.Unmarshal(rawCancel, &toolOut)
	if toolOut.IsError {
		t.Fatalf("cancel/delete via mcp failed: %+v", toolOut)
	}
	if _, err := os.Stat(child.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected child worktree to be removed, stat err=%v", err)
	}

	// 7. Browser MCP tool status & validation.
	_, browserRes := callTestLiteCodeMCP(t, mcpURL, apiSrv.mcpToken, parent.ID, "tools/call", map[string]any{
		"name": "litecode_browser",
		"arguments": map[string]any{
			"action": "status",
		},
	})
	rawBrowser, _ := json.Marshal(browserRes.Result)
	_ = json.Unmarshal(rawBrowser, &toolOut)
	if toolOut.IsError {
		t.Fatalf("litecode_browser status failed: %+v", toolOut)
	}
}
