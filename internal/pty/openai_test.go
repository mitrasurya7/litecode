package pty

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOpenAIAPICommandDetection(t *testing.T) {
	if !IsOpenAIAPICommand("openai-api:prov-123") {
		t.Fatal("expected IsOpenAIAPICommand true")
	}
	if !IsACPCommand("openai-api:prov-123") {
		t.Fatal("expected IsACPCommand true for openai-api command")
	}
	if got := ParseOpenAIAPIProviderID("openai-api:prov-123"); got != "prov-123" {
		t.Fatalf("got %q, want prov-123", got)
	}
	if IsOpenAIAPICommand("openai-api:") || IsOpenAIAPICommand("openai-api:a b") || IsOpenAIAPICommand("agy acp") {
		t.Fatal("expected false for invalid openai-api commands")
	}
}

func TestEffectiveOpenAIToolSteps(t *testing.T) {
	for _, tc := range []struct {
		configured int
		want       int
	}{
		{0, 20},
		{-1, 20},
		{50, 50},
		{999, 200},
	} {
		if got := effectiveOpenAIToolSteps(tc.configured); got != tc.want {
			t.Fatalf("effectiveOpenAIToolSteps(%d) = %d, want %d", tc.configured, got, tc.want)
		}
	}
}

func TestResolveInWorkDir(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	if _, err := resolveInWorkDir(root, "a/b.txt"); err != nil {
		t.Fatalf("expected valid relative path, got error: %v", err)
	}
	if _, err := resolveInWorkDir(root, "../escape.txt"); err == nil {
		t.Fatal("expected error for .. traversal")
	}
	if _, err := resolveInWorkDir(root, filepath.Join(outside, "secret.txt")); err == nil {
		t.Fatal("expected error for absolute path outside workspace")
	}

	link := filepath.Join(root, "evil-link")
	if err := os.Symlink(outside, link); err == nil {
		if _, err := resolveInWorkDir(root, "evil-link/new.txt"); err == nil {
			t.Fatal("expected error for symlink escaping workspace")
		}
	}
}

func TestOpenAISessionToolApprovalAndDeny(t *testing.T) {
	workDir := t.TempDir()
	var step atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		writeChunk := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
			if flusher != nil {
				flusher.Flush()
			}
		}

		switch step.Add(1) {
		case 1:
			// Request write_file tool call (streamed in fragments).
			writeChunk(map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{
					"tool_calls": []map[string]any{{
						"index": 0,
						"id":    "call_w1",
						"type":  "function",
						"function": map[string]any{
							"name":      "write_file",
							"arguments": `{"path":"hello.txt",`,
						},
					}},
				}}},
			})
			writeChunk(map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{
					"tool_calls": []map[string]any{{
						"index": 0,
						"function": map[string]any{
							"arguments": `"content":"hi from openai"}`,
						},
					}},
				}}},
			})
		case 2:
			// Request run_command tool call which we will DENY.
			writeChunk(map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{
					"tool_calls": []map[string]any{{
						"index": 0,
						"id":    "call_c1",
						"type":  "function",
						"function": map[string]any{
							"name":      "run_command",
							"arguments": `{"command":"echo pwned > pwned.txt"}`,
						},
					}},
				}}},
			})
		default:
			writeChunk(map[string]any{
				"choices": []map[string]any{{"delta": map[string]any{"content": "Done!"}}},
			})
			writeChunk(map[string]any{
				"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
			})
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	mgr := NewACPManager()
	mgr.SetCustomProviderResolver(func(id string) (OpenAIProviderConfig, error) {
		return OpenAIProviderConfig{
			ID:      id,
			Name:    "Mock OpenAI",
			BaseURL: srv.URL,
			APIKey:  "test-key",
			Model:   "mock-model",
		}, nil
	})
	defer mgr.CloseAll()

	proc, err := mgr.StartWithOptions("s1", workDir, "openai-api:p1", ACPStartOptions{
		PermissionMode: PermissionApprovalRequired,
	}, nil)
	if err != nil {
		t.Fatalf("StartWithOptions: %v", err)
	}

	_, sub, _ := proc.Subscribe()
	if err := proc.Prompt("create file and run command"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var gotText strings.Builder
	permCount := 0
	timeout := time.After(5 * time.Second)

loop:
	for {
		select {
		case ev, ok := <-sub:
			if !ok {
				t.Fatal("subscriber closed unexpectedly")
			}
			switch ev.Type {
			case "tool_call":
				if ev.ID == "call_2" && !strings.HasPrefix(ev.Title, "Run ") {
					t.Fatalf("expected run_command tool_call title to start with %q, got %q", "Run ", ev.Title)
				}
			case "permission_request":
				permCount++
				if permCount == 1 {
					// Approve write_file.
					if err := proc.RespondPermission(ev.RawID, "allow-once"); err != nil {
						t.Fatalf("approve write_file: %v", err)
					}
				} else {
					if !strings.HasPrefix(ev.Title, "Run ") {
						t.Fatalf("expected run_command permission title to start with %q, got %q", "Run ", ev.Title)
					}
					// Deny run_command.
					if err := proc.RespondPermission(ev.RawID, "reject-once"); err != nil {
						t.Fatalf("deny run_command: %v", err)
					}
				}
			case "assistant_chunk":
				gotText.WriteString(ev.Text)
			case "error":
				t.Fatalf("unexpected error event: %s", ev.Text)
			case "turn_done":
				break loop
			}
		case <-timeout:
			t.Fatal("timed out waiting for turn_done")
		}
	}

	if permCount != 2 {
		t.Fatalf("expected 2 permission prompts, got %d", permCount)
	}
	if data, err := os.ReadFile(filepath.Join(workDir, "hello.txt")); err != nil || string(data) != "hi from openai" {
		t.Fatalf("expected hello.txt to be written, got %q err=%v", string(data), err)
	}
	if _, err := os.Stat(filepath.Join(workDir, "pwned.txt")); !os.IsNotExist(err) {
		t.Fatal("pwned.txt must not exist because run_command was denied")
	}
	if gotText.String() != "Done!" {
		t.Fatalf("expected assistant text Done!, got %q", gotText.String())
	}
}

func TestOpenAIGenerateTextStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	mgr := NewACPManager()
	mgr.SetCustomProviderResolver(func(id string) (OpenAIProviderConfig, error) {
		return OpenAIProviderConfig{ID: id, BaseURL: srv.URL, Model: "mock"}, nil
	})
	var streamed strings.Builder
	got, err := mgr.GenerateTextStream(context.Background(), t.TempDir(), "openai-api:p1", "", "say hi", func(chunk string) {
		streamed.WriteString(chunk)
	})
	if err != nil {
		t.Fatalf("GenerateTextStream: %v", err)
	}
	if got != "Hello" || streamed.String() != "Hello" {
		t.Fatalf("got=%q streamed=%q, want Hello", got, streamed.String())
	}
}

func TestBuildOpenAIUserContentWithImages(t *testing.T) {
	workDir := t.TempDir()
	attachDir := t.TempDir()
	outsideDir := t.TempDir()

	// Minimal valid 1x1 PNG header bytes (detected as image/png by http.DetectContentType).
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde")
	attachPath := filepath.Join(attachDir, "shot.png")
	if err := os.WriteFile(attachPath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	outsidePath := filepath.Join(outsideDir, "secret.png")
	if err := os.WriteFile(outsidePath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	nonImgPath := filepath.Join(attachDir, "notes.txt")
	if err := os.WriteFile(nonImgPath, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Plain text stays a string.
	if got := buildOpenAIUserContent("hello world", workDir, attachDir); got != "hello world" {
		t.Fatalf("expected plain string, got %T", got)
	}

	// Outside path and non-image are ignored; text stays a string.
	badPrompt := fmt.Sprintf("check\n\n[Attached image \"a.png\": %s]\n[Attached image \"b.png\": %s]", outsidePath, nonImgPath)
	if got := buildOpenAIUserContent(badPrompt, workDir, attachDir); got != badPrompt {
		t.Fatalf("expected rejected paths to fall back to string, got %T", got)
	}

	// Valid attachment is encoded as data URL image_url part.
	goodPrompt := fmt.Sprintf("apa isi gambar ini\n\n[Attached image \"shot.png\": %s]", attachPath)
	got := buildOpenAIUserContent(goodPrompt, workDir, attachDir)
	parts, ok := got.([]openAIContentPart)
	if !ok {
		t.Fatalf("expected []openAIContentPart, got %T", got)
	}
	if len(parts) != 2 {
		t.Fatalf("expected 2 parts (text + image_url), got %d", len(parts))
	}
	if parts[0].Type != "text" || parts[0].Text != goodPrompt {
		t.Fatalf("unexpected text part: %+v", parts[0])
	}
	wantURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	if parts[1].Type != "image_url" || parts[1].ImageURL == nil || parts[1].ImageURL.URL != wantURL {
		t.Fatalf("unexpected image part: %+v", parts[1])
	}
}
