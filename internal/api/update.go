package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Version is the semantic version of this LiteCode build. Release builds
// override it via -ldflags "-X litecode/internal/api.Version=x.y.z".
var Version = "0.2.2"

// ReleasePublicKeyHex is an optional hex-encoded Ed25519 public key used to
// verify checksums.txt.sig before applying self-updates. Release builds can
// embed it via -ldflags "-X litecode/internal/api.ReleasePublicKeyHex=<64-hex>".
var ReleasePublicKeyHex = ""

const (
	defaultReleaseAPIURL = "https://api.github.com/repos/mitrasurya7/litecode/releases/latest"
	defaultUpdateCache   = 15 * time.Minute
	maxReleaseJSONBytes  = 2 * 1024 * 1024
	maxChecksumsBytes    = 256 * 1024
	maxUpdateAssetBytes  = 200 * 1024 * 1024
)

var (
	errUpdateInProgress = errors.New("an update is already in progress")
	startupExeOnce      sync.Once
	startupExePath      string
	startupExeErr       error
)

func init() {
	// Capture the executable path at startup before any in-place self-update
	// replaces the inode (on Linux /proc/self/exe acquires a " (deleted)" suffix
	// after atomic rename).
	_, _ = currentExecutablePath()
}

func currentExecutablePath() (string, error) {
	startupExeOnce.Do(func() {
		exe, err := os.Executable()
		if err != nil {
			startupExeErr = err
			return
		}
		exe = strings.TrimSuffix(exe, " (deleted)")
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		startupExePath = exe
	})
	return startupExePath, startupExeErr
}

// CleanupOldExecutable removes a leftover "<exe>.old" file from a previous
// Windows self-update best-effort.
func CleanupOldExecutable() {
	exe, err := currentExecutablePath()
	if err != nil || exe == "" {
		return
	}
	_ = os.Remove(exe + ".old")
}

// ReexecSelf replaces the current process (or spawns a replacement on Windows
// and exits) using the binary path captured at startup.
func ReexecSelf(extraEnv ...string) error {
	exe, err := currentExecutablePath()
	if err != nil || exe == "" {
		return fmt.Errorf("resolve executable for restart: %w", err)
	}
	env := append(os.Environ(), extraEnv...)
	argv := append([]string{exe}, os.Args[1:]...)

	if runtime.GOOS != "windows" {
		if err := syscall.Exec(exe, argv, env); err == nil {
			return nil
		}
	}

	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("spawn updated binary: %w", err)
	}
	os.Exit(0)
	return nil
}

// UpdateStatus describes the current build version and whether a newer GitHub
// Release is available for this platform.
type UpdateStatus struct {
	CurrentVersion        string `json:"current_version"`
	LatestVersion         string `json:"latest_version,omitempty"`
	UpdateAvailable       bool   `json:"update_available"`
	PendingRestartVersion string `json:"pending_restart_version,omitempty"`
	ReleaseURL            string `json:"release_url,omitempty"`
	ReleaseNotes          string `json:"release_notes,omitempty"`
	PublishedAt           string `json:"published_at,omitempty"`
	AssetName             string `json:"asset_name,omitempty"`
	AssetSize             int64  `json:"asset_size,omitempty"`
	DebURL                string `json:"deb_url,omitempty"`
	CanSelfUpdate         bool   `json:"can_self_update"`
	RequiresElevation     bool   `json:"requires_elevation,omitempty"`
	ReadOnlyReason        string `json:"read_only_reason,omitempty"`
	CheckedAt             string `json:"checked_at,omitempty"`
}

// UpdateApplyResponse is returned after applying an update.
type UpdateApplyResponse struct {
	Updated    bool   `json:"updated"`
	Version    string `json:"version"`
	Restarting bool   `json:"restarting"`
}

type ghReleaseAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type ghRelease struct {
	TagName     string           `json:"tag_name"`
	HTMLURL     string           `json:"html_url"`
	Body        string           `json:"body"`
	PublishedAt string           `json:"published_at"`
	Draft       bool             `json:"draft"`
	Prerelease  bool             `json:"prerelease"`
	Assets      []ghReleaseAsset `json:"assets"`
}

const debInstalledDesktopPath = "/usr/local/bin/litecode-desktop"

type exeCapabilities struct {
	path       string
	isDesktop  bool
	writable   bool
	canElevate bool
	preferDeb  bool
	pkexecPath string
	dpkgPath   string
	reason     string
}

type updater struct {
	apiURL            string
	goos              string
	goarch            string
	debExePath        string
	versionFn         func() string
	exePathFn         func() (string, error)
	lookPathFn        func(string) (string, error)
	runPrivCmdFn      func(ctx context.Context, name string, args ...string) ([]byte, error)
	allowInsecureHTTP bool
	cacheTTL          time.Duration
	releasePubKey     ed25519.PublicKey
	releasePubKeyErr  error

	exeOnce sync.Once
	exeCap  exeCapabilities

	fetchMu       sync.Mutex
	mu            sync.Mutex
	cached        *UpdateStatus
	cachedAt      time.Time
	stagedVersion string

	applying atomic.Bool
}

func defaultRunPrivCmd(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = nil
	return cmd.CombinedOutput()
}

func newUpdater() *updater {
	u := &updater{
		apiURL:       defaultReleaseAPIURL,
		goos:         runtime.GOOS,
		goarch:       runtime.GOARCH,
		versionFn:    func() string { return Version },
		exePathFn:    currentExecutablePath,
		lookPathFn:   exec.LookPath,
		runPrivCmdFn: defaultRunPrivCmd,
		cacheTTL:     defaultUpdateCache,
	}
	if hexKey := strings.TrimSpace(ReleasePublicKeyHex); hexKey != "" {
		pub, err := hex.DecodeString(hexKey)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			u.releasePubKeyErr = errors.New("invalid ReleasePublicKeyHex configuration")
		} else {
			u.releasePubKey = ed25519.PublicKey(pub)
		}
	}
	return u
}

func (u *updater) lookPath(file string) (string, error) {
	if u.lookPathFn != nil {
		return u.lookPathFn(file)
	}
	return exec.LookPath(file)
}

func (u *updater) runPrivCmd(ctx context.Context, name string, args ...string) ([]byte, error) {
	if u.runPrivCmdFn != nil {
		return u.runPrivCmdFn(ctx, name, args...)
	}
	return defaultRunPrivCmd(ctx, name, args...)
}

func (u *updater) httpClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			return u.validateDownloadURL(req.URL.String())
		},
	}
}

func (u *updater) validateDownloadURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return errors.New("invalid release URL")
	}
	if u.allowInsecureHTTP && (parsed.Scheme == "http" || parsed.Scheme == "https") {
		return nil
	}
	if parsed.Scheme != "https" {
		return errors.New("update download URL must use https")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "github.com" ||
		host == "api.github.com" ||
		strings.HasSuffix(host, ".github.com") ||
		strings.HasSuffix(host, ".githubusercontent.com") {
		return nil
	}
	return fmt.Errorf("untrusted update host: %s", host)
}

func isDevOrTestBinary(exePath string) bool {
	norm := filepath.ToSlash(strings.ToLower(exePath))
	base := filepath.Base(norm)
	if strings.Contains(norm, "/go-build") ||
		strings.HasSuffix(base, ".test") ||
		strings.HasSuffix(base, ".test.exe") {
		return true
	}
	return false
}

func inspectExecutable(exePath string) exeCapabilities {
	base := strings.ToLower(filepath.Base(exePath))
	isDesktop := strings.Contains(base, "desktop")
	if exePath == "" {
		return exeCapabilities{
			isDesktop: isDesktop,
			writable:  false,
			reason:    "Cannot determine current executable path.",
		}
	}
	if isDevOrTestBinary(exePath) {
		return exeCapabilities{
			path:      exePath,
			isDesktop: isDesktop,
			writable:  false,
			reason:    "Running from a temporary development build (go run); install a release binary to self-update.",
		}
	}
	st, err := os.Stat(exePath)
	if err != nil || !st.Mode().IsRegular() {
		return exeCapabilities{
			path:      exePath,
			isDesktop: isDesktop,
			writable:  false,
			reason:    "Executable file is not directly replaceable.",
		}
	}
	dir := filepath.Dir(exePath)
	f, err := os.CreateTemp(dir, ".litecode-perm-*")
	if err != nil {
		return exeCapabilities{
			path:      exePath,
			isDesktop: isDesktop,
			writable:  false,
			reason:    "Install directory requires administrator permissions (e.g. installed via system package).",
		}
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return exeCapabilities{
		path:      exePath,
		isDesktop: isDesktop,
		writable:  true,
	}
}

func (u *updater) inspectExecutableWithElevation(exePath string) exeCapabilities {
	capInfo := inspectExecutable(exePath)
	if capInfo.writable || exePath == "" || isDevOrTestBinary(exePath) {
		return capInfo
	}
	if u.goos != "linux" {
		return capInfo
	}
	st, err := os.Stat(exePath)
	if err != nil || !st.Mode().IsRegular() {
		return capInfo
	}
	pkexecPath, err := u.lookPath("pkexec")
	if err != nil || pkexecPath == "" {
		return capInfo
	}
	dpkgPath, _ := u.lookPath("dpkg")
	debTarget := debInstalledDesktopPath
	if u.debExePath != "" {
		debTarget = u.debExePath
	}
	capInfo.canElevate = true
	capInfo.pkexecPath = pkexecPath
	capInfo.dpkgPath = dpkgPath
	capInfo.preferDeb = capInfo.isDesktop && filepath.Clean(exePath) == filepath.Clean(debTarget) && dpkgPath != ""
	return capInfo
}

func (u *updater) capabilities() exeCapabilities {
	u.exeOnce.Do(func() {
		exe, err := u.exePathFn()
		if err != nil {
			u.exeCap = exeCapabilities{
				writable: false,
				reason:   "Cannot determine current executable path.",
			}
			return
		}
		u.exeCap = u.inspectExecutableWithElevation(exe)
	})
	return u.exeCap
}

func expectedReleaseAssetName(isDesktop bool, goos, goarch string) string {
	prefix := "litecode"
	if isDesktop {
		prefix = "litecode-desktop"
	}
	ext := ""
	if goos == "windows" {
		ext = ".exe"
	}
	return fmt.Sprintf("%s-%s-%s%s", prefix, goos, goarch, ext)
}

func (u *updater) fetchLatestRelease(ctx context.Context) (*ghRelease, error) {
	if err := u.validateDownloadURL(u.apiURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "LiteCode-Updater/"+normalizeVersion(u.versionFn()))

	resp, err := u.httpClient(10 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("check GitHub releases: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub releases API returned HTTP %d", resp.StatusCode)
	}

	var rel ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReleaseJSONBytes)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("decode GitHub release: %w", err)
	}
	if rel.Draft || rel.Prerelease || strings.TrimSpace(rel.TagName) == "" {
		return nil, nil
	}
	return &rel, nil
}

func (u *updater) buildStatus(rel *ghRelease) UpdateStatus {
	cur := normalizeVersion(u.versionFn())
	capInfo := u.capabilities()
	assetName := expectedReleaseAssetName(capInfo.isDesktop, u.goos, u.goarch)
	nowStr := time.Now().UTC().Format(time.RFC3339)

	u.mu.Lock()
	staged := u.stagedVersion
	u.mu.Unlock()

	st := UpdateStatus{
		CurrentVersion: cur,
		LatestVersion:  cur,
		AssetName:      assetName,
		CanSelfUpdate:  false,
		ReadOnlyReason: capInfo.reason,
		CheckedAt:      nowStr,
	}
	if staged != "" && compareSemver(cur, staged) < 0 {
		st.PendingRestartVersion = staged
		st.LatestVersion = staged
		st.UpdateAvailable = true
	}
	if rel == nil {
		if st.PendingRestartVersion != "" {
			st.CanSelfUpdate = true
			st.ReadOnlyReason = ""
		}
		return st
	}

	latest := normalizeVersion(rel.TagName)
	if compareSemver(st.LatestVersion, latest) < 0 {
		st.LatestVersion = latest
	}
	if htmlURL := strings.TrimSpace(rel.HTMLURL); u.validateDownloadURL(htmlURL) == nil {
		st.ReleaseURL = htmlURL
	}
	st.ReleaseNotes = strings.TrimSpace(rel.Body)
	st.PublishedAt = strings.TrimSpace(rel.PublishedAt)
	st.UpdateAvailable = compareSemver(cur, st.LatestVersion) < 0

	var binAsset *ghReleaseAsset
	var debAsset *ghReleaseAsset
	var checksumsAsset *ghReleaseAsset
	var checksumsSigAsset *ghReleaseAsset
	debSuffix := "_" + u.goarch + ".deb"
	for i := range rel.Assets {
		a := &rel.Assets[i]
		switch {
		case a.Name == assetName:
			binAsset = a
		case a.Name == "checksums.txt":
			checksumsAsset = a
		case a.Name == "checksums.txt.sig":
			checksumsSigAsset = a
		case u.goos == "linux" && strings.HasSuffix(a.Name, debSuffix):
			if debURL := strings.TrimSpace(a.BrowserDownloadURL); u.validateDownloadURL(debURL) == nil {
				st.DebURL = debURL
				debAsset = a
			}
		}
	}

	targetAsset := binAsset
	if !capInfo.writable && capInfo.canElevate && capInfo.preferDeb && debAsset != nil {
		targetAsset = debAsset
	}
	if targetAsset != nil {
		st.AssetName = targetAsset.Name
		st.AssetSize = targetAsset.Size
	}

	switch {
	case u.releasePubKeyErr != nil:
		st.CanSelfUpdate = false
		st.ReadOnlyReason = u.releasePubKeyErr.Error()
	case !capInfo.writable && !capInfo.canElevate:
		st.CanSelfUpdate = false
		st.ReadOnlyReason = capInfo.reason
	case targetAsset == nil:
		st.CanSelfUpdate = false
		st.ReadOnlyReason = fmt.Sprintf("Release does not include a prebuilt package for %s/%s (%s).", u.goos, u.goarch, assetName)
	case checksumsAsset == nil:
		st.CanSelfUpdate = false
		st.ReadOnlyReason = "Release does not include checksums.txt for SHA-256 verification."
	case len(u.releasePubKey) == ed25519.PublicKeySize && checksumsSigAsset == nil:
		st.CanSelfUpdate = false
		st.ReadOnlyReason = "Release does not include checksums.txt.sig for Ed25519 signature verification."
	default:
		st.CanSelfUpdate = true
		st.RequiresElevation = !capInfo.writable && capInfo.canElevate
		st.ReadOnlyReason = ""
	}

	return st
}

func (u *updater) Check(ctx context.Context, force bool) (UpdateStatus, error) {
	if !force {
		u.mu.Lock()
		if u.cached != nil && time.Since(u.cachedAt) < u.cacheTTL {
			cached := *u.cached
			u.mu.Unlock()
			return cached, nil
		}
		u.mu.Unlock()
	}

	u.fetchMu.Lock()
	defer u.fetchMu.Unlock()

	if !force {
		u.mu.Lock()
		if u.cached != nil && time.Since(u.cachedAt) < u.cacheTTL {
			cached := *u.cached
			u.mu.Unlock()
			return cached, nil
		}
		u.mu.Unlock()
	}

	rel, err := u.fetchLatestRelease(ctx)
	if err != nil {
		return u.buildStatus(nil), err
	}
	st := u.buildStatus(rel)

	u.mu.Lock()
	u.cached = &st
	u.cachedAt = time.Now()
	u.mu.Unlock()

	return st, nil
}

func (u *updater) fetchURLBytes(ctx context.Context, downloadURL, label string, maxBytes int64) ([]byte, error) {
	if err := u.validateDownloadURL(downloadURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "LiteCode-Updater/"+normalizeVersion(u.versionFn()))

	resp, err := u.httpClient(30 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", label, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned HTTP %d", label, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", label, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum allowed size", label)
	}
	return data, nil
}

func verifyChecksumsSignature(pub ed25519.PublicKey, checksumsData, sigData []byte) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("invalid Ed25519 public key")
	}
	var sig []byte
	if len(sigData) == ed25519.SignatureSize {
		sig = sigData
	} else {
		var cleaned strings.Builder
		scanner := bufio.NewScanner(bytes.NewReader(sigData))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			cleaned.WriteString(line)
		}
		if err := scanner.Err(); err != nil {
			return fmt.Errorf("read checksums signature: %w", err)
		}
		s := strings.TrimSpace(cleaned.String())
		if s == "" {
			return errors.New("empty checksums signature")
		}
		if decoded, err := hex.DecodeString(s); err == nil && len(decoded) == ed25519.SignatureSize {
			sig = decoded
		} else if decoded, err := base64.StdEncoding.DecodeString(s); err == nil && len(decoded) == ed25519.SignatureSize {
			sig = decoded
		} else if decoded, err := base64.RawStdEncoding.DecodeString(s); err == nil && len(decoded) == ed25519.SignatureSize {
			sig = decoded
		} else {
			return errors.New("invalid Ed25519 signature encoding or length")
		}
	}
	if !ed25519.Verify(pub, checksumsData, sig) {
		return errors.New("checksums.txt Ed25519 signature verification failed")
	}
	return nil
}

func (u *updater) fetchChecksums(ctx context.Context, downloadURL string) (map[string]string, error) {
	data, err := u.fetchURLBytes(ctx, downloadURL, "checksums.txt", maxChecksumsBytes)
	if err != nil {
		return nil, err
	}
	return parseChecksums(bytes.NewReader(data))
}

func parseChecksums(r io.Reader) (map[string]string, error) {
	out := make(map[string]string)
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(strings.TrimSpace(fields[0]))
		if len(hash) != 64 || !isHexString(hash) {
			continue
		}
		name := filepath.Base(strings.TrimPrefix(fields[1], "*"))
		if name != "" && name != "." && name != "/" {
			out[name] = hash
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read checksums.txt: %w", err)
	}
	return out, nil
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func (u *updater) Apply(ctx context.Context, background bool) (UpdateApplyResponse, error) {
	if !u.applying.CompareAndSwap(false, true) {
		return UpdateApplyResponse{}, errUpdateInProgress
	}
	defer u.applying.Store(false)

	if u.releasePubKeyErr != nil {
		return UpdateApplyResponse{}, u.releasePubKeyErr
	}

	cur := normalizeVersion(u.versionFn())
	u.mu.Lock()
	staged := u.stagedVersion
	var cachedLatest string
	if u.cached != nil && time.Since(u.cachedAt) < u.cacheTTL {
		cachedLatest = u.cached.LatestVersion
	}
	u.mu.Unlock()

	if !background && staged != "" && compareSemver(cur, staged) < 0 && cachedLatest != "" && compareSemver(staged, cachedLatest) >= 0 {
		return UpdateApplyResponse{Updated: true, Version: staged}, nil
	}

	exePath, err := u.exePathFn()
	if err != nil {
		return UpdateApplyResponse{}, fmt.Errorf("resolve executable path: %w", err)
	}
	capInfo := u.inspectExecutableWithElevation(exePath)
	if !capInfo.writable && !capInfo.canElevate {
		return UpdateApplyResponse{}, errors.New(capInfo.reason)
	}
	if background && !capInfo.writable {
		return UpdateApplyResponse{Updated: false, Version: cur}, errors.New("automatic background update requires a user-writable install directory")
	}

	rel, err := u.fetchLatestRelease(ctx)
	if err != nil {
		if !background && staged != "" && compareSemver(cur, staged) < 0 {
			return UpdateApplyResponse{Updated: true, Version: staged}, nil
		}
		return UpdateApplyResponse{}, err
	}
	if rel == nil {
		if staged != "" && compareSemver(cur, staged) < 0 {
			return UpdateApplyResponse{Updated: true, Version: staged}, nil
		}
		return UpdateApplyResponse{Updated: false, Version: cur}, nil
	}
	latest := normalizeVersion(rel.TagName)
	if compareSemver(cur, latest) >= 0 {
		return UpdateApplyResponse{Updated: false, Version: cur}, nil
	}
	if staged != "" && compareSemver(staged, latest) >= 0 {
		return UpdateApplyResponse{Updated: true, Version: staged}, nil
	}

	binAssetName := expectedReleaseAssetName(capInfo.isDesktop, u.goos, u.goarch)
	debSuffix := "_" + u.goarch + ".deb"
	var binAsset *ghReleaseAsset
	var debAsset *ghReleaseAsset
	var checksumsAsset *ghReleaseAsset
	var checksumsSigAsset *ghReleaseAsset
	for i := range rel.Assets {
		a := &rel.Assets[i]
		switch {
		case a.Name == binAssetName:
			binAsset = a
		case a.Name == "checksums.txt":
			checksumsAsset = a
		case a.Name == "checksums.txt.sig":
			checksumsSigAsset = a
		case u.goos == "linux" && strings.HasSuffix(a.Name, debSuffix):
			if u.validateDownloadURL(a.BrowserDownloadURL) == nil {
				debAsset = a
			}
		}
	}

	useDeb := !capInfo.writable && capInfo.canElevate && capInfo.preferDeb && debAsset != nil
	targetAsset := binAsset
	if useDeb {
		targetAsset = debAsset
	}
	if targetAsset == nil {
		return UpdateApplyResponse{}, fmt.Errorf("release v%s does not contain asset %s", latest, binAssetName)
	}
	if checksumsAsset == nil {
		return UpdateApplyResponse{}, fmt.Errorf("release v%s is missing checksums.txt", latest)
	}
	if len(u.releasePubKey) == ed25519.PublicKeySize && checksumsSigAsset == nil {
		return UpdateApplyResponse{}, fmt.Errorf("release v%s is missing checksums.txt.sig", latest)
	}
	if targetAsset.Size > maxUpdateAssetBytes {
		return UpdateApplyResponse{}, fmt.Errorf("release asset %s exceeds maximum allowed size", targetAsset.Name)
	}

	checksumsData, err := u.fetchURLBytes(ctx, checksumsAsset.BrowserDownloadURL, "checksums.txt", maxChecksumsBytes)
	if err != nil {
		return UpdateApplyResponse{}, err
	}
	if len(u.releasePubKey) == ed25519.PublicKeySize {
		sigData, err := u.fetchURLBytes(ctx, checksumsSigAsset.BrowserDownloadURL, "checksums.txt.sig", maxChecksumsBytes)
		if err != nil {
			return UpdateApplyResponse{}, err
		}
		if err := verifyChecksumsSignature(u.releasePubKey, checksumsData, sigData); err != nil {
			return UpdateApplyResponse{}, err
		}
	}
	checksums, err := parseChecksums(bytes.NewReader(checksumsData))
	if err != nil {
		return UpdateApplyResponse{}, err
	}
	expectedHash, ok := checksums[targetAsset.Name]
	if !ok {
		if useDeb && binAsset != nil {
			if fallbackHash, okBin := checksums[binAsset.Name]; okBin {
				useDeb = false
				targetAsset = binAsset
				expectedHash = fallbackHash
				ok = true
			}
		}
		if !ok {
			return UpdateApplyResponse{}, fmt.Errorf("checksums.txt does not contain an entry for %s", targetAsset.Name)
		}
	}

	if err := u.validateDownloadURL(targetAsset.BrowserDownloadURL); err != nil {
		return UpdateApplyResponse{}, err
	}

	dlCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, targetAsset.BrowserDownloadURL, nil)
	if err != nil {
		return UpdateApplyResponse{}, err
	}
	req.Header.Set("User-Agent", "LiteCode-Updater/"+cur)

	resp, err := u.httpClient(5 * time.Minute).Do(req)
	if err != nil {
		return UpdateApplyResponse{}, fmt.Errorf("download %s: %w", targetAsset.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return UpdateApplyResponse{}, fmt.Errorf("download %s returned HTTP %d", targetAsset.Name, resp.StatusCode)
	}

	mode := os.FileMode(0o755)
	if st, statErr := os.Stat(exePath); statErr == nil {
		mode = st.Mode().Perm() | 0o111
	}

	var (
		tmpFile *os.File
		tmpPath string
		tmpDir  string
		keepTmp bool
	)
	if capInfo.writable {
		tmpFile, err = os.CreateTemp(filepath.Dir(exePath), ".litecode-update-*")
		if err != nil {
			return UpdateApplyResponse{}, fmt.Errorf("create temporary update file: %w", err)
		}
		tmpPath = tmpFile.Name()
	} else {
		tmpDir, err = os.MkdirTemp("", "litecode-update-*")
		if err != nil {
			return UpdateApplyResponse{}, fmt.Errorf("create temporary update directory: %w", err)
		}
		_ = os.Chmod(tmpDir, 0o755)
		tmpPath = filepath.Join(tmpDir, filepath.Base(targetAsset.Name))
		tmpFile, err = os.OpenFile(tmpPath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			_ = os.RemoveAll(tmpDir)
			return UpdateApplyResponse{}, fmt.Errorf("create temporary package file: %w", err)
		}
	}
	defer func() {
		if tmpFile != nil {
			_ = tmpFile.Close()
		}
		if tmpDir != "" {
			_ = os.RemoveAll(tmpDir)
		} else if !keepTmp && tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmpFile, hasher), io.LimitReader(resp.Body, maxUpdateAssetBytes+1))
	if err != nil {
		return UpdateApplyResponse{}, fmt.Errorf("write update file: %w", err)
	}
	if written > maxUpdateAssetBytes {
		return UpdateApplyResponse{}, fmt.Errorf("downloaded package exceeds maximum allowed size")
	}
	if targetAsset.Size > 0 && written != targetAsset.Size {
		return UpdateApplyResponse{}, fmt.Errorf("incomplete download: got %d bytes, expected %d", written, targetAsset.Size)
	}

	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualHash, expectedHash) {
		return UpdateApplyResponse{}, fmt.Errorf("SHA-256 checksum mismatch for %s", targetAsset.Name)
	}

	if capInfo.writable && u.goos != "windows" {
		if err := tmpFile.Chmod(mode); err != nil {
			return UpdateApplyResponse{}, fmt.Errorf("chmod updated binary: %w", err)
		}
	}
	if err := tmpFile.Sync(); err != nil {
		return UpdateApplyResponse{}, fmt.Errorf("sync updated file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return UpdateApplyResponse{}, fmt.Errorf("close updated file: %w", err)
	}
	tmpFile = nil

	if capInfo.writable {
		if err := replaceExecutable(exePath, tmpPath, u.goos); err != nil {
			return UpdateApplyResponse{}, err
		}
		keepTmp = true
	} else {
		if err := u.applyElevatedInstall(capInfo, exePath, tmpPath, mode, useDeb); err != nil {
			return UpdateApplyResponse{}, err
		}
	}

	u.mu.Lock()
	u.stagedVersion = latest
	u.cached = nil
	u.mu.Unlock()

	return UpdateApplyResponse{
		Updated: true,
		Version: latest,
	}, nil
}

func (u *updater) applyElevatedInstall(capInfo exeCapabilities, exePath, verifiedTmpPath string, mode os.FileMode, useDeb bool) error {
	// Detach from HTTP request cancellation once privileged install starts so a
	// closed tab never aborts dpkg mid-unpack.
	installCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var (
		out []byte
		err error
	)
	if useDeb {
		out, err = u.runPrivCmd(installCtx, capInfo.pkexecPath, capInfo.dpkgPath, "-i", verifiedTmpPath)
	} else {
		const atomicRootSwap = `tmp=$(mktemp "$2.litecode-upd.XXXXXX") || exit 1; trap 'rm -f "$tmp"' EXIT; cp -f -- "$1" "$tmp" && chmod "$3" "$tmp" && mv -f -- "$tmp" "$2"`
		out, err = u.runPrivCmd(
			installCtx,
			capInfo.pkexecPath,
			"sh",
			"-c",
			atomicRootSwap,
			"litecode-updater",
			verifiedTmpPath,
			exePath,
			fmt.Sprintf("%04o", mode.Perm()),
		)
	}
	if err == nil {
		return nil
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		switch exitErr.ExitCode() {
		case 126:
			return errors.New("update cancelled: administrator authentication was dismissed")
		case 127:
			return errors.New("administrator password prompt unavailable (no polkit agent); please update using the terminal command")
		}
	}
	detail := strings.TrimSpace(string(out))
	if len(detail) > 280 {
		detail = detail[len(detail)-280:]
	}
	if detail != "" {
		return fmt.Errorf("install update failed: %s", detail)
	}
	return fmt.Errorf("install update failed: %w", err)
}

func replaceExecutable(exePath, tmpPath, goos string) error {
	if goos == "windows" {
		oldPath := exePath + ".old"
		_ = os.Remove(oldPath)
		if err := os.Rename(exePath, oldPath); err != nil {
			return fmt.Errorf("backup running executable: %w", err)
		}
		if err := os.Rename(tmpPath, exePath); err != nil {
			_ = os.Rename(oldPath, exePath)
			return fmt.Errorf("install updated executable: %w", err)
		}
		return nil
	}
	if err := os.Rename(tmpPath, exePath); err != nil {
		return fmt.Errorf("replace executable: %w", err)
	}
	return nil
}

// RunCLIUpdate checks GitHub Releases from the terminal, verifies SHA-256,
// replaces the running binary in-place, and restarts the user systemd service
// on Linux if active.
func RunCLIUpdate(ctx context.Context, out io.Writer) error {
	u := newUpdater()
	cur := normalizeVersion(u.versionFn())
	fmt.Fprintf(out, "Checking for LiteCode updates (current: v%s)...\n", cur)

	st, err := u.Check(ctx, true)
	if err != nil {
		return err
	}
	if !st.UpdateAvailable {
		fmt.Fprintf(out, "LiteCode is already up to date (v%s).\n", st.CurrentVersion)
		return nil
	}
	if !st.CanSelfUpdate {
		if st.DebURL != "" {
			return fmt.Errorf("v%s is available, %s\nDownload .deb package: %s", st.LatestVersion, strings.ToLower(st.ReadOnlyReason), st.DebURL)
		}
		return fmt.Errorf("v%s is available, %s\nRelease page: %s", st.LatestVersion, strings.ToLower(st.ReadOnlyReason), st.ReleaseURL)
	}

	fmt.Fprintf(out, "Downloading and verifying LiteCode v%s (%s)...\n", st.LatestVersion, st.AssetName)
	if st.RequiresElevation {
		fmt.Fprintln(out, "Administrator permission is required to update the system installation.")
	}
	res, err := u.Apply(ctx, false)
	if err != nil {
		return err
	}
	if !res.Updated {
		fmt.Fprintf(out, "LiteCode is already up to date (v%s).\n", res.Version)
		return nil
	}
	fmt.Fprintf(out, "Successfully updated LiteCode to v%s.\n", res.Version)

	if runtime.GOOS == "linux" {
		if cfgDir, err := os.UserConfigDir(); err == nil {
			unitPath := filepath.Join(cfgDir, "systemd", "user", "litecode.service")
			if _, statErr := os.Stat(unitPath); statErr == nil {
				if restartErr := exec.Command("systemctl", "--user", "try-restart", "litecode.service").Run(); restartErr == nil {
					fmt.Fprintln(out, "Restarted background systemd user service (litecode.service).")
				} else {
					fmt.Fprintln(out, "Note: run 'systemctl --user restart litecode' to restart the background service.")
				}
			}
		}
	}
	return nil
}

// SetRestartHandler registers a callback invoked shortly after POST /api/update/apply
// replaces the binary on disk so the server or desktop shell can gracefully restart.
func (s *Server) SetRestartHandler(fn func()) {
	s.restartMu.Lock()
	s.restartFn = fn
	s.restartMu.Unlock()
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true"
	st, err := s.updater.Check(r.Context(), force)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	qRestart := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("restart")))
	shouldRestart := qRestart != "0" && qRestart != "false"

	res, err := s.updater.Apply(r.Context(), !shouldRestart)
	if err != nil {
		if errors.Is(err, errUpdateInProgress) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.restartMu.RLock()
	restartFn := s.restartFn
	s.restartMu.RUnlock()

	if shouldRestart && res.Updated && restartFn != nil {
		res.Restarting = true
		go func() {
			time.Sleep(250 * time.Millisecond)
			restartFn()
		}()
	}
	writeJSON(w, http.StatusOK, res)
}

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if v == "" {
		return "0.0.0"
	}
	return v
}

type parsedSemver struct {
	major int
	minor int
	patch int
	pre   string
	valid bool
}

func parseSemver(raw string) parsedSemver {
	v := normalizeVersion(raw)
	if v == "" || strings.EqualFold(v, "dev") {
		return parsedSemver{}
	}
	if plus := strings.IndexByte(v, '+'); plus >= 0 {
		v = v[:plus]
	}
	pre := ""
	if dash := strings.IndexByte(v, '-'); dash >= 0 {
		pre = v[dash+1:]
		v = v[:dash]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return parsedSemver{}
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || maj < 0 || min < 0 {
		return parsedSemver{}
	}
	pat := 0
	if len(parts) == 3 {
		var err3 error
		pat, err3 = strconv.Atoi(parts[2])
		if err3 != nil || pat < 0 {
			return parsedSemver{}
		}
	}
	return parsedSemver{
		major: maj,
		minor: min,
		patch: pat,
		pre:   pre,
		valid: true,
	}
}

// compareSemver returns -1 if a < b, 0 if a == b (or either is non-semver like "dev"),
// and +1 if a > b.
func compareSemver(a, b string) int {
	pa := parseSemver(a)
	pb := parseSemver(b)
	if !pa.valid || !pb.valid {
		return 0
	}
	if pa.major != pb.major {
		if pa.major < pb.major {
			return -1
		}
		return 1
	}
	if pa.minor != pb.minor {
		if pa.minor < pb.minor {
			return -1
		}
		return 1
	}
	if pa.patch != pb.patch {
		if pa.patch < pb.patch {
			return -1
		}
		return 1
	}
	if pa.pre == pb.pre {
		return 0
	}
	if pa.pre == "" {
		return 1
	}
	if pb.pre == "" {
		return -1
	}
	return comparePrerelease(pa.pre, pb.pre)
}

func comparePrerelease(a, b string) int {
	ap := strings.Split(a, ".")
	bp := strings.Split(b, ".")
	for i := 0; i < len(ap) && i < len(bp); i++ {
		if ap[i] == bp[i] {
			continue
		}
		ai, aErr := strconv.Atoi(ap[i])
		bi, bErr := strconv.Atoi(bp[i])
		switch {
		case aErr == nil && bErr == nil:
			if ai < bi {
				return -1
			}
			return 1
		case aErr == nil:
			return -1
		case bErr == nil:
			return 1
		default:
			if ap[i] < bp[i] {
				return -1
			}
			return 1
		}
	}
	if len(ap) < len(bp) {
		return -1
	}
	if len(ap) > len(bp) {
		return 1
	}
	return 0
}
