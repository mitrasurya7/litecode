package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"litecode/internal/db"
	"litecode/internal/git"
)

const (
	maxVerifyCommandLen  = 512
	maxVerifyOutputBytes = 64 * 1024
	defaultVerifyTimeout = 180 * time.Second
)

// VerifyResult represents the outcome of running a pre-merge verification command.
type VerifyResult struct {
	OK         bool   `json:"ok"`
	Command    string `json:"command"`
	ExitCode   int    `json:"exit_code"`
	DurationMs int64  `json:"duration_ms"`
	Output     string `json:"output"`
	Truncated  bool   `json:"truncated,omitempty"`
	TimedOut   bool   `json:"timed_out,omitempty"`
}

// tailBuffer keeps at most limit bytes (retaining the tail) in a thread-safe buffer.
type tailBuffer struct {
	mu        sync.Mutex
	buf       []byte
	limit     int
	truncated bool
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.limit <= 0 {
		return len(p), nil
	}
	if len(p) >= t.limit {
		t.buf = append(t.buf[:0], p[len(p)-t.limit:]...)
		t.truncated = true
		return len(p), nil
	}
	if len(t.buf)+len(p) > t.limit {
		drop := len(t.buf) + len(p) - t.limit
		t.buf = append(t.buf[drop:], p...)
		t.truncated = true
		return len(p), nil
	}
	t.buf = append(t.buf, p...)
	return len(p), nil
}

func (t *tailBuffer) String() (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf), t.truncated
}

func (s *Server) handleUpdateWorkspace(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == db.ResearchWorkspaceID {
		writeError(w, http.StatusBadRequest, "cannot modify built-in research workspace")
		return
	}
	var req struct {
		VerifyCommand *string `json:"verify_command"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ws, err := s.store.GetWorkspace(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.VerifyCommand != nil {
		cmdStr := strings.TrimSpace(*req.VerifyCommand)
		if len(cmdStr) > maxVerifyCommandLen {
			writeError(w, http.StatusBadRequest, "verify_command exceeds maximum length")
			return
		}
		ws, err = s.store.UpdateWorkspaceVerifyCommand(r.Context(), id, cmdStr)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	ws.IsGitRepo = git.ValidateRepo(r.Context(), ws.RepoPath) == nil
	if !ws.IsGitRepo {
		ws.SubRepos = git.DiscoverSubRepos(r.Context(), ws.RepoPath)
	}
	writeJSON(w, http.StatusOK, ws)
}

func (s *Server) handleSessionVerify(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Command string `json:"command"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	cmdStr := strings.TrimSpace(req.Command)
	if cmdStr == "" {
		ws, err := s.store.GetWorkspace(r.Context(), sess.WorkspaceID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		cmdStr = strings.TrimSpace(ws.VerifyCommand)
	}
	if cmdStr == "" {
		writeError(w, http.StatusBadRequest, "no verify_command configured for this workspace")
		return
	}
	if len(cmdStr) > maxVerifyCommandLen {
		writeError(w, http.StatusBadRequest, "verify_command exceeds maximum length")
		return
	}

	info, err := os.Stat(sess.WorktreePath)
	if err != nil || !info.IsDir() {
		writeError(w, http.StatusBadRequest, "session worktree path is unavailable")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), defaultVerifyTimeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", cmdStr)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", cmdStr)
	}
	cmd.Dir = sess.WorktreePath

	outBuf := &tailBuffer{limit: maxVerifyOutputBytes}
	cmd.Stdout = outBuf
	cmd.Stderr = outBuf

	start := time.Now()
	runErr := cmd.Run()
	durationMs := time.Since(start).Milliseconds()

	output, truncated := outBuf.String()
	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	exitCode := 0
	ok := runErr == nil && !timedOut
	if !ok {
		if exitErr, okExit := runErr.(*exec.ExitError); okExit {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}

	writeJSON(w, http.StatusOK, VerifyResult{
		OK:         ok,
		Command:    cmdStr,
		ExitCode:   exitCode,
		DurationMs: durationMs,
		Output:     output,
		Truncated:  truncated,
		TimedOut:   timedOut,
	})
}
