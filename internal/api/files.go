package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"litecode/internal/db"
)

const (
	maxPreviewFileBytes = 512 * 1024
	maxRawImageBytes    = 10 * 1024 * 1024
)

var imageContentTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".ico":  "image/x-icon",
	".svg":  "image/svg+xml",
}

var errInvalidPath = errors.New("path escapes worktree")

type fileEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size"`
}

type sessionFilesResponse struct {
	Path    string      `json:"path"`
	Entries []fileEntry `json:"entries"`
}

type sessionFileResponse struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Content   string `json:"content"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
}

var skippedNames = map[string]bool{
	".git":      true,
	".litecode": true,
}

func resolveWorktreePath(root, rel string) (absTarget, cleanRel string, err error) {
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") || filepath.VolumeName(rel) != "" {
		return "", "", errInvalidPath
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", "", errInvalidPath
	}

	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", err
	}
	candidate := filepath.Join(resolvedRoot, clean)
	resolvedTarget, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", "", err
	}

	if resolvedTarget != resolvedRoot && !strings.HasPrefix(resolvedTarget, resolvedRoot+string(filepath.Separator)) {
		return "", "", errInvalidPath
	}
	relOut, err := filepath.Rel(resolvedRoot, resolvedTarget)
	if err != nil {
		return "", "", err
	}
	if relOut == "." {
		return resolvedTarget, "", nil
	}
	return resolvedTarget, filepath.ToSlash(relOut), nil
}

func (s *Server) sessionWorktree(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return "", false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return "", false
	}
	return sess.WorktreePath, true
}

func (s *Server) handleSessionFiles(w http.ResponseWriter, r *http.Request) {
	root, ok := s.sessionWorktree(w, r)
	if !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	if rel == "" {
		rel = "."
	}

	absDir, cleanRel, err := resolveWorktreePath(root, rel)
	if errors.Is(err, errInvalidPath) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, "directory not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	dirEntries, err := os.ReadDir(absDir)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	entries := make([]fileEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		name := de.Name()
		if skippedNames[name] {
			continue
		}
		var size int64
		if info, err := de.Info(); err == nil && !de.IsDir() {
			size = info.Size()
		}
		entryPath := name
		if cleanRel != "" {
			entryPath = cleanRel + "/" + name
		}
		entries = append(entries, fileEntry{
			Name:  name,
			Path:  entryPath,
			IsDir: de.IsDir(),
			Size:  size,
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	writeJSON(w, http.StatusOK, sessionFilesResponse{
		Path:    cleanRel,
		Entries: entries,
	})
}

var skippedSearchDirs = map[string]bool{
	".git":         true,
	".litecode":    true,
	"node_modules": true,
	"dist":         true,
	"bin":          true,
	".next":        true,
	"target":       true,
}

func (s *Server) handleSessionSearchFiles(w http.ResponseWriter, r *http.Request) {
	root, ok := s.sessionWorktree(w, r)
	if !ok {
		return
	}
	s.searchFilesInDir(w, r, root)
}

func (s *Server) handleWorkspaceSearchFiles(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == db.ResearchWorkspaceID {
		writeJSON(w, http.StatusOK, sessionFilesResponse{Path: "", Entries: []fileEntry{}})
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
	targetDir, _, err := resolveRepoSubpath(ws.RepoPath, r.URL.Query().Get("subpath"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.searchFilesInDir(w, r, targetDir)
}

func (s *Server) searchFilesInDir(w http.ResponseWriter, r *http.Request, root string) {
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		writeError(w, http.StatusNotFound, "directory not found")
		return
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	const maxResults = 25

	var entries []fileEntry
	_ = filepath.WalkDir(resolvedRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path == resolvedRoot {
				return nil
			}
			if skippedSearchDirs[name] || skippedNames[name] {
				return filepath.SkipDir
			}
		} else if skippedNames[name] {
			return nil
		}
		rel, err := filepath.Rel(resolvedRoot, path)
		if err != nil {
			return nil
		}
		slash := filepath.ToSlash(rel)
		if d.IsDir() {
			slash += "/"
		}
		if q != "" && !strings.Contains(strings.ToLower(slash), q) {
			return nil
		}
		var size int64
		if !d.IsDir() {
			if info, err := d.Info(); err == nil {
				size = info.Size()
			}
		}
		entries = append(entries, fileEntry{
			Name:  name,
			Path:  slash,
			IsDir: d.IsDir(),
			Size:  size,
		})
		if len(entries) >= 200 {
			return fs.SkipAll
		}
		return nil
	})

	sort.Slice(entries, func(i, j int) bool {
		if len(entries[i].Path) != len(entries[j].Path) {
			return len(entries[i].Path) < len(entries[j].Path)
		}
		return strings.ToLower(entries[i].Path) < strings.ToLower(entries[j].Path)
	})
	if len(entries) > maxResults {
		entries = entries[:maxResults]
	}
	if entries == nil {
		entries = []fileEntry{}
	}

	writeJSON(w, http.StatusOK, sessionFilesResponse{Path: "", Entries: entries})
}

type fileSearchMatch struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Snippet string `json:"snippet"`
	Symbol  string `json:"symbol,omitempty"`
	Kind    string `json:"kind,omitempty"`
}

type sessionGrepResponse struct {
	Mode    string            `json:"mode"`
	Matches []fileSearchMatch `json:"matches"`
}

var symbolDeclRe = regexp.MustCompile(`(?i)^\s*(?:export\s+(?:default\s+)?)?(?:pub(?:\([^)]+\))?\s+)?(?:async\s+)?(func|function|def|fn|class|struct|interface|type|enum|trait|const|let)\s+(?:\([^)]+\)\s+)?([A-Za-z_][A-Za-z0-9_]*)`)

func extractSymbolMeta(snippet string) (symbol, kind string, ok bool) {
	m := symbolDeclRe.FindStringSubmatch(snippet)
	if len(m) < 3 {
		return "", "", false
	}
	kw := strings.ToLower(m[1])
	name := m[2]
	switch kw {
	case "func", "function", "def", "fn":
		return name, "fn", true
	case "class", "struct", "interface", "type", "enum", "trait":
		return name, "type", true
	default:
		if strings.Contains(snippet, "=>") || strings.Contains(snippet, "function(") || strings.Contains(snippet, "function ") {
			return name, "fn", true
		}
		return name, "var", true
	}
}

func (s *Server) handleSessionGrepFiles(w http.ResponseWriter, r *http.Request) {
	root, ok := s.sessionWorktree(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))
	if mode != "symbols" {
		mode = "text"
	}
	if q == "" {
		writeJSON(w, http.StatusOK, sessionGrepResponse{Mode: mode, Matches: []fileSearchMatch{}})
		return
	}
	const maxMatches = 60

	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()

	args := []string{"-C", root, "grep", "-n", "-I", "--no-color", "-i", "--max-count=10"}
	if mode == "symbols" {
		escaped := regexp.QuoteMeta(q)
		pattern := `^[[:space:]]*(export[[:space:]]+(default[[:space:]]+)?)?(pub(\([^)]+\))?[[:space:]]+)?(async[[:space:]]+)?(func|function|def|fn|class|struct|interface|type|enum|trait|const|let)[[:space:]]+(\([^)]+\)[[:space:]]+)?[A-Za-z0-9_]*` + escaped
		args = append(args, "-E", "-e", pattern)
	} else {
		args = append(args, "-F", "-e", q)
	}
	args = append(args, "--", ".", ":(exclude).litecode")

	cmd := exec.CommandContext(ctx, "git", args...)
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			writeJSON(w, http.StatusOK, sessionGrepResponse{Mode: mode, Matches: []fileSearchMatch{}})
			return
		}
		if len(out) == 0 {
			writeJSON(w, http.StatusOK, sessionGrepResponse{Mode: mode, Matches: []fileSearchMatch{}})
			return
		}
	}

	ql := strings.ToLower(q)
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	matches := make([]fileSearchMatch, 0, min(len(lines), maxMatches))
	for _, raw := range lines {
		if raw == "" {
			continue
		}
		parts := strings.SplitN(raw, ":", 3)
		if len(parts) < 3 {
			continue
		}
		lineNum, err := strconv.Atoi(parts[1])
		if err != nil || lineNum <= 0 {
			continue
		}
		snippet := strings.TrimSpace(parts[2])
		if len(snippet) > 160 {
			snippet = snippet[:160]
		}
		match := fileSearchMatch{
			Path:    strings.TrimPrefix(filepath.ToSlash(parts[0]), "./"),
			Line:    lineNum,
			Snippet: snippet,
		}
		if mode == "symbols" {
			sym, kind, ok := extractSymbolMeta(parts[2])
			if !ok || !strings.Contains(strings.ToLower(sym), ql) {
				continue
			}
			match.Symbol = sym
			match.Kind = kind
		}
		matches = append(matches, match)
		if len(matches) >= maxMatches {
			break
		}
	}

	writeJSON(w, http.StatusOK, sessionGrepResponse{Mode: mode, Matches: matches})
}

func (s *Server) handleSessionFile(w http.ResponseWriter, r *http.Request) {
	root, ok := s.sessionWorktree(w, r)
	if !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	if rel == "" || rel == "." {
		writeError(w, http.StatusBadRequest, "path query parameter is required")
		return
	}

	absFile, cleanRel, err := resolveWorktreePath(root, rel)
	if errors.Is(err, errInvalidPath) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, "file not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	info, err := os.Stat(absFile)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if info.IsDir() {
		writeError(w, http.StatusBadRequest, "path is a directory")
		return
	}

	f, err := os.Open(absFile)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxPreviewFileBytes+1))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	truncated := len(data) > maxPreviewFileBytes
	if truncated {
		data = data[:maxPreviewFileBytes]
	}

	isBinary := bytes.IndexByte(data, 0) >= 0
	content := ""
	if !isBinary {
		content = string(data)
	}

	writeJSON(w, http.StatusOK, sessionFileResponse{
		Path:      cleanRel,
		Size:      info.Size(),
		Content:   content,
		Binary:    isBinary,
		Truncated: truncated,
	})
}

type updateSessionFileRequest struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func hasSkippedSegment(rel string) bool {
	for _, seg := range strings.Split(rel, "/") {
		if skippedNames[seg] {
			return true
		}
	}
	return false
}

func (s *Server) handleUpdateSessionFile(w http.ResponseWriter, r *http.Request) {
	root, ok := s.sessionWorktree(w, r)
	if !ok {
		return
	}
	var req updateSessionFileRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}
	if req.Path == "" || req.Path == "." {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}

	absFile, cleanRel, err := resolveWorktreePath(root, req.Path)
	if errors.Is(err, errInvalidPath) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, "file not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cleanRel == "" || hasSkippedSegment(cleanRel) {
		writeError(w, http.StatusBadRequest, "cannot edit this path")
		return
	}

	info, err := os.Stat(absFile)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if info.IsDir() {
		writeError(w, http.StatusBadRequest, "path is a directory")
		return
	}

	data := []byte(req.Content)
	if bytes.IndexByte(data, 0) >= 0 {
		writeError(w, http.StatusBadRequest, "binary content is not supported")
		return
	}

	// Write atomically in the same directory so a failed write cannot truncate the original file.
	tmp, err := os.CreateTemp(filepath.Dir(absFile), ".litecode-edit-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.Rename(tmpPath, absFile); err != nil {
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, sessionFileResponse{
		Path:      cleanRel,
		Size:      int64(len(data)),
		Content:   req.Content,
		Binary:    false,
		Truncated: false,
	})
}

func (s *Server) handleSessionFileRaw(w http.ResponseWriter, r *http.Request) {
	root, ok := s.sessionWorktree(w, r)
	if !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	if rel == "" || rel == "." {
		writeError(w, http.StatusBadRequest, "path query parameter is required")
		return
	}

	ext := strings.ToLower(filepath.Ext(rel))
	contentType, allowed := imageContentTypes[ext]
	if !allowed {
		writeError(w, http.StatusUnsupportedMediaType, "only image files are supported for raw preview")
		return
	}

	absFile, _, err := resolveWorktreePath(root, rel)
	if errors.Is(err, errInvalidPath) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, "file not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	info, err := os.Stat(absFile)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if info.IsDir() {
		writeError(w, http.StatusBadRequest, "path is a directory")
		return
	}
	if info.Size() > maxRawImageBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "image exceeds preview limit")
		return
	}

	f, err := os.Open(absFile)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(f, maxRawImageBytes))
}

var allowedAttachmentExts = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

func (s *Server) attachmentsDir() string {
	base := ""
	if s.acpMgr != nil {
		base = s.acpMgr.Home()
	}
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			base = filepath.Join(home, ".litecode")
		} else {
			base = os.TempDir()
		}
	}
	return filepath.Join(base, "attachments")
}

// cleanupOrphanAttachments removes uploaded attachment files older than minAge
// that are no longer referenced by any persisted session event.
func (s *Server) cleanupOrphanAttachments(ctx context.Context, minAge time.Duration) int {
	dir := s.attachmentsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	cutoff := time.Now().Add(-minAge)
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == "" || strings.HasPrefix(name, ".") {
			continue
		}
		info, err := entry.Info()
		if err != nil || (minAge > 0 && info.ModTime().After(cutoff)) {
			continue
		}
		referenced, err := s.store.IsAttachmentReferenced(ctx, name)
		if err != nil || referenced {
			continue
		}
		if os.Remove(filepath.Join(dir, name)) == nil {
			removed++
		}
	}
	return removed
}

func (s *Server) saveAttachment(data []byte, origName string) (map[string]any, int, string) {
	if int64(len(data)) > maxRawImageBytes {
		return nil, http.StatusRequestEntityTooLarge, "image exceeds size limit"
	}
	mimeType := http.DetectContentType(data)
	ext, ok := allowedAttachmentExts[mimeType]
	if !ok {
		return nil, http.StatusUnsupportedMediaType, "only PNG, JPEG, GIF, and WebP images are supported"
	}
	dir := s.attachmentsDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, http.StatusInternalServerError, "create attachments dir: " + err.Error()
	}
	id := newID()
	filename := id + ext
	absPath := filepath.Join(dir, filename)
	if err := os.WriteFile(absPath, data, 0o600); err != nil {
		return nil, http.StatusInternalServerError, "save attachment: " + err.Error()
	}
	name := filepath.Base(origName)
	if name == "." || name == "" {
		name = filename
	}
	sum := sha256.Sum256(data)
	return map[string]any{
		"id":        id,
		"name":      name,
		"filename":  filename,
		"path":      absPath,
		"size":      len(data),
		"mime_type": mimeType,
		"url":       "/api/attachments/" + filename,
		"sha256":    hex.EncodeToString(sum[:]),
	}, http.StatusCreated, ""
}

func (s *Server) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	const maxUploadBytes = maxRawImageBytes
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+1024*1024)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeError(w, http.StatusBadRequest, "invalid multipart upload: "+err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "file field is required")
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read upload: "+err.Error())
		return
	}
	payload, status, errMsg := s.saveAttachment(data, header.Filename)
	if errMsg != "" {
		writeError(w, status, errMsg)
		return
	}
	writeJSON(w, status, payload)
}

func readClipboardImage(ctx context.Context) ([]byte, string) {
	mimes := []string{"image/png", "image/jpeg", "image/webp", "image/gif"}
	run := func(name string, args ...string) ([]byte, bool) {
		path, err := exec.LookPath(name)
		if err != nil {
			return nil, false
		}
		cmd := exec.CommandContext(ctx, path, args...)
		out, err := cmd.Output()
		if err != nil || len(out) == 0 || int64(len(out)) > maxRawImageBytes {
			return nil, false
		}
		return out, true
	}

	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if types, ok := run("wl-paste", "--list-types"); ok {
			available := string(types)
			for _, m := range mimes {
				if strings.Contains(available, m) {
					if data, ok := run("wl-paste", "--type", m, "--no-newline"); ok {
						return data, m
					}
				}
			}
		}
	}

	if targets, ok := run("xclip", "-selection", "clipboard", "-t", "TARGETS", "-o"); ok {
		available := string(targets)
		for _, m := range mimes {
			if strings.Contains(available, m) {
				if data, ok := run("xclip", "-selection", "clipboard", "-t", m, "-o"); ok {
					return data, m
				}
			}
		}
	}
	return nil, ""
}

// handleClipboardImage reads an image directly from the OS clipboard via
// wl-paste or xclip. This is a fallback for Linux WebKitGTK (Wails .deb) where
// Ctrl+V inside a <textarea> often omits image entries from clipboardData.
func (s *Server) handleClipboardImage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	data, mimeType := readClipboardImage(ctx)
	if len(data) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ext := allowedAttachmentExts[mimeType]
	if ext == "" {
		ext = ".png"
	}
	payload, status, errMsg := s.saveAttachment(data, "pasted"+ext)
	if errMsg != "" {
		writeError(w, status, errMsg)
		return
	}
	writeJSON(w, status, payload)
}

const maxClipboardTextBytes = 1 << 20 // 1 MiB

func readClipboardText(ctx context.Context) (string, bool) {
	run := func(name string, args ...string) (string, bool) {
		path, err := exec.LookPath(name)
		if err != nil {
			return "", false
		}
		cmd := exec.CommandContext(ctx, path, args...)
		out, err := cmd.Output()
		if err != nil || int64(len(out)) > maxClipboardTextBytes {
			return "", false
		}
		return string(out), true
	}

	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if text, ok := run("wl-paste", "--no-newline"); ok {
			return text, true
		}
	}
	if text, ok := run("xclip", "-selection", "clipboard", "-o"); ok {
		return text, true
	}
	if text, ok := run("xsel", "-ob"); ok {
		return text, true
	}
	if text, ok := run("pbpaste"); ok {
		return text, true
	}
	return "", false
}

// handleClipboardText reads plain text from the OS clipboard via wl-paste,
// xclip, xsel, or pbpaste as a fallback when navigator.clipboard.readText is
// blocked (e.g. Linux WebKitGTK in Wails .deb builds).
func (s *Server) handleClipboardText(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	text, ok := readClipboardText(ctx)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

func (s *Server) handleGetAttachment(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if name == "" || name != filepath.Base(name) || strings.Contains(name, "..") {
		writeError(w, http.StatusBadRequest, "invalid attachment name")
		return
	}
	ext := strings.ToLower(filepath.Ext(name))
	contentType, ok := imageContentTypes[ext]
	if !ok || ext == ".svg" {
		writeError(w, http.StatusNotFound, "attachment not found")
		return
	}
	absPath := filepath.Join(s.attachmentsDir(), name)
	f, err := os.Open(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "attachment not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(f, maxRawImageBytes))
}
