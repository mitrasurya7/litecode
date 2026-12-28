package pty

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Minimal MCP client (stdio + streamable HTTP) so openai-api sessions can use
// the MCP servers configured in Settings. Tools are exposed as mcp__<server>__<tool>.

const (
	mcpToolPrefix  = "mcp__"
	mcpInitTimeout = 30 * time.Second
)

var mcpNameSanitizeRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

type mcpConn interface {
	rpc(ctx context.Context, method string, params any) (json.RawMessage, error)
	notify(method string)
	close()
}

type mcpToolRef struct {
	conn mcpConn
	name string // original tool name
}

type mcpToolSet struct {
	mu    sync.Mutex
	conns []mcpConn
	defs  []openAIToolDef
	refs  map[string]mcpToolRef
}

func sanitizeMCPName(s string) string { return mcpNameSanitizeRe.ReplaceAllString(s, "_") }

// loadMCPTools connects to every server and lists tools. Failing servers are skipped.
func loadMCPTools(ctx context.Context, servers []MCPServer) *mcpToolSet {
	ts := &mcpToolSet{refs: map[string]mcpToolRef{}}
	for _, s := range servers {
		var c mcpConn
		var err error
		switch s.Transport {
		case "http", "sse":
			c = &mcpHTTPConn{url: s.URL, headers: s.Headers, client: &http.Client{}}
		default:
			c, err = newMCPStdioConn(s)
		}
		if err != nil {
			continue
		}
		if _, err = c.rpc(ctx, "initialize", map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "litecode", "version": "1"},
		}); err != nil {
			c.close()
			continue
		}
		c.notify("notifications/initialized")
		raw, err := c.rpc(ctx, "tools/list", map[string]any{})
		if err != nil {
			c.close()
			continue
		}
		var list struct {
			Tools []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		}
		if json.Unmarshal(raw, &list) != nil {
			c.close()
			continue
		}
		ts.conns = append(ts.conns, c)
		for _, t := range list.Tools {
			full := mcpToolPrefix + sanitizeMCPName(s.Name) + "__" + sanitizeMCPName(t.Name)
			if len(full) > 64 {
				full = full[:64]
			}
			if _, dup := ts.refs[full]; dup {
				continue
			}
			schema := t.InputSchema
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			ts.refs[full] = mcpToolRef{conn: c, name: t.Name}
			ts.defs = append(ts.defs, openAIToolDef{Type: "function", Function: openAIFunctionSpec{
				Name: full, Description: "[MCP " + s.Name + "] " + t.Description, Parameters: schema,
			}})
		}
	}
	return ts
}

func (ts *mcpToolSet) closeAll() {
	if ts == nil {
		return
	}
	for _, c := range ts.conns {
		c.close()
	}
}

func (ts *mcpToolSet) call(ctx context.Context, fullName string, args map[string]any) (any, string, string) {
	ref, ok := ts.refs[fullName]
	if !ok {
		return "error: unknown tool " + fullName, "error: unknown tool " + fullName, "failed"
	}
	if args == nil {
		args = map[string]any{}
	}
	raw, err := ref.conn.rpc(ctx, "tools/call", map[string]any{"name": ref.name, "arguments": args})
	if err != nil {
		return "error: " + err.Error(), "error: " + err.Error(), "failed"
	}
	var res struct {
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Data     string `json:"data"`
			MIMEType string `json:"mimeType"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "error: invalid MCP result: " + err.Error(), "error: invalid MCP result: " + err.Error(), "failed"
	}
	var b strings.Builder
	parts := []openAIContentPart{}
	for _, c := range res.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		} else if c.Type == "image" {
			if part, ok := mcpImagePart(c.Data, c.MIMEType); ok {
				parts = append(parts, part)
			} else {
				fmt.Fprintln(&b, "[image omitted: unsupported or invalid image]")
			}
		} else {
			fmt.Fprintf(&b, "[%s content omitted]", c.Type)
		}
		b.WriteString("\n")
	}
	text := strings.TrimSpace(b.String())
	if len(text) > maxOpenAICmdOutBytes {
		text = text[:maxOpenAICmdOutBytes] + "\n... (truncated)"
	}
	content := any(text)
	if len(parts) > 0 {
		contentParts := make([]openAIContentPart, 0, len(parts)+1)
		if text != "" {
			contentParts = append(contentParts, openAIContentPart{Type: "text", Text: text})
		}
		contentParts = append(contentParts, parts...)
		content = contentParts
	}
	// Keep tool event output readable without exposing large base64 payloads.
	if text == "" && len(parts) > 0 {
		text = fmt.Sprintf("[%d image(s) returned]", len(parts))
	}
	if res.IsError {
		return content, text, "failed"
	}
	return content, text, "completed"
}

func mcpImagePart(data, mimeType string) (openAIContentPart, bool) {
	mimeType = strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	if !allowedOpenAIImageMIME[mimeType] || data == "" || len(data) > base64.StdEncoding.EncodedLen(maxOpenAIImageBytes) {
		return openAIContentPart{}, false
	}
	decoded, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(decoded) == 0 || len(decoded) > maxOpenAIImageBytes || !strings.HasPrefix(http.DetectContentType(decoded), mimeType) {
		return openAIContentPart{}, false
	}
	return openAIContentPart{Type: "image_url", ImageURL: &openAIImageURL{URL: "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(decoded)}}, true
}

type rpcMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  any             `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (m *rpcMsg) result() (json.RawMessage, error) {
	if m.Error != nil {
		return nil, fmt.Errorf("mcp error %d: %s", m.Error.Code, m.Error.Message)
	}
	return m.Result, nil
}

// ---- stdio ----

type mcpStdioConn struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	out    *bufio.Reader
	nextID int64
}

func newMCPStdioConn(s MCPServer) (*mcpStdioConn, error) {
	if strings.TrimSpace(s.Command) == "" {
		return nil, errors.New("empty command")
	}
	cmd := exec.Command(s.Command, s.Args...)
	cmd.Env = os.Environ()
	for _, kv := range s.Env {
		cmd.Env = append(cmd.Env, kv.Name+"="+kv.Value)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &mcpStdioConn{cmd: cmd, stdin: in, out: bufio.NewReaderSize(out, 1<<20)}, nil
}

func (c *mcpStdioConn) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	id := c.nextID
	line, _ := json.Marshal(rpcMsg{JSONRPC: "2.0", ID: &id, Method: method, Params: params})
	if _, err := c.stdin.Write(append(line, '\n')); err != nil {
		return nil, err
	}
	type reply struct {
		raw json.RawMessage
		err error
	}
	ch := make(chan reply, 1)
	go func() {
		for {
			l, err := c.out.ReadBytes('\n')
			if err != nil {
				ch <- reply{nil, err}
				return
			}
			var m rpcMsg
			if json.Unmarshal(bytes.TrimSpace(l), &m) != nil || m.ID == nil || *m.ID != id || m.Method != "" {
				continue // notification, server request, or noise
			}
			raw, err := m.result()
			ch <- reply{raw, err}
			return
		}
	}()
	select {
	case r := <-ch:
		return r.raw, r.err
	case <-ctx.Done():
		c.closeLocked() // unblocks the reader goroutine
		return nil, ctx.Err()
	}
}

func (c *mcpStdioConn) notify(method string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	line, _ := json.Marshal(rpcMsg{JSONRPC: "2.0", Method: method})
	_, _ = c.stdin.Write(append(line, '\n'))
}

func (c *mcpStdioConn) closeLocked() {
	_ = c.stdin.Close()
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	go func() { _ = c.cmd.Wait() }()
}

func (c *mcpStdioConn) close() {
	// Kill without taking mu: an in-flight rpc holds it while waiting on output.
	_ = c.stdin.Close()
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	go func() { _ = c.cmd.Wait() }()
}

// ---- streamable HTTP ----

type mcpHTTPConn struct {
	mu      sync.Mutex
	url     string
	headers []MCPKeyValue
	client  *http.Client
	session string
	nextID  int64
}

func (c *mcpHTTPConn) post(ctx context.Context, msg rpcMsg) (*http.Response, error) {
	body, _ := json.Marshal(msg)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for _, h := range c.headers {
		req.Header.Set(h.Name, h.Value)
	}
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	return c.client.Do(req)
}

func (c *mcpHTTPConn) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	id := c.nextID
	resp, err := c.post(ctx, rpcMsg{JSONRPC: "2.0", ID: &id, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if s := resp.Header.Get("Mcp-Session-Id"); s != "" {
		c.session = s
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp http status %d", resp.StatusCode)
	}
	var m rpcMsg
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
		for sc.Scan() {
			data, ok := strings.CutPrefix(sc.Text(), "data:")
			if !ok {
				continue
			}
			var cand rpcMsg
			if json.Unmarshal([]byte(strings.TrimSpace(data)), &cand) == nil && cand.ID != nil && *cand.ID == id && cand.Method == "" {
				return cand.result()
			}
		}
		if err := sc.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("mcp: no response in event stream")
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&m); err != nil {
		return nil, err
	}
	return m.result()
}

func (c *mcpHTTPConn) notify(method string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if resp, err := c.post(ctx, rpcMsg{JSONRPC: "2.0", Method: method}); err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

func (c *mcpHTTPConn) close() {}

// ---- ACPProcess glue ----

// openaiMCPTools lazily connects to configured MCP servers (once per session).
func (p *ACPProcess) openaiMCPTools(ctx context.Context) []openAIToolDef {
	p.mu.Lock()
	servers := p.openaiMCPServers
	set := p.openaiMCP
	closed := p.closed
	p.mu.Unlock()
	if set == nil && len(servers) > 0 && !closed {
		cctx, cancel := context.WithTimeout(ctx, mcpInitTimeout)
		set = loadMCPTools(cctx, servers)
		cancel()
		p.mu.Lock()
		if p.closed || p.openaiMCP != nil {
			p.mu.Unlock()
			set.closeAll()
			set = p.openaiMCP
		} else {
			p.openaiMCP = set
			p.mu.Unlock()
		}
	}
	if set == nil {
		return nil
	}
	return set.defs
}

func (p *ACPProcess) openaiExecuteMCPTool(ctx context.Context, name string, args map[string]any) (any, string) {
	p.mu.Lock()
	set := p.openaiMCP
	mode := NormalizePermissionMode(p.permissionMode)
	p.mu.Unlock()
	if set == nil {
		return "error: unknown tool " + name, "failed"
	}
	if mode != PermissionAuto && mode != PermissionFullAccess {
		detail, _ := json.Marshal(args)
		allowed, err := p.openaiRequestPermission(ctx, name, string(detail))
		if err != nil {
			return "error: permission cancelled", "failed"
		}
		if !allowed {
			return "error: user denied " + name, "failed"
		}
	}
	res, _, status := set.call(ctx, name, args)
	return res, status
}
