package pty

import (
	"context"
	"encoding/base64"
	"testing"
	"time"
)

const fakeMCP = `
import sys, json
for l in sys.stdin:
    m = json.loads(l)
    if "id" not in m: continue
    r = {}
    if m["method"] == "tools/list":
        r = {"tools": [{"name": "echo", "description": "d", "inputSchema": {"type": "object"}}]}
    elif m["method"] == "tools/call":
        r = {"content": [{"type": "text", "text": "hi " + m["params"]["arguments"]["x"]}]}
    print(json.dumps({"jsonrpc": "2.0", "id": m["id"], "result": r}), flush=True)
`

func TestMCPStdioTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ts := loadMCPTools(ctx, []MCPServer{{Name: "my srv", Transport: "stdio", Command: "python3", Args: []string{"-c", fakeMCP}}})
	defer ts.closeAll()
	if len(ts.defs) != 1 || ts.defs[0].Function.Name != "mcp__my_srv__echo" {
		t.Fatalf("defs: %+v", ts.defs)
	}
	out, display, status := ts.call(ctx, "mcp__my_srv__echo", map[string]any{"x": "bob"})
	if out != "hi bob" || status != "completed" {
		t.Fatalf("got %v %q %q", out, display, status)
	}
}

func TestMCPImageResultBecomesOpenAIImagePart(t *testing.T) {
	data := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n"))
	part, ok := mcpImagePart(data, "image/png")
	if !ok || part.Type != "image_url" || part.ImageURL == nil || part.ImageURL.URL != "data:image/png;base64,"+data {
		t.Fatalf("unexpected image part: %+v, ok=%t", part, ok)
	}
	if _, ok := mcpImagePart("not base64", "image/png"); ok {
		t.Fatal("invalid image data was accepted")
	}
}
