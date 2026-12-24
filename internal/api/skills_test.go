package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func newTestSkillsServer(t *testing.T) (*Server, string) {
	t.Helper()
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	mgr := pty.NewManager()
	t.Cleanup(mgr.CloseAll)

	srv := New(store, mgr, nil)
	t.Cleanup(srv.Close)

	skillsDir := t.TempDir()
	srv.SetSkillsDir(skillsDir)
	return srv, skillsDir
}

func TestParseSkillMarkdownFrontmatter(t *testing.T) {
	raw := `---
name: ponytail
description: >
  Lazy senior dev mode: the smallest change that fully solves the task.
  Keep safety nets intact.
argument-hint: "[lite|full|ultra|off]"
license: MIT
---

# Ponytail

Write less code.
`
	doc := parseSkillMarkdown(raw, "fallback")
	if doc.Name != "ponytail" {
		t.Fatalf("expected name ponytail, got %q", doc.Name)
	}
	if !strings.Contains(doc.Description, "Lazy senior dev mode") || !strings.Contains(doc.Description, "Keep safety nets intact.") {
		t.Fatalf("expected folded description, got %q", doc.Description)
	}
	if doc.ArgumentHint != "[lite|full|ultra|off]" {
		t.Fatalf("expected argument-hint, got %q", doc.ArgumentHint)
	}
	if doc.License != "MIT" {
		t.Fatalf("expected license MIT, got %q", doc.License)
	}
	if !strings.HasPrefix(doc.Body, "# Ponytail") {
		t.Fatalf("expected body without frontmatter, got %q", doc.Body)
	}
}

func TestSkillsInstallTemplateCRUDAndToggle(t *testing.T) {
	srv, skillsDir := newTestSkillsServer(t)

	// 1. Initial list returns built-in templates including ponytail.
	req := httptest.NewRequest(http.MethodGet, "/api/skills", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/skills status = %d: %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Skills    []Skill         `json:"skills"`
		Templates []SkillTemplate `json:"templates"`
		GlobalDir string          `json:"global_dir"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listResp.GlobalDir != skillsDir {
		t.Fatalf("expected global_dir %q, got %q", skillsDir, listResp.GlobalDir)
	}
	hasPonytail := false
	for _, tpl := range listResp.Templates {
		if tpl.ID == "ponytail" {
			hasPonytail = true
			break
		}
	}
	if !hasPonytail {
		t.Fatalf("expected built-in ponytail template")
	}

	// 2. Install ponytail template enabled globally.
	body := bytes.NewBufferString(`{"template_id":"ponytail","enabled":true}`)
	req = httptest.NewRequest(http.MethodPost, "/api/skills/install-template", body)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/skills/install-template status = %d: %s", rec.Code, rec.Body.String())
	}
	var installed Skill
	if err := json.Unmarshal(rec.Body.Bytes(), &installed); err != nil {
		t.Fatalf("decode installed: %v", err)
	}
	if installed.ID != "ponytail" || !installed.Enabled || !installed.Editable {
		t.Fatalf("unexpected installed skill: %+v", installed)
	}
	if _, err := os.Stat(filepath.Join(skillsDir, "ponytail", "SKILL.md")); err != nil {
		t.Fatalf("expected SKILL.md on disk: %v", err)
	}

	// 3. Create custom global skill.
	body = bytes.NewBufferString(`{"name":"Go Idioms","description":"Prefer idiomatic Go.","body":"# Go Idioms\nUse errors.Is and table-driven tests.","enabled":false}`)
	req = httptest.NewRequest(http.MethodPost, "/api/skills", body)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/skills status = %d: %s", rec.Code, rec.Body.String())
	}
	var custom Skill
	if err := json.Unmarshal(rec.Body.Bytes(), &custom); err != nil {
		t.Fatalf("decode custom: %v", err)
	}
	if custom.ID != "go-idioms" || custom.Enabled {
		t.Fatalf("unexpected custom skill: %+v", custom)
	}

	// 4. Toggle custom skill ON.
	body = bytes.NewBufferString(`{"enabled":true}`)
	req = httptest.NewRequest(http.MethodPatch, "/api/skills/go-idioms/toggle", body)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH toggle status = %d: %s", rec.Code, rec.Body.String())
	}

	// 5. Update custom skill content.
	body = bytes.NewBufferString(`{"content":"---\nname: go-idioms\ndescription: Updated Go rules\n---\n\nAlways check errors.\n"}`)
	req = httptest.NewRequest(http.MethodPut, "/api/skills/go-idioms", body)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT skill status = %d: %s", rec.Code, rec.Body.String())
	}
	var updated Skill
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated: %v", err)
	}
	if updated.Description != "Updated Go rules" || !updated.Enabled {
		t.Fatalf("unexpected updated skill: %+v", updated)
	}

	// 6. Delete custom skill.
	req = httptest.NewRequest(http.MethodDelete, "/api/skills/go-idioms", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE skill status = %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(skillsDir, "go-idioms")); !os.IsNotExist(err) {
		t.Fatalf("expected skill dir deleted, stat err = %v", err)
	}
}

func TestSkillsImportFromURLAndCandidates(t *testing.T) {
	urls, fallback, err := buildSkillImportURLs("DietrichGebert/ponytail")
	if err != nil {
		t.Fatalf("buildSkillImportURLs failed: %v", err)
	}
	if fallback != "ponytail" {
		t.Fatalf("expected fallback ponytail, got %q", fallback)
	}
	found := false
	for _, u := range urls {
		if u == "https://raw.githubusercontent.com/DietrichGebert/ponytail/main/skills/ponytail/SKILL.md" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected canonical ponytail raw URL in %v", urls)
	}

	// Mock remote SKILL.md server.
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/markdown")
		_, _ = w.Write([]byte("---\nname: remote-skill\ndescription: Imported from URL\n---\n\n# Remote Skill\nDo great work.\n"))
	}))
	defer remote.Close()

	srv, skillsDir := newTestSkillsServer(t)
	payload, _ := json.Marshal(map[string]any{
		"source":  remote.URL + "/SKILL.md",
		"enabled": true,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/skills/import", bytes.NewReader(payload))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/skills/import status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Skill      Skill  `json:"skill"`
		FetchedURL string `json:"fetched_url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode import resp: %v", err)
	}
	if resp.Skill.ID != "remote-skill" || !resp.Skill.Enabled {
		t.Fatalf("unexpected imported skill: %+v", resp.Skill)
	}
	if _, err := os.Stat(filepath.Join(skillsDir, "remote-skill", "SKILL.md")); err != nil {
		t.Fatalf("expected imported SKILL.md on disk: %v", err)
	}
}

func TestBuildSkillContextPrefixAndWorkspaceDiscovery(t *testing.T) {
	srv, skillsDir := newTestSkillsServer(t)
	wsDir := t.TempDir()

	// Write a global enabled skill (ponytail) and a workspace-local on-demand skill (perf-check).
	if err := os.MkdirAll(filepath.Join(skillsDir, "ponytail"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillsDir, "ponytail", "SKILL.md"), []byte("---\nname: ponytail\ndescription: Lazy senior dev\n---\n\nKeep diffs tiny.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := srv.store.SetSkillEnabled(context.Background(), "ponytail", true); err != nil {
		t.Fatal(err)
	}

	wsSkillDir := filepath.Join(wsDir, ".agents", "skills", "perf-check")
	if err := os.MkdirAll(wsSkillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsSkillDir, "SKILL.md"), []byte("---\nname: perf-check\ndescription: Profile hot paths\n---\n\nMeasure allocations first.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	prefix, fps := srv.buildSkillContextPrefix(context.Background(), wsDir, "Please inspect @perf-check for this handler", nil, true)
	if !strings.Contains(prefix, `name="ponytail"`) || !strings.Contains(prefix, `trigger="always-on"`) {
		t.Fatalf("expected always-on ponytail in prefix, got:\n%s", prefix)
	}
	if !strings.Contains(prefix, `name="perf-check"`) || !strings.Contains(prefix, `trigger="mentioned"`) {
		t.Fatalf("expected mentioned perf-check in prefix, got:\n%s", prefix)
	}
	if len(fps) != 2 {
		t.Fatalf("expected 2 fingerprints, got %d", len(fps))
	}

	// Verify already-injected always-on skill is skipped on next turn when proc tracks fingerprints.
	proc := &pty.ACPProcess{}
	proc.MarkSkillsInjected(fps)
	nextPrefix, _ := srv.buildSkillContextPrefix(context.Background(), wsDir, "Follow-up without mention", proc, true)
	if nextPrefix != "" {
		t.Fatalf("expected empty prefix when always-on already injected, got:\n%s", nextPrefix)
	}
	// Explicit @mention still injects even if previously seen.
	mentionPrefix, _ := srv.buildSkillContextPrefix(context.Background(), wsDir, "@ponytail ultra refactor this", proc, true)
	if !strings.Contains(mentionPrefix, `name="ponytail"`) || !strings.Contains(mentionPrefix, `trigger="mentioned"`) {
		t.Fatalf("expected explicit @ponytail mention to re-inject, got:\n%s", mentionPrefix)
	}
}
