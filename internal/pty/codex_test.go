package pty

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIsCodexAppServerCommand(t *testing.T) {
	if !IsCodexAppServerCommand("codex app-server --stdio") {
		t.Fatal("expected true for codex app-server --stdio")
	}
	if !IsACPCommand("codex app-server --stdio") {
		t.Fatal("expected IsACPCommand true for codex app-server --stdio")
	}
	if IsCodexAppServerCommand("codex") {
		t.Fatal("expected false for bare codex")
	}
	if IsACPCommand("codex") {
		t.Fatal("expected IsACPCommand false for bare codex")
	}
	if IsCodexAppServerCommand("agy acp --stdio") {
		t.Fatal("expected false for agy acp --stdio")
	}
}

const mockCodexAppServerScript = `import sys, json

turn_counter = 0

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    params = msg.get("params") or {}

    if m == "initialize":
        send({"id": mid, "result": {"userAgent": "mock-codex", "codexHome": "/tmp/.codex", "platformFamily": "unix", "platformOs": "linux"}})
    elif m == "initialized":
        pass
    elif m == "model/list":
        send({"id": mid, "result": {"data": [
            {
                "id": "gpt-6.3-astra",
                "model": "gpt-6.3-astra",
                "displayName": "GPT-6.3-Astra",
                "description": "Primary model",
                "hidden": False,
                "isDefault": True,
                "defaultReasoningEffort": "high",
                "supportedReasoningEfforts": [
                    {"reasoningEffort": "low", "description": "Fast"},
                    {"reasoningEffort": "high", "description": "Deep"}
                ]
            },
            {
                "id": "hidden-model",
                "model": "hidden-model",
                "displayName": "Hidden",
                "description": "",
                "hidden": True,
                "isDefault": False,
                "defaultReasoningEffort": "medium",
                "supportedReasoningEfforts": []
            }
        ], "nextCursor": None}})
    elif m == "thread/start":
        send({"id": mid, "result": {
            "thread": {"id": "thr-1"},
            "model": "gpt-6.3-astra",
            "reasoningEffort": "high"
        }})
    elif m == "turn/start":
        turn_counter += 1
        tid = f"turn-{turn_counter}"
        send({"id": mid, "result": {"turn": {"id": tid, "status": "inProgress"}}})
        send({"method": "turn/started", "params": {"threadId": "thr-1", "turn": {"id": tid, "status": "inProgress"}}})

        text = ""
        for item in params.get("input") or []:
            if item.get("type") == "text":
                text += item.get("text", "")

        if "need-approval" in text:
            send({
                "id": 99,
                "method": "item/commandExecution/requestApproval",
                "params": {
                    "kind": "command",
                    "threadId": "thr-1",
                    "turnId": tid,
                    "itemId": "cmd-1",
                    "startedAtMs": 1,
                    "environmentId": None,
                    "command": "rm -rf build",
                    "cwd": "/tmp"
                }
            })
            # Wait for client response on next line
            resp_line = sys.stdin.readline()
            resp = json.loads(resp_line)
            decision = (resp.get("result") or {}).get("decision")
            send({"method": "item/agentMessage/delta", "params": {"threadId": "thr-1", "turnId": tid, "itemId": "msg-1", "delta": f"decision={decision}"}})
            send({"method": "turn/completed", "params": {"threadId": "thr-1", "turn": {"id": tid, "status": "completed", "error": None}}})
        else:
            send({"method": "item/reasoning/summaryTextDelta", "params": {"threadId": "thr-1", "turnId": tid, "itemId": "r-1", "delta": "Thinking...", "summaryIndex": 0}})
            send({"method": "item/started", "params": {"threadId": "thr-1", "turnId": tid, "item": {"type": "commandExecution", "id": "c-1", "command": "git status", "status": "inProgress"}}})
            send({"method": "item/completed", "params": {"threadId": "thr-1", "turnId": tid, "item": {"type": "commandExecution", "id": "c-1", "command": "git status", "status": "completed", "exitCode": 0}}})
            send({"method": "item/agentMessage/delta", "params": {"threadId": "thr-1", "turnId": tid, "itemId": "m-1", "delta": f"echo:{params.get('model')}/{params.get('effort')}:{text}"}})
            send({"method": "thread/tokenUsage/updated", "params": {"threadId": "thr-1", "turnId": tid, "tokenUsage": {
                "total": {"totalTokens": 150, "inputTokens": 100, "cachedInputTokens": 20, "outputTokens": 40, "reasoningOutputTokens": 10},
                "last": {"totalTokens": 150, "inputTokens": 100, "cachedInputTokens": 20, "outputTokens": 40, "reasoningOutputTokens": 10},
                "modelContextWindow": 200000
            }}})
            send({"method": "turn/completed", "params": {"threadId": "thr-1", "turn": {"id": tid, "status": "completed", "error": None}}})
    elif m == "turn/interrupt":
        send({"id": mid, "result": {}})
`

func TestCodexAppServerHandshakeStreamAndApproval(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "mock_codex.py")
	if err := os.WriteFile(script, []byte(mockCodexAppServerScript), 0o755); err != nil {
		t.Fatalf("write mock: %v", err)
	}

	mgr := NewACPManager()
	mgr.SetHome(filepath.Join(dir, "acp-home"))
	defer mgr.CloseAll()

	cmd := "python3 " + script + " app-server --stdio"
	proc, err := mgr.StartWithOptions("codex-1", dir, cmd, ACPStartOptions{
		InitialPrompt:  "hello codex",
		PermissionMode: PermissionApprovalRequired,
	}, nil)
	if err != nil {
		t.Fatalf("StartWithOptions: %v", err)
	}

	snap, ch, unsub := proc.Subscribe()
	defer unsub()

	var assistant, thought strings.Builder
	var sawMeta, sawToolCompleted, sawUsage, sawDone bool

	handle := func(ev ACPEvent) {
		switch ev.Type {
		case "meta":
			if len(ev.Models) == 2 && ev.CurrentModel == "gpt-6.3-astra::high" {
				sawMeta = true
			}
		case "assistant_chunk":
			assistant.WriteString(ev.Text)
		case "thought_chunk":
			thought.WriteString(ev.Text)
		case "tool_call":
			if ev.ID == "c-1" && ev.Title == "Run git status" && ev.Status == "completed" {
				sawToolCompleted = true
			}
		case "usage":
			if ev.InputTokens == 100 && ev.OutputTokens == 50 && ev.ContextLimit == 200000 {
				sawUsage = true
			}
		case "turn_done":
			sawDone = true
		case "error":
			t.Errorf("unexpected error event: %s", ev.Text)
		}
	}

	for _, ev := range snap {
		handle(ev)
	}
	deadline := time.After(5 * time.Second)
	for !sawDone {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("stream closed early; assistant=%q", assistant.String())
			}
			handle(ev)
		case <-deadline:
			t.Fatalf("timed out waiting for codex turn_done")
		}
	}

	if !sawMeta {
		t.Fatal("expected meta event with codex models and default effort")
	}
	if thought.String() != "Thinking..." {
		t.Fatalf("unexpected thought: %q", thought.String())
	}
	if !sawToolCompleted {
		t.Fatal("expected completed tool_call event for git status")
	}
	if !sawUsage {
		t.Fatal("expected usage event from thread/tokenUsage/updated")
	}
	if assistant.String() != "echo:gpt-6.3-astra/high:hello codex" {
		t.Fatalf("unexpected assistant output: %q", assistant.String())
	}
	// Ensure Codex models did not pollute Antigravity's cached meta.
	if cachedModels, _ := mgr.CachedMeta(); len(cachedModels) != 0 {
		t.Fatalf("expected Antigravity cachedMeta to remain empty, got %d models", len(cachedModels))
	}

	// Switch model/effort and test interactive approval round-trip.
	if err := proc.SetModel("gpt-6.3-astra::low"); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	assistant.Reset()
	sawDone = false
	if err := proc.Prompt("need-approval"); err != nil {
		t.Fatalf("Prompt approval: %v", err)
	}

	deadline = time.After(5 * time.Second)
	sawPerm := false
	for !sawDone {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatal("stream closed early during approval turn")
			}
			if ev.Type == "permission_request" && ev.Status == "" {
				sawPerm = true
				if err := proc.RespondPermission(ev.RawID, "accept"); err != nil {
					t.Fatalf("RespondPermission: %v", err)
				}
			} else if ev.Type == "assistant_chunk" {
				assistant.WriteString(ev.Text)
			} else if ev.Type == "turn_done" {
				sawDone = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for approval turn (sawPerm=%v)", sawPerm)
		}
	}
	if !sawPerm {
		t.Fatal("expected permission_request event")
	}
	if assistant.String() != "decision=accept" {
		t.Fatalf("expected decision=accept, got %q", assistant.String())
	}
}

func TestCodexGenerateTextStream(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "mock_codex.py")
	if err := os.WriteFile(script, []byte(mockCodexAppServerScript), 0o755); err != nil {
		t.Fatalf("write mock: %v", err)
	}

	mgr := NewACPManager()
	mgr.SetHome(filepath.Join(dir, "acp-home"))
	defer mgr.CloseAll()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var streamed strings.Builder
	out, err := mgr.GenerateTextStream(ctx, dir, "python3 "+script+" app-server --stdio", "gpt-6.3-astra::low", "ping", func(chunk string) {
		streamed.WriteString(chunk)
	})
	if err != nil {
		t.Fatalf("GenerateTextStream: %v", err)
	}
	if out != "echo:gpt-6.3-astra/low:ping" || streamed.String() != out {
		t.Fatalf("unexpected output: out=%q streamed=%q", out, streamed.String())
	}
}
