package pty

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type codexTurnResult struct {
	err error
}

type codexPendingReq struct {
	method      string
	permissions json.RawMessage
}

// IsCodexAppServerCommand reports whether command invokes Codex's built-in
// JSON-RPC stdio app-server (e.g. "codex app-server --stdio").
func IsCodexAppServerCommand(command string) bool {
	fields := strings.Fields(strings.TrimSpace(command))
	for _, tok := range fields {
		if tok == "app-server" {
			return true
		}
	}
	return false
}

func isCodexCommand(fields []string) bool {
	return len(fields) > 0 && filepath.Base(fields[0]) == "codex"
}

func splitCodexModelSpec(spec string) (model, effort string) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", ""
	}
	if m, e, ok := strings.Cut(spec, "::"); ok {
		return strings.TrimSpace(m), strings.TrimSpace(e)
	}
	return spec, ""
}

func formatCodexEffortLabel(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "none":
		return "None"
	case "minimal":
		return "Minimal"
	case "low":
		return "Low"
	case "medium":
		return "Medium"
	case "high":
		return "High"
	case "xhigh":
		return "XHigh"
	case "max":
		return "Max"
	case "ultra":
		return "Ultra"
	case "persistent":
		return "Persistent"
	default:
		if effort == "" {
			return ""
		}
		return strings.ToUpper(effort[:1]) + effort[1:]
	}
}

func codexApprovalPolicy(mode string) string {
	switch NormalizePermissionMode(mode) {
	case PermissionFullAccess:
		return "never"
	case PermissionAutoAcceptEdits, PermissionAuto:
		return "on-request"
	default:
		return "untrusted"
	}
}

func codexSandboxMode(mode string) string {
	if NormalizePermissionMode(mode) == PermissionFullAccess {
		return "danger-full-access"
	}
	return "workspace-write"
}

func codexSandboxPolicy(mode, workDir string) map[string]any {
	if NormalizePermissionMode(mode) == PermissionFullAccess {
		return map[string]any{"type": "dangerFullAccess"}
	}
	return map[string]any{
		"type":                "workspaceWrite",
		"writableRoots":       []string{workDir},
		"networkAccess":       false,
		"excludeTmpdirEnvVar": false,
		"excludeSlashTmp":     false,
	}
}

func (p *ACPProcess) codexHandshake(ephemeral bool) ([]ACPOption, []ACPOption, error) {
	_, err := p.call("initialize", map[string]any{
		"clientInfo": map[string]string{
			"name":    "litecode",
			"version": "0.2.0",
		},
		"capabilities": map[string]any{
			"experimentalApi": false,
		},
	}, 20*time.Second)
	if err != nil {
		return nil, nil, err
	}

	if err := p.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"method":  "initialized",
	}); err != nil {
		return nil, nil, err
	}

	var outModels []ACPOption
	defaultModelSpec := ""
	defaultEffortByModel := make(map[string]string)

	if !ephemeral {
		if rawModels, listErr := p.call("model/list", map[string]any{}, 15*time.Second); listErr == nil {
			var parsed struct {
				Data []struct {
					ID                        string `json:"id"`
					Model                     string `json:"model"`
					DisplayName               string `json:"displayName"`
					Description               string `json:"description"`
					Hidden                    bool   `json:"hidden"`
					IsDefault                 bool   `json:"isDefault"`
					DefaultReasoningEffort    string `json:"defaultReasoningEffort"`
					SupportedReasoningEfforts []struct {
						ReasoningEffort string `json:"reasoningEffort"`
						Description     string `json:"description"`
					} `json:"supportedReasoningEfforts"`
				} `json:"data"`
			}
			if json.Unmarshal(rawModels, &parsed) == nil {
				for _, m := range parsed.Data {
					if m.Hidden {
						continue
					}
					id := strings.TrimSpace(m.Model)
					if id == "" {
						id = strings.TrimSpace(m.ID)
					}
					if id == "" {
						continue
					}
					name := strings.TrimSpace(m.DisplayName)
					if name == "" {
						name = id
					}
					if m.DefaultReasoningEffort != "" {
						defaultEffortByModel[id] = m.DefaultReasoningEffort
					}
					if len(m.SupportedReasoningEfforts) > 0 {
						for _, ef := range m.SupportedReasoningEfforts {
							eVal := strings.TrimSpace(ef.ReasoningEffort)
							if eVal == "" {
								continue
							}
							optID := id + "::" + eVal
							desc := m.Description
							if ef.Description != "" {
								desc = ef.Description
							}
							outModels = append(outModels, ACPOption{
								ID:          optID,
								Name:        fmt.Sprintf("%s (%s)", name, formatCodexEffortLabel(eVal)),
								Description: desc,
							})
						}
						if m.IsDefault && defaultModelSpec == "" {
							ef := m.DefaultReasoningEffort
							if ef == "" {
								ef = m.SupportedReasoningEfforts[0].ReasoningEffort
							}
							defaultModelSpec = id + "::" + ef
						}
					} else {
						outModels = append(outModels, ACPOption{
							ID:          id,
							Name:        name,
							Description: m.Description,
						})
						if m.IsDefault && defaultModelSpec == "" {
							defaultModelSpec = id
						}
					}
				}
			}
		}
	}

	threadParams := map[string]any{
		"cwd": p.workDir,
	}
	if ephemeral {
		threadParams["approvalPolicy"] = "never"
		threadParams["sandbox"] = "read-only"
		threadParams["ephemeral"] = true
	} else {
		mode := p.PermissionMode()
		threadParams["approvalPolicy"] = codexApprovalPolicy(mode)
		threadParams["sandbox"] = codexSandboxMode(mode)
	}

	threadRes, err := p.call("thread/start", threadParams, 20*time.Second)
	if err != nil {
		return nil, nil, err
	}

	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoningEffort"`
	}
	if err := json.Unmarshal(threadRes, &started); err != nil {
		return nil, nil, fmt.Errorf("parse thread/start: %w", err)
	}
	if started.Thread.ID == "" {
		return nil, nil, errors.New("thread/start returned empty thread id")
	}

	curModel := strings.TrimSpace(started.Model)
	curEffort := strings.TrimSpace(started.ReasoningEffort)
	if curEffort == "" && curModel != "" {
		curEffort = defaultEffortByModel[curModel]
	}

	currentSpec := curModel
	if curModel != "" && curEffort != "" {
		candidate := curModel + "::" + curEffort
		for _, opt := range outModels {
			if opt.ID == candidate {
				currentSpec = candidate
				break
			}
		}
	}
	if currentSpec == "" {
		currentSpec = defaultModelSpec
	}
	if currentSpec == "" && len(outModels) > 0 {
		currentSpec = outModels[0].ID
	}

	p.mu.Lock()
	p.sessionID = started.Thread.ID
	if p.codexModel == "" {
		p.codexModel, p.codexEffort = splitCodexModelSpec(currentSpec)
	}
	p.mu.Unlock()

	if !ephemeral && (len(outModels) > 0 || currentSpec != "") {
		p.emit(ACPEvent{
			Type:         "meta",
			Models:       outModels,
			CurrentModel: currentSpec,
		})
	}
	return outModels, nil, nil
}

func (p *ACPProcess) codexSetModel(modelID string) error {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return nil
	}
	model, effort := splitCodexModelSpec(modelID)
	p.mu.Lock()
	p.codexModel = model
	p.codexEffort = effort
	p.mu.Unlock()
	p.emit(ACPEvent{Type: "meta", CurrentModel: modelID})
	return nil
}

func (p *ACPProcess) codexPromptTurn(wireText string, ephemeral bool, timeout time.Duration) error {
	p.mu.Lock()
	sid := p.sessionID
	model := p.codexModel
	effort := p.codexEffort
	mode := p.permissionMode
	closed := p.closed
	if closed {
		p.mu.Unlock()
		return os.ErrClosed
	}
	turnDone := make(chan codexTurnResult, 1)
	p.codexTurnDone = turnDone
	p.codexTurnID = ""
	p.mu.Unlock()

	defer func() {
		p.mu.Lock()
		if p.codexTurnDone == turnDone {
			p.codexTurnDone = nil
		}
		p.codexTurnID = ""
		p.mu.Unlock()
	}()

	params := map[string]any{
		"threadId": sid,
		"cwd":      p.workDir,
		"input": []map[string]any{
			{
				"type":          "text",
				"text":          wireText,
				"text_elements": []any{},
			},
		},
	}
	if model != "" {
		params["model"] = model
	}
	if effort != "" {
		params["effort"] = effort
	}
	if ephemeral {
		params["approvalPolicy"] = "never"
		params["sandboxPolicy"] = map[string]any{
			"type":          "readOnly",
			"networkAccess": false,
		}
	} else {
		params["approvalPolicy"] = codexApprovalPolicy(mode)
		params["sandboxPolicy"] = codexSandboxPolicy(mode, p.workDir)
	}

	res, err := p.call("turn/start", params, 30*time.Second)
	if err != nil {
		return err
	}
	var started struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(res, &started) == nil && started.Turn.ID != "" {
		p.mu.Lock()
		p.codexTurnID = started.Turn.ID
		p.mu.Unlock()
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case outcome := <-turnDone:
		return outcome.err
	case <-p.done:
		return os.ErrClosed
	case <-timer.C:
		_ = p.codexCancel()
		return errors.New("codex turn timed out")
	}
}

func (p *ACPProcess) codexCancel() error {
	p.mu.Lock()
	sid := p.sessionID
	tid := p.codexTurnID
	p.mu.Unlock()
	if sid == "" || tid == "" {
		return nil
	}
	_, err := p.call("turn/interrupt", map[string]string{
		"threadId": sid,
		"turnId":   tid,
	}, 10*time.Second)
	return err
}

func (p *ACPProcess) handleCodexNotification(method string, params json.RawMessage) {
	switch method {
	case "item/agentMessage/delta":
		var n struct {
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
		}
		if json.Unmarshal(params, &n) == nil && n.Delta != "" {
			if n.ItemID != "" {
				p.mu.Lock()
				if p.codexStreamedItems == nil {
					p.codexStreamedItems = make(map[string]bool)
				}
				p.codexStreamedItems[n.ItemID] = true
				p.mu.Unlock()
			}
			p.emit(ACPEvent{Type: "assistant_chunk", Text: n.Delta})
		}

	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		var n struct {
			Delta string `json:"delta"`
		}
		if json.Unmarshal(params, &n) == nil && n.Delta != "" {
			p.emit(ACPEvent{Type: "thought_chunk", Text: n.Delta})
		}

	case "item/reasoning/summaryPartAdded":
		p.emit(ACPEvent{Type: "thought_chunk", Text: "\n"})

	case "item/started":
		p.handleCodexItemEvent(params, false)

	case "item/completed":
		p.handleCodexItemEvent(params, true)

	case "thread/tokenUsage/updated":
		var n struct {
			TokenUsage struct {
				Total struct {
					TotalTokens           int `json:"totalTokens"`
					InputTokens           int `json:"inputTokens"`
					CachedInputTokens     int `json:"cachedInputTokens"`
					OutputTokens          int `json:"outputTokens"`
					ReasoningOutputTokens int `json:"reasoningOutputTokens"`
				} `json:"total"`
				Last struct {
					TotalTokens           int `json:"totalTokens"`
					InputTokens           int `json:"inputTokens"`
					CachedInputTokens     int `json:"cachedInputTokens"`
					OutputTokens          int `json:"outputTokens"`
					ReasoningOutputTokens int `json:"reasoningOutputTokens"`
				} `json:"last"`
				ModelContextWindow int `json:"modelContextWindow"`
			} `json:"tokenUsage"`
		}
		if json.Unmarshal(params, &n) == nil {
			u := n.TokenUsage
			outTok := u.Total.OutputTokens + u.Total.ReasoningOutputTokens
			ctxUsed := u.Last.TotalTokens
			if ctxUsed == 0 {
				ctxUsed = u.Last.InputTokens + u.Last.OutputTokens
			}
			if u.Total.TotalTokens > 0 || ctxUsed > 0 || u.ModelContextWindow > 0 {
				p.emit(ACPEvent{
					Type:         "usage",
					Status:       "snapshot",
					InputTokens:  u.Total.InputTokens,
					OutputTokens: outTok,
					CachedTokens: u.Total.CachedInputTokens,
					TotalTokens:  u.Total.TotalTokens,
					ContextUsed:  ctxUsed,
					ContextLimit: u.ModelContextWindow,
				})
			}
		}

	case "turn/started":
		var n struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		if json.Unmarshal(params, &n) == nil && n.Turn.ID != "" {
			p.mu.Lock()
			p.codexTurnID = n.Turn.ID
			p.mu.Unlock()
		}

	case "turn/completed":
		var n struct {
			Turn struct {
				Status string `json:"status"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"turn"`
		}
		var turnErr error
		if json.Unmarshal(params, &n) == nil && n.Turn.Status == "failed" {
			msg := "Codex turn failed"
			if n.Turn.Error != nil && strings.TrimSpace(n.Turn.Error.Message) != "" {
				msg = strings.TrimSpace(n.Turn.Error.Message)
			}
			turnErr = errors.New(msg)
		}
		p.mu.Lock()
		ch := p.codexTurnDone
		p.codexStreamedItems = nil
		p.mu.Unlock()
		if ch != nil {
			select {
			case ch <- codexTurnResult{err: turnErr}:
			default:
			}
		}

	case "error":
		var n struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
			WillRetry bool `json:"willRetry"`
		}
		if json.Unmarshal(params, &n) == nil && !n.WillRetry && strings.TrimSpace(n.Error.Message) != "" {
			p.emit(ACPEvent{Type: "error", Text: strings.TrimSpace(n.Error.Message)})
		}

	case "serverRequest/resolved":
		var n struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(params, &n) == nil && len(n.RequestID) > 0 {
			key := strings.TrimSpace(string(n.RequestID))
			p.mu.Lock()
			delete(p.pendingApprovals, key)
			delete(p.codexPendingReqs, key)
			p.mu.Unlock()
		}
	}
}

func (p *ACPProcess) handleCodexItemEvent(params json.RawMessage, completed bool) {
	var env struct {
		Item struct {
			Type     string `json:"type"`
			ID       string `json:"id"`
			Text     string `json:"text"`
			Command  string `json:"command"`
			Status   string `json:"status"`
			ExitCode *int   `json:"exitCode"`
			Server   string `json:"server"`
			Tool     string `json:"tool"`
			Query    string `json:"query"`
			Changes  []struct {
				Path string `json:"path"`
			} `json:"changes"`
		} `json:"item"`
	}
	if json.Unmarshal(params, &env) != nil {
		return
	}
	it := env.Item
	status := mapCodexItemStatus(it.Status, completed, it.ExitCode)

	switch it.Type {
	case "agentMessage":
		if completed && it.Text != "" {
			p.mu.Lock()
			alreadyStreamed := it.ID != "" && p.codexStreamedItems[it.ID]
			p.mu.Unlock()
			if !alreadyStreamed {
				p.emit(ACPEvent{Type: "assistant_chunk", Text: it.Text})
			}
		}
	case "commandExecution":
		title := "Run command"
		if cmd := strings.TrimSpace(it.Command); cmd != "" {
			title = "Run " + cmd
		}
		p.emit(ACPEvent{Type: "tool_call", ID: it.ID, Title: title, Status: status})
	case "fileChange":
		title := "Edit files"
		if len(it.Changes) == 1 {
			title = "Edit " + filepath.Base(it.Changes[0].Path)
		} else if len(it.Changes) > 1 {
			title = fmt.Sprintf("Edit %d files", len(it.Changes))
		}
		p.emit(ACPEvent{Type: "tool_call", ID: it.ID, Title: title, Status: status})
	case "mcpToolCall":
		title := strings.TrimSpace(it.Tool)
		if it.Server != "" && title != "" {
			title = it.Server + "." + title
		} else if title == "" {
			title = "MCP tool"
		}
		p.emit(ACPEvent{Type: "tool_call", ID: it.ID, Title: title, Status: status})
	case "dynamicToolCall":
		title := strings.TrimSpace(it.Tool)
		if title == "" {
			title = "Tool call"
		}
		p.emit(ACPEvent{Type: "tool_call", ID: it.ID, Title: title, Status: status})
	case "webSearch":
		title := "Web search"
		if q := strings.TrimSpace(it.Query); q != "" {
			title = "Search " + q
		}
		p.emit(ACPEvent{Type: "tool_call", ID: it.ID, Title: title, Status: status})
	case "collabAgentToolCall":
		title := "Sub-agent"
		if it.Tool != "" {
			title = "Sub-agent: " + it.Tool
		}
		p.emit(ACPEvent{Type: "tool_call", ID: it.ID, Title: title, Status: status})
	}
}

func mapCodexItemStatus(raw string, completed bool, exitCode *int) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "failed", "declined":
		return "failed"
	case "completed":
		if exitCode != nil && *exitCode != 0 {
			return "failed"
		}
		return "completed"
	case "inprogress", "in_progress":
		return "in_progress"
	default:
		if completed {
			if exitCode != nil && *exitCode != 0 {
				return "failed"
			}
			return "completed"
		}
		return "in_progress"
	}
}

func (p *ACPProcess) handleCodexServerRequest(rawID json.RawMessage, method string, params json.RawMessage) {
	rawCopy := append(json.RawMessage(nil), rawID...)
	key := strings.TrimSpace(string(rawCopy))

	var title, toolKind string
	var options []ACPPermissionOption
	var reqMeta codexPendingReq
	reqMeta.method = method

	switch method {
	case "item/commandExecution/requestApproval", "execCommandApproval":
		var req struct {
			Command string `json:"command"`
			Reason  string `json:"reason"`
		}
		_ = json.Unmarshal(params, &req)
		toolKind = "execute"
		title = "Run command"
		if cmd := strings.TrimSpace(req.Command); cmd != "" {
			title = "Run " + cmd
		}
		if r := strings.TrimSpace(req.Reason); r != "" {
			title += " (" + r + ")"
		}
		options = []ACPPermissionOption{
			{OptionID: "accept", Name: "Allow once", Kind: "allow_once"},
			{OptionID: "acceptForSession", Name: "Allow for session", Kind: "allow_always"},
			{OptionID: "decline", Name: "Deny", Kind: "reject_once"},
		}

	case "item/fileChange/requestApproval", "applyPatchApproval":
		var req struct {
			Reason    string `json:"reason"`
			GrantRoot string `json:"grantRoot"`
		}
		_ = json.Unmarshal(params, &req)
		toolKind = "edit"
		title = "Edit files"
		if r := strings.TrimSpace(req.Reason); r != "" {
			title = "Edit files: " + r
		} else if root := strings.TrimSpace(req.GrantRoot); root != "" {
			title = "Edit files in " + root
		}
		options = []ACPPermissionOption{
			{OptionID: "accept", Name: "Allow once", Kind: "allow_once"},
			{OptionID: "acceptForSession", Name: "Allow for session", Kind: "allow_always"},
			{OptionID: "decline", Name: "Deny", Kind: "reject_once"},
		}

	case "item/permissions/requestApproval":
		var req struct {
			Reason      string          `json:"reason"`
			Permissions json.RawMessage `json:"permissions"`
		}
		_ = json.Unmarshal(params, &req)
		reqMeta.permissions = append(json.RawMessage(nil), req.Permissions...)
		toolKind = "execute"
		title = "Grant additional permissions"
		if r := strings.TrimSpace(req.Reason); r != "" {
			title = "Grant permissions: " + r
		}
		options = []ACPPermissionOption{
			{OptionID: "turn", Name: "Allow for turn", Kind: "allow_once"},
			{OptionID: "session", Name: "Allow for session", Kind: "allow_always"},
			{OptionID: "deny", Name: "Deny", Kind: "reject_once"},
		}

	default:
		_ = p.writeJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      rawCopy,
			"error": map[string]any{
				"code":    -32601,
				"message": "Unsupported client request method: " + method,
			},
		})
		return
	}

	p.mu.Lock()
	if p.codexPendingReqs == nil {
		p.codexPendingReqs = make(map[string]codexPendingReq)
	}
	p.codexPendingReqs[key] = reqMeta
	p.mu.Unlock()

	mode := p.PermissionMode()
	if shouldAutoApprove(mode, toolKind, title) {
		if opt, ok := pickAllowOption(options, mode); ok {
			if err := p.RespondPermission(rawCopy, opt.OptionID); err == nil {
				p.emit(ACPEvent{
					Type:    "permission_request",
					RawID:   rawCopy,
					Title:   title,
					Status:  "auto_approved",
					Text:    opt.Name,
					Options: options,
				})
				return
			}
		}
	}

	p.mu.Lock()
	if p.pendingApprovals == nil {
		p.pendingApprovals = make(map[string]string)
	}
	p.pendingApprovals[key] = title
	p.mu.Unlock()

	p.emit(ACPEvent{
		Type:    "permission_request",
		RawID:   rawCopy,
		Title:   title,
		Options: options,
	})
}

func (p *ACPProcess) codexRespondPermission(rawID json.RawMessage, optionID string) error {
	key := strings.TrimSpace(string(rawID))
	p.mu.Lock()
	meta := p.codexPendingReqs[key]
	delete(p.codexPendingReqs, key)
	p.mu.Unlock()

	var result any
	denied := optionID == "" || optionID == "decline" || optionID == "cancel" || optionID == "deny"

	switch meta.method {
	case "item/permissions/requestApproval":
		if denied {
			result = map[string]any{
				"permissions": map[string]any{},
				"scope":       "turn",
			}
		} else {
			scope := optionID
			if scope != "session" {
				scope = "turn"
			}
			perms := any(map[string]any{})
			if len(meta.permissions) > 0 {
				perms = meta.permissions
			}
			result = map[string]any{
				"permissions": perms,
				"scope":       scope,
			}
		}
	case "execCommandApproval", "applyPatchApproval":
		decision := "denied"
		switch optionID {
		case "accept":
			decision = "approved"
		case "acceptForSession":
			decision = "approved_for_session"
		case "":
			decision = "abort"
		}
		result = map[string]any{"decision": decision}
	default:
		decision := "cancel"
		switch optionID {
		case "accept", "acceptForSession", "decline", "cancel":
			decision = optionID
		}
		result = map[string]any{"decision": decision}
	}

	err := p.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(rawID),
		"result":  result,
	})
	if err == nil {
		p.mu.Lock()
		delete(p.pendingApprovals, key)
		for i := len(p.events) - 1; i >= 0; i-- {
			if p.events[i].Type == "permission_request" &&
				strings.TrimSpace(string(p.events[i].RawID)) == key &&
				p.events[i].Status == "" {
				p.events[i].Status = "resolved"
				if denied {
					p.events[i].Text = "Denied"
				} else {
					p.events[i].Text = "Allowed"
				}
				break
			}
		}
		p.mu.Unlock()
	}
	return err
}
