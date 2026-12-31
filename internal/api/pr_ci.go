package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"litecode/internal/db"
	"litecode/internal/git"
)

type PRCheckItem struct {
	Name       string `json:"name"`
	Status     string `json:"status"` // passing | failing | pending
	Conclusion string `json:"conclusion,omitempty"`
	URL        string `json:"url,omitempty"`
}

type PRStatusResponse struct {
	Provider string        `json:"provider"`
	HasPR    bool          `json:"has_pr"`
	PRURL    string        `json:"pr_url,omitempty"`
	PRTitle  string        `json:"pr_title,omitempty"`
	PRNumber int           `json:"pr_number,omitempty"`
	PRState  string        `json:"pr_state,omitempty"`
	Overall  string        `json:"overall"` // passing | failing | pending | none | unknown
	Checks   []PRCheckItem `json:"checks"`
	Error    string        `json:"error,omitempty"`
}

var ghRunIDRe = regexp.MustCompile(`/actions/runs/(\d+)`)

func normalizeCheckStatus(status, conclusion string) string {
	s := strings.ToUpper(strings.TrimSpace(status))
	c := strings.ToUpper(strings.TrimSpace(conclusion))
	switch c {
	case "FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE":
		return "failing"
	case "SUCCESS", "SKIPPED", "NEUTRAL":
		return "passing"
	}
	switch s {
	case "FAILURE", "FAILED", "ERROR", "CANCELLED", "CANCELED", "TIMED_OUT":
		return "failing"
	case "SUCCESS", "PASSED":
		return "passing"
	default:
		return "pending"
	}
}

func computeOverallCI(checks []PRCheckItem) string {
	if len(checks) == 0 {
		return "none"
	}
	hasPending := false
	for _, c := range checks {
		if c.Status == "failing" {
			return "failing"
		}
		if c.Status == "pending" {
			hasPending = true
		}
	}
	if hasPending {
		return "pending"
	}
	return "passing"
}

func (s *Server) handleSessionPRStatus(w http.ResponseWriter, r *http.Request) {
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
	if sess.WorkspaceID == db.ResearchWorkspaceID || git.ValidateRepo(r.Context(), sess.WorktreePath) != nil {
		writeJSON(w, http.StatusOK, PRStatusResponse{Provider: "github", HasPR: false, Overall: "none", Checks: []PRCheckItem{}})
		return
	}

	provider := sessionPRProvider(r.Context(), sess.WorktreePath)
	cli := "gh"
	if provider == "gitlab" {
		cli = "glab"
	}
	if _, err := exec.LookPath(cli); err != nil {
		writeJSON(w, http.StatusOK, PRStatusResponse{
			Provider: provider,
			HasPR:    false,
			Overall:  "unknown",
			Checks:   []PRCheckItem{},
			Error:    cli + " CLI not installed",
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	if provider == "gitlab" {
		cmd := exec.CommandContext(ctx, "glab", "mr", "view", "-F", "json")
		cmd.Dir = sess.WorktreePath
		out, err := cmd.Output()
		if err != nil {
			writeJSON(w, http.StatusOK, PRStatusResponse{Provider: "gitlab", HasPR: false, Overall: "none", Checks: []PRCheckItem{}})
			return
		}
		var mr struct {
			IID          int    `json:"iid"`
			Title        string `json:"title"`
			State        string `json:"state"`
			WebURL       string `json:"web_url"`
			HeadPipeline *struct {
				Status string `json:"status"`
				WebURL string `json:"web_url"`
			} `json:"head_pipeline"`
		}
		if json.Unmarshal(out, &mr) != nil {
			writeJSON(w, http.StatusOK, PRStatusResponse{Provider: "gitlab", HasPR: false, Overall: "unknown", Checks: []PRCheckItem{}})
			return
		}
		checks := []PRCheckItem{}
		if mr.HeadPipeline != nil && mr.HeadPipeline.Status != "" {
			checks = append(checks, PRCheckItem{
				Name:       "pipeline",
				Status:     normalizeCheckStatus(mr.HeadPipeline.Status, ""),
				Conclusion: mr.HeadPipeline.Status,
				URL:        mr.HeadPipeline.WebURL,
			})
		}
		writeJSON(w, http.StatusOK, PRStatusResponse{
			Provider: "gitlab",
			HasPR:    true,
			PRURL:    mr.WebURL,
			PRTitle:  mr.Title,
			PRNumber: mr.IID,
			PRState:  mr.State,
			Overall:  computeOverallCI(checks),
			Checks:   checks,
		})
		return
	}

	cmd := exec.CommandContext(ctx, "gh", "pr", "view", "--json", "number,title,url,state,statusCheckRollup")
	cmd.Dir = sess.WorktreePath
	out, err := cmd.Output()
	if err != nil {
		writeJSON(w, http.StatusOK, PRStatusResponse{Provider: "github", HasPR: false, Overall: "none", Checks: []PRCheckItem{}})
		return
	}
	var pr struct {
		Number            int    `json:"number"`
		Title             string `json:"title"`
		URL               string `json:"url"`
		State             string `json:"state"`
		StatusCheckRollup []struct {
			Name       string `json:"name"`
			Context    string `json:"context"`
			Status     string `json:"status"`
			State      string `json:"state"`
			Conclusion string `json:"conclusion"`
			DetailsURL string `json:"detailsUrl"`
			TargetURL  string `json:"targetUrl"`
		} `json:"statusCheckRollup"`
	}
	if json.Unmarshal(out, &pr) != nil {
		writeJSON(w, http.StatusOK, PRStatusResponse{Provider: "github", HasPR: false, Overall: "unknown", Checks: []PRCheckItem{}})
		return
	}
	checks := make([]PRCheckItem, 0, len(pr.StatusCheckRollup))
	for _, c := range pr.StatusCheckRollup {
		name := c.Name
		if name == "" {
			name = c.Context
		}
		st := c.Status
		if st == "" {
			st = c.State
		}
		url := c.DetailsURL
		if url == "" {
			url = c.TargetURL
		}
		checks = append(checks, PRCheckItem{
			Name:       name,
			Status:     normalizeCheckStatus(st, c.Conclusion),
			Conclusion: c.Conclusion,
			URL:        url,
		})
	}
	writeJSON(w, http.StatusOK, PRStatusResponse{
		Provider: "github",
		HasPR:    true,
		PRURL:    pr.URL,
		PRTitle:  pr.Title,
		PRNumber: pr.Number,
		PRState:  pr.State,
		Overall:  computeOverallCI(checks),
		Checks:   checks,
	})
}

func (s *Server) handleSessionPRCILogs(w http.ResponseWriter, r *http.Request) {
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
	if sess.WorkspaceID == db.ResearchWorkspaceID || git.ValidateRepo(r.Context(), sess.WorktreePath) != nil {
		writeError(w, http.StatusBadRequest, "not a git repository")
		return
	}

	var req struct {
		CheckURL string `json:"check_url"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeJSON(w, r, &req)
	}

	provider := sessionPRProvider(r.Context(), sess.WorktreePath)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	outBuf := &tailBuffer{limit: maxVerifyOutputBytes}
	var cmd *exec.Cmd
	if provider == "gitlab" {
		if _, err := exec.LookPath("glab"); err != nil {
			writeError(w, http.StatusFailedDependency, "GitLab CLI (glab) is not installed on PATH")
			return
		}
		cmd = exec.CommandContext(ctx, "glab", "ci", "trace")
	} else {
		if _, err := exec.LookPath("gh"); err != nil {
			writeError(w, http.StatusFailedDependency, "GitHub CLI (gh) is not installed on PATH")
			return
		}
		if m := ghRunIDRe.FindStringSubmatch(req.CheckURL); len(m) == 2 {
			cmd = exec.CommandContext(ctx, "gh", "run", "view", m[1], "--log-failed")
		} else {
			cmd = exec.CommandContext(ctx, "gh", "pr", "checks")
		}
	}
	cmd.Dir = sess.WorktreePath
	cmd.Stdout = outBuf
	cmd.Stderr = outBuf
	_ = cmd.Run()

	logs, truncated := outBuf.String()
	writeJSON(w, http.StatusOK, map[string]any{
		"provider":  provider,
		"logs":      logs,
		"truncated": truncated,
	})
}
