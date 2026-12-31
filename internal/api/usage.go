package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"litecode/internal/db"
)

func usagePeriodSince(period string, now time.Time) (string, *time.Time, bool) {
	p := strings.ToLower(strings.TrimSpace(period))
	if p == "" || p == "all" {
		return "all", nil, true
	}
	loc := now.Location()
	var t time.Time
	switch p {
	case "day":
		t = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	case "month":
		t = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	case "year":
		t = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, loc)
	default:
		return "", nil, false
	}
	return p, &t, true
}

func (s *Server) handleUsageOverview(w http.ResponseWriter, r *http.Request) {
	period, since, ok := usagePeriodSince(r.URL.Query().Get("period"), time.Now())
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid period: must be day, month, year, or all")
		return
	}
	overview, err := s.store.GetUsageOverview(r.Context(), period, since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleResetUsage(w http.ResponseWriter, r *http.Request) {
	workspaceID := strings.TrimSpace(r.URL.Query().Get("workspace_id"))
	deleted, err := s.store.ResetUsage(r.Context(), workspaceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (s *Server) handleResetWorkspaceUsage(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := s.store.GetWorkspace(r.Context(), id); errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	deleted, err := s.store.ResetUsage(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (s *Server) handleWorkspaceUsage(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := s.store.GetWorkspace(r.Context(), id); errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	summary, err := s.store.GetWorkspaceUsageSummary(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleSessionUsage(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := s.store.GetSession(r.Context(), id); errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	summary, err := s.store.GetSessionUsageSummary(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, summary)
}
