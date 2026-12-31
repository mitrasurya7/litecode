package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"litecode/internal/db"
)

const (
	maxPromptTemplateTitleLen   = 80
	maxPromptTemplateContentLen = 8000
)

func (s *Server) handleListPromptTemplates(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListPromptTemplates(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreatePromptTemplate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	title := strings.TrimSpace(req.Title)
	content := strings.TrimSpace(req.Content)
	if title == "" || content == "" {
		writeError(w, http.StatusBadRequest, "title and content are required")
		return
	}
	if len(title) > maxPromptTemplateTitleLen {
		writeError(w, http.StatusBadRequest, "title exceeds maximum length")
		return
	}
	if len(content) > maxPromptTemplateContentLen {
		writeError(w, http.StatusBadRequest, "content exceeds maximum length")
		return
	}
	item, err := s.store.CreatePromptTemplate(r.Context(), db.PromptTemplate{
		ID:      newID(),
		Title:   title,
		Content: content,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleUpdatePromptTemplate(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	title := strings.TrimSpace(req.Title)
	content := strings.TrimSpace(req.Content)
	if title == "" || content == "" {
		writeError(w, http.StatusBadRequest, "title and content are required")
		return
	}
	if len(title) > maxPromptTemplateTitleLen {
		writeError(w, http.StatusBadRequest, "title exceeds maximum length")
		return
	}
	if len(content) > maxPromptTemplateContentLen {
		writeError(w, http.StatusBadRequest, "content exceeds maximum length")
		return
	}
	item, err := s.store.UpdatePromptTemplate(r.Context(), id, title, content)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "prompt template not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeletePromptTemplate(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	err := s.store.DeletePromptTemplate(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "prompt template not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}
