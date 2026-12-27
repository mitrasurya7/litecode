package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.5", "0.1.5", 0},
		{"v0.1.5", "0.1.5", 0},
		{"0.1.5", "v0.1.6", -1},
		{"0.1.9", "0.1.10", -1},
		{"0.2.0", "0.1.99", 1},
		{"1.0.0", "0.9.9", 1},
		{"0.1.5-rc.1", "0.1.5", -1},
		{"0.1.5", "0.1.5-alpha.1", 1},
		{"0.1.5-alpha.1", "0.1.5-alpha.2", -1},
		{"0.1.5+build1", "0.1.5+build2", 0},
		{"dev", "0.1.6", 0},
		{"0.1.5", "dev", 0},
	}
	for _, tc := range cases {
		if got := compareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("compareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestValidateDownloadURL(t *testing.T) {
	u := newUpdater()
	valid := []string{
		"https://api.github.com/repos/mitrasurya7/litecode/releases/latest",
		"https://github.com/mitrasurya7/litecode/releases/download/v0.1.6/litecode-linux-amd64",
		"https://objects.githubusercontent.com/github-production-release-asset/123",
	}
	for _, raw := range valid {
		if err := u.validateDownloadURL(raw); err != nil {
			t.Errorf("expected valid URL %q, got error: %v", raw, err)
		}
	}

	invalid := []string{
		"http://github.com/mitrasurya7/litecode/releases/download/v0.1.6/litecode-linux-amd64",
		"https://evil.example.com/litecode-linux-amd64",
		"https://githubusercontent.com.evil.com/bin",
		"file:///etc/passwd",
		"",
	}
	for _, raw := range invalid {
		if err := u.validateDownloadURL(raw); err == nil {
			t.Errorf("expected invalid URL %q to be rejected", raw)
		}
	}
}

func newTestServerForUpdate(t *testing.T) *Server {
	t.Helper()
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ptyMgr := pty.NewManager()
	t.Cleanup(func() { ptyMgr.CloseAll() })

	s := New(store, ptyMgr, nil)
	t.Cleanup(func() { s.Close() })
	return s
}

func TestUpdateStatusCachingAndNoRelease404(t *testing.T) {
	dir := t.TempDir()
	fakeExe := filepath.Join(dir, "litecode")
	if err := os.WriteFile(fakeExe, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	var hits atomic.Int32
	var return404 atomic.Bool
	return404.Store(true)

	var ghSrv *httptest.Server
	ghSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if return404.Load() {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(ghRelease{
			TagName: "v0.2.0",
			HTMLURL: ghSrv.URL + "/releases/tag/v0.2.0",
			Body:    "Auto-update support",
			Assets: []ghReleaseAsset{
				{Name: "litecode-linux-amd64", Size: 1234, BrowserDownloadURL: ghSrv.URL + "/dl/litecode-linux-amd64"},
				{Name: "checksums.txt", Size: 88, BrowserDownloadURL: ghSrv.URL + "/dl/checksums.txt"},
				{Name: "litecode-desktop_0.2.0_amd64.deb", Size: 4567, BrowserDownloadURL: ghSrv.URL + "/dl/litecode.deb"},
			},
		})
	}))
	defer ghSrv.Close()

	s := newTestServerForUpdate(t)
	s.updater = &updater{
		apiURL:            ghSrv.URL + "/releases/latest",
		goos:              "linux",
		goarch:            "amd64",
		versionFn:         func() string { return "0.1.5" },
		exePathFn:         func() (string, error) { return fakeExe, nil },
		allowInsecureHTTP: true,
		cacheTTL:          10 * time.Minute,
	}

	// 1. 404 (no releases published yet) returns up-to-date gracefully.
	req1 := newLocalRequest(http.MethodGet, "/api/update/status", nil)
	rec1 := httptest.NewRecorder()
	s.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("status on 404 = %d, body=%s", rec1.Code, rec1.Body.String())
	}
	var st1 UpdateStatus
	if err := json.NewDecoder(rec1.Body).Decode(&st1); err != nil {
		t.Fatal(err)
	}
	if st1.UpdateAvailable {
		t.Fatalf("expected UpdateAvailable=false on 404")
	}

	// 2. Cached call does not hit upstream; force=1 refreshes and sees v0.2.0.
	return404.Store(false)
	recCached := httptest.NewRecorder()
	s.ServeHTTP(recCached, newLocalRequest(http.MethodGet, "/api/update/status", nil))
	if hits.Load() != 1 {
		t.Fatalf("expected cached response without hitting GitHub again, hits=%d", hits.Load())
	}

	recForced := httptest.NewRecorder()
	s.ServeHTTP(recForced, newLocalRequest(http.MethodGet, "/api/update/status?force=1", nil))
	if recForced.Code != http.StatusOK {
		t.Fatalf("forced status = %d", recForced.Code)
	}
	var st2 UpdateStatus
	if err := json.NewDecoder(recForced.Body).Decode(&st2); err != nil {
		t.Fatal(err)
	}
	if !st2.UpdateAvailable || st2.LatestVersion != "0.2.0" || !st2.CanSelfUpdate {
		t.Fatalf("unexpected status: %+v", st2)
	}
	if st2.DebURL == "" {
		t.Fatalf("expected deb_url to be populated on linux/amd64")
	}
}

func TestUpdateApplySuccessChecksumMismatchAndLocalOnly(t *testing.T) {
	dir := t.TempDir()
	fakeExe := filepath.Join(dir, "litecode")
	originalPayload := []byte("#!/bin/sh\necho v0.1.5\n")
	if err := os.WriteFile(fakeExe, originalPayload, 0o755); err != nil {
		t.Fatal(err)
	}

	newPayload := []byte("#!/bin/sh\necho v0.2.0\n")
	sum := sha256.Sum256(newPayload)
	goodHash := hex.EncodeToString(sum[:])

	var tamper atomic.Bool
	var ghSrv *httptest.Server
	ghSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_ = json.NewEncoder(w).Encode(ghRelease{
				TagName: "v0.2.0",
				HTMLURL: ghSrv.URL + "/releases/tag/v0.2.0",
				Assets: []ghReleaseAsset{
					{
						Name:               "litecode-linux-amd64",
						Size:               int64(len(newPayload)),
						BrowserDownloadURL: ghSrv.URL + "/dl/litecode-linux-amd64",
					},
					{
						Name:               "checksums.txt",
						BrowserDownloadURL: ghSrv.URL + "/dl/checksums.txt",
					},
				},
			})
		case "/dl/checksums.txt":
			fmt.Fprintf(w, "%s  litecode-linux-amd64\n", goodHash)
		case "/dl/litecode-linux-amd64":
			if tamper.Load() {
				_, _ = w.Write([]byte("#!/bin/sh\necho v9.9.9\n"))
				return
			}
			_, _ = w.Write(newPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghSrv.Close()

	s := newTestServerForUpdate(t)
	s.updater = &updater{
		apiURL:            ghSrv.URL + "/releases/latest",
		goos:              "linux",
		goarch:            "amd64",
		versionFn:         func() string { return "0.1.5" },
		exePathFn:         func() (string, error) { return fakeExe, nil },
		allowInsecureHTTP: true,
		cacheTTL:          time.Minute,
	}

	restartTriggered := make(chan struct{}, 1)
	s.SetRestartHandler(func() {
		select {
		case restartTriggered <- struct{}{}:
		default:
		}
	})

	// 1. Remote / cross-origin request must be blocked by localOnly.
	remoteReq := httptest.NewRequest(http.MethodPost, "/api/update/apply", nil)
	remoteReq.Host = "192.168.1.10:27480"
	remoteReq.RemoteAddr = "192.168.1.55:44321"
	remoteRec := httptest.NewRecorder()
	s.ServeHTTP(remoteRec, remoteReq)
	if remoteRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for remote update apply, got %d", remoteRec.Code)
	}

	// 2. Tampered download fails SHA-256 verification and leaves binary + dir clean.
	tamper.Store(true)
	badRec := httptest.NewRecorder()
	s.ServeHTTP(badRec, newLocalRequest(http.MethodPost, "/api/update/apply", nil))
	if badRec.Code != http.StatusInternalServerError || !strings.Contains(badRec.Body.String(), "checksum") {
		t.Fatalf("expected checksum failure, got %d: %s", badRec.Code, badRec.Body.String())
	}
	gotBytes, err := os.ReadFile(fakeExe)
	if err != nil || string(gotBytes) != string(originalPayload) {
		t.Fatalf("original binary was modified after checksum failure")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("expected temporary download files to be cleaned up, found %d files", len(entries))
	}

	// 3. Valid download replaces executable atomically and triggers restart callback.
	tamper.Store(false)
	okRec := httptest.NewRecorder()
	s.ServeHTTP(okRec, newLocalRequest(http.MethodPost, "/api/update/apply", nil))
	if okRec.Code != http.StatusOK {
		t.Fatalf("apply failed (%d): %s", okRec.Code, okRec.Body.String())
	}
	var res UpdateApplyResponse
	if err := json.NewDecoder(okRec.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if !res.Updated || !res.Restarting || res.Version != "0.2.0" {
		t.Fatalf("unexpected apply response: %+v", res)
	}
	updatedBytes, err := os.ReadFile(fakeExe)
	if err != nil || string(updatedBytes) != string(newPayload) {
		t.Fatalf("binary content = %q, want %q", string(updatedBytes), string(newPayload))
	}
	st, err := os.Stat(fakeExe)
	if err != nil || st.Mode().Perm()&0o111 == 0 {
		t.Fatalf("updated binary lost executable permission: %v", st.Mode())
	}

	select {
	case <-restartTriggered:
	case <-time.After(2 * time.Second):
		t.Fatal("expected restart handler to be triggered")
	}
}

func TestReplaceExecutableWindowsBackup(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "litecode.exe")
	tmp := filepath.Join(dir, ".litecode-update-1")
	if err := os.WriteFile(exe, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("v2"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := replaceExecutable(exe, tmp, "windows"); err != nil {
		t.Fatalf("replaceExecutable(windows): %v", err)
	}
	got, err := os.ReadFile(exe)
	if err != nil || string(got) != "v2" {
		t.Fatalf("updated exe = %q, err=%v", string(got), err)
	}
	old, err := os.ReadFile(exe + ".old")
	if err != nil || string(old) != "v1" {
		t.Fatalf("backup exe.old = %q, err=%v", string(old), err)
	}
}
