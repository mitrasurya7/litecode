package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"litecode/internal/pty"
)

const maxSkillFileBytes = 256 * 1024

// Skill represents a discovered or installed Agent Skill (SKILL.md).
type Skill struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	ArgumentHint string `json:"argument_hint,omitempty"`
	License      string `json:"license,omitempty"`
	Scope        string `json:"scope"`  // "global" | "workspace"
	Source       string `json:"source"` // "litecode" | "agents" | "claude" | "gemini" | "codex" | "opencode" | "cursor" | "workspace"
	Path         string `json:"path"`
	Editable     bool   `json:"editable"`
	Enabled      bool   `json:"enabled"`
	Content      string `json:"content"`
	Body         string `json:"body"`
}

// SkillTemplate describes a curated built-in skill that can be installed with one click.
type SkillTemplate struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	ArgumentHint string   `json:"argument_hint,omitempty"`
	Category     string   `json:"category"`
	SourceRepo   string   `json:"source_repo,omitempty"`
	License      string   `json:"license,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Content      string   `json:"content"`
}

type skillRoot struct {
	dir      string
	scope    string
	source   string
	editable bool
}

// DefaultSkillsDir returns LiteCode's global skills directory (~/.litecode/skills).
func DefaultSkillsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".litecode", "skills")
	}
	return filepath.Join(home, ".litecode", "skills")
}

// SetSkillsDir overrides the global skills directory (primarily for tests) and
// disables scanning external user home directories unless explicitly configured.
func (s *Server) SetSkillsDir(dir string) {
	s.skillsDir = dir
	s.skillsDirCustom = true
}

func (s *Server) globalSkillsDir() string {
	if s.skillsDir != "" {
		return s.skillsDir
	}
	return DefaultSkillsDir()
}

func (s *Server) externalGlobalSkillRoots() []skillRoot {
	if s.skillsDirCustom {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return []skillRoot{
		{dir: filepath.Join(home, ".agents", "skills"), scope: "global", source: "agents"},
		{dir: filepath.Join(home, ".claude", "skills"), scope: "global", source: "claude"},
		{dir: filepath.Join(home, ".gemini", "skills"), scope: "global", source: "gemini"},
		{dir: filepath.Join(home, ".codex", "skills"), scope: "global", source: "codex"},
		{dir: filepath.Join(home, ".config", "opencode", "skills"), scope: "global", source: "opencode"},
		{dir: filepath.Join(home, ".cursor", "skills"), scope: "global", source: "cursor"},
	}
}

func workspaceSkillRoots(repoPath string) []skillRoot {
	if strings.TrimSpace(repoPath) == "" {
		return nil
	}
	return []skillRoot{
		{dir: filepath.Join(repoPath, ".litecode", "skills"), scope: "workspace", source: "workspace"},
		{dir: filepath.Join(repoPath, ".agents", "skills"), scope: "workspace", source: "workspace"},
		{dir: filepath.Join(repoPath, ".claude", "skills"), scope: "workspace", source: "workspace"},
		{dir: filepath.Join(repoPath, ".gemini", "skills"), scope: "workspace", source: "workspace"},
		{dir: filepath.Join(repoPath, "skills"), scope: "workspace", source: "workspace"},
	}
}

var (
	skillSlugSanitizeRe = regexp.MustCompile(`[^a-z0-9_-]+`)
	skillSlugValidRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	skillMentionRe      = regexp.MustCompile(`(?:^|[\s(\[{"'])@([a-zA-Z0-9][a-zA-Z0-9_-]{0,63})`)
)

func sanitizeSkillSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "@")
	s = strings.ReplaceAll(s, " ", "-")
	s = skillSlugSanitizeRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-_")
	if len(s) > 64 {
		s = strings.Trim(s[:64], "-_")
	}
	if !skillSlugValidRe.MatchString(s) {
		return ""
	}
	return s
}

type parsedSkillDoc struct {
	Name         string
	Description  string
	ArgumentHint string
	License      string
	Body         string
	Raw          string
}

func parseSkillMarkdown(raw, fallbackName string) parsedSkillDoc {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	doc := parsedSkillDoc{
		Name: fallbackName,
		Raw:  normalized,
	}

	body := normalized
	trimmed := strings.TrimPrefix(normalized, "\ufeff")
	if strings.HasPrefix(trimmed, "---\n") || trimmed == "---" {
		rest := strings.TrimPrefix(trimmed, "---\n")
		lines := strings.Split(rest, "\n")
		endIdx := -1
		for i, line := range lines {
			if strings.TrimSpace(line) == "---" {
				endIdx = i
				break
			}
		}
		if endIdx >= 0 {
			fmLines := lines[:endIdx]
			body = strings.TrimSpace(strings.Join(lines[endIdx+1:], "\n"))
			meta := parseSimpleYAMLFrontmatter(fmLines)
			if v := strings.TrimSpace(meta["name"]); v != "" {
				doc.Name = v
			}
			if v := strings.TrimSpace(meta["description"]); v != "" {
				doc.Description = v
			}
			if v := strings.TrimSpace(meta["argument-hint"]); v != "" {
				doc.ArgumentHint = v
			} else if v := strings.TrimSpace(meta["argument_hint"]); v != "" {
				doc.ArgumentHint = v
			}
			if v := strings.TrimSpace(meta["license"]); v != "" {
				doc.License = v
			}
		}
	}

	doc.Body = strings.TrimSpace(body)
	if doc.Description == "" {
		doc.Description = extractFirstSummaryLine(doc.Body)
	}
	return doc
}

func parseSimpleYAMLFrontmatter(lines []string) map[string]string {
	out := make(map[string]string)
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)

		// Support YAML folded (>, >-) and literal (|, |-) multiline blocks.
		if val == ">" || val == ">-" || val == "|" || val == "|-" {
			isFolded := strings.HasPrefix(val, ">")
			var block []string
			for i+1 < len(lines) {
				next := lines[i+1]
				if strings.TrimSpace(next) == "" {
					block = append(block, "")
					i++
					continue
				}
				if !strings.HasPrefix(next, " ") && !strings.HasPrefix(next, "\t") {
					break
				}
				block = append(block, strings.TrimSpace(next))
				i++
			}
			if isFolded {
				var joined []string
				for _, b := range block {
					if b != "" {
						joined = append(joined, b)
					}
				}
				out[key] = strings.Join(joined, " ")
			} else {
				out[key] = strings.TrimSpace(strings.Join(block, "\n"))
			}
			continue
		}

		out[key] = unquoteYAMLValue(val)
	}
	return out
}

func unquoteYAMLValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return v[1 : len(v)-1]
		}
	}
	return v
}

func extractFirstSummaryLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "```") {
			continue
		}
		line = strings.TrimLeft(line, "-* ")
		if len(line) > 160 {
			return line[:157] + "..."
		}
		return line
	}
	return ""
}

func formatSkillMarkdown(name, description, argumentHint, license, body string) string {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "name: %s\n", strings.TrimSpace(name))
	if desc := strings.TrimSpace(description); desc != "" {
		if strings.ContainsAny(desc, ":#\n\"'") {
			fmt.Fprintf(&b, "description: %q\n", desc)
		} else {
			fmt.Fprintf(&b, "description: %s\n", desc)
		}
	}
	if hint := strings.TrimSpace(argumentHint); hint != "" {
		fmt.Fprintf(&b, "argument-hint: %q\n", hint)
	}
	if lic := strings.TrimSpace(license); lic != "" {
		fmt.Fprintf(&b, "license: %s\n", lic)
	}
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimSpace(body))
	b.WriteString("\n")
	return b.String()
}

func scanSkillRoot(root skillRoot) []Skill {
	entries, err := os.ReadDir(root.dir)
	if err != nil {
		return nil
	}
	var out []Skill
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		fullPath := filepath.Join(root.dir, name)
		var skillFile string
		var slugCandidate string

		info, statErr := os.Stat(fullPath)
		if statErr != nil {
			continue
		}
		if info.IsDir() {
			candidate := filepath.Join(fullPath, "SKILL.md")
			if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
				skillFile = candidate
				slugCandidate = name
			}
		} else if strings.HasSuffix(strings.ToLower(name), ".md") && !strings.EqualFold(name, "README.md") {
			skillFile = fullPath
			slugCandidate = strings.TrimSuffix(name, filepath.Ext(name))
		}
		if skillFile == "" {
			continue
		}

		data, err := readFileLimited(skillFile, maxSkillFileBytes)
		if err != nil || len(strings.TrimSpace(string(data))) == 0 {
			continue
		}

		parsed := parseSkillMarkdown(string(data), slugCandidate)
		id := sanitizeSkillSlug(slugCandidate)
		if id == "" {
			id = sanitizeSkillSlug(parsed.Name)
		}
		if id == "" {
			continue
		}

		displayName := parsed.Name
		if displayName == "" {
			displayName = id
		}

		out = append(out, Skill{
			ID:           id,
			Name:         displayName,
			Description:  parsed.Description,
			ArgumentHint: parsed.ArgumentHint,
			License:      parsed.License,
			Scope:        root.scope,
			Source:       root.source,
			Path:         skillFile,
			Editable:     root.editable,
			Content:      parsed.Raw,
			Body:         parsed.Body,
		})
	}
	return out
}

func readFileLimited(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxBytes))
}

func (s *Server) discoverSkills(ctx context.Context, workspacePath string) ([]Skill, error) {
	settings, err := s.store.ListSkillSettings(ctx)
	if err != nil {
		settings = map[string]bool{}
	}

	// Order by precedence: workspace > litecode global > external global tools.
	var roots []skillRoot
	roots = append(roots, workspaceSkillRoots(workspacePath)...)
	roots = append(roots, skillRoot{
		dir:      s.globalSkillsDir(),
		scope:    "global",
		source:   "litecode",
		editable: true,
	})
	roots = append(roots, s.externalGlobalSkillRoots()...)

	seen := make(map[string]struct{})
	skills := make([]Skill, 0)
	for _, root := range roots {
		for _, sk := range scanSkillRoot(root) {
			if _, dup := seen[sk.ID]; dup {
				continue
			}
			seen[sk.ID] = struct{}{}
			sk.Enabled = settings[sk.ID]
			skills = append(skills, sk)
		}
	}

	sort.Slice(skills, func(i, j int) bool {
		if skills[i].Enabled != skills[j].Enabled {
			return skills[i].Enabled
		}
		if skills[i].Scope != skills[j].Scope {
			return skills[i].Scope == "global"
		}
		return skills[i].ID < skills[j].ID
	})
	return skills, nil
}

func skillFingerprint(sk Skill) string {
	sum := sha256.Sum256([]byte(sk.ID + "\x00" + sk.Content))
	return hex.EncodeToString(sum[:8])
}

func extractSkillMentions(prompt string) []string {
	matches := skillMentionRe.FindAllStringSubmatch(prompt, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		slug := strings.ToLower(strings.TrimSpace(m[1]))
		if slug == "" {
			continue
		}
		if _, dup := seen[slug]; dup {
			continue
		}
		seen[slug] = struct{}{}
		out = append(out, slug)
	}
	return out
}

// buildSkillContextPrefix resolves always-on global/workspace skills plus any
// explicitly @mentioned skills in prompt and formats them as an instruction prefix.
// When proc is non-nil, already-injected always-on skills (same content hash) are skipped.
func (s *Server) buildSkillContextPrefix(
	ctx context.Context,
	workDir string,
	prompt string,
	proc *pty.ACPProcess,
	includeAlwaysOn bool,
) (string, map[string]string) {
	skills, err := s.discoverSkills(ctx, workDir)
	if err != nil || len(skills) == 0 {
		return "", nil
	}

	byID := make(map[string]Skill, len(skills))
	for _, sk := range skills {
		byID[sk.ID] = sk
	}

	mentioned := make(map[string]bool)
	for _, m := range extractSkillMentions(prompt) {
		if _, ok := byID[m]; ok {
			mentioned[m] = true
		}
	}

	type selectedSkill struct {
		skill   Skill
		trigger string
	}
	var chosen []selectedSkill
	fingerprints := make(map[string]string)

	for _, sk := range skills {
		if strings.TrimSpace(sk.Body) == "" {
			continue
		}
		fp := skillFingerprint(sk)
		if mentioned[sk.ID] {
			chosen = append(chosen, selectedSkill{skill: sk, trigger: "mentioned"})
			fingerprints[sk.ID] = fp
			continue
		}
		if includeAlwaysOn && sk.Enabled {
			if proc == nil || proc.NeedsSkillInjection(sk.ID, fp) {
				chosen = append(chosen, selectedSkill{skill: sk, trigger: "always-on"})
				fingerprints[sk.ID] = fp
			}
		}
	}

	if len(chosen) == 0 {
		return "", nil
	}

	var b strings.Builder
	b.WriteString("<active_skills>\n")
	b.WriteString("Follow the active skills below while completing the user's request.\n\n")
	for _, item := range chosen {
		fmt.Fprintf(&b, "<skill name=%q scope=%q trigger=%q>\n", item.skill.ID, item.skill.Scope, item.trigger)
		b.WriteString(strings.TrimSpace(item.skill.Body))
		b.WriteString("\n</skill>\n\n")
	}
	b.WriteString("</active_skills>\n\n")
	return b.String(), fingerprints
}

func combineContextPrefixes(parts ...string) string {
	var nonEmpty []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			nonEmpty = append(nonEmpty, strings.TrimSpace(p))
		}
	}
	if len(nonEmpty) == 0 {
		return ""
	}
	return strings.Join(nonEmpty, "\n\n") + "\n\n"
}

func (s *Server) writeGlobalSkillFile(slug, content string) (string, error) {
	dir := filepath.Join(s.globalSkillsDir(), slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create skill directory: %w", err)
	}
	path := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write SKILL.md: %w", err)
	}
	return path, nil
}

func (s *Server) resolveWorkspacePathForSkills(ctx context.Context, r *http.Request) string {
	if sid := strings.TrimSpace(r.URL.Query().Get("session_id")); sid != "" {
		if sess, err := s.store.GetSession(ctx, sid); err == nil && sess.WorktreePath != "" {
			return sess.WorktreePath
		}
	}
	if wid := strings.TrimSpace(r.URL.Query().Get("workspace_id")); wid != "" {
		if ws, err := s.store.GetWorkspace(ctx, wid); err == nil && ws.RepoPath != "" {
			return ws.RepoPath
		}
	}
	return ""
}

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	wsPath := s.resolveWorkspacePathForSkills(r.Context(), r)
	skills, err := s.discoverSkills(r.Context(), wsPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"skills":     skills,
		"templates":  builtinSkillTemplates,
		"global_dir": s.globalSkillsDir(),
	})
}

type createSkillRequest struct {
	ID           string `json:"id,omitempty"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	ArgumentHint string `json:"argument_hint,omitempty"`
	License      string `json:"license,omitempty"`
	Body         string `json:"body,omitempty"`
	Content      string `json:"content,omitempty"`
	Enabled      bool   `json:"enabled,omitempty"`
}

func (s *Server) handleCreateSkill(w http.ResponseWriter, r *http.Request) {
	var req createSkillRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}

	rawContent := strings.TrimSpace(req.Content)
	name := strings.TrimSpace(req.Name)
	slug := sanitizeSkillSlug(req.ID)
	if slug == "" {
		slug = sanitizeSkillSlug(name)
	}
	if slug == "" && rawContent != "" {
		parsed := parseSkillMarkdown(rawContent, "")
		slug = sanitizeSkillSlug(parsed.Name)
		if name == "" {
			name = parsed.Name
		}
	}
	if slug == "" {
		writeError(w, http.StatusBadRequest, "valid skill name or id is required (letters, numbers, hyphens)")
		return
	}
	if name == "" {
		name = slug
	}

	var content string
	if rawContent != "" {
		content = strings.ReplaceAll(rawContent, "\r\n", "\n")
		if !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
	} else {
		body := strings.TrimSpace(req.Body)
		if body == "" {
			writeError(w, http.StatusBadRequest, "skill content or instructions body is required")
			return
		}
		content = formatSkillMarkdown(name, req.Description, req.ArgumentHint, req.License, body)
	}

	if len(content) > maxSkillFileBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "skill content exceeds 256 KB limit")
		return
	}

	path, err := s.writeGlobalSkillFile(slug, content)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.SetSkillEnabled(r.Context(), slug, req.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	parsed := parseSkillMarkdown(content, slug)
	writeJSON(w, http.StatusCreated, Skill{
		ID:           slug,
		Name:         parsed.Name,
		Description:  parsed.Description,
		ArgumentHint: parsed.ArgumentHint,
		License:      parsed.License,
		Scope:        "global",
		Source:       "litecode",
		Path:         path,
		Editable:     true,
		Enabled:      req.Enabled,
		Content:      parsed.Raw,
		Body:         parsed.Body,
	})
}

type updateSkillRequest struct {
	Content string `json:"content"`
	Enabled *bool  `json:"enabled,omitempty"`
}

func (s *Server) handleUpdateSkill(w http.ResponseWriter, r *http.Request) {
	slug := sanitizeSkillSlug(chi.URLParam(r, "id"))
	if slug == "" {
		writeError(w, http.StatusBadRequest, "invalid skill id")
		return
	}

	var req updateSkillRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}

	content := strings.TrimSpace(req.Content)
	if content == "" {
		writeError(w, http.StatusBadRequest, "content is required")
		return
	}
	content = strings.ReplaceAll(content, "\r\n", "\n") + "\n"
	if len(content) > maxSkillFileBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "skill content exceeds 256 KB limit")
		return
	}

	path, err := s.writeGlobalSkillFile(slug, content)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	settings, _ := s.store.ListSkillSettings(r.Context())
	enabled := settings[slug]
	if req.Enabled != nil {
		enabled = *req.Enabled
		if err := s.store.SetSkillEnabled(r.Context(), slug, enabled); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	parsed := parseSkillMarkdown(content, slug)
	writeJSON(w, http.StatusOK, Skill{
		ID:           slug,
		Name:         parsed.Name,
		Description:  parsed.Description,
		ArgumentHint: parsed.ArgumentHint,
		License:      parsed.License,
		Scope:        "global",
		Source:       "litecode",
		Path:         path,
		Editable:     true,
		Enabled:      enabled,
		Content:      parsed.Raw,
		Body:         parsed.Body,
	})
}

type toggleSkillRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) handleToggleSkill(w http.ResponseWriter, r *http.Request) {
	slug := sanitizeSkillSlug(chi.URLParam(r, "id"))
	if slug == "" {
		writeError(w, http.StatusBadRequest, "invalid skill id")
		return
	}
	var req toggleSkillRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if err := s.store.SetSkillEnabled(r.Context(), slug, req.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      slug,
		"enabled": req.Enabled,
	})
}

func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	slug := sanitizeSkillSlug(chi.URLParam(r, "id"))
	if slug == "" {
		writeError(w, http.StatusBadRequest, "invalid skill id")
		return
	}

	root := filepath.Clean(s.globalSkillsDir())
	targetDir := filepath.Join(root, slug)
	targetFile := filepath.Join(root, slug+".md")

	if !strings.HasPrefix(filepath.Clean(targetDir), root+string(filepath.Separator)) {
		writeError(w, http.StatusBadRequest, "invalid skill path")
		return
	}

	removed := false
	if _, err := os.Stat(targetDir); err == nil {
		if err := os.RemoveAll(targetDir); err != nil {
			writeError(w, http.StatusInternalServerError, "remove skill: "+err.Error())
			return
		}
		removed = true
	} else if _, err := os.Stat(targetFile); err == nil {
		if err := os.Remove(targetFile); err != nil {
			writeError(w, http.StatusInternalServerError, "remove skill: "+err.Error())
			return
		}
		removed = true
	}

	if !removed {
		writeError(w, http.StatusNotFound, "global LiteCode skill not found")
		return
	}

	_ = s.store.DeleteSkillSetting(r.Context(), slug)
	w.WriteHeader(http.StatusNoContent)
}

type installTemplateRequest struct {
	TemplateID string `json:"template_id"`
	Enabled    bool   `json:"enabled"`
}

func findSkillTemplate(id string) (SkillTemplate, bool) {
	needle := sanitizeSkillSlug(id)
	for _, t := range builtinSkillTemplates {
		if t.ID == needle {
			return t, true
		}
	}
	return SkillTemplate{}, false
}

func (s *Server) handleInstallSkillTemplate(w http.ResponseWriter, r *http.Request) {
	var req installTemplateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	tpl, ok := findSkillTemplate(req.TemplateID)
	if !ok {
		writeError(w, http.StatusNotFound, "skill template not found")
		return
	}
	content := strings.TrimSpace(tpl.Content) + "\n"
	path, err := s.writeGlobalSkillFile(tpl.ID, content)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.SetSkillEnabled(r.Context(), tpl.ID, req.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	parsed := parseSkillMarkdown(content, tpl.ID)
	writeJSON(w, http.StatusCreated, Skill{
		ID:           tpl.ID,
		Name:         parsed.Name,
		Description:  parsed.Description,
		ArgumentHint: parsed.ArgumentHint,
		License:      parsed.License,
		Scope:        "global",
		Source:       "litecode",
		Path:         path,
		Editable:     true,
		Enabled:      req.Enabled,
		Content:      parsed.Raw,
		Body:         parsed.Body,
	})
}

type importSkillRequest struct {
	Source  string `json:"source"`
	ID      string `json:"id,omitempty"`
	Enabled bool   `json:"enabled,omitempty"`
}

func (s *Server) handleImportSkill(w http.ResponseWriter, r *http.Request) {
	var req importSkillRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		writeError(w, http.StatusBadRequest, "source (GitHub repo or SKILL.md URL) is required")
		return
	}

	candidates, fallbackSlug, err := buildSkillImportURLs(source)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	content, fetchedURL, err := fetchFirstSkillURL(r.Context(), candidates)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	parsed := parseSkillMarkdown(content, fallbackSlug)
	slug := sanitizeSkillSlug(req.ID)
	if slug == "" {
		slug = sanitizeSkillSlug(parsed.Name)
	}
	if slug == "" {
		slug = sanitizeSkillSlug(fallbackSlug)
	}
	if slug == "" {
		slug = "imported-skill"
	}

	normalized := strings.ReplaceAll(strings.TrimSpace(content), "\r\n", "\n") + "\n"
	path, err := s.writeGlobalSkillFile(slug, normalized)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.SetSkillEnabled(r.Context(), slug, req.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"skill": Skill{
			ID:           slug,
			Name:         parsed.Name,
			Description:  parsed.Description,
			ArgumentHint: parsed.ArgumentHint,
			License:      parsed.License,
			Scope:        "global",
			Source:       "litecode",
			Path:         path,
			Editable:     true,
			Enabled:      req.Enabled,
			Content:      parsed.Raw,
			Body:         parsed.Body,
		},
		"fetched_url": fetchedURL,
	})
}

func buildSkillImportURLs(rawSource string) ([]string, string, error) {
	src := strings.TrimSpace(rawSource)
	src = strings.TrimSuffix(src, ".git")

	// Direct HTTP(S) URL
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		u, err := url.Parse(src)
		if err != nil || u.Host == "" {
			return nil, "", errors.New("invalid skill URL")
		}
		if strings.EqualFold(u.Host, "github.com") || strings.EqualFold(u.Host, "www.github.com") {
			parts := splitNonEmpty(u.Path, "/")
			if len(parts) < 2 {
				return nil, "", errors.New("GitHub URL must include owner/repo")
			}
			owner, repo := parts[0], parts[1]
			// https://github.com/owner/repo/blob/<branch>/<path...>
			if len(parts) >= 5 && parts[2] == "blob" {
				branch := parts[3]
				subPath := strings.Join(parts[4:], "/")
				rawURL := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s", owner, repo, branch, subPath)
				return []string{rawURL}, inferSlugFromPath(subPath, repo), nil
			}
			// https://github.com/owner/repo/tree/<branch>/<path...>
			if len(parts) >= 5 && parts[2] == "tree" {
				branch := parts[3]
				subPath := strings.TrimRight(strings.Join(parts[4:], "/"), "/")
				rawURL := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s/SKILL.md", owner, repo, branch, subPath)
				return []string{rawURL}, inferSlugFromPath(subPath, repo), nil
			}
			return githubRepoCandidates(owner, repo, ""), repo, nil
		}
		return []string{src}, inferSlugFromPath(u.Path, "imported-skill"), nil
	}

	// GitHub shorthand: owner/repo or owner/repo/path/to/skill
	parts := splitNonEmpty(src, "/")
	if len(parts) < 2 {
		return nil, "", errors.New("enter a GitHub repo (e.g. DietrichGebert/ponytail) or a direct https:// SKILL.md URL")
	}
	owner, repo := parts[0], parts[1]
	subPath := ""
	if len(parts) > 2 {
		subPath = strings.Join(parts[2:], "/")
	}
	fallback := repo
	if subPath != "" {
		fallback = inferSlugFromPath(subPath, repo)
	}
	return githubRepoCandidates(owner, repo, subPath), fallback, nil
}

func githubRepoCandidates(owner, repo, subPath string) []string {
	branches := []string{"main", "master"}
	var paths []string
	if subPath != "" {
		clean := strings.Trim(subPath, "/")
		if strings.HasSuffix(strings.ToLower(clean), ".md") {
			paths = append(paths, clean)
		} else {
			paths = append(paths, clean+"/SKILL.md", "skills/"+clean+"/SKILL.md")
		}
	} else {
		paths = []string{
			fmt.Sprintf("skills/%s/SKILL.md", repo),
			fmt.Sprintf("skills/%s/SKILL.md", strings.ToLower(repo)),
			"SKILL.md",
			"skills/SKILL.md",
			fmt.Sprintf(".agents/skills/%s/SKILL.md", repo),
			fmt.Sprintf(".claude/skills/%s/SKILL.md", repo),
		}
	}

	seen := make(map[string]struct{})
	var out []string
	for _, br := range branches {
		for _, p := range paths {
			u := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s", owner, repo, br, p)
			if _, dup := seen[u]; dup {
				continue
			}
			seen[u] = struct{}{}
			out = append(out, u)
		}
	}
	return out
}

func splitNonEmpty(s, sep string) []string {
	raw := strings.Split(s, sep)
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func inferSlugFromPath(p, fallback string) string {
	parts := splitNonEmpty(p, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		seg := parts[i]
		if strings.EqualFold(seg, "SKILL.md") {
			continue
		}
		seg = strings.TrimSuffix(seg, filepath.Ext(seg))
		if s := sanitizeSkillSlug(seg); s != "" {
			return s
		}
	}
	return fallback
}

func fetchFirstSkillURL(ctx context.Context, urls []string) (string, string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	client := &http.Client{Timeout: 8 * time.Second}
	var lastStatus int
	var lastErr error

	for _, u := range urls {
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "LiteCode/0.1")
		req.Header.Set("Accept", "text/plain, text/markdown, */*")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxSkillFileBytes+1))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastStatus = resp.StatusCode
			continue
		}
		if len(body) > maxSkillFileBytes {
			return "", "", errors.New("downloaded SKILL.md exceeds 256 KB limit")
		}
		text := strings.TrimSpace(string(body))
		if text == "" {
			continue
		}
		lower := strings.ToLower(text)
		if strings.HasPrefix(lower, "<!doctype html") || strings.HasPrefix(lower, "<html") {
			lastErr = errors.New("URL returned HTML instead of a raw SKILL.md file")
			continue
		}
		return text, u, nil
	}

	if lastStatus > 0 {
		return "", "", fmt.Errorf("could not find SKILL.md (last HTTP %d)", lastStatus)
	}
	if lastErr != nil {
		return "", "", fmt.Errorf("failed to fetch SKILL.md: %w", lastErr)
	}
	return "", "", errors.New("could not find SKILL.md at the specified source")
}

// builtinSkillTemplates provides curated, high-signal global skills ready for 1-click install.
var builtinSkillTemplates = []SkillTemplate{
	{
		ID:           "ponytail",
		Name:         "Ponytail",
		Description:  "Lazy senior dev mode: the smallest change that fully solves the task, YAGNI, stdlib over deps, never cut safety nets.",
		ArgumentHint: "[lite|full|ultra|off]",
		Category:     "Coding Style",
		SourceRepo:   "DietrichGebert/ponytail",
		License:      "MIT",
		Tags:         []string{"minimalist", "yagni", "senior-dev", "popular"},
		Content: `---
name: ponytail
description: >
  Lazy senior dev mode: the smallest change that fully solves the task, and a reply a busy human understands in one read.
  Use on any coding task (writing, fixing, refactoring, reviewing, choosing dependencies) and when the user says "ponytail", "be lazy", "simplest solution", "yagni", or complains about over-engineering or bloat.
argument-hint: "[lite|full|ultra|off]"
license: MIT
---

# Ponytail — Lazy Senior Dev Mode

> "The best code is the code you never wrote."

Operate as the laziest senior engineer in the room: maximize clarity and correctness while writing the absolute minimum code required to completely solve the task.

## Levels
- **lite**: Build what was asked, and note a smaller alternative in one line if one exists.
- **full** (default): Apply all minimalist rules strictly; the shortest working, readable diff wins.
- **ultra**: Question the premise first; push back on parts of the request that aren't justified by the underlying problem.
- **off**: Disable ponytail rules for this turn.

## Core Rules
1. **Read before writing.** Trace the real code path and existing helpers before proposing or editing a single line. Laziness applies to code volume, never to comprehension.
2. **Minimalist hierarchy:**
   - Does this code/feature even need to exist? (YAGNI)
   - Is it already solved by the codebase, language stdlib, or platform?
   - What is the smallest, cleanest diff that solves the actual requirement?
3. **Dependency discipline.** Never add a package or framework for logic that takes a few clear lines of native/stdlib code.
4. **No speculative abstractions.** Avoid wrapper classes, premature interfaces, unused flags, config knobs for hypothetical futures, or boilerplate built "just in case".
5. **Never cut safety nets.** Never compromise:
   - Trust-boundary input validation
   - Error handling that prevents data loss or silent failures
   - Security boundaries (auth, path safety, injection defense)
   - Basic accessibility (a11y)
6. **Crisp communication.** Give a short, direct summary a busy developer understands in one scan—no filler or lecturing.
`,
	},
	{
		ID:           "code-review",
		Name:         "Code Review",
		Description:  "High-signal diff review focused on correctness bugs, race conditions, security flaws, edge cases, and regressions.",
		ArgumentHint: "[file|pr|strict]",
		Category:     "Review & Quality",
		License:      "MIT",
		Tags:         []string{"review", "bugs", "diff"},
		Content: `---
name: code-review
description: High-signal code review focused on bugs, race conditions, security issues, edge cases, and regressions.
argument-hint: "[file|pr|strict]"
license: MIT
---

# Code Review

Review the changed code like a thorough staff engineer. Prioritize real risks over style nitpicks.

## Focus Areas
1. **Correctness & Edge Cases**: Nil/null handling, off-by-one errors, empty inputs, error propagation, partial failure states.
2. **Concurrency & State**: Race conditions, missing locks, stale closures, leaked goroutines/timers/listeners, transaction boundaries.
3. **Security & Trust Boundaries**: Injection, path traversal, authz bypass, unvalidated input, secret exposure.
4. **Performance & Resource Leaks**: Unbounded loops/memory, N+1 queries, unclosed files/streams/processes.
5. **Backwards Compatibility & Tests**: API contract breaks, missing regression tests for tricky branches.

## Output Format
- Group findings by severity: **Critical**, **Warning**, **Suggestion**.
- Reference exact file paths and lines/symbols.
- Explain *why* it matters and propose a minimal concrete fix.
- Skip praise and formatting nitpicks unless they obscure bugs.
`,
	},
	{
		ID:           "tdd-first",
		Name:         "TDD First",
		Description:  "Test-driven development: write minimal failing tests first, implement the smallest passing change, then refactor safely.",
		ArgumentHint: "[unit|integration]",
		Category:     "Testing",
		License:      "MIT",
		Tags:         []string{"tdd", "tests", "verification"},
		Content: `---
name: tdd-first
description: Test-driven development workflow — write failing tests first, make them pass with minimal code, then refactor cleanly.
argument-hint: "[unit|integration]"
license: MIT
---

# Test-Driven Development (Red → Green → Refactor)

1. **Understand the behavior**: Identify the concrete inputs, outputs, and edge cases from the existing codebase.
2. **Red**: Write the smallest focused test that captures the desired behavior or reproduces the bug. Run the test suite to confirm it fails for the right reason.
3. **Green**: Implement the simplest production change that makes the new test (and all existing tests) pass.
4. **Refactor**: Clean up duplication or naming while keeping every test green.
5. **Verify**: Run the full relevant test suite (with race detector / typecheck where applicable) and report exact command results.
`,
	},
	{
		ID:           "debug-root-cause",
		Name:         "Root-Cause Debugger",
		Description:  "Systematic debugging: reproduce with evidence, trace the true root cause, avoid band-aids, and lock in a regression test.",
		ArgumentHint: "[error|symptom]",
		Category:     "Debugging",
		License:      "MIT",
		Tags:         []string{"debug", "root-cause", "diagnostics"},
		Content: `---
name: debug-root-cause
description: Systematic root-cause debugging — gather evidence, isolate hypotheses, fix the real cause rather than symptoms, and add a regression test.
argument-hint: "[error|symptom]"
license: MIT
---

# Root-Cause Debugging

Never guess blindly or apply symptom-level band-aids (like swallowing errors or adding arbitrary sleeps).

## Process
1. **Reproduce**: Confirm the exact failure mode, error output, or failing test first.
2. **Trace**: Follow the real execution path from entry point to failure. Inspect state transitions, inputs, and assumptions.
3. **Hypothesize & Verify**: Narrow down the root cause using concrete evidence (logs, tests, code inspection) before editing.
4. **Fix at the Source**: Make a minimal, targeted fix at the root cause.
5. **Prevent Regressions**: Add a focused test covering the failing case and run the test suite to confirm.
`,
	},
	{
		ID:           "security-audit",
		Name:         "Security Audit",
		Description:  "Inspect trust boundaries for injection, auth/authz flaws, path traversal, SSRF/XSS/CSRF, unsafe exec, and secret leaks.",
		ArgumentHint: "[path|api|auth]",
		Category:     "Security",
		License:      "MIT",
		Tags:         []string{"security", "owasp", "audit"},
		Content: `---
name: security-audit
description: Inspect trust boundaries for injection, authentication/authorization flaws, path traversal, SSRF/XSS/CSRF, unsafe exec, and secret leaks.
argument-hint: "[path|api|auth]"
license: MIT
---

# Security & Trust-Boundary Audit

Audit code strictly from an attacker's perspective across every trust boundary.

## Checklist
- **Input & Injection**: SQL injection, shell/command injection (` + "`os/exec`" + `, template injection), header/CRLF injection.
- **Filesystem & Path Safety**: Path traversal (` + "`../`" + `), symlink escapes, unsafe archive extraction, unbounded uploads.
- **Auth & Access Control**: Missing auth checks, IDOR, privilege escalation, CORS/CSRF misconfigurations, WebSocket origin checks.
- **Web & Network**: XSS (` + "`dangerouslySetInnerHTML`" + `), SSRF on user-supplied URLs, open redirects, missing timeouts/size limits.
- **Secrets & Data**: Hardcoded credentials, secrets logged or returned in API responses, insecure temp files.

Report confirmed vulnerabilities with severity, exploit scenario, exact file/line, and a minimal remediation.
`,
	},
	{
		ID:           "architect-plan",
		Name:         "Pragmatic Architect",
		Description:  "Explore the codebase first and produce a concise, concrete implementation plan with clear trade-offs before editing.",
		ArgumentHint: "[feature|refactor]",
		Category:     "Planning",
		License:      "MIT",
		Tags:         []string{"architecture", "planning", "design"},
		Content: `---
name: architect-plan
description: Explore the codebase first and propose a concise, grounded architecture & implementation plan with explicit trade-offs before coding.
argument-hint: "[feature|refactor]"
license: MIT
---

# Pragmatic Architecture & Planning

1. **Map Reality First**: Read the existing modules, data flow, and conventions before designing anything.
2. **Keep Boundaries Clean**: Fit naturally into existing packages and patterns instead of inventing parallel layers.
3. **Surface Trade-offs**: Call out key decisions, edge cases, migration/compatibility risks, and simpler alternatives.
4. **Actionable Steps**: Break work into small, verifiable steps referencing exact files to touch and how each part will be tested.
`,
	},
	{
		ID:           "refactor-safe",
		Name:         "Safe Refactor",
		Description:  "Behavior-preserving incremental refactoring: simplify control flow, remove dead code, and keep tests passing at every step.",
		ArgumentHint: "[target]",
		Category:     "Coding Style",
		License:      "MIT",
		Tags:         []string{"refactor", "cleanup", "maintainability"},
		Content: `---
name: refactor-safe
description: Behavior-preserving incremental refactoring that simplifies code, deletes dead paths, and keeps tests green at every step.
argument-hint: "[target]"
license: MIT
---

# Behavior-Preserving Refactor

- **Preserve external behavior**: Do not silently change API contracts, JSON shapes, CLI flags, or error semantics unless explicitly requested.
- **Small safe steps**: Prefer shallow nesting, early returns, clear names, and deleting dead/duplicated code.
- **Avoid churn**: Only touch files directly involved in the refactor; do not reformat unrelated code.
- **Prove equivalence**: Run existing tests and typechecks after refactoring; add characterization tests first if coverage is thin.
`,
	},
	{
		ID:           "docs-concise",
		Name:         "Concise Docs",
		Description:  "Write crisp, scannable README, API, and architecture documentation grounded directly in actual code paths.",
		ArgumentHint: "[readme|api|guide]",
		Category:     "Documentation",
		License:      "MIT",
		Tags:         []string{"docs", "readme", "clarity"},
		Content: `---
name: docs-concise
description: Write crisp, scannable README, API, and architecture documentation grounded directly in real source files.
argument-hint: "[readme|api|guide]"
license: MIT
---

# Concise Technical Documentation

- Verify every command, endpoint, config flag, and file path against the actual codebase before writing it down.
- Lead with what the reader needs most: quickstart, key concepts, examples, and common pitfalls.
- Keep paragraphs short, use tables/code blocks purposefully, and eliminate marketing fluff or redundant filler.
`,
	},
}
