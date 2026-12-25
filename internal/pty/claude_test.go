package pty

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIsClaudeStreamCommand(t *testing.T) {
	if !IsClaudeStreamCommand("claude -p --input-format stream-json --output-format stream-json --verbose --permission-prompt-tool stdio") {
		t.Fatal("expected true for claude stream-json command")
	}
	if !IsACPCommand("claude -p --output-format=stream-json") {
		t.Fatal("expected IsACPCommand true for claude stream-json command")
	}
	if IsClaudeStreamCommand("claude") {
		t.Fatal("expected false for bare claude")
	}
	if IsACPCommand("claude") {
		t.Fatal("expected IsACPCommand false for bare claude")
	}
}

const mockClaudeStreamScript = `import sys, json

current_model = "claude-sonnet-4-6"

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    mtype = msg.get("type")

    if mtype == "control_request":
        rid = msg.get("request_id")
        req = msg.get("request") or {}
        sub = req.get("subtype")
        if sub == "initialize":
            send({
                "type": "control_response",
                "response": {
                    "subtype": "success",
                    "request_id": rid,
                    "response": {
                        "models": [
                            {"value": "claude-sonnet-4-6", "displayName": "Sonnet 4.6", "description": "Balanced"},
                            {"value": "claude-opus-4-6", "displayName": "Opus 4.6", "description": "Deep reasoning"}
                        ]
                    }
                }
            })
        elif sub == "set_model":
            current_model = req.get("model") or current_model
            send({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {}}})
        elif sub == "set_permission_mode":
            send({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {}}})
        elif sub == "interrupt":
            send({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {}}})
        continue

    if mtype == "user":
        content = ((msg.get("message") or {}).get("content")) or ""
        send({"type": "system", "subtype": "init", "session_id": "cl-sess-1", "model": current_model})

        if "need-approval" in content:
            send({
                "type": "control_request",
                "request_id": "perm-1",
                "request": {
                    "subtype": "can_use_tool",
                    "tool_name": "Bash",
                    "input": {"command": "rm -rf dist"},
                    "tool_use_id": "tu-perm"
                }
            })
            resp_line = sys.stdin.readline()
            resp = json.loads(resp_line)
            inner = ((resp.get("response") or {}).get("response")) or {}
            behavior = inner.get("behavior")
            cmd = ((inner.get("updatedInput") or {}).get("command")) or ""
            send({"type": "stream_event", "event": {"type": "message_start"}})
            send({"type": "stream_event", "event": {"type": "content_block_delta", "delta": {"type": "text_delta", "text": f"perm={behavior}:{cmd}"}}})
            send({"type": "assistant", "message": {"content": [{"type": "text", "text": f"perm={behavior}:{cmd}"}]}})
            send({"type": "result", "subtype": "success", "is_error": False, "result": f"perm={behavior}:{cmd}"})
        else:
            send({"type": "stream_event", "event": {"type": "message_start"}})
            send({"type": "stream_event", "event": {"type": "content_block_delta", "delta": {"type": "thinking_delta", "thinking": "Inspecting repo..."}}})
            send({"type": "stream_event", "event": {"type": "content_block_start", "content_block": {"type": "tool_use", "id": "tu-1", "name": "Bash"}}})
            send({"type": "assistant", "message": {
                "content": [
                    {"type": "thinking", "thinking": "Inspecting repo..."},
                    {"type": "tool_use", "id": "tu-1", "name": "Bash", "input": {"command": "go test ./..."}},
                    {"type": "text", "text": f"claude:{current_model}:{content}"}
                ],
                "usage": {"input_tokens": 200, "output_tokens": 50, "cache_read_input_tokens": 30}
            }})
            send({"type": "user", "message": {"content": [{"type": "tool_result", "tool_use_id": "tu-1", "is_error": False}]}})
            send({"type": "result", "subtype": "success", "is_error": False, "result": f"claude:{current_model}:{content}", "usage": {"input_tokens": 200, "output_tokens": 50, "cache_read_input_tokens": 30}, "modelUsage": {current_model: {"contextWindow": 200000}}})
`

func TestClaudeStreamHandshakePromptAndApproval(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "mock_claude.py")
	if err := os.WriteFile(script, []byte(mockClaudeStreamScript), 0o755); err != nil {
		t.Fatalf("write mock: %v", err)
	}

	mgr := NewACPManager()
	mgr.SetHome(filepath.Join(dir, "acp-home"))
	defer mgr.CloseAll()

	cmd := "python3 " + script + " --output-format stream-json"
	proc, err := mgr.StartWithOptions("claude-1", dir, cmd, ACPStartOptions{
		InitialPrompt:  "hello claude",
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
			if len(ev.Models) == 2 && ev.Models[0].ID == "claude-sonnet-4-6" {
				sawMeta = true
			}
		case "assistant_chunk":
			assistant.WriteString(ev.Text)
		case "thought_chunk":
			thought.WriteString(ev.Text)
		case "tool_call":
			if ev.ID == "tu-1" && ev.Status == "completed" {
				sawToolCompleted = true
			}
		case "usage":
			if ev.ContextLimit == 200000 && ev.InputTokens == 200 && ev.OutputTokens == 50 {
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
			t.Fatal("timed out waiting for claude turn_done")
		}
	}

	if !sawMeta {
		t.Fatal("expected meta event with claude models")
	}
	if thought.String() != "Inspecting repo..." {
		t.Fatalf("unexpected thought (should not duplicate): %q", thought.String())
	}
	if !sawToolCompleted {
		t.Fatal("expected completed tool_call event")
	}
	if !sawUsage {
		t.Fatal("expected usage event with contextWindow")
	}
	if assistant.String() != "claude:claude-sonnet-4-6:hello claude" {
		t.Fatalf("unexpected assistant output: %q", assistant.String())
	}
	if cachedModels, _ := mgr.CachedMeta(); len(cachedModels) != 0 {
		t.Fatalf("expected Antigravity cachedMeta to stay empty, got %d", len(cachedModels))
	}

	// Switch model and test interactive approval round-trip (verifying no duplicate text with stream_event + assistant).
	if err := proc.SetModel("claude-opus-4-6"); err != nil {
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
				if ev.Title != "Run rm -rf dist" {
					t.Fatalf("unexpected approval title: %q", ev.Title)
				}
				if err := proc.RespondPermission(ev.RawID, "allow"); err != nil {
					t.Fatalf("RespondPermission: %v", err)
				}
			} else if ev.Type == "assistant_chunk" {
				assistant.WriteString(ev.Text)
			} else if ev.Type == "turn_done" {
				sawDone = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for claude approval turn (sawPerm=%v)", sawPerm)
		}
	}
	if !sawPerm {
		t.Fatal("expected permission_request event")
	}
	if assistant.String() != "perm=allow:rm -rf dist" {
		t.Fatalf("expected perm=allow:rm -rf dist without duplication, got %q", assistant.String())
	}
}

func TestClaudeGenerateTextStream(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "mock_claude.py")
	if err := os.WriteFile(script, []byte(mockClaudeStreamScript), 0o755); err != nil {
		t.Fatalf("write mock: %v", err)
	}

	mgr := NewACPManager()
	mgr.SetHome(filepath.Join(dir, "acp-home"))
	defer mgr.CloseAll()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var streamed strings.Builder
	out, err := mgr.GenerateTextStream(ctx, dir, "python3 "+script+" --output-format stream-json", "claude-opus-4-6", "ping", func(chunk string) {
		streamed.WriteString(chunk)
	})
	if err != nil {
		t.Fatalf("GenerateTextStream: %v", err)
	}
	if out != "claude:claude-opus-4-6:ping" || streamed.String() != out {
		t.Fatalf("unexpected output: out=%q streamed=%q", out, streamed.String())
	}
}
