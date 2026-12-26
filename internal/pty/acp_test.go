package pty

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIsACPCommand(t *testing.T) {
	if !IsACPCommand("agy acp --stdio --sandbox") {
		t.Fatal("expected true for agy acp --stdio --sandbox")
	}
	if !IsACPCommand("agy acp") {
		t.Fatal("expected true for agy acp")
	}
	if !IsACPCommand("omp --mode=acp") {
		t.Fatal("expected true for omp --mode=acp")
	}
	if !IsACPCommand("omp --mode acp") {
		t.Fatal("expected true for omp --mode acp")
	}
	if !IsACPCommand("opencode acp") {
		t.Fatal("expected true for opencode acp")
	}
	if IsACPCommand("omp --mode=text") {
		t.Fatal("expected false for omp --mode=text")
	}
	if IsACPCommand("omp --mode") {
		t.Fatal("expected false for omp --mode")
	}
	if IsACPCommand("agy --sandbox") {
		t.Fatal("expected false for agy --sandbox")
	}
	if IsACPCommand("sh") {
		t.Fatal("expected false for sh")
	}
}

func TestACPManagerConfigOptionsHandshake(t *testing.T) {
	mock := `import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"protocolVersion":1,"agentInfo":{"name":"mock-omp"}}}) + "\n")
        sys.stdout.flush()
    elif m == "session/new":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{
            "sessionId":"sess-omp-1",
            "configOptions":[
                {"id":"mode","category":"mode","currentValue":"default","options":[{"value":"default","name":"Default"},{"value":"plan","name":"Plan"}]},
                {"id":"model","category":"model","currentValue":"m1","options":[{"value":"m1","name":"Model 1","description":"First"}]}
            ]
        }}) + "\n")
        sys.stdout.flush()
    elif m == "session/set_config_option":
        params = msg.get("params", {})
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{
            "configOptions":[{"id":params.get("configId"),"category":"model","currentValue":params.get("value"),"options":[]}]
        }}) + "\n")
        sys.stdout.flush()
    elif m == "session/set_model":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"error":{"code":-32603,"message":"Unknown ACP ext method: session/set_model"}}) + "\n")
        sys.stdout.flush()
`
	script := filepath.Join(t.TempDir(), "mock_omp_acp.py")
	if err := os.WriteFile(script, []byte(mock), 0o700); err != nil {
		t.Fatal(err)
	}
	mgr := NewACPManager()
	mgr.SetHome(t.TempDir())
	defer mgr.CloseAll()

	proc, err := mgr.Start("omp-test", t.TempDir(), "python3 "+script, "", nil)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	_, ch, unsub := proc.Subscribe()
	defer unsub()

	deadline := time.After(5 * time.Second)
	var gotModel, gotMode bool
	for !(gotModel && gotMode) {
		select {
		case ev := <-ch:
			if ev.Type == "meta" && len(ev.Models) == 1 && ev.Models[0].ID == "m1" && ev.CurrentModel == "m1" {
				gotModel = true
			}
			if ev.Type == "meta" && len(ev.Modes) == 2 && ev.CurrentMode == "default" {
				gotMode = true
			}
			if ev.Type == "error" {
				t.Fatalf("unexpected error: %s", ev.Text)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for configOptions meta (gotModel=%v gotMode=%v)", gotModel, gotMode)
		}
	}
	if err := proc.SetModel("m2"); err != nil {
		t.Fatalf("SetModel via configOptions failed: %v", err)
	}
}

func TestACPManagerHandshakePromptAndStream(t *testing.T) {
	// Tiny mock ACP server written in Python (no external deps).
	mock := `import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"protocolVersion":1,"agentInfo":{"name":"mock"}}}) + "\n")
        sys.stdout.flush()
    elif m == "session/new":
        sys.stdout.write(json.dumps({
            "jsonrpc":"2.0",
            "id":mid,
            "result":{
                "sessionId":"mock-sess-1",
                "models":{
                    "currentModelId":"model-a",
                    "availableModels":[{"modelId":"model-a","name":"Model A"},{"modelId":"model-b","name":"Model B"}]
                },
                "modes":{
                    "currentModeId":"auto",
                    "availableModes":[{"id":"auto","name":"Auto"},{"id":"plan","name":"Plan"}]
                }
            }
        }) + "\n")
        sys.stdout.flush()
    elif m == "session/set_model":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{}}) + "\n")
        sys.stdout.flush()
    elif m == "session/set_mode":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{}}) + "\n")
        sys.stdout.flush()
    elif m == "session/prompt":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"mock-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"t1","title":"read main.go","status":"completed"}}}) + "\n")
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"mock-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Hello from mock ACP"}}}}) + "\n")
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"stopReason":"end_turn"}}) + "\n")
        sys.stdout.flush()
`
	dir := t.TempDir()
	script := filepath.Join(dir, "mock_acp.py")
	if err := os.WriteFile(script, []byte(mock), 0o755); err != nil {
		t.Fatalf("write mock: %v", err)
	}

	mgr := NewACPManager()
	defer mgr.CloseAll()

	proc, err := mgr.Start("acp-1", dir, "python3 "+script, "hi", nil)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	snapshot, ch, unsub := proc.Subscribe()
	defer unsub()

	var assistant strings.Builder
	sawTool := false
	sawDone := false
	sawMeta := false

	process := func(ev ACPEvent) {
		switch ev.Type {
		case "meta":
			if len(ev.Models) == 2 && ev.CurrentModel == "model-a" && len(ev.Modes) == 2 && ev.CurrentMode == "auto" {
				sawMeta = true
			}
		case "assistant_chunk":
			assistant.WriteString(ev.Text)
		case "tool_call":
			if ev.Title == "read main.go" && ev.Status == "completed" {
				sawTool = true
			}
		case "turn_done":
			sawDone = true
		}
	}

	for _, ev := range snapshot {
		process(ev)
	}

	timeout := time.After(4 * time.Second)
	for !sawDone {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("channel closed early, assistant=%q", assistant.String())
			}
			process(ev)
		case <-timeout:
			t.Fatalf("timed out waiting for ACP turn_done, assistant=%q tool=%v", assistant.String(), sawTool)
		}
	}

	if assistant.String() != "Hello from mock ACP" {
		t.Fatalf("unexpected assistant output: %q", assistant.String())
	}
	if !sawTool {
		t.Fatal("expected to receive tool_call event")
	}
	if !sawMeta {
		t.Fatal("expected to receive meta event with models and modes")
	}
	if proc.IsWorking() {
		t.Fatal("expected ACP process to be idle (IsWorking=false) after turn_done")
	}
	if mgr.WorkingSessions()["acp-1"] {
		t.Fatal("expected WorkingSessions to omit idle ACP session after turn_done")
	}
	if err := proc.SetModel("model-b"); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	if err := proc.SetMode("plan"); err != nil {
		t.Fatalf("SetMode: %v", err)
	}

	if err := mgr.Stop("acp-1"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestACPEnvIsolation(t *testing.T) {
	home := t.TempDir()
	env := ACPEnv(home)
	wantHome := "HOME=" + home
	wantCfg := "XDG_CONFIG_HOME=" + filepath.Join(home, ".config")
	wantData := "XDG_DATA_HOME=" + filepath.Join(home, ".local", "share")

	foundHome, foundCfg, foundData := false, false, false
	for _, kv := range env {
		switch kv {
		case wantHome:
			foundHome = true
		case wantCfg:
			foundCfg = true
		case wantData:
			foundData = true
		}
	}
	if !foundHome || !foundCfg || !foundData {
		t.Fatalf("missing isolated env vars: home=%v cfg=%v data=%v", foundHome, foundCfg, foundData)
	}
}

func TestNormalizePermissionMode(t *testing.T) {
	cases := map[string]string{
		"":                  PermissionApprovalRequired,
		"unknown":           PermissionApprovalRequired,
		"approval-required": PermissionApprovalRequired,
		"auto-accept-edits": PermissionAutoAcceptEdits,
		"AUTO":              PermissionAuto,
		"full-access":       PermissionFullAccess,
	}
	for in, want := range cases {
		if got := NormalizePermissionMode(in); got != want {
			t.Fatalf("NormalizePermissionMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShouldAutoApprove(t *testing.T) {
	// Approval required never auto-approves.
	if shouldAutoApprove(PermissionApprovalRequired, "edit", "Edit main.go") {
		t.Fatal("approval-required should not auto-approve edits")
	}

	// Auto-accept edits approves edits, rejects shell/read/delete.
	if !shouldAutoApprove(PermissionAutoAcceptEdits, "edit", "Edit main.go") {
		t.Fatal("auto-accept-edits should approve edit kind")
	}
	if !shouldAutoApprove(PermissionAutoAcceptEdits, "", "Write src/app.ts") {
		t.Fatal("auto-accept-edits should approve write title")
	}
	if shouldAutoApprove(PermissionAutoAcceptEdits, "execute", "Run npm test") {
		t.Fatal("auto-accept-edits should not approve execute kind")
	}
	if shouldAutoApprove(PermissionAutoAcceptEdits, "", "Run shell command") {
		t.Fatal("auto-accept-edits should not approve shell command title")
	}

	// Auto approves edits and safe reads, rejects dangerous commands and deletes.
	if !shouldAutoApprove(PermissionAuto, "read", "Read config.json") {
		t.Fatal("auto should approve read kind")
	}
	if !shouldAutoApprove(PermissionAuto, "edit", "Edit app.go") {
		t.Fatal("auto should approve edit kind")
	}
	if !shouldAutoApprove(PermissionAuto, "", "git status") {
		t.Fatal("auto should approve git status")
	}
	if shouldAutoApprove(PermissionAuto, "", "rm -rf /tmp/foo") {
		t.Fatal("auto should reject rm -rf")
	}
	if shouldAutoApprove(PermissionAuto, "delete", "Delete file") {
		t.Fatal("auto should reject delete kind")
	}

	// Full access approves everything.
	if !shouldAutoApprove(PermissionFullAccess, "execute", "rm -rf /tmp/foo") {
		t.Fatal("full-access should approve all actions")
	}
}

func TestPickAllowOption(t *testing.T) {
	opts := []ACPPermissionOption{
		{OptionID: "reject", Name: "Reject", Kind: "reject_once"},
		{OptionID: "once", Name: "Allow once", Kind: "allow_once"},
		{OptionID: "always", Name: "Allow always", Kind: "allow_always"},
	}

	got, ok := pickAllowOption(opts, PermissionAutoAcceptEdits)
	if !ok || got.OptionID != "once" {
		t.Fatalf("expected allow_once for auto-accept-edits, got %+v (ok=%v)", got, ok)
	}

	got, ok = pickAllowOption(opts, PermissionFullAccess)
	if !ok || got.OptionID != "always" {
		t.Fatalf("expected allow_always for full-access, got %+v (ok=%v)", got, ok)
	}

	_, ok = pickAllowOption([]ACPPermissionOption{{OptionID: "r", Name: "Deny", Kind: "reject_once"}}, PermissionFullAccess)
	if ok {
		t.Fatal("expected no allow option when only reject is present")
	}
}

func TestParsePromptUsage(t *testing.T) {
	ev := parsePromptUsage([]byte(`{"stopReason":"end_turn","usage":{"inputTokens":1200,"outputTokens":350,"thoughtTokens":50,"cachedReadTokens":400}}`))
	if ev == nil {
		t.Fatal("expected non-nil usage event")
	}
	if ev.Type != "usage" || ev.Status != "turn" {
		t.Fatalf("unexpected type/status: %+v", ev)
	}
	if ev.InputTokens != 1200 || ev.OutputTokens != 400 || ev.CachedTokens != 400 || ev.TotalTokens != 1600 {
		t.Fatalf("unexpected token counts: %+v", ev)
	}

	ev2 := parsePromptUsage([]byte(`{"_meta":{"usage":{"input_tokens":500,"output_tokens":125,"total_tokens":625}}}`))
	if ev2 == nil || ev2.InputTokens != 500 || ev2.OutputTokens != 125 || ev2.TotalTokens != 625 {
		t.Fatalf("expected _meta.usage parsing to succeed, got %+v", ev2)
	}

	if got := parsePromptUsage([]byte(`{"stopReason":"end_turn"}`)); got != nil {
		t.Fatalf("expected nil for response without usage, got %+v", got)
	}
}

type discardWriteCloser struct{}

func (discardWriteCloser) Write(p []byte) (int, error) { return len(p), nil }
func (discardWriteCloser) Close() error                { return nil }

func TestPendingApprovalTrackingAndResolve(t *testing.T) {
	p := &ACPProcess{
		id:             "sess-approval",
		stdin:          discardWriteCloser{},
		permissionMode: PermissionApprovalRequired,
		subscribers:    make(map[chan ACPEvent]struct{}),
	}

	rawID := []byte(`42`)
	params := []byte(`{"toolCall":{"title":"Run rm -rf build","kind":"execute"},"options":[{"optionId":"once","name":"Allow once","kind":"allow_once"}]}`)
	p.handlePermissionRequest(rawID, params)

	title, count := p.PendingApproval()
	if count != 1 || title != "Run rm -rf build" {
		t.Fatalf("expected pending approval (1, Run rm -rf build), got (%d, %q)", count, title)
	}

	if err := p.RespondPermission(rawID, "once"); err != nil {
		t.Fatalf("RespondPermission: %v", err)
	}
	title, count = p.PendingApproval()
	if count != 0 || title != "" {
		t.Fatalf("expected pending approval cleared after response, got (%d, %q)", count, title)
	}
}

func TestACPManagerIdleAutoClose(t *testing.T) {
	mock := `import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"protocolVersion":1}}) + "\n")
        sys.stdout.flush()
    elif m == "session/new":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"sessionId":"sess-idle"}}) + "\n")
        sys.stdout.flush()
`
	script := filepath.Join(t.TempDir(), "mock_idle_acp.py")
	if err := os.WriteFile(script, []byte(mock), 0o700); err != nil {
		t.Fatal(err)
	}

	mgr := NewACPManager()
	mgr.SetHome(t.TempDir())
	mgr.SetIdleTimeout(150 * time.Millisecond)
	defer mgr.CloseAll()

	exited := make(chan error, 1)
	if _, err := mgr.Start("idle-test", t.TempDir(), "python3 "+script, "", func(code int, err error) {
		if code != 0 {
			exited <- errors.New("expected exit code 0 on idle close")
			return
		}
		exited <- err
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	select {
	case err := <-exited:
		if !errors.Is(err, ErrIdleClosed) {
			t.Fatalf("expected ErrIdleClosed, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for idle ACP process auto-close")
	}

	if _, err := mgr.Get("idle-test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected idle process removed from manager, got err=%v", err)
	}
}

func TestACPManagerHandshakeFailureCleansUpProcess(t *testing.T) {
	mock := `import sys, json, time
for line in sys.stdin:
    msg = json.loads(line)
    mid = msg.get("id")
    sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"error":{"code":-32000,"message":"boom"}}) + "\n")
    sys.stdout.flush()
    time.sleep(60)
`
	script := filepath.Join(t.TempDir(), "mock_fail_acp.py")
	if err := os.WriteFile(script, []byte(mock), 0o700); err != nil {
		t.Fatal(err)
	}

	mgr := NewACPManager()
	mgr.SetHome(t.TempDir())
	defer mgr.CloseAll()

	exited := make(chan struct{}, 1)
	if _, err := mgr.Start("fail-test", t.TempDir(), "python3 "+script, "", func(int, error) {
		exited <- struct{}{}
	}); err != nil {
		t.Fatalf("start: %v", err)
	}

	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for failed handshake process to be cleaned up")
	}

	if _, err := mgr.Get("fail-test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected failed process removed from manager, got err=%v", err)
	}
}

func TestACPManagerEvictsExcessIdleProcesses(t *testing.T) {
	mock := `import sys, json, time
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"protocolVersion":1}}) + "\n")
        sys.stdout.flush()
    elif m == "session/new":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"sessionId":"sess-evict"}}) + "\n")
        sys.stdout.flush()
    elif m == "session/prompt":
        time.sleep(2)
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"stopReason":"end_turn"}}) + "\n")
        sys.stdout.flush()
`
	script := filepath.Join(t.TempDir(), "mock_evict_acp.py")
	if err := os.WriteFile(script, []byte(mock), 0o700); err != nil {
		t.Fatal(err)
	}

	mgr := NewACPManager()
	mgr.SetHome(t.TempDir())
	mgr.SetIdleTimeout(time.Hour) // disable timer so only maxIdle eviction fires
	mgr.SetMaxIdle(1)
	defer mgr.CloseAll()

	waitReady := func(p *ACPProcess) {
		t.Helper()
		snap, ch, unsub := p.Subscribe()
		defer unsub()
		for _, ev := range snap {
			if ev.Type == "status" && ev.Status == "ready" {
				return
			}
		}
		deadline := time.After(5 * time.Second)
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					t.Fatal("channel closed before ready")
				}
				if ev.Type == "status" && ev.Status == "ready" {
					return
				}
			case <-deadline:
				t.Fatal("timed out waiting for ready")
			}
		}
	}

	evictedFirst := make(chan error, 1)
	p1, err := mgr.Start("s1", t.TempDir(), "python3 "+script, "", func(_ int, err error) {
		evictedFirst <- err
	})
	if err != nil {
		t.Fatalf("start s1: %v", err)
	}
	waitReady(p1)

	// Start a second session while s1 is idle: s1 must be evicted immediately.
	p2, err := mgr.Start("s2", t.TempDir(), "python3 "+script, "busy work", nil)
	if err != nil {
		t.Fatalf("start s2: %v", err)
	}

	select {
	case err := <-evictedFirst:
		if !errors.Is(err, ErrIdleClosed) {
			t.Fatalf("expected s1 evicted with ErrIdleClosed, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for s1 to be evicted")
	}

	// s2 is busy working, so starting s3 must NOT evict s2.
	p3, err := mgr.Start("s3", t.TempDir(), "python3 "+script, "", nil)
	if err != nil {
		t.Fatalf("start s3: %v", err)
	}
	waitReady(p3)

	if _, err := mgr.Get("s2"); err != nil {
		t.Fatalf("expected busy session s2 to remain running, got err=%v", err)
	}
	_ = p2
}

func TestSubscribeWithHistoryOverlaysResolvedPermissionsAndMeta(t *testing.T) {
	var persisted []ACPEvent
	p := &ACPProcess{
		id:               "sess-1",
		subscribers:      make(map[chan ACPEvent]struct{}),
		pendingApprovals: make(map[string]string),
		onPersist: func(_ string, ev ACPEvent) {
			persisted = append(persisted, ev)
		},
	}

	// Simulate older persisted history that is no longer in p.events.
	persisted = []ACPEvent{
		{Type: "user", Text: "first turn"},
		{Type: "permission_request", RawID: json.RawMessage("7"), Title: "Run cmd"},
	}

	// Live process has meta, resolved permission, status, and an unflushed chunk.
	p.emit(ACPEvent{Type: "meta", CurrentModel: "test-model"})
	p.emit(ACPEvent{Type: "permission_request", RawID: json.RawMessage("7"), Title: "Run cmd", Status: "resolved", Text: "Allowed"})
	p.emit(ACPEvent{Type: "assistant_chunk", Text: "hello "})
	p.emit(ACPEvent{Type: "assistant_chunk", Text: "world"})
	p.emit(ACPEvent{Type: "status", Status: "thinking"})

	snap, _, unsub := p.SubscribeWithHistory(func() []ACPEvent {
		return append([]ACPEvent(nil), persisted...)
	})
	defer unsub()

	if len(snap) < 4 {
		t.Fatalf("expected full snapshot with history + meta + status, got %+v", snap)
	}
	if snap[0].Type != "user" || snap[0].Text != "first turn" {
		t.Fatalf("expected first event to be older persisted user turn, got %+v", snap[0])
	}
	if snap[1].Type != "permission_request" || snap[1].Status != "resolved" || snap[1].Text != "Allowed" {
		t.Fatalf("expected resolved permission overlay, got %+v", snap[1])
	}
	foundMeta, foundStatus := false, false
	for _, ev := range snap {
		if ev.Type == "meta" && ev.CurrentModel == "test-model" {
			foundMeta = true
		}
		if ev.Type == "status" && ev.Status == "thinking" {
			foundStatus = true
		}
	}
	if !foundMeta || !foundStatus {
		t.Fatalf("expected meta=%v and status=%v in snapshot: %+v", foundMeta, foundStatus, snap)
	}
}
