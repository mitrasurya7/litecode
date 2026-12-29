package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm()&0o111 == 0) {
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

func TestUpdateBackgroundStageThenInstantRestart(t *testing.T) {
	dir := t.TempDir()
	fakeExe := filepath.Join(dir, "litecode")
	if err := os.WriteFile(fakeExe, []byte("v0.1.5"), 0o755); err != nil {
		t.Fatal(err)
	}

	newPayload := []byte("v0.2.0-binary")
	sum := sha256.Sum256(newPayload)
	goodHash := hex.EncodeToString(sum[:])

	var downloads atomic.Int32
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
			downloads.Add(1)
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

	// 1. Background stage (?restart=0) replaces binary on disk without restarting.
	stageRec := httptest.NewRecorder()
	s.ServeHTTP(stageRec, newLocalRequest(http.MethodPost, "/api/update/apply?restart=0", nil))
	if stageRec.Code != http.StatusOK {
		t.Fatalf("background stage failed (%d): %s", stageRec.Code, stageRec.Body.String())
	}
	var stageRes UpdateApplyResponse
	if err := json.NewDecoder(stageRec.Body).Decode(&stageRes); err != nil {
		t.Fatal(err)
	}
	if !stageRes.Updated || stageRes.Restarting || stageRes.Version != "0.2.0" {
		t.Fatalf("unexpected background stage response: %+v", stageRes)
	}
	select {
	case <-restartTriggered:
		t.Fatal("restart handler should NOT fire for ?restart=0")
	case <-time.After(350 * time.Millisecond):
	}

	// 2. Status now reports pending_restart_version = "0.2.0".
	stRec := httptest.NewRecorder()
	s.ServeHTTP(stRec, newLocalRequest(http.MethodGet, "/api/update/status", nil))
	var st UpdateStatus
	if err := json.NewDecoder(stRec.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	if st.PendingRestartVersion != "0.2.0" || !st.UpdateAvailable {
		t.Fatalf("expected PendingRestartVersion=0.2.0, got %+v", st)
	}

	// 3. Subsequent apply (restart=1) triggers restart without re-downloading.
	applyRec := httptest.NewRecorder()
	s.ServeHTTP(applyRec, newLocalRequest(http.MethodPost, "/api/update/apply", nil))
	if applyRec.Code != http.StatusOK {
		t.Fatalf("restart apply failed (%d): %s", applyRec.Code, applyRec.Body.String())
	}
	if downloads.Load() != 1 {
		t.Fatalf("expected binary to be downloaded only once, downloads=%d", downloads.Load())
	}
	select {
	case <-restartTriggered:
	case <-time.After(2 * time.Second):
		t.Fatal("expected restart handler to fire after user confirms restart")
	}
}

func TestUpdateElevatedDebInstallViaPkexec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permissions required")
	}
	if os.Geteuid() == 0 {
		t.Skip("read-only directory check does not apply when running tests as root")
	}

	parent := t.TempDir()
	roDir := filepath.Join(parent, "usr-local-bin")
	if err := os.MkdirAll(roDir, 0o755); err != nil {
		t.Fatal(err)
	}
	roExe := filepath.Join(roDir, "litecode-desktop")
	if err := os.WriteFile(roExe, []byte("old-desktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })

	debPayload := []byte("fake-deb-package-v0.2.0")
	sum := sha256.Sum256(debPayload)
	debHash := hex.EncodeToString(sum[:])

	var ghSrv *httptest.Server
	ghSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_ = json.NewEncoder(w).Encode(ghRelease{
				TagName: "v0.2.0",
				HTMLURL: ghSrv.URL + "/releases/tag/v0.2.0",
				Assets: []ghReleaseAsset{
					{
						Name:               "litecode-desktop_0.2.0_amd64.deb",
						Size:               int64(len(debPayload)),
						BrowserDownloadURL: ghSrv.URL + "/dl/litecode-desktop_0.2.0_amd64.deb",
					},
					{
						Name:               "checksums.txt",
						BrowserDownloadURL: ghSrv.URL + "/dl/checksums.txt",
					},
				},
			})
		case "/dl/checksums.txt":
			fmt.Fprintf(w, "%s  litecode-desktop_0.2.0_amd64.deb\n", debHash)
		case "/dl/litecode-desktop_0.2.0_amd64.deb":
			_, _ = w.Write(debPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghSrv.Close()

	var capturedCmd string
	var capturedDebBytes []byte
	var simulateCancel atomic.Bool

	s := newTestServerForUpdate(t)
	s.updater = &updater{
		apiURL:     ghSrv.URL + "/releases/latest",
		goos:       "linux",
		goarch:     "amd64",
		debExePath: roExe,
		versionFn:  func() string { return "0.1.5" },
		exePathFn:  func() (string, error) { return roExe, nil },
		lookPathFn: func(bin string) (string, error) {
			switch bin {
			case "pkexec":
				return "/usr/bin/pkexec", nil
			case "dpkg":
				return "/usr/bin/dpkg", nil
			default:
				return "", exec.ErrNotFound
			}
		},
		runPrivCmdFn: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if simulateCancel.Load() {
				// Exit code 126 mirrors pkexec authentication dismissed.
				err := exec.CommandContext(ctx, "sh", "-c", "exit 126").Run()
				return nil, err
			}
			capturedCmd = name + " " + strings.Join(args, " ")
			if len(args) == 3 && args[0] == "/usr/bin/dpkg" && args[1] == "-i" {
				b, err := os.ReadFile(args[2])
				if err != nil {
					return nil, err
				}
				capturedDebBytes = b
			}
			return []byte("Setting up litecode-desktop (0.2.0) ..."), nil
		},
		allowInsecureHTTP: true,
		cacheTTL:          time.Minute,
	}

	// 1. Status marks CanSelfUpdate=true and RequiresElevation=true for .deb install.
	stRec := httptest.NewRecorder()
	s.ServeHTTP(stRec, newLocalRequest(http.MethodGet, "/api/update/status", nil))
	if stRec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", stRec.Code, stRec.Body.String())
	}
	var st UpdateStatus
	if err := json.NewDecoder(stRec.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	if !st.CanSelfUpdate || !st.RequiresElevation || st.AssetName != "litecode-desktop_0.2.0_amd64.deb" {
		t.Fatalf("unexpected elevated status: %+v", st)
	}

	// 2. Background silent apply (?restart=0) must NOT pop up pkexec unexpectedly.
	bgRec := httptest.NewRecorder()
	s.ServeHTTP(bgRec, newLocalRequest(http.MethodPost, "/api/update/apply?restart=0", nil))
	if bgRec.Code == http.StatusOK {
		t.Fatalf("expected background apply on elevated install to be rejected")
	}

	// 3. User cancelling pkexec password prompt returns clear cancellation message.
	simulateCancel.Store(true)
	cancelRec := httptest.NewRecorder()
	s.ServeHTTP(cancelRec, newLocalRequest(http.MethodPost, "/api/update/apply", nil))
	if cancelRec.Code != http.StatusInternalServerError || !strings.Contains(cancelRec.Body.String(), "cancelled") {
		t.Fatalf("expected cancelled message, got %d: %s", cancelRec.Code, cancelRec.Body.String())
	}

	// 4. Interactive apply verifies SHA-256 of .deb and invokes pkexec dpkg -i.
	simulateCancel.Store(false)
	okRec := httptest.NewRecorder()
	s.ServeHTTP(okRec, newLocalRequest(http.MethodPost, "/api/update/apply", nil))
	if okRec.Code != http.StatusOK {
		t.Fatalf("elevated apply failed (%d): %s", okRec.Code, okRec.Body.String())
	}
	if !strings.HasPrefix(capturedCmd, "/usr/bin/pkexec /usr/bin/dpkg -i ") {
		t.Fatalf("unexpected privileged command: %q", capturedCmd)
	}
	if string(capturedDebBytes) != string(debPayload) {
		t.Fatalf("dpkg received wrong .deb payload: %q", string(capturedDebBytes))
	}
}

func TestVerifyChecksumsSignature(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef  litecode-linux-amd64\n")
	rawSig := ed25519.Sign(priv, data)

	// Raw 64-byte signature.
	if err := verifyChecksumsSignature(pub, data, rawSig); err != nil {
		t.Fatalf("raw sig failed: %v", err)
	}
	// Hex-encoded with whitespace/comments.
	hexSig := []byte("# LiteCode release signature\n" + hex.EncodeToString(rawSig) + "\n")
	if err := verifyChecksumsSignature(pub, data, hexSig); err != nil {
		t.Fatalf("hex sig failed: %v", err)
	}
	// Base64-encoded with whitespace.
	b64Sig := []byte("  " + base64.StdEncoding.EncodeToString(rawSig) + "\n")
	if err := verifyChecksumsSignature(pub, data, b64Sig); err != nil {
		t.Fatalf("base64 sig failed: %v", err)
	}
	// Tampered data fails.
	if err := verifyChecksumsSignature(pub, append(data, 'x'), rawSig); err == nil {
		t.Fatal("expected tampered data to fail signature verification")
	}
	// Wrong key fails.
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	if err := verifyChecksumsSignature(otherPub, data, rawSig); err == nil {
		t.Fatal("expected wrong public key to fail signature verification")
	}
	// Malformed signature fails.
	if err := verifyChecksumsSignature(pub, data, []byte("not-a-signature")); err == nil {
		t.Fatal("expected malformed signature to fail")
	}
}

func TestUpdateApplyEd25519Signed(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	fakeExe := filepath.Join(dir, "litecode")
	if err := os.WriteFile(fakeExe, []byte("v0.1.5"), 0o755); err != nil {
		t.Fatal(err)
	}

	newPayload := []byte("v0.2.0-signed-binary")
	sum := sha256.Sum256(newPayload)
	goodHash := hex.EncodeToString(sum[:])
	checksumsBody := fmt.Sprintf("%s  litecode-linux-amd64\n", goodHash)
	sigHex := hex.EncodeToString(ed25519.Sign(priv, []byte(checksumsBody)))

	var includeSig atomic.Bool
	var tamperChecksums atomic.Bool
	var binDownloads atomic.Int32
	includeSig.Store(true)

	var ghSrv *httptest.Server
	ghSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			assets := []ghReleaseAsset{
				{
					Name:               "litecode-linux-amd64",
					Size:               int64(len(newPayload)),
					BrowserDownloadURL: ghSrv.URL + "/dl/litecode-linux-amd64",
				},
				{
					Name:               "checksums.txt",
					BrowserDownloadURL: ghSrv.URL + "/dl/checksums.txt",
				},
			}
			if includeSig.Load() {
				assets = append(assets, ghReleaseAsset{
					Name:               "checksums.txt.sig",
					BrowserDownloadURL: ghSrv.URL + "/dl/checksums.txt.sig",
				})
			}
			_ = json.NewEncoder(w).Encode(ghRelease{
				TagName: "v0.2.0",
				HTMLURL: ghSrv.URL + "/releases/tag/v0.2.0",
				Assets:  assets,
			})
		case "/dl/checksums.txt":
			if tamperChecksums.Load() {
				_, _ = w.Write([]byte(strings.Replace(checksumsBody, goodHash, strings.Repeat("a", 64), 1)))
				return
			}
			_, _ = w.Write([]byte(checksumsBody))
		case "/dl/checksums.txt.sig":
			_, _ = w.Write([]byte(sigHex))
		case "/dl/litecode-linux-amd64":
			binDownloads.Add(1)
			_, _ = w.Write(newPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghSrv.Close()

	u := &updater{
		apiURL:            ghSrv.URL + "/releases/latest",
		goos:              "linux",
		goarch:            "amd64",
		versionFn:         func() string { return "0.1.5" },
		exePathFn:         func() (string, error) { return fakeExe, nil },
		allowInsecureHTTP: true,
		cacheTTL:          time.Minute,
		releasePubKey:     pub,
	}

	// 1. Missing .sig -> Check reports CanSelfUpdate=false, Apply fails before downloading binary.
	includeSig.Store(false)
	stNoSig, err := u.Check(context.Background(), true)
	if err != nil {
		t.Fatalf("Check without sig: %v", err)
	}
	if stNoSig.CanSelfUpdate || !strings.Contains(stNoSig.ReadOnlyReason, "checksums.txt.sig") {
		t.Fatalf("expected CanSelfUpdate=false due to missing sig, got %+v", stNoSig)
	}
	if _, err := u.Apply(context.Background(), false); err == nil || !strings.Contains(err.Error(), "checksums.txt.sig") {
		t.Fatalf("expected missing sig error, got %v", err)
	}
	if binDownloads.Load() != 0 {
		t.Fatalf("binary should not be downloaded when sig is missing")
	}

	// 2. Tampered checksums.txt -> Apply fails signature verification before downloading binary.
	includeSig.Store(true)
	tamperChecksums.Store(true)
	if _, err := u.Apply(context.Background(), false); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("expected signature verification error, got %v", err)
	}
	if binDownloads.Load() != 0 {
		t.Fatalf("binary should not be downloaded when signature verification fails")
	}

	// 3. Valid .sig -> Apply succeeds and replaces binary.
	tamperChecksums.Store(false)
	res, err := u.Apply(context.Background(), false)
	if err != nil {
		t.Fatalf("Apply with valid sig: %v", err)
	}
	if !res.Updated || res.Version != "0.2.0" {
		t.Fatalf("unexpected apply response: %+v", res)
	}
	got, _ := os.ReadFile(fakeExe)
	if string(got) != string(newPayload) {
		t.Fatalf("binary = %q, want %q", string(got), string(newPayload))
	}
}
