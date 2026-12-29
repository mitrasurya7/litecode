package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func TestMockACPHelper(t *testing.T) {
	reply := os.Getenv("LITECODE_MOCK_ACP_REPLY")
	if reply == "" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			fmt.Fprintf(os.Stdout, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}`+"\n", req.ID)
		case "session/new":
			fmt.Fprintf(os.Stdout, `{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"btw-sess-1"}}`+"\n", req.ID)
		case "session/prompt":
			chunk, _ := json.Marshal(reply)
			fmt.Fprintf(os.Stdout, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"btw-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":%s}}}}`+"\n", chunk)
			fmt.Fprintf(os.Stdout, `{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}`+"\n", req.ID)
		}
	}
	os.Exit(0)
}

func mockACPCommand(t *testing.T, reply string) string {
	t.Helper()
	t.Setenv("LITECODE_MOCK_ACP_REPLY", reply)
	return os.Args[0] + " -test.run=^TestMockACPHelper$ -- acp"
}

func TestSessionBtwJSONAndSSEWithoutPollutingMainHistory(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	apiSrv := New(store, ptyMgr, nil)
	defer apiSrv.Close()
	srv := httptest.NewServer(apiSrv)
	defer srv.Close()

	repoDir := initRepo(t)
	mockACP := mockACPCommand(t, "Quick sidechat answer.")

	ctx := context.Background()
	ws, err := store.CreateWorkspace(ctx, db.Workspace{ID: "ws-btw", Name: "demo", RepoPath: repoDir})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	sess, err := store.CreateSession(ctx, db.Session{
		ID:           "sess-btw",
		WorkspaceID:  ws.ID,
		Title:        "Main feature",
		BranchName:   "main",
		WorktreePath: repoDir,
		AgentCommand: mockACP,
		Status:       "idle",
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.AppendSessionEvent(ctx, sess.ID, `{"type":"user","text":"Implement auth"}`); err != nil {
		t.Fatalf("AppendSessionEvent: %v", err)
	}

	// 1. JSON mode
	payload, _ := json.Marshal(btwRequest{
		Question: "What JWT library are we using?",
		History:  []btwMessage{{Role: "user", Text: "Earlier Q"}, {Role: "assistant", Text: "Earlier A"}},
		Stream:   false,
	})
	resp, err := http.Post(srv.URL+"/api/sessions/"+sess.ID+"/btw", "application/json", bytes.NewReader(payload))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /btw JSON: status=%v err=%v", resp.StatusCode, err)
	}
	var jsonRes map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&jsonRes)
	resp.Body.Close()
	if jsonRes["answer"] != "Quick sidechat answer." {
		t.Fatalf("unexpected /btw answer: %+v", jsonRes)
	}

	// 2. SSE streaming mode
	streamPayload, _ := json.Marshal(btwRequest{
		Question: "And where is token expiry set?",
		Stream:   true,
	})
	resp, err = http.Post(srv.URL+"/api/sessions/"+sess.ID+"/btw", "application/json", bytes.NewReader(streamPayload))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /btw SSE: status=%v err=%v", resp.StatusCode, err)
	}
	rawSSE, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(rawSSE), "Quick sidechat answer.") || !strings.Contains(string(rawSSE), `"done":true`) {
		t.Fatalf("unexpected SSE output: %q", string(rawSSE))
	}

	// 3. Main session persisted events MUST remain untouched (still only the original 1 event).
	events, err := store.ListSessionEvents(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ListSessionEvents: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected main session events untouched (len=1), got %d", len(events))
	}

	// 4. Empty question must return 400.
	badResp, err := http.Post(srv.URL+"/api/sessions/"+sess.ID+"/btw", "application/json", bytes.NewBufferString(`{"question":"   "}`))
	if err != nil {
		t.Fatalf("POST /btw empty: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty question, got %d", badResp.StatusCode)
	}
}
