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

type claudeControlResp struct {
	payload json.RawMessage
	err     error
}

type claudePendingPerm struct {
	requestID   string
	input       json.RawMessage
	suggestions json.RawMessage
}

// IsClaudeStreamCommand reports whether command invokes Claude Code's built-in
// bidirectional NDJSON stdio streaming protocol (e.g. "claude -p --input-format stream-json --output-format stream-json ...").
func IsClaudeStreamCommand(command string) bool {
	fields := strings.Fields(strings.TrimSpace(command))
	for i, tok := range fields {
		if tok == "--output-format=stream-json" {
			return true
		}
		if tok == "--output-format" && i+1 < len(fields) && fields[i+1] == "stream-json" {
			return true
		}
	}
	return false
}

func isClaudeCommand(fields []string) bool {
	return len(fields) > 0 && filepath.Base(fields[0]) == "claude"
}

func claudePermissionMode(mode string) string {
	switch NormalizePermissionMode(mode) {
	case PermissionFullAccess:
		return "bypassPermissions"
	case PermissionAutoAcceptEdits:
		return "acceptEdits"
	default:
		return "default"
	}
}

func (p *ACPProcess) claudeControlCall(req map[string]any, timeout time.Duration) (json.RawMessage, error) {
	reqID := fmt.Sprintf("req_%d", p.nextID.Add(1))
	ch := make(chan claudeControlResp, 1)

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, os.ErrClosed
	}
	if p.claudeControlPending == nil {
		p.claudeControlPending = make(map[string]chan claudeControlResp)
	}
	p.claudeControlPending[reqID] = ch
	p.mu.Unlock()

	defer func() {
		p.mu.Lock()
		delete(p.claudeControlPending, reqID)
		p.mu.Unlock()
	}()

	if err := p.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": reqID,
		"request":    req,
	}); err != nil {
		return nil, err
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case resp, ok := <-ch:
		if !ok {
			return nil, os.ErrClosed
		}
		if resp.err != nil {
			return nil, resp.err
		}
		return resp.payload, nil
	case <-p.done:
		return nil, os.ErrClosed
	case <-timer.C:
		subtype, _ := req["subtype"].(string)
		return nil, fmt.Errorf("claude control %s timed out", subtype)
	}
}

func (p *ACPProcess) claudeHandshake(ephemeral bool) ([]ACPOption, []ACPOption, error) {
	raw, err := p.claudeControlCall(map[string]any{
		"subtype": "initialize",
	}, 20*time.Second)
	if err != nil {
		return nil, nil, err
	}

	var outModels []ACPOption
	if len(raw) > 0 {
		var parsed struct {
			Models []struct {
				Value       string `json:"value"`
				ID          string `json:"id"`
				DisplayName string `json:"displayName"`
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"models"`
			SupportedModels []struct {
				Value       string `json:"value"`
				ID          string `json:"id"`
				DisplayName string `json:"displayName"`
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"supported_models"`
		}
		if json.Unmarshal(raw, &parsed) == nil {
			list := parsed.Models
			if len(list) == 0 {
				list = parsed.SupportedModels
			}
			for _, m := range list {
				id := strings.TrimSpace(m.Value)
				if id == "" {
					id = strings.TrimSpace(m.ID)
				}
				if id == "" {
					continue
				}
				name := strings.TrimSpace(m.DisplayName)
				if name == "" {
					name = strings.TrimSpace(m.Name)
				}
				if name == "" {
					name = id
				}
				outModels = append(outModels, ACPOption{
					ID:          id,
					Name:        name,
					Description: m.Description,
				})
			}
		}
	}

	// Apply initial permission mode (read-only plan mode for ephemeral /btw & title generation).
	targetMode := claudePermissionMode(p.PermissionMode())
	if ephemeral {
		targetMode = "plan"
	}
	if targetMode != "default" {
		_, _ = p.claudeControlCall(map[string]any{
			"subtype": "set_permission_mode",
			"mode":    targetMode,
		}, 10*time.Second)
	}

	p.mu.Lock()
	if p.sessionID == "" {
		p.sessionID = "claude-ready"
	}
	p.mu.Unlock()

	if !ephemeral && len(outModels) > 0 {
		p.emit(ACPEvent{
			Type:         "meta",
			Models:       outModels,
			CurrentModel: outModels[0].ID,
		})
	}
	return outModels, nil, nil
}

func (p *ACPProcess) claudeSetModel(modelID string) error {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return nil
	}
	if _, err := p.claudeControlCall(map[string]any{
		"subtype": "set_model",
		"model":   modelID,
	}, 15*time.Second); err != nil {
		return err
	}
	p.emit(ACPEvent{Type: "meta", CurrentModel: modelID})
	return nil
}

func (p *ACPProcess) claudeSetPermissionMode(mode string) {
	target := claudePermissionMode(mode)
	go func() {
		_, _ = p.claudeControlCall(map[string]any{
			"subtype": "set_permission_mode",
			"mode":    target,
		}, 10*time.Second)
	}()
}

func (p *ACPProcess) claudePromptTurn(wireText string, timeout time.Duration) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return os.ErrClosed
	}
	sid := p.sessionID
	turnDone := make(chan codexTurnResult, 1)
	p.codexTurnDone = turnDone
	p.claudeStreamedText = false
	p.claudeStreamedThought = false
	p.claudeTurnEmittedText = false
	p.mu.Unlock()

	defer func() {
		p.mu.Lock()
		if p.codexTurnDone == turnDone {
			p.codexTurnDone = nil
		}
		p.mu.Unlock()
	}()

	payload := map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": wireText,
		},
		"parent_tool_use_id": nil,
	}
	if sid != "" && sid != "claude-ready" {
		payload["session_id"] = sid
	}
	if err := p.writeJSON(payload); err != nil {
		return err
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case outcome := <-turnDone:
		return outcome.err
	case <-p.done:
		return os.ErrClosed
	case <-timer.C:
		_ = p.claudeCancel()
		return errors.New("claude turn timed out")
	}
}

func (p *ACPProcess) claudeCancel() error {
	_, err := p.claudeControlCall(map[string]any{
		"subtype": "interrupt",
	}, 10*time.Second)
	return err
}

func (p *ACPProcess) handleClaudeLine(line string) {
	var env struct {
		Type string `json:"type"`
	}
	if json.Unmarshal([]byte(line), &env) != nil {
		return
	}

	switch env.Type {
	case "control_response":
		var msg struct {
			Response struct {
				Subtype   string          `json:"subtype"`
				RequestID string          `json:"request_id"`
				Response  json.RawMessage `json:"response"`
				Error     string          `json:"error"`
			} `json:"response"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil || msg.Response.RequestID == "" {
			return
		}
		p.mu.Lock()
		ch := p.claudeControlPending[msg.Response.RequestID]
		p.mu.Unlock()
		if ch != nil {
			var err error
			if msg.Response.Subtype == "error" {
				errMsg := strings.TrimSpace(msg.Response.Error)
				if errMsg == "" {
					errMsg = "claude control request failed"
				}
				err = errors.New(errMsg)
			}
			select {
			case ch <- claudeControlResp{payload: msg.Response.Response, err: err}:
			default:
			}
		}

	case "control_request":
		p.handleClaudeControlRequest(line)

	case "system":
		var msg struct {
			Subtype   string `json:"subtype"`
			SessionID string `json:"session_id"`
			Model     string `json:"model"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil {
			return
		}
		if msg.Subtype == "init" {
			if msg.SessionID != "" {
				p.mu.Lock()
				p.sessionID = msg.SessionID
				p.mu.Unlock()
			}
			if m := strings.TrimSpace(msg.Model); m != "" {
				p.emit(ACPEvent{Type: "meta", CurrentModel: m})
			}
		}

	case "stream_event":
		var msg struct {
			Event struct {
				Type         string `json:"type"`
				ContentBlock *struct {
					Type string `json:"type"`
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"content_block"`
				Delta *struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					Thinking string `json:"thinking"`
				} `json:"delta"`
			} `json:"event"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil {
			return
		}
		switch msg.Event.Type {
		case "message_start":
			p.mu.Lock()
			p.claudeStreamedText = false
			p.claudeStreamedThought = false
			p.mu.Unlock()
		case "content_block_start":
			if cb := msg.Event.ContentBlock; cb != nil && cb.Type == "tool_use" && cb.ID != "" {
				title := strings.TrimSpace(cb.Name)
				if title == "" {
					title = "Tool call"
				}
				p.emit(ACPEvent{Type: "tool_call", ID: cb.ID, Title: title, Status: "in_progress"})
			}
		case "content_block_delta":
			if d := msg.Event.Delta; d != nil {
				switch d.Type {
				case "text_delta":
					if d.Text != "" {
						p.mu.Lock()
						p.claudeStreamedText = true
						p.claudeTurnEmittedText = true
						p.mu.Unlock()
						p.emit(ACPEvent{Type: "assistant_chunk", Text: d.Text})
					}
				case "thinking_delta":
					if d.Thinking != "" {
						p.mu.Lock()
						p.claudeStreamedThought = true
						p.mu.Unlock()
						p.emit(ACPEvent{Type: "thought_chunk", Text: d.Thinking})
					}
				}
			}
		}

	case "assistant":
		var msg struct {
			Message struct {
				Content []struct {
					Type     string          `json:"type"`
					Text     string          `json:"text"`
					Thinking string          `json:"thinking"`
					ID       string          `json:"id"`
					Name     string          `json:"name"`
					Input    json.RawMessage `json:"input"`
				} `json:"content"`
				Usage *struct {
					InputTokens              int `json:"input_tokens"`
					OutputTokens             int `json:"output_tokens"`
					CacheReadInputTokens     int `json:"cache_read_input_tokens"`
					CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil {
			return
		}
		p.mu.Lock()
		streamedText := p.claudeStreamedText
		streamedThought := p.claudeStreamedThought
		p.claudeStreamedText = false
		p.claudeStreamedThought = false
		p.mu.Unlock()

		for _, blk := range msg.Message.Content {
			switch blk.Type {
			case "text":
				if !streamedText && blk.Text != "" {
					p.mu.Lock()
					p.claudeTurnEmittedText = true
					p.mu.Unlock()
					p.emit(ACPEvent{Type: "assistant_chunk", Text: blk.Text})
				}
			case "thinking":
				if !streamedThought && blk.Thinking != "" {
					p.emit(ACPEvent{Type: "thought_chunk", Text: blk.Thinking})
				}
			case "tool_use":
				if blk.ID != "" {
					p.emit(ACPEvent{
						Type:   "tool_call",
						ID:     blk.ID,
						Title:  formatClaudeToolTitle(blk.Name, blk.Input),
						Status: "in_progress",
					})
				}
			}
		}
		if u := msg.Message.Usage; u != nil {
			ctxUsed := u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
			if ctxUsed > 0 {
				p.emit(ACPEvent{
					Type:        "usage",
					Status:      "snapshot",
					ContextUsed: ctxUsed,
				})
			}
		}

	case "user":
		var msg struct {
			Message struct {
				Content []struct {
					Type      string `json:"type"`
					ToolUseID string `json:"tool_use_id"`
					IsError   bool   `json:"is_error"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil {
			return
		}
		for _, blk := range msg.Message.Content {
			if blk.Type == "tool_result" && blk.ToolUseID != "" {
				st := "completed"
				if blk.IsError {
					st = "failed"
				}
				p.emit(ACPEvent{Type: "tool_call", ID: blk.ToolUseID, Status: st})
			}
		}

	case "result":
		var msg struct {
			Subtype string `json:"subtype"`
			IsError bool   `json:"is_error"`
			Result  string `json:"result"`
			Errors  []string `json:"errors"`
			Usage   *struct {
				InputTokens              int `json:"input_tokens"`
				OutputTokens             int `json:"output_tokens"`
				CacheReadInputTokens     int `json:"cache_read_input_tokens"`
				CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
			} `json:"usage"`
			ModelUsage map[string]struct {
				InputTokens              int `json:"inputTokens"`
				OutputTokens             int `json:"outputTokens"`
				CacheReadInputTokens     int `json:"cacheReadInputTokens"`
				CacheCreationInputTokens int `json:"cacheCreationInputTokens"`
				ContextWindow            int `json:"contextWindow"`
			} `json:"modelUsage"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil {
			return
		}

		// Emit usage summary (including contextWindow when available from modelUsage).
		var inTok, outTok, cachedTok, ctxLimit int
		if msg.Usage != nil {
			inTok = msg.Usage.InputTokens + msg.Usage.CacheCreationInputTokens
			outTok = msg.Usage.OutputTokens
			cachedTok = msg.Usage.CacheReadInputTokens
		}
		for _, mu := range msg.ModelUsage {
			if mu.ContextWindow > ctxLimit {
				ctxLimit = mu.ContextWindow
			}
			if inTok == 0 && outTok == 0 {
				inTok += mu.InputTokens + mu.CacheCreationInputTokens
				outTok += mu.OutputTokens
				cachedTok += mu.CacheReadInputTokens
			}
		}
		if inTok > 0 || outTok > 0 || cachedTok > 0 || ctxLimit > 0 {
			p.emit(ACPEvent{
				Type:         "usage",
				Status:       "turn",
				InputTokens:  inTok,
				OutputTokens: outTok,
				CachedTokens: cachedTok,
				TotalTokens:  inTok + outTok + cachedTok,
				ContextLimit: ctxLimit,
			})
		}

		var turnErr error
		if msg.IsError {
			errText := strings.TrimSpace(msg.Result)
			if errText == "" && len(msg.Errors) > 0 {
				errText = strings.Join(msg.Errors, "; ")
			}
			if errText == "" {
				errText = "Claude turn failed"
			}
			turnErr = errors.New(errText)
		} else if strings.TrimSpace(msg.Result) != "" {
			p.mu.Lock()
			alreadyEmitted := p.claudeTurnEmittedText
			p.mu.Unlock()
			if !alreadyEmitted {
				p.emit(ACPEvent{Type: "assistant_chunk", Text: msg.Result})
			}
		}

		p.mu.Lock()
		ch := p.codexTurnDone
		p.mu.Unlock()
		if ch != nil {
			select {
			case ch <- codexTurnResult{err: turnErr}:
			default:
			}
		}
	}
}

func (p *ACPProcess) handleClaudeControlRequest(line string) {
	var msg struct {
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype               string          `json:"subtype"`
			ToolName              string          `json:"tool_name"`
			Input                 json.RawMessage `json:"input"`
			PermissionSuggestions json.RawMessage `json:"permission_suggestions"`
		} `json:"request"`
	}
	if json.Unmarshal([]byte(line), &msg) != nil || msg.RequestID == "" {
		return
	}

	if msg.Request.Subtype != "can_use_tool" {
		// Acknowledge non-permission control requests (e.g. hooks) so Claude CLI never blocks.
		_ = p.writeJSON(map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": msg.RequestID,
				"response":   map[string]any{},
			},
		})
		return
	}

	rawID, _ := json.Marshal(msg.RequestID)
	key := strings.TrimSpace(string(rawID))
	title := formatClaudeToolTitle(msg.Request.ToolName, msg.Request.Input)
	toolKind := claudeToolKind(msg.Request.ToolName)

	options := []ACPPermissionOption{
		{OptionID: "allow", Name: "Allow once", Kind: "allow_once"},
		{OptionID: "allow_session", Name: "Allow for session", Kind: "allow_always"},
		{OptionID: "deny", Name: "Deny", Kind: "reject_once"},
	}

	p.mu.Lock()
	if p.claudePendingPerms == nil {
		p.claudePendingPerms = make(map[string]claudePendingPerm)
	}
	p.claudePendingPerms[key] = claudePendingPerm{
		requestID:   msg.RequestID,
		input:       append(json.RawMessage(nil), msg.Request.Input...),
		suggestions: append(json.RawMessage(nil), msg.Request.PermissionSuggestions...),
	}
	p.mu.Unlock()

	mode := p.PermissionMode()
	if shouldAutoApprove(mode, toolKind, title) {
		if opt, ok := pickAllowOption(options, mode); ok {
			if err := p.RespondPermission(rawID, opt.OptionID); err == nil {
				p.emit(ACPEvent{
					Type:    "permission_request",
					RawID:   rawID,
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
		RawID:   rawID,
		Title:   title,
		Options: options,
	})
}

func (p *ACPProcess) claudeRespondPermission(rawID json.RawMessage, optionID string) error {
	key := strings.TrimSpace(string(rawID))
	p.mu.Lock()
	perm, ok := p.claudePendingPerms[key]
	delete(p.claudePendingPerms, key)
	p.mu.Unlock()

	reqID := perm.requestID
	if !ok {
		_ = json.Unmarshal(rawID, &reqID)
	}
	if reqID == "" {
		return errors.New("missing claude permission request_id")
	}

	denied := optionID == "" || optionID == "deny" || optionID == "cancel"
	var body map[string]any
	if denied {
		body = map[string]any{
			"behavior": "deny",
			"message":  "User denied this action",
		}
	} else {
		updatedInput := any(map[string]any{})
		if len(perm.input) > 0 {
			updatedInput = perm.input
		}
		body = map[string]any{
			"behavior":     "allow",
			"updatedInput": updatedInput,
		}
		if optionID == "allow_session" && len(perm.suggestions) > 0 && string(perm.suggestions) != "null" {
			body["updatedPermissions"] = perm.suggestions
		}
	}

	err := p.writeJSON(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": reqID,
			"response":   body,
		},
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

func claudeToolKind(toolName string) string {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "edit", "write", "multiedit", "notebookedit":
		return "edit"
	case "read", "ls", "notebookread":
		return "read"
	case "glob", "grep", "websearch", "webfetch":
		return "search"
	default:
		return "execute"
	}
}

func formatClaudeToolTitle(toolName string, rawInput json.RawMessage) string {
	name := strings.TrimSpace(toolName)
	if name == "" {
		return "Tool call"
	}
	var in struct {
		Command     string `json:"command"`
		FilePath    string `json:"file_path"`
		Path        string `json:"path"`
		Pattern     string `json:"pattern"`
		Query       string `json:"query"`
		URL         string `json:"url"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(rawInput, &in)

	switch strings.ToLower(name) {
	case "bash":
		if cmd := strings.TrimSpace(in.Command); cmd != "" {
			return "Run " + cmd
		}
		return "Run command"
	case "edit", "multiedit", "notebookedit":
		if fp := strings.TrimSpace(in.FilePath); fp != "" {
			return "Edit " + filepath.Base(fp)
		}
		return "Edit file"
	case "write":
		if fp := strings.TrimSpace(in.FilePath); fp != "" {
			return "Write " + filepath.Base(fp)
		}
		return "Write file"
	case "read":
		if fp := strings.TrimSpace(in.FilePath); fp != "" {
			return "Read " + filepath.Base(fp)
		}
		return "Read file"
	case "grep":
		if pat := strings.TrimSpace(in.Pattern); pat != "" {
			return "Search " + pat
		}
		return "Search"
	case "glob":
		if pat := strings.TrimSpace(in.Pattern); pat != "" {
			return "Find " + pat
		}
		return "Find files"
	case "websearch":
		if q := strings.TrimSpace(in.Query); q != "" {
			return "Search " + q
		}
		return "Web search"
	case "webfetch":
		if u := strings.TrimSpace(in.URL); u != "" {
			return "Fetch " + u
		}
		return "Web fetch"
	default:
		if desc := strings.TrimSpace(in.Description); desc != "" {
			return name + ": " + desc
		}
		if p := strings.TrimSpace(in.FilePath); p != "" {
			return name + " " + filepath.Base(p)
		}
		if p := strings.TrimSpace(in.Path); p != "" {
			return name + " " + filepath.Base(p)
		}
		return name
	}
}
