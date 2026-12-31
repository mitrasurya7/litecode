package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"litecode/internal/db"
	"litecode/internal/pty"
)

const customModelsCacheTTL = 5 * time.Minute

type cachedCustomModels struct {
	models    []string
	fetchedAt time.Time
}

func (s *Server) setCachedCustomModels(id string, models []string) {
	s.customModelsMu.Lock()
	defer s.customModelsMu.Unlock()
	if s.customModels == nil {
		s.customModels = make(map[string]cachedCustomModels)
	}
	cp := make([]string, len(models))
	copy(cp, models)
	s.customModels[id] = cachedCustomModels{models: cp, fetchedAt: time.Now()}
}

func (s *Server) getCachedCustomModels(id string) ([]string, bool) {
	s.customModelsMu.Lock()
	defer s.customModelsMu.Unlock()
	entry, ok := s.customModels[id]
	if !ok || time.Since(entry.fetchedAt) > customModelsCacheTTL {
		return nil, false
	}
	return entry.models, true
}

func (s *Server) deleteCachedCustomModels(id string) {
	s.customModelsMu.Lock()
	defer s.customModelsMu.Unlock()
	delete(s.customModels, id)
}

func (s *Server) resolveCustomProviderModels(ctx context.Context, cp db.CustomProvider) []pty.ACPOption {
	models, ok := s.getCachedCustomModels(cp.ID)
	if !ok {
		res := fetchModelsFromEndpoint(ctx, cp.BaseURL, cp.APIKey)
		if res.OK {
			models = res.Models
			s.setCachedCustomModels(cp.ID, models)
		}
	}
	desc := cp.Name + " (OpenAI-compatible API)"
	out := make([]pty.ACPOption, 0, len(models)+1)
	seen := make(map[string]struct{}, len(models)+1)
	if m := strings.TrimSpace(cp.Model); m != "" {
		seen[m] = struct{}{}
		out = append(out, pty.ACPOption{ID: m, Name: m, Description: desc})
	}
	for _, m := range models {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if _, dup := seen[m]; dup {
			continue
		}
		seen[m] = struct{}{}
		out = append(out, pty.ACPOption{ID: m, Name: m, Description: desc})
	}
	return out
}

type customProviderView struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	BaseURL    string    `json:"base_url"`
	Model      string    `json:"model"`
	Category   string    `json:"category"`
	HasAPIKey  bool      `json:"has_api_key"`
	APIKeyHint string    `json:"api_key_hint"`
	CreatedAt  time.Time `json:"created_at"`
}

func normalizeProviderCategory(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "custom":
		return "custom", nil
	case "other":
		return "other", nil
	default:
		return "", errors.New("category must be 'custom' or 'other'")
	}
}

func toCustomProviderView(p db.CustomProvider) customProviderView {
	cat := p.Category
	if cat != "other" {
		cat = "custom"
	}
	return customProviderView{
		ID:         p.ID,
		Name:       p.Name,
		BaseURL:    p.BaseURL,
		Model:      p.Model,
		Category:   cat,
		HasAPIKey:  p.APIKey != "",
		APIKeyHint: maskAPIKey(p.APIKey),
		CreatedAt:  p.CreatedAt,
	}
}

func maskAPIKey(key string) string {
	k := strings.TrimSpace(key)
	if k == "" {
		return ""
	}
	if len(k) <= 6 {
		return "••••"
	}
	return k[:3] + "••••" + k[len(k)-4:]
}

func validateBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", errors.New("invalid base_url")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("base_url must be an http:// or https:// URL")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

type createCustomProviderRequest struct {
	Name     string `json:"name"`
	BaseURL  string `json:"base_url"`
	APIKey   string `json:"api_key"`
	Model    string `json:"model"`
	Category string `json:"category"`
}

func (s *Server) handleListCustomProviders(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListCustomProviders(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]customProviderView, 0, len(list))
	for _, p := range list {
		out = append(out, toCustomProviderView(p))
	}
	writeJSON(w, http.StatusOK, map[string][]customProviderView{"providers": out})
}

func (s *Server) handleCreateCustomProvider(w http.ResponseWriter, r *http.Request) {
	var req createCustomProviderRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	model := strings.TrimSpace(req.Model)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	baseURL, err := validateBaseURL(req.BaseURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	category, err := normalizeProviderCategory(req.Category)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	id := newID()
	created, err := s.store.CreateCustomProvider(r.Context(), db.CustomProvider{
		ID:       id,
		Name:     name,
		BaseURL:  baseURL,
		APIKey:   strings.TrimSpace(req.APIKey),
		Model:    model,
		Category: category,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, toCustomProviderView(created))
}

func (s *Server) handleUpdateCustomProvider(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	existing, err := s.store.GetCustomProvider(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "provider not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var req struct {
		Name     string  `json:"name"`
		BaseURL  string  `json:"base_url"`
		APIKey   *string `json:"api_key"`
		Model    *string `json:"model"`
		Category *string `json:"category"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	baseURL, err := validateBaseURL(req.BaseURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	apiKey := existing.APIKey
	if req.APIKey != nil {
		apiKey = strings.TrimSpace(*req.APIKey)
	}
	model := existing.Model
	if req.Model != nil {
		model = strings.TrimSpace(*req.Model)
	}
	category := existing.Category
	if req.Category != nil {
		category, err = normalizeProviderCategory(*req.Category)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	updated, err := s.store.UpdateCustomProvider(r.Context(), db.CustomProvider{
		ID:       id,
		Name:     name,
		BaseURL:  baseURL,
		APIKey:   apiKey,
		Model:    model,
		Category: category,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.deleteCachedCustomModels(id)
	writeJSON(w, http.StatusOK, toCustomProviderView(updated))
}

func (s *Server) handleDeleteCustomProvider(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.DeleteCustomProvider(r.Context(), id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "provider not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.deleteCachedCustomModels(id)
	w.WriteHeader(http.StatusNoContent)
}

type fetchModelsResult struct {
	OK      bool     `json:"ok"`
	Status  int      `json:"status,omitempty"`
	Message string   `json:"message"`
	Models  []string `json:"models"`
}

func fetchModelsFromEndpoint(ctx context.Context, rawBaseURL, apiKey string) fetchModelsResult {
	baseURL, err := validateBaseURL(rawBaseURL)
	if err != nil {
		return fetchModelsResult{OK: false, Message: err.Error(), Models: []string{}}
	}

	reqCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	endpoint := baseURL + "/models"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fetchModelsResult{OK: false, Message: err.Error(), Models: []string{}}
	}
	if key := strings.TrimSpace(apiKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fetchModelsResult{OK: false, Message: err.Error(), Models: []string{}}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fetchModelsResult{
			OK:      false,
			Status:  resp.StatusCode,
			Message: fmt.Sprintf("HTTP %d from %s", resp.StatusCode, endpoint),
			Models:  []string{},
		}
	}

	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	models := make([]string, 0)
	seen := make(map[string]struct{})
	if json.Unmarshal(body, &parsed) == nil {
		for _, m := range parsed.Data {
			id := strings.TrimSpace(m.ID)
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			models = append(models, id)
			if len(models) >= 200 {
				break
			}
		}
	}
	sort.Strings(models)

	return fetchModelsResult{
		OK:      true,
		Status:  resp.StatusCode,
		Message: fmt.Sprintf("Connected (%d models)", len(models)),
		Models:  models,
	}
}

func (s *Server) handleFetchCustomProviderModels(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	res := fetchModelsFromEndpoint(r.Context(), req.BaseURL, req.APIKey)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTestCustomProvider(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	p, err := s.store.GetCustomProvider(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "provider not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	res := fetchModelsFromEndpoint(r.Context(), p.BaseURL, p.APIKey)
	if res.OK {
		s.setCachedCustomModels(p.ID, res.Models)
	}
	writeJSON(w, http.StatusOK, res)
}
