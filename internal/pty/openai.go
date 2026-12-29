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
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	OpenAIAPICommandPrefix = "openai-api:"
	maxOpenAIToolSteps     = 20
	maxOpenAIReadBytes     = 256 * 1024
	maxOpenAICmdOutBytes   = 64 * 1024
	maxOpenAIImageBytes    = 10 * 1024 * 1024
)

var (
	attachedImageRe        = regexp.MustCompile(`\[Attached image "([^"]+)":\s*([^\]]+)\]`)
	allowedOpenAIImageMIME = map[string]bool{
		"image/png":  true,
		"image/jpeg": true,
		"image/gif":  true,
		"image/webp": true,
	}
)

// OpenAIProviderConfig holds runtime settings for an OpenAI-compatible custom provider.
type OpenAIProviderConfig struct {
	ID      string
	Name    string
	BaseURL string
	APIKey  string
	Model   string
}

// IsOpenAIAPICommand returns true when command refers to a saved OpenAI-compatible provider.
func IsOpenAIAPICommand(command string) bool {
	return ParseOpenAIAPIProviderID(command) != ""
}

// ParseOpenAIAPIProviderID extracts the provider ID from an `openai-api:<id>` command.
func ParseOpenAIAPIProviderID(command string) string {
	trimmed := strings.TrimSpace(command)
	if !strings.HasPrefix(trimmed, OpenAIAPICommandPrefix) {
		return ""
	}
	id := strings.TrimSpace(strings.TrimPrefix(trimmed, OpenAIAPICommandPrefix))
	if id == "" || strings.ContainsAny(id, " \t\r\n") {
		return ""
	}
	return id
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    any              `json:"content,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

func loadOpenAIImagePart(rawPath, workDir, attachmentsDir string) (openAIContentPart, bool) {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return openAIContentPart{}, false
	}
	var resolved string
	var err error
	if attachmentsDir != "" {
		resolved, err = resolveInWorkDir(attachmentsDir, rawPath)
	}
	if (attachmentsDir == "" || err != nil) && workDir != "" {
		resolved, err = resolveInWorkDir(workDir, rawPath)
	}
	if err != nil {
		return openAIContentPart{}, false
	}
	f, err := os.Open(resolved)
	if err != nil {
		return openAIContentPart{}, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxOpenAIImageBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxOpenAIImageBytes {
		return openAIContentPart{}, false
	}
	mimeType := http.DetectContentType(data)
	if !allowedOpenAIImageMIME[mimeType] {
		return openAIContentPart{}, false
	}
	return openAIContentPart{
		Type:     "image_url",
		ImageURL: &openAIImageURL{URL: "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)},
	}, true
}

func buildOpenAIUserContent(userText, workDir, attachmentsDir string) any {
	matches := attachedImageRe.FindAllStringSubmatch(userText, -1)
	if len(matches) == 0 {
		return userText
	}
	var parts []openAIContentPart
	seen := make(map[string]bool)
	for _, m := range matches {
		imgPath := strings.TrimSpace(m[2])
		if imgPath == "" || seen[imgPath] {
			continue
		}
		seen[imgPath] = true
		if part, ok := loadOpenAIImagePart(imgPath, workDir, attachmentsDir); ok {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return userText
	}
	return append([]openAIContentPart{{Type: "text", Text: userText}}, parts...)
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIToolFunction `json:"function"`
}

type openAIToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAIToolDef struct {
	Type     string             `json:"type"`
	Function openAIFunctionSpec `json:"function"`
}

type openAIFunctionSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

var openAIAgentTools = []openAIToolDef{
	{
		Type: "function",
		Function: openAIFunctionSpec{
			Name:        "read_file",
			Description: "Read a UTF-8 text file inside the workspace directory.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":       map[string]any{"type": "string", "description": "Relative path inside the workspace."},
					"start_line": map[string]any{"type": "integer", "description": "Optional 1-indexed start line."},
					"end_line":   map[string]any{"type": "integer", "description": "Optional 1-indexed inclusive end line."},
				},
				"required": []string{"path"},
			},
		},
	},
	{
		Type: "function",
		Function: openAIFunctionSpec{
			Name:        "write_file",
			Description: "Create or overwrite a file inside the workspace directory.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":    map[string]any{"type": "string", "description": "Relative path inside the workspace."},
					"content": map[string]any{"type": "string", "description": "Full file content to write."},
				},
				"required": []string{"path", "content"},
			},
		},
	},
	{
		Type: "function",
		Function: openAIFunctionSpec{
			Name:        "edit_file",
			Description: "Replace an exact text target in a file inside the workspace directory.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":        map[string]any{"type": "string", "description": "Relative path inside the workspace."},
					"target":      map[string]any{"type": "string", "description": "Exact existing text to replace."},
					"replacement": map[string]any{"type": "string", "description": "Replacement text."},
				},
				"required": []string{"path", "target", "replacement"},
			},
		},
	},
	{
		Type: "function",
		Function: openAIFunctionSpec{
			Name:        "run_command",
			Description: "Execute a shell command inside the workspace directory (requires user approval unless auto/full-access).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{"type": "string", "description": "Shell command to run."},
				},
				"required": []string{"command"},
			},
		},
	},
}

func (p *ACPProcess) openaiSetModel(modelID string) error {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return nil
	}
	p.mu.Lock()
	p.openaiModel = modelID
	p.mu.Unlock()
	p.emit(ACPEvent{Type: "meta", CurrentModel: modelID})
	return nil
}

func (p *ACPProcess) openaiCancel() error {
	p.mu.Lock()
	cancel := p.openaiTurnCancel
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

func (p *ACPProcess) openaiRespondPermission(rawID json.RawMessage, optionID string) error {
	var key string
	if err := json.Unmarshal(rawID, &key); err != nil {
		key = strings.TrimSpace(string(rawID))
	}
	allowed := strings.HasPrefix(strings.ToLower(strings.TrimSpace(optionID)), "allow")

	p.mu.Lock()
	ch, ok := p.openaiPendingPerms[key]
	if ok {
		delete(p.openaiPendingPerms, key)
	}
	delete(p.pendingApprovals, key)
	if p.pendingApprovals != nil && len(p.pendingApprovals) == 0 {
		// keep map non-nil
	}
	for i := len(p.events) - 1; i >= 0; i-- {
		if p.events[i].Type == "permission_request" &&
			p.events[i].Status == "" &&
			eventRawIDMatches(p.events[i].RawID, key) {
			p.events[i].Status = "resolved"
			if allowed {
				p.events[i].Text = "Allowed"
			} else {
				p.events[i].Text = "Denied"
			}
			break
		}
	}
	p.mu.Unlock()

	if !ok {
		return errors.New("permission request not found or already resolved")
	}
	select {
	case ch <- allowed:
	default:
	}
	p.emit(ACPEvent{Type: "permission_resolved", RawID: rawID})
	return nil
}

func eventRawIDMatches(raw json.RawMessage, key string) bool {
	if len(raw) == 0 {
		return false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s == key
	}
	return strings.TrimSpace(string(raw)) == key
}

func (p *ACPProcess) openaiRequestPermission(ctx context.Context, title, detail string) (bool, error) {
	reqID := fmt.Sprintf("perm-%d", p.nextID.Add(1))
	rawID, _ := json.Marshal(reqID)
	ch := make(chan bool, 1)

	p.mu.Lock()
	if p.openaiPendingPerms == nil {
		p.openaiPendingPerms = make(map[string]chan bool)
	}
	if p.pendingApprovals == nil {
		p.pendingApprovals = make(map[string]string)
	}
	p.openaiPendingPerms[reqID] = ch
	p.pendingApprovals[reqID] = title
	p.mu.Unlock()

	p.emit(ACPEvent{
		Type:   "permission_request",
		RawID:  rawID,
		Title:  title,
		Text:   detail,
		Status: "",
		Options: []ACPPermissionOption{
			{OptionID: "allow-once", Name: "Allow once", Kind: "allow_once"},
			{OptionID: "reject-once", Name: "Reject", Kind: "reject_once"},
		},
	})
	p.emit(ACPEvent{Type: "status", Status: "awaiting_approval"})

	select {
	case allowed, ok := <-ch:
		p.emit(ACPEvent{Type: "status", Status: "thinking"})
		if !ok {
			return false, context.Canceled
		}
		return allowed, nil
	case <-ctx.Done():
		p.mu.Lock()
		delete(p.openaiPendingPerms, reqID)
		delete(p.pendingApprovals, reqID)
		for i := len(p.events) - 1; i >= 0; i-- {
			if p.events[i].Type == "permission_request" &&
				p.events[i].Status == "" &&
				eventRawIDMatches(p.events[i].RawID, reqID) {
				p.events[i].Status = "resolved"
				p.events[i].Text = "Cancelled"
				break
			}
		}
		p.mu.Unlock()
		return false, ctx.Err()
	}
}

func (p *ACPProcess) openaiNeedsApproval(toolName string) bool {
	p.mu.Lock()
	mode := NormalizePermissionMode(p.permissionMode)
	p.mu.Unlock()
	switch toolName {
	case "read_file":
		return false
	case "write_file", "edit_file":
		return mode == PermissionApprovalRequired
	case "run_command":
		return mode == PermissionApprovalRequired || mode == PermissionAutoAcceptEdits
	default:
		return true
	}
}

func resolveInWorkDir(workDir, reqPath string) (string, error) {
	reqPath = strings.TrimSpace(reqPath)
	if reqPath == "" {
		return "", errors.New("path is required")
	}
	absRoot, err := filepath.Abs(workDir)
	if err != nil {
		return "", fmt.Errorf("resolve workspace root: %w", err)
	}
	origAbsRoot := absRoot
	if realRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = realRoot
	}

	var candidate string
	if filepath.IsAbs(reqPath) {
		candidate = filepath.Clean(reqPath)
	} else {
		candidate = filepath.Clean(filepath.Join(absRoot, reqPath))
	}

	// Ensure lexical containment before touching the filesystem (accept either
	// the original or symlink-resolved root, e.g. /var vs /private/var on macOS).
	if err := checkContained(absRoot, candidate); err != nil {
		if origAbsRoot == absRoot || checkContained(origAbsRoot, candidate) != nil {
			return "", err
		}
	}

	// Also verify symlink containment using the deepest existing ancestor.
	ancestor := candidate
	var suffix []string
	for {
		realAnc, err := filepath.EvalSymlinks(ancestor)
		if err == nil {
			resolved := realAnc
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			if err := checkContained(absRoot, resolved); err != nil {
				return "", err
			}
			return resolved, nil
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			break
		}
		suffix = append(suffix, filepath.Base(ancestor))
		ancestor = parent
	}
	return candidate, nil
}

func checkContained(absRoot, target string) error {
	rel, err := filepath.Rel(absRoot, target)
	if err != nil {
		return fmt.Errorf("invalid path: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path escapes workspace directory: %s", target)
	}
	return nil
}

func (p *ACPProcess) openaiExecuteTool(ctx context.Context, tc openAIToolCall) (any, string) {
	name := strings.TrimSpace(tc.Function.Name)
	var args map[string]any
	if strings.TrimSpace(tc.Function.Arguments) != "" {
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil {
			return fmt.Sprintf("error: invalid tool arguments JSON: %v", err), "failed"
		}
	}
	strArg := func(k string) string {
		v, _ := args[k].(string)
		return v
	}
	intArg := func(k string) int {
		if f, ok := args[k].(float64); ok {
			return int(f)
		}
		return 0
	}

	if strings.HasPrefix(name, mcpToolPrefix) {
		return p.openaiExecuteMCPTool(ctx, name, args)
	}

	switch name {
	case "read_file":
		target, err := resolveInWorkDir(p.workDir, strArg("path"))
		if err != nil {
			return "error: " + err.Error(), "failed"
		}
		data, err := os.ReadFile(target)
		if err != nil {
			return "error: " + err.Error(), "failed"
		}
		if len(data) > maxOpenAIReadBytes {
			data = data[:maxOpenAIReadBytes]
		}
		text := string(data)
		startLine, endLine := intArg("start_line"), intArg("end_line")
		if startLine > 0 || endLine > 0 {
			lines := strings.Split(text, "\n")
			if startLine < 1 {
				startLine = 1
			}
			if endLine < 1 || endLine > len(lines) {
				endLine = len(lines)
			}
			if startLine > len(lines) || startLine > endLine {
				return "", "completed"
			}
			text = strings.Join(lines[startLine-1:endLine], "\n")
		}
		return text, "completed"

	case "write_file":
		relPath := strArg("path")
		target, err := resolveInWorkDir(p.workDir, relPath)
		if err != nil {
			return "error: " + err.Error(), "failed"
		}
		content := strArg("content")
		if p.openaiNeedsApproval(name) {
			allowed, err := p.openaiRequestPermission(ctx, "write_file: "+relPath, fmt.Sprintf("Write %d bytes to %s", len(content), relPath))
			if err != nil {
				return "error: permission cancelled", "failed"
			}
			if !allowed {
				return "error: user denied write_file", "failed"
			}
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return "error: " + err.Error(), "failed"
		}
		if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
			return "error: " + err.Error(), "failed"
		}
		return fmt.Sprintf("wrote %d bytes to %s", len(content), relPath), "completed"

	case "edit_file":
		relPath := strArg("path")
		targetPath, err := resolveInWorkDir(p.workDir, relPath)
		if err != nil {
			return "error: " + err.Error(), "failed"
		}
		oldText := strArg("target")
		newText := strArg("replacement")
		if oldText == "" {
			return "error: target must not be empty", "failed"
		}
		if p.openaiNeedsApproval(name) {
			allowed, err := p.openaiRequestPermission(ctx, "edit_file: "+relPath, fmt.Sprintf("Edit %s", relPath))
			if err != nil {
				return "error: permission cancelled", "failed"
			}
			if !allowed {
				return "error: user denied edit_file", "failed"
			}
		}
		raw, err := os.ReadFile(targetPath)
		if err != nil {
			return "error: " + err.Error(), "failed"
		}
		src := string(raw)
		if !strings.Contains(src, oldText) {
			return "error: target text not found in file", "failed"
		}
		updated := strings.Replace(src, oldText, newText, 1)
		if err := os.WriteFile(targetPath, []byte(updated), 0o644); err != nil {
			return "error: " + err.Error(), "failed"
		}
		return fmt.Sprintf("edited %s", relPath), "completed"

	case "run_command":
		command := strings.TrimSpace(strArg("command"))
		if command == "" {
			return "error: command is required", "failed"
		}
		if p.openaiNeedsApproval(name) {
			allowed, err := p.openaiRequestPermission(ctx, "Run "+command, command)
			if err != nil {
				return "error: permission cancelled", "failed"
			}
			if !allowed {
				return "error: user denied run_command", "failed"
			}
		}
		shell, shellArgs := shellCommand(command)
		cmd := exec.CommandContext(ctx, shell, shellArgs...)
		cmd.Dir = p.workDir
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		err := cmd.Run()
		res := out.String()
		if len(res) > maxOpenAICmdOutBytes {
			res = res[:maxOpenAICmdOutBytes] + "\n... (truncated)"
		}
		if err != nil {
			if strings.TrimSpace(res) == "" {
				return "error: " + err.Error(), "failed"
			}
			return res + "\nexit error: " + err.Error(), "failed"
		}
		return res, "completed"

	default:
		return "error: unknown tool " + name, "failed"
	}
}

func (p *ACPProcess) openaiStreamChat(ctx context.Context, model string, messages []openAIMessage, tools []openAIToolDef, emitEvents bool) (string, []openAIToolCall, *ACPEvent, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(p.openaiCfg.BaseURL), "/")
	endpoint := baseURL + "/chat/completions"

	payload := map[string]any{
		"model":    model,
		"messages": messages,
		"stream":   true,
	}
	if len(tools) > 0 {
		payload["tools"] = tools
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", nil, nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if key := strings.TrimSpace(p.openaiCfg.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	client := p.openaiHTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := strings.TrimSpace(string(errBody))
		if msg == "" {
			return "", nil, nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, endpoint)
		}
		return "", nil, nil, fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, endpoint, msg)
	}

	type sseChunk struct {
		Choices []struct {
			Delta struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					Index    int    `json:"index"`
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}

	var textBuf strings.Builder
	tcMap := make(map[int]*openAIToolCall)
	var usageEv *ACPEvent

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk sseChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Usage != nil && (chunk.Usage.PromptTokens > 0 || chunk.Usage.CompletionTokens > 0 || chunk.Usage.TotalTokens > 0) {
			usageEv = &ACPEvent{
				Type:         "usage",
				InputTokens:  chunk.Usage.PromptTokens,
				OutputTokens: chunk.Usage.CompletionTokens,
				TotalTokens:  chunk.Usage.TotalTokens,
			}
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.ReasoningContent != "" && emitEvents {
				p.emit(ACPEvent{Type: "thought_chunk", Text: ch.Delta.ReasoningContent})
			}
			if ch.Delta.Content != "" {
				textBuf.WriteString(ch.Delta.Content)
				if emitEvents {
					p.emit(ACPEvent{Type: "assistant_chunk", Text: ch.Delta.Content})
				}
			}
			for _, dtc := range ch.Delta.ToolCalls {
				cur, ok := tcMap[dtc.Index]
				if !ok {
					cur = &openAIToolCall{Type: "function"}
					tcMap[dtc.Index] = cur
				}
				if dtc.ID != "" {
					cur.ID = dtc.ID
				}
				if dtc.Type != "" {
					cur.Type = dtc.Type
				}
				if dtc.Function.Name != "" {
					cur.Function.Name += dtc.Function.Name
				}
				if dtc.Function.Arguments != "" {
					cur.Function.Arguments += dtc.Function.Arguments
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return textBuf.String(), nil, usageEv, err
	}

	indices := make([]int, 0, len(tcMap))
	for idx := range tcMap {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	calls := make([]openAIToolCall, 0, len(indices))
	for i, idx := range indices {
		tc := *tcMap[idx]
		if tc.ID == "" {
			tc.ID = fmt.Sprintf("call-%d", i+1)
		}
		calls = append(calls, tc)
	}
	return textBuf.String(), calls, usageEv, nil
}

func formatOpenAIToolTitle(tc openAIToolCall) string {
	name := strings.TrimSpace(tc.Function.Name)
	var in struct {
		Command string `json:"command"`
		Path    string `json:"path"`
	}
	_ = json.Unmarshal([]byte(tc.Function.Arguments), &in)

	switch name {
	case "run_command":
		if cmd := strings.TrimSpace(in.Command); cmd != "" {
			return "Run " + cmd
		}
		return "Run command"
	case "read_file":
		if p := strings.TrimSpace(in.Path); p != "" {
			return "Read " + filepath.Base(p)
		}
		return "Read file"
	case "write_file":
		if p := strings.TrimSpace(in.Path); p != "" {
			return "Write " + filepath.Base(p)
		}
		return "Write file"
	case "edit_file":
		if p := strings.TrimSpace(in.Path); p != "" {
			return "Edit " + filepath.Base(p)
		}
		return "Edit file"
	default:
		if name != "" {
			return name
		}
		return "tool"
	}
}

func (p *ACPProcess) openaiPromptTurn(userText string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	p.mu.Lock()
	p.openaiTurnCancel = cancel
	model := p.openaiModel
	if model == "" {
		model = p.openaiCfg.Model
	}
	if len(p.openaiMessages) == 0 {
		p.openaiMessages = append(p.openaiMessages, openAIMessage{
			Role:    "system",
			Content: "You are a helpful coding assistant operating inside the user's git worktree. Use the provided tools carefully and keep file paths relative to the workspace root.",
		})
	}
	p.openaiMessages = append(p.openaiMessages, openAIMessage{
		Role:    "user",
		Content: buildOpenAIUserContent(userText, p.workDir, p.openaiAttachmentsDir),
	})
	p.mu.Unlock()

	defer func() {
		cancel()
		p.mu.Lock()
		p.openaiTurnCancel = nil
		p.mu.Unlock()
	}()

	if model == "" {
		return errors.New("no model configured for custom provider")
	}

	for step := 0; step < maxOpenAIToolSteps; step++ {
		p.mu.Lock()
		msgsCopy := make([]openAIMessage, len(p.openaiMessages))
		copy(msgsCopy, p.openaiMessages)
		p.mu.Unlock()

		tools := append(append([]openAIToolDef{}, openAIAgentTools...), p.openaiMCPTools(ctx)...)
		text, calls, usageEv, err := p.openaiStreamChat(ctx, model, msgsCopy, tools, true)
		if usageEv != nil {
			p.emit(*usageEv)
		}
		if err != nil {
			return err
		}

		p.mu.Lock()
		p.openaiMessages = append(p.openaiMessages, openAIMessage{
			Role:      "assistant",
			Content:   text,
			ToolCalls: calls,
		})
		p.mu.Unlock()

		if len(calls) == 0 {
			return nil
		}

		for _, tc := range calls {
			title := formatOpenAIToolTitle(tc)
			p.emit(ACPEvent{
				Type:   "tool_call",
				ID:     tc.ID,
				Title:  title,
				Status: "running",
				Text:   tc.Function.Arguments,
			})
			result, status := p.openaiExecuteTool(ctx, tc)
			displayResult := ""
			if s, ok := result.(string); ok {
				displayResult = s
			} else if parts, ok := result.([]openAIContentPart); ok {
				var summary strings.Builder
				for _, part := range parts {
					if part.Type == "text" {
						summary.WriteString(part.Text)
						summary.WriteByte('\n')
					} else if part.Type == "image_url" {
						summary.WriteString("[image returned]\n")
					}
				}
				displayResult = strings.TrimSpace(summary.String())
			}
			p.emit(ACPEvent{
				Type:   "tool_call_update",
				ID:     tc.ID,
				Title:  title,
				Status: status,
				Text:   displayResult,
			})
			p.mu.Lock()
			p.openaiMessages = append(p.openaiMessages, openAIMessage{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    result,
			})
			p.mu.Unlock()
		}
	}
	return fmt.Errorf("exceeded maximum tool steps (%d)", maxOpenAIToolSteps)
}

func (m *ACPManager) startOpenAISession(sessionID, workDir, command string, opts ACPStartOptions, onExit ExitHandler) (*ACPProcess, error) {
	providerID := ParseOpenAIAPIProviderID(command)
	if providerID == "" {
		return nil, errors.New("invalid openai-api command")
	}
	m.mu.RLock()
	resolver := m.customProviderResolver
	m.mu.RUnlock()
	if resolver == nil {
		return nil, errors.New("custom provider resolver not configured")
	}
	cfg, err := resolver(providerID)
	if err != nil {
		return nil, fmt.Errorf("resolve custom provider %s: %w", providerID, err)
	}
	model := strings.TrimSpace(opts.InitialModel)
	if model == "" {
		model = strings.TrimSpace(cfg.Model)
	}

	m.mu.Lock()
	if _, exists := m.procs[sessionID]; exists {
		m.mu.Unlock()
		return nil, fmt.Errorf("acp session %s already running", sessionID)
	}
	acpHome := m.acpHome
	var mcpServers []MCPServer
	if m.mcpServersProvider != nil {
		mcpServers = m.mcpServersProvider(sessionID)
	}

	var attachmentsDir string
	if acpHome != "" {
		attachmentsDir = filepath.Join(acpHome, "attachments")
	} else if home, err := os.UserHomeDir(); err == nil && home != "" {
		attachmentsDir = filepath.Join(home, ".litecode", "attachments")
	} else {
		attachmentsDir = filepath.Join(os.TempDir(), "attachments")
	}

	proc := &ACPProcess{
		id:                   sessionID,
		workDir:              workDir,
		openai:               true,
		openaiCfg:            cfg,
		openaiMCPServers:     mcpServers,
		openaiModel:          model,
		openaiPendingPerms:   make(map[string]chan bool),
		openaiHTTPClient:     &http.Client{},
		openaiAttachmentsDir: attachmentsDir,
		sessionID:            sessionID,
		permissionMode:       NormalizePermissionMode(opts.PermissionMode),
		pending:              make(map[int64]chan rpcResponse),
		pendingApprovals:     make(map[string]string),
		subscribers:          make(map[chan ACPEvent]struct{}),
		done:                 make(chan struct{}),
		onPersist:            m.onPersist,
		idleTimeout:          m.idleTimeout,
		lastActive:           time.Now(),
		onIdleClose:          func() { go func() { _ = m.Stop(sessionID) }() },
		onBecomeIdle:         func() { m.evictExcessIdle(sessionID, true) },
	}
	if len(opts.InitialSkillFingerprints) > 0 {
		proc.MarkSkillsInjected(opts.InitialSkillFingerprints)
	}
	if opts.ContextPrefix != "" {
		proc.pendingContextPrefix = opts.ContextPrefix
	}
	m.procs[sessionID] = proc
	m.mu.Unlock()

	m.evictExcessIdle(sessionID, true)

	models := []ACPOption{}
	if model != "" {
		models = append(models, ACPOption{ID: model, Name: model})
	}
	proc.emit(ACPEvent{
		Type:                  "meta",
		Models:                models,
		CurrentModel:          model,
		CurrentPermissionMode: proc.permissionMode,
	})
	proc.emit(ACPEvent{Type: "status", Status: "ready"})

	go func() {
		<-proc.done
		m.mu.Lock()
		if cur, ok := m.procs[proc.id]; ok && cur == proc {
			delete(m.procs, proc.id)
		}
		m.mu.Unlock()
		if onExit != nil && !proc.suppressExit.Load() {
			onExit(0, nil)
		}
	}()

	if prompt := strings.TrimSpace(opts.InitialPrompt); prompt != "" {
		_ = proc.Prompt(prompt)
	}
	return proc, nil
}
