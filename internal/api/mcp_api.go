package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"litecode/internal/db"
	"litecode/internal/pty"
)

type mcpServerView struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Transport  string    `json:"transport"`
	Command    string    `json:"command,omitempty"`
	Args       []string  `json:"args,omitempty"`
	URL        string    `json:"url,omitempty"`
	EnvKeys    []string  `json:"env_keys"`
	HeaderKeys []string  `json:"header_keys"`
	Enabled    bool      `json:"enabled"`
	CreatedAt  time.Time `json:"created_at"`
}

func decodeMCPArgs(raw string) []string {
	var out []string
	if strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &out) != nil {
		return []string{}
	}
	return out
}

func decodeMCPKeyValues(raw string) []pty.MCPKeyValue {
	var out []pty.MCPKeyValue
	if strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &out) != nil {
		return []pty.MCPKeyValue{}
	}
	return out
}

func mcpKeys(kvs []pty.MCPKeyValue) []string {
	keys := make([]string, 0, len(kvs))
	for _, kv := range kvs {
		if k := strings.TrimSpace(kv.Name); k != "" {
			keys = append(keys, k)
		}
	}
	return keys
}

func toMCPServerView(m db.MCPServer) mcpServerView {
	return mcpServerView{
		ID:         m.ID,
		Name:       m.Name,
		Transport:  m.Transport,
		Command:    m.Command,
		Args:       decodeMCPArgs(m.ArgsJSON),
		URL:        m.URL,
		EnvKeys:    mcpKeys(decodeMCPKeyValues(m.EnvJSON)),
		HeaderKeys: mcpKeys(decodeMCPKeyValues(m.HeadersJSON)),
		Enabled:    m.Enabled,
		CreatedAt:  m.CreatedAt,
	}
}

func loadEnabledACPMCPServers(store *db.Store) []pty.MCPServer {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	list, err := store.ListMCPServers(ctx)
	if err != nil {
		return nil
	}
	out := make([]pty.MCPServer, 0, len(list))
	for _, m := range list {
		if !m.Enabled {
			continue
		}
		out = append(out, pty.MCPServer{
			Name:      m.Name,
			Transport: m.Transport,
			Command:   m.Command,
			Args:      decodeMCPArgs(m.ArgsJSON),
			Env:       decodeMCPKeyValues(m.EnvJSON),
			URL:       m.URL,
			Headers:   decodeMCPKeyValues(m.HeadersJSON),
		})
	}
	return out
}

func cleanMCPKeyValues(in []pty.MCPKeyValue) []pty.MCPKeyValue {
	out := make([]pty.MCPKeyValue, 0, len(in))
	for _, kv := range in {
		name := strings.TrimSpace(kv.Name)
		if name == "" {
			continue
		}
		out = append(out, pty.MCPKeyValue{
			Name:  name,
			Value: kv.Value,
		})
	}
	return out
}

type createMCPServerRequest struct {
	Name      string            `json:"name"`
	Transport string            `json:"transport"`
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	Env       []pty.MCPKeyValue `json:"env"`
	URL       string            `json:"url"`
	Headers   []pty.MCPKeyValue `json:"headers"`
	Enabled   *bool             `json:"enabled"`
}

func (s *Server) handleListMCPServers(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListMCPServers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]mcpServerView, 0, len(list))
	for _, m := range list {
		out = append(out, toMCPServerView(m))
	}
	writeJSON(w, http.StatusOK, map[string][]mcpServerView{"servers": out})
}

func (s *Server) handleCreateMCPServer(w http.ResponseWriter, r *http.Request) {
	var req createMCPServerRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	transport := strings.ToLower(strings.TrimSpace(req.Transport))
	if transport == "" {
		transport = "stdio"
	}

	var command, serverURL string
	var args []string
	var env, headers []pty.MCPKeyValue

	switch transport {
	case "stdio":
		command = strings.TrimSpace(req.Command)
		if command == "" {
			writeError(w, http.StatusBadRequest, "command is required for stdio transport")
			return
		}
		args = make([]string, 0, len(req.Args))
		for _, a := range req.Args {
			if a != "" {
				args = append(args, a)
			}
		}
		env = cleanMCPKeyValues(req.Env)
		headers = []pty.MCPKeyValue{}
	case "http", "sse":
		u, err := validateBaseURL(req.URL)
		if err != nil {
			writeError(w, http.StatusBadRequest, "url must be an http:// or https:// URL")
			return
		}
		serverURL = u
		args = []string{}
		env = []pty.MCPKeyValue{}
		headers = cleanMCPKeyValues(req.Headers)
	default:
		writeError(w, http.StatusBadRequest, "transport must be stdio, http, or sse")
		return
	}

	argsJSON, _ := json.Marshal(args)
	envJSON, _ := json.Marshal(env)
	headersJSON, _ := json.Marshal(headers)
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	created, err := s.store.CreateMCPServer(r.Context(), db.MCPServer{
		ID:          newID(),
		Name:        name,
		Transport:   transport,
		Command:     command,
		ArgsJSON:    string(argsJSON),
		EnvJSON:     string(envJSON),
		URL:         serverURL,
		HeadersJSON: string(headersJSON),
		Enabled:     enabled,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, toMCPServerView(created))
}

func (s *Server) handleToggleMCPServer(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	updated, err := s.store.SetMCPServerEnabled(r.Context(), id, req.Enabled)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "mcp server not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toMCPServerView(updated))
}

func (s *Server) handleDeleteMCPServer(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.DeleteMCPServer(r.Context(), id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "mcp server not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
