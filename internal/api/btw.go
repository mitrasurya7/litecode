package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"litecode/internal/db"
	"litecode/internal/pty"
)

type btwMessage struct {
	Role string `json:"role"` // "user" | "assistant"
	Text string `json:"text"`
}

type btwRequest struct {
	Question string       `json:"question"`
	History  []btwMessage `json:"history,omitempty"`
	ModelID  string       `json:"model_id,omitempty"`
	Stream   bool         `json:"stream,omitempty"`
}

func (s *Server) handleSessionBtw(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var req btwRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	question := strings.TrimSpace(req.Question)
	if question == "" {
		writeError(w, http.StatusBadRequest, "question is required")
		return
	}

	s.resolveSessionBranch(r.Context(), &sess)
	prompt := s.buildBtwPrompt(r.Context(), sess, req.History, question)

	cmd := sess.AgentCommand
	if !pty.IsACPCommand(cmd) {
		cmd = "agy acp --stdio --sandbox"
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	wantsStream := req.Stream || strings.Contains(r.Header.Get("Accept"), "text/event-stream")
	if !wantsStream {
		answer, err := s.acpMgr.GenerateTextStream(ctx, sess.WorktreePath, cmd, req.ModelID, prompt, nil)
		if err != nil {
			writeError(w, http.StatusBadGateway, "sidechat failed: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"answer": answer})
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		answer, err := s.acpMgr.GenerateTextStream(ctx, sess.WorktreePath, cmd, req.ModelID, prompt, nil)
		if err != nil {
			writeError(w, http.StatusBadGateway, "sidechat failed: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"answer": answer})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	var writeMu sync.Mutex
	sendSSE := func(payload any) {
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}
		writeMu.Lock()
		_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
		writeMu.Unlock()
	}

	answer, err := s.acpMgr.GenerateTextStream(ctx, sess.WorktreePath, cmd, req.ModelID, prompt, func(chunk string) {
		sendSSE(map[string]any{"chunk": chunk})
	})
	if err != nil {
		sendSSE(map[string]any{"error": err.Error()})
		return
	}
	sendSSE(map[string]any{"done": true, "answer": answer})
}

func (s *Server) buildBtwPrompt(ctx context.Context, sess db.Session, history []btwMessage, question string) string {
	var b strings.Builder
	b.WriteString("You are answering an ephemeral /btw side-question alongside an active coding session.\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Do NOT run shell commands, do NOT invoke tools, and do NOT modify any files.\n")
	b.WriteString("- Answer directly, clearly, and concisely using the conversation context below and your knowledge.\n")
	b.WriteString("- Match the user's language.\n\n")

	if sess.Title != "" || sess.BranchName != "" {
		fmt.Fprintf(&b, "Active thread: %s (branch: %s)\n", sess.Title, sess.BranchName)
	}

	// Prefer live in-memory events when available, else fall back to persisted SQLite events.
	var events []pty.ACPEvent
	if proc, err := s.acpMgr.Get(sess.ID); err == nil {
		events = proc.SnapshotEvents()
	}
	if len(events) == 0 {
		if rawList, err := s.store.ListSessionEvents(ctx, sess.ID); err == nil {
			events = make([]pty.ACPEvent, 0, len(rawList))
			for _, raw := range rawList {
				var ev pty.ACPEvent
				if json.Unmarshal([]byte(raw), &ev) == nil {
					events = append(events, ev)
				}
			}
		}
	}

	if ctxText := summarizeEventsForBtw(events, 5000); ctxText != "" {
		b.WriteString("\nMain thread conversation context:\n")
		b.WriteString(ctxText)
		b.WriteString("\n")
	}

	if len(history) > 0 {
		b.WriteString("\nPrevious /btw sidechat messages:\n")
		start := 0
		if len(history) > 10 {
			start = len(history) - 10
		}
		for _, m := range history[start:] {
			text := strings.TrimSpace(m.Text)
			if text == "" {
				continue
			}
			role := "User"
			if strings.EqualFold(m.Role, "assistant") {
				role = "Assistant"
			}
			if len(text) > 1200 {
				text = text[:1200] + "..."
			}
			fmt.Fprintf(&b, "%s: %s\n", role, text)
		}
	}

	if skillPrefix, _ := s.buildSkillContextPrefix(ctx, sess.WorktreePath, question, nil, false); skillPrefix != "" {
		b.WriteString("\n")
		b.WriteString(skillPrefix)
	}

	b.WriteString("\nUser's /btw question:\n")
	b.WriteString(question)
	return b.String()
}

func summarizeEventsForBtw(events []pty.ACPEvent, maxChars int) string {
	type turn struct {
		role string
		text string
	}
	var turns []turn
	for _, ev := range events {
		switch ev.Type {
		case "user":
			if t := strings.TrimSpace(ev.Text); t != "" {
				turns = append(turns, turn{role: "User", text: t})
			}
		case "assistant_chunk":
			if ev.Text == "" {
				continue
			}
			if len(turns) > 0 && turns[len(turns)-1].role == "Assistant" {
				turns[len(turns)-1].text += ev.Text
			} else {
				turns = append(turns, turn{role: "Assistant", text: ev.Text})
			}
		}
	}
	if len(turns) == 0 {
		return ""
	}
	var selected []string
	total := 0
	for i := len(turns) - 1; i >= 0; i-- {
		entry := turns[i].role + ": " + strings.TrimSpace(turns[i].text)
		if total+len(entry) > maxChars && len(selected) > 0 {
			break
		}
		selected = append(selected, entry)
		total += len(entry) + 1
	}
	for i, j := 0, len(selected)-1; i < j; i, j = i+1, j-1 {
		selected[i], selected[j] = selected[j], selected[i]
	}
	return strings.Join(selected, "\n")
}
