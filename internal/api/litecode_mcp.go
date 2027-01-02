package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"litecode/internal/db"
	"litecode/internal/git"
	"litecode/internal/pty"
)

const (
	litecodeMCPProtocolVersion = "2024-11-05"
	litecodeMCPTokenHeader     = "X-LiteCode-MCP-Token"
	litecodeMCPSessionHeader   = "X-LiteCode-Session-ID"
)

func generateMCPToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return newID() + newID()
	}
	return hex.EncodeToString(b[:])
}

func (s *Server) mcpBaseURL() string {
	s.remoteMu.RLock()
	port := s.listenPort
	s.remoteMu.RUnlock()
	if port <= 0 {
		return ""
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

func (s *Server) litecodeMCPServerConfig(sessionID string) (pty.MCPServer, bool) {
	base := s.mcpBaseURL()
	if base == "" || sessionID == "" || sessionID == acpLoginSessionID {
		return pty.MCPServer{}, false
	}
	return pty.MCPServer{
		Name:      "litecode",
		Transport: "http",
		URL:       base + "/api/mcp/litecode",
		Headers: []pty.MCPKeyValue{
			{Name: litecodeMCPTokenHeader, Value: s.mcpToken},
			{Name: litecodeMCPSessionHeader, Value: sessionID},
		},
	}, true
}

type mcpRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpRPCError    `json:"error,omitempty"`
}

type mcpToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func (s *Server) handleLiteCodeMCP(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.Header.Get(litecodeMCPTokenHeader))
	if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.mcpToken)) != 1 {
		writeError(w, http.StatusUnauthorized, "unauthorized: invalid litecode mcp token")
		return
	}

	var req mcpRPCRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, mcpRPCResponse{
			JSONRPC: "2.0",
			Error:   &mcpRPCError{Code: -32700, Message: "parse error: " + err.Error()},
		})
		return
	}

	// JSON-RPC notifications have no id and expect no result payload.
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	callerSessionID := strings.TrimSpace(r.Header.Get(litecodeMCPSessionHeader))
	if callerSessionID == "" {
		callerSessionID = strings.TrimSpace(r.URL.Query().Get("session_id"))
	}

	switch req.Method {
	case "initialize":
		writeJSON(w, http.StatusOK, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": litecodeMCPProtocolVersion,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "litecode",
					"version": Version,
				},
			},
		})
	case "ping":
		writeJSON(w, http.StatusOK, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		})
	case "tools/list":
		writeJSON(w, http.StatusOK, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": litecodeMCPTools()},
		})
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			writeJSON(w, http.StatusOK, mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcpRPCError{Code: -32602, Message: "invalid params: " + err.Error()},
			})
			return
		}
		content, isErr := s.callLiteCodeMCPTool(r.Context(), callerSessionID, params.Name, params.Arguments)
		writeJSON(w, http.StatusOK, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": content,
				"isError": isErr,
			},
		})
	default:
		writeJSON(w, http.StatusOK, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &mcpRPCError{Code: -32601, Message: "method not found: " + req.Method},
		})
	}
}

func litecodeMCPTools() []mcpToolDef {
	return []mcpToolDef{
		{
			Name:        "litecode_get_context",
			Description: "Get the current LiteCode session, workspace, repositories, and all child sub-agent threads with their live status and any pending permission requests.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "litecode_list_workspaces",
			Description: "List all configured LiteCode workspaces.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "litecode_spawn_subagent",
			Description: "Spawn an isolated child sub-agent thread (with its own git worktree by default) to execute a delegated task.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":           map[string]any{"type": "string", "description": "Short title for the child thread."},
					"prompt":          map[string]any{"type": "string", "description": "Detailed task instructions for the sub-agent."},
					"role":            map[string]any{"type": "string", "description": "Optional role label (e.g. 'Backend', 'Researcher')."},
					"repo_subpath":    map[string]any{"type": "string", "description": "Optional sub-repository name for multi-repo workspaces."},
					"use_worktree":    map[string]any{"type": "boolean", "description": "Whether to isolate in a git worktree (defaults to true on git repos)."},
					"permission_mode": map[string]any{"type": "string", "description": "Optional permission mode: 'approval-required', 'auto-accept-edits', 'auto', or 'full-access'."},
					"inherit_context": map[string]any{"type": "boolean", "description": "Whether to include a summary of the parent conversation (defaults to true)."},
					"allow_duplicate": map[string]any{"type": "boolean", "description": "Set to true to bypass the duplicate active sub-agent check (same repo and title)."},
					"model_id":        map[string]any{"type": "string", "description": "Optional model ID override for the target provider."},
					"agent_command":   map[string]any{"type": "string", "description": "Optional agent CLI command or provider ID override (use launch_cmd or id from litecode_get_context providers to delegate to another provider, e.g. 'agy acp --stdio', 'codex app-server --stdio', 'openai-api:<id>'). Defaults to parent provider."},
				},
				"required": []string{"prompt"},
			},
		},
		{
			Name:        "litecode_send_prompt",
			Description: "Send a follow-up prompt or instruction to an existing child sub-agent thread (resuming it if idle).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_id": map[string]any{"type": "string", "description": "Target child session ID."},
					"prompt":     map[string]any{"type": "string", "description": "Follow-up prompt to deliver."},
				},
				"required": []string{"session_id", "prompt"},
			},
		},
		{
			Name:        "litecode_cancel_subagent",
			Description: "Cancel an active turn on a child sub-agent, optionally stop its process, or delete the child thread and clean up its worktree/branch.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_id": map[string]any{"type": "string", "description": "Target child session ID."},
					"stop":       map[string]any{"type": "boolean", "description": "If true, terminate the running child process."},
					"delete":     map[string]any{"type": "boolean", "description": "If true, delete the child thread and remove its git worktree/branch."},
				},
				"required": []string{"session_id"},
			},
		},
		{
			Name:        "litecode_resolve_permission",
			Description: "Approve or reject a pending permission request on a child sub-agent thread that is waiting for approval.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_id": map[string]any{"type": "string", "description": "Target child session ID."},
					"decision":   map[string]any{"type": "string", "enum": []string{"allow", "deny"}, "description": "Simple allow/deny decision when option_id is not specified."},
					"option_id":  map[string]any{"type": "string", "description": "Exact permission option ID from the pending permission request."},
					"raw_id":     map[string]any{"type": "string", "description": "Optional JSON raw_id of a specific permission request (defaults to the latest pending one)."},
				},
				"required": []string{"session_id"},
			},
		},
		{
			Name:        "litecode_read_subagent",
			Description: "Read the latest assistant response, live status, pending permissions, and git working tree summary of a child sub-agent thread.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_id": map[string]any{"type": "string", "description": "Target child session ID."},
				},
				"required": []string{"session_id"},
			},
		},
		{
			Name:        "litecode_browser",
			Description: "Control LiteCode's built-in Live Browser panel: inspect DOM/forms (snapshot), fill inputs/selects (fill), click/hover/scroll, press keys, wait for elements/text, inspect console/network errors, set viewport, navigate, screenshot, or evaluate JS.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":     map[string]any{"type": "string", "enum": []string{"status", "start", "stop", "navigate", "snapshot", "click", "hover", "scroll", "fill", "press", "wait", "console", "network", "viewport", "screenshot", "eval"}, "description": "Browser action to perform."},
					"url":        map[string]any{"type": "string", "description": "URL for 'start' or 'navigate' (e.g. 'http://localhost:3000/')."},
					"selector":   map[string]any{"type": "string", "description": "CSS selector for 'click', 'hover', 'scroll', 'fill', 'press' (optional focus), or 'wait'."},
					"value":      map[string]any{"type": "string", "description": "Value to set for 'fill' (works for inputs, textareas, selects, checkboxes)."},
					"key":        map[string]any{"type": "string", "description": "Key name for 'press' (e.g. 'Enter', 'Tab', 'Escape')."},
					"text":       map[string]any{"type": "string", "description": "Visible text to wait for in 'wait'."},
					"timeout_ms": map[string]any{"type": "integer", "description": "Timeout in milliseconds for 'wait' (default 5000, max 30000)."},
					"delta_x":    map[string]any{"type": "number", "description": "Horizontal scroll delta in pixels for 'scroll'."},
					"delta_y":    map[string]any{"type": "number", "description": "Vertical scroll delta in pixels for 'scroll' (default 400)."},
					"width":      map[string]any{"type": "integer", "description": "Viewport width in pixels for 'viewport'."},
					"height":     map[string]any{"type": "integer", "description": "Viewport height in pixels for 'viewport'."},
					"script":     map[string]any{"type": "string", "description": "JavaScript expression to evaluate for 'eval'."},
				},
				"required": []string{"action"},
			},
		},
		{
			Name:        "litecode_ssh_list_hosts",
			Description: "List saved SSH remote hosts configured in LiteCode and indicate which host (if any) is currently active.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "litecode_ssh_exec",
			Description: "Run a shell command on a remote SSH host from the local agent (defaults to the active SSH host if host_id is omitted).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"host_id":     map[string]any{"type": "string", "description": "Optional SSH host ID, name, or hostname. Defaults to the active SSH host."},
					"command":     map[string]any{"type": "string", "description": "Shell command to execute on the remote host."},
					"cwd":         map[string]any{"type": "string", "description": "Optional remote working directory to cd into before running the command."},
					"timeout_sec": map[string]any{"type": "integer", "description": "Optional command timeout in seconds (default 30, max 120)."},
				},
				"required": []string{"command"},
			},
		},
		{
			Name:        "litecode_ssh_read_file",
			Description: "Read a file from a remote SSH host (defaults to the active SSH host if host_id is omitted). Output is capped at 64 KB.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"host_id": map[string]any{"type": "string", "description": "Optional SSH host ID, name, or hostname. Defaults to the active SSH host."},
					"path":    map[string]any{"type": "string", "description": "Absolute or home-relative path on the remote host."},
				},
				"required": []string{"path"},
			},
		},
		{
			Name:        "litecode_ssh_write_file",
			Description: "Write UTF-8 content to a file on a remote SSH host (creates parent directories if needed; defaults to the active SSH host if host_id is omitted).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"host_id": map[string]any{"type": "string", "description": "Optional SSH host ID, name, or hostname. Defaults to the active SSH host."},
					"path":    map[string]any{"type": "string", "description": "Path to write on the remote host."},
					"content": map[string]any{"type": "string", "description": "Full file content to write."},
				},
				"required": []string{"path", "content"},
			},
		},
	}
}

type mcpSubagentStatus struct {
	Session            db.Session                `json:"session"`
	LiveState          string                    `json:"live_state"`
	PendingPermissions []mcpPendingPermissionInfo `json:"pending_permissions,omitempty"`
}

type mcpPendingPermissionInfo struct {
	RawID   string                    `json:"raw_id"`
	Title   string                    `json:"title,omitempty"`
	Options []pty.ACPPermissionOption `json:"options,omitempty"`
}

type mcpProviderInfo struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	LaunchCmd string   `json:"launch_cmd"`
	Models    []string `json:"models,omitempty"`
}

func (s *Server) availableMCPProviders(ctx context.Context) []mcpProviderInfo {
	out := make([]mcpProviderInfo, 0, len(knownProviders))
	for _, p := range knownProviders {
		if _, err := pty.LookupCLI(p.cmd); err != nil {
			continue
		}
		out = append(out, mcpProviderInfo{
			ID:        p.id,
			Name:      p.name,
			Kind:      p.kind,
			LaunchCmd: p.launchCmd,
		})
	}
	if custom, err := s.store.ListCustomProviders(ctx); err == nil {
		for _, cp := range custom {
			var models []string
			if m := strings.TrimSpace(cp.Model); m != "" {
				models = append(models, m)
			}
			if cached, ok := s.getCachedCustomModels(cp.ID); ok {
				for _, m := range cached {
					m = strings.TrimSpace(m)
					if m != "" && m != strings.TrimSpace(cp.Model) {
						models = append(models, m)
					}
				}
			}
			out = append(out, mcpProviderInfo{
				ID:        cp.ID,
				Name:      cp.Name,
				Kind:      "openai-api",
				LaunchCmd: "openai-api:" + cp.ID,
				Models:    models,
			})
		}
	}
	return out
}

func mcpTextContent(v any) []map[string]any {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		raw = []byte(fmt.Sprintf("%v", v))
	}
	return []map[string]any{
		{"type": "text", "text": string(raw)},
	}
}

func (s *Server) callLiteCodeMCPTool(ctx context.Context, callerID, name string, args map[string]any) ([]map[string]any, bool) {
	res, isErr := s.execLiteCodeMCPTool(ctx, callerID, name, args)
	if content, ok := res.([]map[string]any); ok {
		return content, isErr
	}
	return mcpTextContent(res), isErr
}

func (s *Server) execLiteCodeMCPTool(ctx context.Context, callerID, name string, args map[string]any) (any, bool) {
	switch name {
	case "litecode_get_context":
		if callerID == "" {
			return map[string]string{"error": "missing caller session id"}, true
		}
		sess, err := s.store.GetSession(ctx, callerID)
		if err != nil {
			return map[string]string{"error": "caller session not found: " + err.Error()}, true
		}
		ws, err := s.store.GetWorkspace(ctx, sess.WorkspaceID)
		if err != nil {
			return map[string]string{"error": "workspace not found: " + err.Error()}, true
		}
		children, err := s.store.ListDescendantSessions(ctx, callerID)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		s.resolveSessionBranches(ctx, children)
		subStatuses := make([]mcpSubagentStatus, 0, len(children))
		for _, c := range children {
			subStatuses = append(subStatuses, s.inspectSessionLive(c))
		}
		var subRepos []string
		if ws.ID != db.ResearchWorkspaceID && git.ValidateRepo(ctx, ws.RepoPath) != nil {
			subRepos = git.DiscoverSubRepos(ctx, ws.RepoPath)
		}
		return map[string]any{
			"session":   sess,
			"workspace": ws,
			"sub_repos": subRepos,
			"subagents": subStatuses,
			"providers": s.availableMCPProviders(ctx),
		}, false

	case "litecode_list_workspaces":
		list, err := s.store.ListWorkspaces(ctx)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return map[string]any{"workspaces": list}, false

	case "litecode_spawn_subagent":
		if callerID == "" {
			return map[string]string{"error": "missing caller session id"}, true
		}
		prompt := mcpStringArg(args, "prompt")
		if prompt == "" {
			return map[string]string{"error": "prompt is required"}, true
		}
		inherit := true
		if v, ok := mcpBoolArg(args, "inherit_context"); ok {
			inherit = v
		}
		var useWorktree *bool
		if v, ok := mcpBoolArg(args, "use_worktree"); ok {
			useWorktree = &v
		}
		allowDuplicate, _ := mcpBoolArg(args, "allow_duplicate")
		req := createSubagentRequest{
			Title:          mcpStringArg(args, "title"),
			Role:           mcpStringArg(args, "role"),
			RepoSubpath:    mcpStringArg(args, "repo_subpath"),
			AgentCommand:   mcpStringArg(args, "agent_command"),
			Prompt:         prompt,
			ModelID:        mcpStringArg(args, "model_id"),
			PermissionMode: mcpStringArg(args, "permission_mode"),
			UseWorktree:    useWorktree,
			InheritContext: inherit,
			AllowDuplicate: allowDuplicate,
		}
		created, _, err := s.createSubagent(ctx, callerID, req)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return map[string]any{"subagent": created}, false

	case "litecode_send_prompt":
		targetID := mcpStringArg(args, "session_id")
		prompt := mcpStringArg(args, "prompt")
		if targetID == "" || prompt == "" {
			return map[string]string{"error": "session_id and prompt are required"}, true
		}
		target, err := s.authorizeChildSession(ctx, callerID, targetID)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		if _, err := s.deliverSessionPrompt(ctx, target, prompt); err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return map[string]any{"status": "sent", "session_id": target.ID}, false

	case "litecode_cancel_subagent":
		targetID := mcpStringArg(args, "session_id")
		if targetID == "" {
			return map[string]string{"error": "session_id is required"}, true
		}
		target, err := s.authorizeChildSession(ctx, callerID, targetID)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		doDelete, _ := mcpBoolArg(args, "delete")
		doStop, _ := mcpBoolArg(args, "stop")
		if doDelete {
			if _, err := s.deleteSession(ctx, target.ID); err != nil {
				return map[string]string{"error": err.Error()}, true
			}
			return map[string]any{"status": "deleted", "session_id": target.ID}, false
		}
		if doStop {
			_ = s.ptyMgr.Stop(target.ID)
			s.stopSessionShells(target.ID)
			_ = s.acpMgr.Stop(target.ID)
			_ = s.store.UpdateSessionStatus(ctx, target.ID, "idle")
			return map[string]any{"status": "stopped", "session_id": target.ID}, false
		}
		if proc, err := s.acpMgr.Get(target.ID); err == nil {
			if err := proc.Cancel(); err != nil {
				return map[string]string{"error": "cancel failed: " + err.Error()}, true
			}
			return map[string]any{"status": "cancelled", "session_id": target.ID}, false
		}
		if err := s.ptyMgr.Stop(target.ID); err == nil {
			_ = s.store.UpdateSessionStatus(ctx, target.ID, "idle")
			return map[string]any{"status": "stopped", "session_id": target.ID}, false
		}
		return map[string]any{"status": "already_idle", "session_id": target.ID}, false

	case "litecode_resolve_permission":
		targetID := mcpStringArg(args, "session_id")
		if targetID == "" {
			return map[string]string{"error": "session_id is required"}, true
		}
		target, err := s.authorizeChildSession(ctx, callerID, targetID)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		proc, err := s.acpMgr.Get(target.ID)
		if err != nil {
			return map[string]string{"error": "session is not active"}, true
		}
		events := proc.SnapshotEvents()
		rawIDArg := mcpStringArg(args, "raw_id")
		var targetEv *pty.ACPEvent
		for i := len(events) - 1; i >= 0; i-- {
			ev := events[i]
			if ev.Type == "permission_request" && ev.Status == "" {
				if rawIDArg == "" || strings.TrimSpace(string(ev.RawID)) == rawIDArg {
					copyEv := ev
					targetEv = &copyEv
					break
				}
			}
		}
		if targetEv == nil {
			return map[string]string{"error": "no matching pending permission request found"}, true
		}
		optionID := mcpStringArg(args, "option_id")
		if optionID == "" {
			decision := strings.ToLower(mcpStringArg(args, "decision"))
			if decision == "" {
				decision = "allow"
			}
			optionID = pickPermissionOption(targetEv.Options, decision)
		}
		if optionID == "" {
			return map[string]string{"error": "no matching permission option_id available"}, true
		}
		if err := proc.RespondPermission(targetEv.RawID, optionID); err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return map[string]any{
			"status":     "resolved",
			"session_id": target.ID,
			"raw_id":     strings.TrimSpace(string(targetEv.RawID)),
			"option_id":  optionID,
		}, false

	case "litecode_read_subagent":
		targetID := mcpStringArg(args, "session_id")
		if targetID == "" {
			return map[string]string{"error": "session_id is required"}, true
		}
		target, err := s.authorizeChildSession(ctx, callerID, targetID)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		s.resolveSessionBranch(ctx, &target)
		info := s.inspectSessionLive(target)
		var lastOutput string
		if rawEvents, err := s.store.ListSessionEvents(ctx, target.ID); err == nil && len(rawEvents) > 0 {
			lastOutput = extractLatestAssistantSummary(rawEvents, 6000)
		}
		var gitStatus string
		if target.WorkspaceID != db.ResearchWorkspaceID && git.ValidateRepo(ctx, target.WorktreePath) == nil {
			if st, err := git.Status(ctx, target.WorktreePath); err == nil {
				gitStatus = strings.TrimSpace(st)
			}
		}
		return map[string]any{
			"subagent":    info,
			"last_output": lastOutput,
			"git_status":  gitStatus,
		}, false

	case "litecode_browser":
		return s.execLiteCodeBrowserMCP(ctx, args)

	case "litecode_ssh_list_hosts":
		hosts, err := s.store.ListRemoteHosts(ctx)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		activeID := s.activeRemoteHostID(ctx)
		views := make([]RemoteHostView, 0, len(hosts))
		for _, h := range hosts {
			views = append(views, toRemoteHostView(h, activeID))
		}
		return map[string]any{
			"active_host_id": activeID,
			"hosts":          views,
		}, false

	case "litecode_ssh_exec":
		return s.execLiteCodeSSHExecMCP(ctx, args)

	case "litecode_ssh_read_file":
		return s.execLiteCodeSSHReadFileMCP(ctx, args)

	case "litecode_ssh_write_file":
		return s.execLiteCodeSSHWriteFileMCP(ctx, args)

	default:
		return map[string]string{"error": "unknown tool: " + name}, true
	}
}

func (s *Server) execLiteCodeSSHExecMCP(ctx context.Context, args map[string]any) (any, bool) {
	command := mcpStringArg(args, "command")
	if command == "" {
		return map[string]string{"error": "command is required"}, true
	}
	host, err := s.resolveRemoteHost(ctx, mcpStringArg(args, "host_id"))
	if err != nil {
		return map[string]string{"error": err.Error()}, true
	}
	timeout := defaultSSHExecTimeout
	if v, ok := args["timeout_sec"].(float64); ok && v > 0 {
		t := time.Duration(v) * time.Second
		if t > maxSSHExecTimeout {
			t = maxSSHExecTimeout
		}
		timeout = t
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	remoteCmd := command
	if cwd := mcpStringArg(args, "cwd"); cwd != "" {
		remoteCmd = fmt.Sprintf("cd -- %s && %s", shellSingleQuote(cwd), command)
	}
	res, err := execSSHCommand(runCtx, host, remoteCmd, nil)
	if err != nil {
		return map[string]string{"error": err.Error()}, true
	}
	return map[string]any{
		"host":      host.Name,
		"host_id":   host.ID,
		"stdout":    res.Stdout,
		"stderr":    res.Stderr,
		"exit_code": res.ExitCode,
		"truncated": res.Truncated,
	}, res.ExitCode != 0
}

func (s *Server) execLiteCodeSSHReadFileMCP(ctx context.Context, args map[string]any) (any, bool) {
	remotePath := mcpStringArg(args, "path")
	if remotePath == "" || hasControl(remotePath) {
		return map[string]string{"error": "valid path is required"}, true
	}
	host, err := s.resolveRemoteHost(ctx, mcpStringArg(args, "host_id"))
	if err != nil {
		return map[string]string{"error": err.Error()}, true
	}
	runCtx, cancel := context.WithTimeout(ctx, defaultSSHExecTimeout)
	defer cancel()

	cmd := fmt.Sprintf("cat -- %s", shellSingleQuote(remotePath))
	res, err := execSSHCommand(runCtx, host, cmd, nil)
	if err != nil {
		return map[string]string{"error": err.Error()}, true
	}
	if res.ExitCode != 0 {
		return map[string]any{
			"host":      host.Name,
			"path":      remotePath,
			"error":     res.Stderr,
			"exit_code": res.ExitCode,
		}, true
	}
	return map[string]any{
		"host":      host.Name,
		"host_id":   host.ID,
		"path":      remotePath,
		"content":   res.Stdout,
		"truncated": res.Truncated,
	}, false
}

func (s *Server) execLiteCodeSSHWriteFileMCP(ctx context.Context, args map[string]any) (any, bool) {
	remotePath := mcpStringArg(args, "path")
	if remotePath == "" || hasControl(remotePath) {
		return map[string]string{"error": "valid path is required"}, true
	}
	rawContent, ok := args["content"].(string)
	if !ok {
		return map[string]string{"error": "content must be a string"}, true
	}
	if len(rawContent) > maxSSHWriteBytes {
		return map[string]string{"error": fmt.Sprintf("content exceeds %d byte limit", maxSSHWriteBytes)}, true
	}
	host, err := s.resolveRemoteHost(ctx, mcpStringArg(args, "host_id"))
	if err != nil {
		return map[string]string{"error": err.Error()}, true
	}
	runCtx, cancel := context.WithTimeout(ctx, defaultSSHExecTimeout)
	defer cancel()

	quotedPath := shellSingleQuote(remotePath)
	cmd := fmt.Sprintf(`dir=$(dirname -- %s) && mkdir -p -- "$dir" && cat > %s`, quotedPath, quotedPath)
	res, err := execSSHCommand(runCtx, host, cmd, strings.NewReader(rawContent))
	if err != nil {
		return map[string]string{"error": err.Error()}, true
	}
	if res.ExitCode != 0 {
		return map[string]any{
			"host":      host.Name,
			"path":      remotePath,
			"error":     res.Stderr,
			"exit_code": res.ExitCode,
		}, true
	}
	return map[string]any{
		"host":    host.Name,
		"host_id": host.ID,
		"path":    remotePath,
		"bytes":   len(rawContent),
	}, false
}

func (s *Server) execLiteCodeBrowserMCP(ctx context.Context, args map[string]any) (any, bool) {
	action := strings.ToLower(mcpStringArg(args, "action"))
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		timeout := 20 * time.Second
		if action == "wait" {
			if v, ok := args["timeout_ms"].(float64); ok && v > 0 {
				ms := int(v)
				if ms > 30000 {
					ms = 30000
				}
				timeout = time.Duration(ms+5000) * time.Millisecond
			}
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	switch action {
	case "status", "":
		return s.liveBrowser.Status(), false
	case "start":
		st, err := s.liveBrowser.Start(mcpStringArg(args, "url"))
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return st, false
	case "stop":
		return s.liveBrowser.Stop(), false
	case "navigate":
		targetURL := mcpStringArg(args, "url")
		if targetURL == "" {
			return map[string]string{"error": "url is required for navigate"}, true
		}
		if s.liveBrowser.CDPURL() == "" {
			st, err := s.liveBrowser.Start(targetURL)
			if err != nil {
				return map[string]string{"error": err.Error()}, true
			}
			return st, false
		}
		if err := s.liveBrowser.Navigate(ctx, targetURL); err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return s.liveBrowser.Status(), false
	case "snapshot":
		snap, err := s.liveBrowser.Snapshot(ctx)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return snap, false
	case "click":
		sel := mcpStringArg(args, "selector")
		if sel == "" {
			return map[string]string{"error": "selector is required for click"}, true
		}
		res, err := s.liveBrowser.Click(ctx, sel)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return res, false
	case "fill":
		sel := mcpStringArg(args, "selector")
		if sel == "" {
			return map[string]string{"error": "selector is required for fill"}, true
		}
		res, err := s.liveBrowser.Fill(ctx, sel, mcpStringArg(args, "value"))
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return res, false
	case "press":
		key := mcpStringArg(args, "key")
		if key == "" {
			return map[string]string{"error": "key is required for press"}, true
		}
		if err := s.liveBrowser.PressKey(ctx, key, mcpStringArg(args, "selector")); err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return map[string]any{"pressed": key}, false
	case "wait":
		sel := mcpStringArg(args, "selector")
		txt := mcpStringArg(args, "text")
		if sel == "" && txt == "" {
			return map[string]string{"error": "selector or text is required for wait"}, true
		}
		timeoutMs := 5000
		if v, ok := args["timeout_ms"].(float64); ok && v > 0 {
			timeoutMs = int(v)
		}
		res, err := s.liveBrowser.WaitFor(ctx, sel, txt, timeoutMs)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return res, false
	case "hover":
		sel := mcpStringArg(args, "selector")
		if sel == "" {
			return map[string]string{"error": "selector is required for hover"}, true
		}
		res, err := s.liveBrowser.Hover(ctx, sel)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return res, false
	case "scroll":
		dx, _ := args["delta_x"].(float64)
		dy, _ := args["delta_y"].(float64)
		res, err := s.liveBrowser.Scroll(ctx, mcpStringArg(args, "selector"), dx, dy)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return res, false
	case "console":
		return map[string]any{"logs": s.liveBrowser.ConsoleLogs()}, false
	case "network":
		return map[string]any{"errors": s.liveBrowser.NetworkErrors()}, false
	case "viewport":
		w, _ := args["width"].(float64)
		h, _ := args["height"].(float64)
		if w <= 0 || h <= 0 {
			return map[string]string{"error": "positive width and height are required for viewport"}, true
		}
		if err := s.liveBrowser.SetViewport(ctx, int(w), int(h)); err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		cw, ch := clampViewport(int(w), int(h))
		return map[string]any{"viewport": map[string]int{"width": cw, "height": ch}}, false
	case "screenshot":
		b64, err := s.liveBrowser.Screenshot(ctx)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return []map[string]any{
			{"type": "image", "data": b64, "mimeType": "image/png"},
		}, false
	case "eval":
		script := mcpStringArg(args, "script")
		if script == "" {
			return map[string]string{"error": "script is required for eval"}, true
		}
		val, err := s.liveBrowser.Eval(ctx, script)
		if err != nil {
			return map[string]string{"error": err.Error()}, true
		}
		return map[string]any{"result": val}, false
	default:
		return map[string]string{"error": "unknown browser action: " + action}, true
	}
}

func (s *Server) authorizeChildSession(ctx context.Context, callerID, targetID string) (db.Session, error) {
	if callerID == "" {
		return db.Session{}, errors.New("missing caller session id")
	}
	descendants, err := s.store.ListDescendantSessions(ctx, callerID)
	if err != nil {
		return db.Session{}, err
	}
	for _, d := range descendants {
		if d.ID == targetID {
			return d, nil
		}
	}
	return db.Session{}, errors.New("target session is not a child of this session")
}

func (s *Server) inspectSessionLive(sess db.Session) mcpSubagentStatus {
	out := mcpSubagentStatus{
		Session:   sess,
		LiveState: sess.Status,
	}
	if proc, err := s.acpMgr.Get(sess.ID); err == nil {
		events := proc.SnapshotEvents()
		for _, ev := range events {
			if ev.Type == "permission_request" && ev.Status == "" {
				out.PendingPermissions = append(out.PendingPermissions, mcpPendingPermissionInfo{
					RawID:   strings.TrimSpace(string(ev.RawID)),
					Title:   ev.Title,
					Options: ev.Options,
				})
			}
		}
		if len(out.PendingPermissions) > 0 {
			out.LiveState = "permission_needed"
		} else if proc.IsWorking() {
			out.LiveState = "running"
		} else {
			out.LiveState = "idle"
		}
		return out
	}
	if _, err := s.ptyMgr.Get(sess.ID); err == nil {
		out.LiveState = "running"
	}
	return out
}

func pickPermissionOption(options []pty.ACPPermissionOption, decision string) string {
	wantReject := decision == "deny" || decision == "reject"
	for _, opt := range options {
		kind := strings.ToLower(opt.Kind)
		if wantReject && (strings.Contains(kind, "reject") || strings.Contains(kind, "deny")) {
			return opt.OptionID
		}
		if !wantReject && strings.Contains(kind, "allow") {
			return opt.OptionID
		}
	}
	for _, opt := range options {
		id := strings.ToLower(opt.OptionID)
		if wantReject && (strings.Contains(id, "reject") || strings.Contains(id, "deny")) {
			return opt.OptionID
		}
		if !wantReject && (strings.Contains(id, "allow") || strings.Contains(id, "accept") || strings.Contains(id, "once")) {
			return opt.OptionID
		}
	}
	if len(options) > 0 && !wantReject {
		return options[0].OptionID
	}
	return ""
}

func mcpStringArg(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func mcpBoolArg(args map[string]any, key string) (bool, bool) {
	if args == nil {
		return false, false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}
