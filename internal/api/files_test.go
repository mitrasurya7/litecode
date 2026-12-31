package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func TestSessionFilesAndFileSecurity(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	srv := httptest.NewServer(New(store, ptyMgr, nil))
	defer srv.Close()

	repoDir := initRepo(t)
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("top-secret"), 0o644); err != nil {
		t.Fatalf("write outside: %v", err)
	}

	wsBody, _ := json.Marshal(map[string]string{"name": "demo", "repo_path": repoDir})
	resp, err := http.Post(srv.URL+"/api/workspaces", "application/json", bytes.NewReader(wsBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/workspaces: status=%v err=%v", resp.StatusCode, err)
	}
	var ws db.Workspace
	_ = json.NewDecoder(resp.Body).Decode(&ws)
	resp.Body.Close()

	sessBody, _ := json.Marshal(map[string]string{
		"workspace_id":  ws.ID,
		"title":         "files test",
		"agent_command": testSleepCmd(1),
	})
	resp, err = http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(sessBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions: status=%v err=%v", resp.StatusCode, err)
	}
	var sess db.Session
	_ = json.NewDecoder(resp.Body).Decode(&sess)
	resp.Body.Close()

	// Seed nested dir, binary file, large file, and escaping symlink inside worktree.
	subDir := filepath.Join(sess.WorktreePath, "src")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "hello.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatalf("write hello.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sess.WorktreePath, "bin.dat"), []byte{0, 1, 2, 3}, 0o644); err != nil {
		t.Fatalf("write bin.dat: %v", err)
	}
	big := bytes.Repeat([]byte("a"), maxPreviewFileBytes+10)
	if err := os.WriteFile(filepath.Join(sess.WorktreePath, "big.txt"), big, 0o644); err != nil {
		t.Fatalf("write big.txt: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(sess.WorktreePath, "escape.txt")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	// 1. Root listing excludes .git and sorts dirs before files.
	resp, err = http.Get(srv.URL + "/api/sessions/" + sess.ID + "/files")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET files: status=%v err=%v", resp.StatusCode, err)
	}
	var list sessionFilesResponse
	_ = json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if len(list.Entries) == 0 || list.Entries[0].Name != "src" || !list.Entries[0].IsDir {
		t.Fatalf("expected src dir first, got %+v", list.Entries)
	}
	for _, e := range list.Entries {
		if e.Name == ".git" {
			t.Fatalf("expected .git skipped, got %+v", list.Entries)
		}
	}

	// 2. Read nested text file.
	resp, err = http.Get(srv.URL + "/api/sessions/" + sess.ID + "/file?path=" + url.QueryEscape("src/hello.go"))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET file: status=%v err=%v", resp.StatusCode, err)
	}
	var f sessionFileResponse
	_ = json.NewDecoder(resp.Body).Decode(&f)
	resp.Body.Close()
	if f.Content != "package main\n" || f.Binary || f.Truncated || f.Path != "src/hello.go" {
		t.Fatalf("unexpected file resp: %+v", f)
	}

	// 3. Binary file flagged.
	resp, err = http.Get(srv.URL + "/api/sessions/" + sess.ID + "/file?path=bin.dat")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET bin.dat: status=%v err=%v", resp.StatusCode, err)
	}
	var binResp sessionFileResponse
	_ = json.NewDecoder(resp.Body).Decode(&binResp)
	resp.Body.Close()
	if !binResp.Binary || binResp.Content != "" {
		t.Fatalf("expected binary flag, got %+v", binResp)
	}

	// 4. Large file truncated.
	resp, err = http.Get(srv.URL + "/api/sessions/" + sess.ID + "/file?path=big.txt")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET big.txt: status=%v err=%v", resp.StatusCode, err)
	}
	var bigResp sessionFileResponse
	_ = json.NewDecoder(resp.Body).Decode(&bigResp)
	resp.Body.Close()
	if !bigResp.Truncated || len(bigResp.Content) != maxPreviewFileBytes {
		t.Fatalf("expected truncated at %d, got truncated=%v len=%d", maxPreviewFileBytes, bigResp.Truncated, len(bigResp.Content))
	}

	// 5. Reject traversal, absolute path, and symlink escape.
	for _, bad := range []string{"../secret.txt", "../../etc/passwd", "/etc/passwd", "escape.txt"} {
		resp, err = http.Get(srv.URL + "/api/sessions/" + sess.ID + "/file?path=" + url.QueryEscape(bad))
		if err != nil {
			t.Fatalf("GET bad %q: %v", bad, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for %q, got %d", bad, resp.StatusCode)
		}
	}

	// 6. Raw image preview serves image with sandbox CSP and rejects non-images.
	if err := os.WriteFile(filepath.Join(sess.WorktreePath, "logo.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), 0o644); err != nil {
		t.Fatalf("write svg: %v", err)
	}
	resp, err = http.Get(srv.URL + "/api/sessions/" + sess.ID + "/file/raw?path=logo.svg")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET raw svg: status=%v err=%v", resp.StatusCode, err)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "image/svg+xml" {
		t.Fatalf("expected image/svg+xml, got %q", ct)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); csp == "" {
		t.Fatalf("expected sandbox CSP header on raw image")
	}
	resp.Body.Close()

	resp, err = http.Get(srv.URL + "/api/sessions/" + sess.ID + "/file/raw?path=app.txt")
	if err != nil {
		t.Fatalf("GET raw txt: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for non-image raw preview, got %d", resp.StatusCode)
	}

	// 7. Search files matches nested file paths and folders.
	resp, err = http.Get(srv.URL + "/api/sessions/" + sess.ID + "/search-files?q=hello")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET search-files: status=%v err=%v", resp.StatusCode, err)
	}
	var searchResp sessionFilesResponse
	_ = json.NewDecoder(resp.Body).Decode(&searchResp)
	resp.Body.Close()
	if len(searchResp.Entries) != 1 || searchResp.Entries[0].Path != "src/hello.go" {
		t.Fatalf("expected [src/hello.go], got %+v", searchResp.Entries)
	}

	resp, err = http.Get(srv.URL + "/api/sessions/" + sess.ID + "/search-files?q=src")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET search-files folder: status=%v err=%v", resp.StatusCode, err)
	}
	var folderSearchResp sessionFilesResponse
	_ = json.NewDecoder(resp.Body).Decode(&folderSearchResp)
	resp.Body.Close()
	if len(folderSearchResp.Entries) == 0 || folderSearchResp.Entries[0].Path != "src/" || !folderSearchResp.Entries[0].IsDir {
		t.Fatalf("expected src/ dir first, got %+v", folderSearchResp.Entries)
	}

	// 7b. Workspace search-files works before a session exists and rejects escaping subpath.
	if err := os.MkdirAll(filepath.Join(repoDir, "pkg"), 0o755); err != nil {
		t.Fatalf("mkdir pkg: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "pkg", "util.go"), []byte("package pkg\n"), 0o644); err != nil {
		t.Fatalf("write util.go: %v", err)
	}
	resp, err = http.Get(srv.URL + "/api/workspaces/" + ws.ID + "/search-files?q=pkg")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET workspace search-files: status=%v err=%v", resp.StatusCode, err)
	}
	var wsSearchResp sessionFilesResponse
	_ = json.NewDecoder(resp.Body).Decode(&wsSearchResp)
	resp.Body.Close()
	if len(wsSearchResp.Entries) == 0 || wsSearchResp.Entries[0].Path != "pkg/" || !wsSearchResp.Entries[0].IsDir {
		t.Fatalf("expected pkg/ dir first from workspace search, got %+v", wsSearchResp.Entries)
	}
	resp, err = http.Get(srv.URL + "/api/workspaces/" + ws.ID + "/search-files?q=util&subpath=" + url.QueryEscape("pkg"))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET workspace search-files subpath: status=%v err=%v", resp.StatusCode, err)
	}
	var wsSubSearchResp sessionFilesResponse
	_ = json.NewDecoder(resp.Body).Decode(&wsSubSearchResp)
	resp.Body.Close()
	if len(wsSubSearchResp.Entries) == 0 || wsSubSearchResp.Entries[0].Path != "util.go" {
		t.Fatalf("expected util.go from subpath search, got %+v", wsSubSearchResp.Entries)
	}
	resp, err = http.Get(srv.URL + "/api/workspaces/" + ws.ID + "/search-files?subpath=" + url.QueryEscape("../"))
	if err != nil {
		t.Fatalf("GET workspace search-files escape: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for escaping subpath, got %d", resp.StatusCode)
	}

	// 8. Update existing file succeeds and persists content.
	putJSON := func(path, content string) *http.Response {
		body, _ := json.Marshal(map[string]string{"path": path, "content": content})
		req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/sessions/"+sess.ID+"/file", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("PUT file %q: %v", path, err)
		}
		return res
	}
	resp = putJSON("src/hello.go", "package main\n\nfunc main() {}\n")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for PUT src/hello.go, got %d", resp.StatusCode)
	}
	var updated sessionFileResponse
	_ = json.NewDecoder(resp.Body).Decode(&updated)
	resp.Body.Close()
	if updated.Content != "package main\n\nfunc main() {}\n" || updated.Size != int64(len(updated.Content)) {
		t.Fatalf("unexpected updated response: %+v", updated)
	}
	disk, err := os.ReadFile(filepath.Join(subDir, "hello.go"))
	if err != nil || string(disk) != updated.Content {
		t.Fatalf("disk content mismatch: got %q err=%v", string(disk), err)
	}

	// 9. Reject traversal, symlink escape, directory, .git, and binary writes.
	for _, bad := range []string{"../secret.txt", "escape.txt", "src", ".git"} {
		resp = putJSON(bad, "nope")
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for PUT %q, got %d", bad, resp.StatusCode)
		}
	}
	resp = putJSON("src/hello.go", "abc\x00def")
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for binary PUT, got %d", resp.StatusCode)
	}
}

func TestUploadAndGetAttachment(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	apiSrv := New(store, pty.NewManager(), nil)
	apiSrv.acpMgr.SetHome(t.TempDir())
	defer apiSrv.Close()

	srv := httptest.NewServer(apiSrv)
	defer srv.Close()

	upload := func(name string, payload []byte) *http.Response {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, err := mw.CreateFormFile("file", name)
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		if _, err := fw.Write(payload); err != nil {
			t.Fatalf("Write: %v", err)
		}
		_ = mw.Close()
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/attachments", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /api/attachments: %v", err)
		}
		return resp
	}

	// Valid 1x1 PNG upload succeeds and can be fetched back.
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
		0x42, 0x60, 0x82,
	}
	resp := upload("screenshot.png", pngBytes)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for png upload, got %d", resp.StatusCode)
	}
	var out struct {
		Filename string `json:"filename"`
		Path     string `json:"path"`
		URL      string `json:"url"`
		MimeType string `json:"mime_type"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode upload resp: %v", err)
	}
	resp.Body.Close()
	if out.MimeType != "image/png" || out.URL == "" || out.Path == "" {
		t.Fatalf("unexpected upload payload: %+v", out)
	}

	getResp, err := http.Get(srv.URL + out.URL)
	if err != nil || getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET attachment: status=%v err=%v", getResp.StatusCode, err)
	}
	getResp.Body.Close()
	if ct := getResp.Header.Get("Content-Type"); ct != "image/png" {
		t.Fatalf("expected image/png, got %q", ct)
	}

	// Non-image upload is rejected with 415.
	bad := upload("evil.txt", []byte("not an image"))
	bad.Body.Close()
	if bad.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text upload, got %d", bad.StatusCode)
	}
}

func TestSessionGrepFilesTextAndSymbols(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	srv := httptest.NewServer(New(store, ptyMgr, nil))
	defer srv.Close()

	repoDir := initRepo(t)
	wsBody, _ := json.Marshal(map[string]string{"name": "demo", "repo_path": repoDir})
	wsResp, err := http.Post(srv.URL+"/api/workspaces", "application/json", bytes.NewReader(wsBody))
	if err != nil || wsResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/workspaces: status=%v err=%v", wsResp.StatusCode, err)
	}
	var ws db.Workspace
	if err := json.NewDecoder(wsResp.Body).Decode(&ws); err != nil {
		t.Fatalf("decode ws: %v", err)
	}
	wsResp.Body.Close()

	sessBody, _ := json.Marshal(map[string]string{
		"workspace_id":  ws.ID,
		"title":         "grep-test",
		"agent_command": testSleepCmd(1),
	})
	sessResp, err := http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader(sessBody))
	if err != nil || sessResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions: status=%v err=%v", sessResp.StatusCode, err)
	}
	var sess db.Session
	if err := json.NewDecoder(sessResp.Body).Decode(&sess); err != nil {
		t.Fatalf("decode sess: %v", err)
	}
	sessResp.Body.Close()

	// Write a tracked-or-indexed file inside the session worktree.
	samplePath := filepath.Join(sess.WorktreePath, "helper.go")
	sample := "package main\n\nfunc computeTotal(a, b int) int {\n\treturn a + b\n}\n\ntype OrderSummary struct{}\n"
	if err := os.WriteFile(samplePath, []byte(sample), 0o644); err != nil {
		t.Fatalf("write sample: %v", err)
	}
	gitAdd := exec.Command("git", "-C", sess.WorktreePath, "add", "helper.go")
	if out, err := gitAdd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v: %s", err, out)
	}

	// Empty query returns empty matches.
	emptyResp, err := http.Get(srv.URL + "/api/sessions/" + sess.ID + "/grep-files?q=&mode=text")
	if err != nil || emptyResp.StatusCode != http.StatusOK {
		t.Fatalf("empty grep: status=%v err=%v", emptyResp.StatusCode, err)
	}
	var emptyOut sessionGrepResponse
	if err := json.NewDecoder(emptyResp.Body).Decode(&emptyOut); err != nil {
		t.Fatalf("decode empty: %v", err)
	}
	emptyResp.Body.Close()
	if len(emptyOut.Matches) != 0 {
		t.Fatalf("expected 0 matches for empty query, got %d", len(emptyOut.Matches))
	}

	// Text mode finds exact line.
	textResp, err := http.Get(srv.URL + "/api/sessions/" + sess.ID + "/grep-files?mode=text&q=" + url.QueryEscape("return a + b"))
	if err != nil || textResp.StatusCode != http.StatusOK {
		t.Fatalf("text grep: status=%v err=%v", textResp.StatusCode, err)
	}
	var textOut sessionGrepResponse
	if err := json.NewDecoder(textResp.Body).Decode(&textOut); err != nil {
		t.Fatalf("decode text: %v", err)
	}
	textResp.Body.Close()
	if len(textOut.Matches) != 1 || textOut.Matches[0].Path != "helper.go" || textOut.Matches[0].Line != 4 {
		t.Fatalf("unexpected text matches: %+v", textOut.Matches)
	}

	// Symbols mode finds function declaration with kind=fn.
	symResp, err := http.Get(srv.URL + "/api/sessions/" + sess.ID + "/grep-files?mode=symbols&q=" + url.QueryEscape("compute"))
	if err != nil || symResp.StatusCode != http.StatusOK {
		t.Fatalf("symbols grep: status=%v err=%v", symResp.StatusCode, err)
	}
	var symOut sessionGrepResponse
	if err := json.NewDecoder(symResp.Body).Decode(&symOut); err != nil {
		t.Fatalf("decode symbols: %v", err)
	}
	symResp.Body.Close()
	if len(symOut.Matches) != 1 || symOut.Matches[0].Symbol != "computeTotal" || symOut.Matches[0].Kind != "fn" || symOut.Matches[0].Line != 3 {
		t.Fatalf("unexpected symbol matches: %+v", symOut.Matches)
	}
}
