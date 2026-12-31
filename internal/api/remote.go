package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"litecode/internal/db"
)

const (
	settingRemoteToken     = "_remote_auth_token"
	settingRemotePublicURL = "_remote_public_url"
)

// TailscaleStatus describes whether Tailscale is available on this machine and
// whether LiteCode's local port is currently exposed via `tailscale serve`.
type TailscaleStatus struct {
	Installed   bool   `json:"installed"`
	Running     bool   `json:"running"`
	Serving     bool   `json:"serving"`
	URL         string `json:"url,omitempty"`
	NeedsSetup  string `json:"needs_setup,omitempty"` // "", "not_installed", "not_logged_in", "needs_operator"
	Error       string `json:"error,omitempty"`
	OperatorCmd string `json:"operator_cmd,omitempty"`
}

// RemotePairingInfo describes the remote access state and QR pairing payload
// for companion clients (e.g. LiteCode Android app over local Wi-Fi/LAN or Tailscale Serve).
type RemotePairingInfo struct {
	Enabled       bool             `json:"enabled"`
	Source        string           `json:"source"` // "flag", "db", or "none"
	URL           string           `json:"url,omitempty"`
	LANURL        string           `json:"lan_url,omitempty"`
	LANAccessible bool             `json:"lan_accessible"`
	TailscaleURL  string           `json:"tailscale_url,omitempty"`
	Tailscale     *TailscaleStatus `json:"tailscale,omitempty"`
	Token         string           `json:"token,omitempty"`
	QRPayload     string           `json:"qr_payload,omitempty"`
}

func isInternalSettingKey(k string) bool {
	return strings.HasPrefix(k, "_")
}

func generateRemoteToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func normalizeRemoteURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("url must be a valid http:// or https:// address")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func buildQRPayload(serverURL, token string) string {
	if token == "" {
		return ""
	}
	payload := struct {
		V     int    `json:"v"`
		URL   string `json:"url,omitempty"`
		Token string `json:"token"`
	}{
		V:     1,
		URL:   serverURL,
		Token: token,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(b)
}

// SetRemoteToken configures a static bearer token (e.g. from CLI flag or env),
// overriding any token persisted in SQLite.
func (s *Server) SetRemoteToken(token string) {
	token = strings.TrimSpace(token)
	s.remoteMu.Lock()
	defer s.remoteMu.Unlock()
	if token != "" {
		s.remoteToken = token
		s.remoteFromFlag = true
	} else {
		s.remoteFromFlag = false
	}
}

func (s *Server) loadPersistedRemoteToken() {
	if s.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tok, err := s.store.GetAppSetting(ctx, settingRemoteToken)
	if err != nil {
		return
	}
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return
	}
	s.remoteMu.Lock()
	if !s.remoteFromFlag {
		s.remoteToken = tok
	}
	s.remoteMu.Unlock()
}

func (s *Server) currentRemoteToken() (token string, fromFlag bool) {
	s.remoteMu.RLock()
	defer s.remoteMu.RUnlock()
	return s.remoteToken, s.remoteFromFlag
}

// SetListenPort records the local TCP port LiteCode is bound to so it can
// manage `tailscale serve --bg <port>` automatically when remote access is enabled.
func (s *Server) SetListenPort(port int) {
	s.remoteMu.Lock()
	s.listenPort = port
	s.remoteMu.Unlock()
}

// SetListenAddr records the bound listen address and TCP port so LiteCode knows
// whether it is reachable over the local network (LAN) and which port to expose.
func (s *Server) SetListenAddr(listenAddr string, port int) {
	s.remoteMu.Lock()
	s.listenPort = port
	s.lanAccessible = isLANListenAddr(listenAddr)
	s.remoteMu.Unlock()
}

func isLANListenAddr(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	host = strings.Trim(host, "[]")
	if host == "" || host == "0.0.0.0" || host == "::" {
		return true
	}
	return !isLoopbackHost(host)
}

func detectLANIP() string {
	// Ask the OS routing table for the preferred outbound private IPv4 (no packet sent).
	if conn, err := net.DialTimeout("udp4", "192.0.2.1:80", 200*time.Millisecond); err == nil {
		_ = conn.Close()
		if udpAddr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			if ip := udpAddr.IP.To4(); ip != nil && !ip.IsLoopback() && ip.IsPrivate() {
				return ip.String()
			}
		}
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip4 := ip.To4(); ip4 != nil && !ip4.IsLoopback() && ip4.IsPrivate() {
				return ip4.String()
			}
		}
	}
	return ""
}

// DetectLANURL returns this machine's local Wi-Fi/LAN HTTP URL for the given port.
func DetectLANURL(port int) string {
	if port <= 0 {
		return ""
	}
	ip := detectLANIP()
	if ip == "" {
		return ""
	}
	return "http://" + net.JoinHostPort(ip, strconv.Itoa(port))
}

// RemoteEnabled reports whether remote Bearer authentication is currently active.
func (s *Server) RemoteEnabled() bool {
	tok, _ := s.currentRemoteToken()
	return tok != ""
}

func hasProxyHeaders(r *http.Request) bool {
	return r.Header.Get("X-Forwarded-For") != "" ||
		r.Header.Get("X-Forwarded-Host") != "" ||
		r.Header.Get("Forwarded") != ""
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	remoteAddr = strings.TrimSpace(remoteAddr)
	if remoteAddr == "" {
		return false
	}
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func isNonProxiedLoopback(r *http.Request) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return isLoopbackRemoteAddr(r.RemoteAddr) &&
		isLoopbackHost(strings.Trim(host, "[]")) &&
		!hasProxyHeaders(r)
}

func isDirectLocalRequest(r *http.Request) bool {
	return isNonProxiedLoopback(r) && allowLocalOrigin(r)
}

func extractBearerToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) < 7 || !strings.EqualFold(auth[:7], "bearer ") {
		return ""
	}
	return strings.TrimSpace(auth[7:])
}

func hashRemoteToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Server) validBearerToken(r *http.Request) bool {
	got := extractBearerToken(r)
	if got == "" {
		return false
	}
	if expected, _ := s.currentRemoteToken(); expected != "" {
		if subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1 {
			return true
		}
	}
	if s.store != nil {
		if dev, err := s.store.GetPairedDeviceByTokenHash(r.Context(), hashRemoteToken(got)); err == nil {
			now := time.Now()
			if !dev.IsExpired(now) {
				if dev.LastSeenAt == nil || now.Sub(*dev.LastSeenAt) > 5*time.Minute {
					go func(id string) {
						ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
						defer cancel()
						_ = s.store.TouchPairedDeviceLastSeen(ctx, id)
					}(dev.ID)
				}
				return true
			}
		}
	}
	return false
}

func (s *Server) hasRemoteAuthConfigured(ctx context.Context) bool {
	if tok, _ := s.currentRemoteToken(); tok != "" {
		return true
	}
	if s.store != nil {
		if devices, err := s.store.ListPairedDevices(ctx); err == nil && len(devices) > 0 {
			return true
		}
	}
	return false
}

const (
	maxAuthRateLimitIPs      = 256
	authRateLimitWindow      = time.Minute
	maxAuthFailuresPerWindow = 5
)

type authFailureEntry struct {
	windowStart time.Time
	lastSeen    time.Time
	failures    int
}

type authRateLimiter struct {
	mu      sync.Mutex
	entries map[string]*authFailureEntry
}

func newAuthRateLimiter() *authRateLimiter {
	return &authRateLimiter{
		entries: make(map[string]*authFailureEntry),
	}
}

func (l *authRateLimiter) isLimited(ip string, now time.Time) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[ip]
	if !ok {
		return false
	}
	if now.Sub(e.windowStart) >= authRateLimitWindow {
		delete(l.entries, ip)
		return false
	}
	return e.failures >= maxAuthFailuresPerWindow
}

func (l *authRateLimiter) recordFailure(ip string, now time.Time) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	if e, ok := l.entries[ip]; ok {
		if now.Sub(e.windowStart) >= authRateLimitWindow {
			e.windowStart = now
			e.failures = 1
		} else {
			e.failures++
		}
		e.lastSeen = now
		return
	}

	if len(l.entries) >= maxAuthRateLimitIPs {
		for k, e := range l.entries {
			if now.Sub(e.windowStart) >= authRateLimitWindow {
				delete(l.entries, k)
			}
		}
	}
	if len(l.entries) >= maxAuthRateLimitIPs {
		var oldestKey string
		var oldestTime time.Time
		for k, e := range l.entries {
			if oldestKey == "" || e.lastSeen.Before(oldestTime) {
				oldestKey = k
				oldestTime = e.lastSeen
			}
		}
		if oldestKey != "" {
			delete(l.entries, oldestKey)
		}
	}

	l.entries[ip] = &authFailureEntry{
		windowStart: now,
		lastSeen:    now,
		failures:    1,
	}
}

func (l *authRateLimiter) recordSuccess(ip string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.entries, ip)
	l.mu.Unlock()
}

func extractRemoteClientIP(r *http.Request) string {
	if isLoopbackRemoteAddr(r.RemoteAddr) {
		// Tailscale Serve (or another trusted loopback proxy) sets/appends the client IP;
		// take the rightmost non-empty entry so clients cannot spoof earlier hops.
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				candidate := strings.TrimSpace(parts[i])
				if candidate == "" {
					continue
				}
				if ip := net.ParseIP(strings.Trim(candidate, "[]")); ip != nil {
					return ip.String()
				}
				return candidate
			}
		}
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	if host == "" {
		return "unknown"
	}
	return host
}

func isTopLevelSPANavigation(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !isLoopbackHost(u.Hostname()) {
			return false
		}
	}
	secMode := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Mode")))
	secDest := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")))
	return secMode == "navigate" && (secDest == "" || secDest == "document")
}

// requestGuard allows direct loopback requests without Bearer auth (enforcing
// opt-in CSRF + boot-cookie protection when enabled), and allows remote requests
// (e.g. via Tailscale Serve) only when a valid Bearer token is presented.
func (s *Server) requestGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isNonProxiedLoopback(r) {
			if !allowLocalOrigin(r) && !isTopLevelSPANavigation(r) {
				writeError(w, http.StatusForbidden, "forbidden: cross-origin request")
				return
			}
			if !s.requireLoopbackCSRF(r) {
				writeError(w, http.StatusForbidden, "csrf token required")
				return
			}
			if r.Method == http.MethodGet && !strings.HasPrefix(r.URL.Path, "/api/") {
				s.ensureSPABootCookie(w, r)
			}
			next.ServeHTTP(w, r)
			return
		}
		if s.hasRemoteAuthConfigured(r.Context()) {
			now := time.Now()
			clientIP := extractRemoteClientIP(r)
			if s.authLimiter.isLimited(clientIP, now) {
				w.Header().Set("Retry-After", "60")
				writeError(w, http.StatusTooManyRequests, "too many failed authentication attempts")
				return
			}
			if s.validBearerToken(r) {
				s.authLimiter.recordSuccess(clientIP)
				next.ServeHTTP(w, r)
				return
			}
			s.authLimiter.recordFailure(clientIP, now)
			w.Header().Set("WWW-Authenticate", `Bearer realm="litecode"`)
			writeError(w, http.StatusUnauthorized, "unauthorized: invalid or missing bearer token")
			return
		}
		writeError(w, http.StatusForbidden, "forbidden: non-local request")
	})
}

func isOperatorPermissionError(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "access denied") ||
		strings.Contains(lower, "operator") ||
		strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "must be root") ||
		strings.Contains(lower, "run as root") ||
		strings.Contains(lower, "sudo")
}

func operatorSetupCmd() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	username := strings.TrimSpace(os.Getenv("USER"))
	if u, err := user.Current(); err == nil && strings.TrimSpace(u.Username) != "" {
		username = strings.TrimSpace(u.Username)
	}
	if username == "" {
		username = "$USER"
	}
	return "sudo tailscale set --operator=" + username
}

func inspectTailscale(ctx context.Context, port int) TailscaleStatus {
	bin, err := exec.LookPath("tailscale")
	if err != nil {
		return TailscaleStatus{
			Installed:  false,
			NeedsSetup: "not_installed",
		}
	}

	tctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(tctx, bin, "status", "--json").Output()
	if err != nil {
		return TailscaleStatus{
			Installed:  true,
			Running:    false,
			NeedsSetup: "not_logged_in",
		}
	}

	var status struct {
		BackendState string `json:"BackendState"`
		Self         struct {
			DNSName string `json:"DNSName"`
		} `json:"Self"`
	}
	if err := json.Unmarshal(out, &status); err != nil {
		return TailscaleStatus{
			Installed:  true,
			Running:    false,
			NeedsSetup: "not_logged_in",
		}
	}
	if status.BackendState != "Running" {
		return TailscaleStatus{
			Installed:  true,
			Running:    false,
			NeedsSetup: "not_logged_in",
		}
	}

	dns := strings.TrimSuffix(strings.TrimSpace(status.Self.DNSName), ".")
	tsURL := ""
	if dns != "" {
		tsURL = "https://" + dns
	}

	serving := false
	if port > 0 {
		sctx, scancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer scancel()
		if serveOut, serr := exec.CommandContext(sctx, bin, "serve", "status", "--json").Output(); serr == nil {
			s := string(serveOut)
			portStr := strconv.Itoa(port)
			if strings.Contains(s, "127.0.0.1:"+portStr) || strings.Contains(s, "localhost:"+portStr) {
				serving = true
			}
		}
	}

	return TailscaleStatus{
		Installed: true,
		Running:   true,
		Serving:   serving,
		URL:       tsURL,
	}
}

// DetectTailscaleURL performs a best-effort lookup of this machine's Tailscale
// HTTPS MagicDNS URL (e.g. "https://my-host.tail1234.ts.net").
func DetectTailscaleURL(ctx context.Context) string {
	return inspectTailscale(ctx, 0).URL
}

// EnsureTailscaleServe attempts to expose LiteCode's local port via
// `tailscale serve --bg <port>` when remote auth is enabled and Tailscale is running.
func (s *Server) EnsureTailscaleServe(ctx context.Context) TailscaleStatus {
	s.remoteMu.RLock()
	port := s.listenPort
	enabled := s.remoteToken != ""
	s.remoteMu.RUnlock()

	st := inspectTailscale(ctx, port)
	if !st.Installed || !st.Running || port <= 0 || !enabled {
		if !st.Installed || !st.Running || !enabled {
			s.remoteMu.Lock()
			s.tailscaleErr = ""
			s.remoteMu.Unlock()
		}
		return st
	}
	if st.Serving {
		s.remoteMu.Lock()
		s.tailscaleErr = ""
		s.remoteMu.Unlock()
		return st
	}

	bin, err := exec.LookPath("tailscale")
	if err != nil {
		st.Installed = false
		st.NeedsSetup = "not_installed"
		return st
	}

	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(sctx, bin, "serve", "--bg", strconv.Itoa(port)).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		if len(msg) > 240 {
			msg = msg[:240]
		}
		s.remoteMu.Lock()
		s.tailscaleErr = msg
		s.remoteMu.Unlock()
		st.Error = msg
		if isOperatorPermissionError(msg) {
			st.NeedsSetup = "needs_operator"
			st.OperatorCmd = operatorSetupCmd()
		}
		return st
	}

	s.remoteMu.Lock()
	s.tailscaleErr = ""
	s.remoteMu.Unlock()
	st.Serving = true
	return st
}

func (s *Server) stopTailscaleServe(ctx context.Context) {
	s.remoteMu.RLock()
	port := s.listenPort
	s.remoteMu.RUnlock()
	if port <= 0 {
		return
	}
	st := inspectTailscale(ctx, port)
	if !st.Installed || !st.Running || !st.Serving {
		return
	}
	bin, err := exec.LookPath("tailscale")
	if err != nil {
		return
	}
	sctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_ = exec.CommandContext(sctx, bin, "serve", "--https=443", "off").Run()
	s.remoteMu.Lock()
	s.tailscaleErr = ""
	s.remoteMu.Unlock()
}

// EnsureRemotePairing returns the active remote pairing info, generating and
// persisting a new token in SQLite if none is configured yet.
func EnsureRemotePairing(ctx context.Context, store *db.Store, overrideToken, publicURL string) (RemotePairingInfo, error) {
	savedURL, _ := store.GetAppSetting(ctx, settingRemotePublicURL)
	if publicURL != "" {
		normalized, err := normalizeRemoteURL(publicURL)
		if err != nil {
			return RemotePairingInfo{}, err
		}
		if err := store.SetAppSetting(ctx, settingRemotePublicURL, normalized); err != nil {
			return RemotePairingInfo{}, err
		}
		savedURL = normalized
	}

	tsURL := DetectTailscaleURL(ctx)
	lanURL := DetectLANURL(27480)
	effectiveURL := savedURL
	if effectiveURL == "" {
		if lanURL != "" {
			effectiveURL = lanURL
		} else {
			effectiveURL = tsURL
		}
	}

	if tok := strings.TrimSpace(overrideToken); tok != "" {
		return RemotePairingInfo{
			Enabled:       true,
			Source:        "flag",
			URL:           effectiveURL,
			LANURL:        lanURL,
			LANAccessible: true,
			TailscaleURL:  tsURL,
			Token:         tok,
			QRPayload:     buildQRPayload(effectiveURL, tok),
		}, nil
	}

	tok, err := store.GetAppSetting(ctx, settingRemoteToken)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		return RemotePairingInfo{}, err
	}
	tok = strings.TrimSpace(tok)
	if tok == "" {
		tok, err = generateRemoteToken()
		if err != nil {
			return RemotePairingInfo{}, err
		}
		if err := store.SetAppSetting(ctx, settingRemoteToken, tok); err != nil {
			return RemotePairingInfo{}, err
		}
	}
	return RemotePairingInfo{
		Enabled:       true,
		Source:        "db",
		URL:           effectiveURL,
		LANURL:        lanURL,
		LANAccessible: true,
		TailscaleURL:  tsURL,
		Token:         tok,
		QRPayload:     buildQRPayload(effectiveURL, tok),
	}, nil
}

func (s *Server) buildPairingInfo(ctx context.Context) RemotePairingInfo {
	s.remoteMu.RLock()
	tok := s.remoteToken
	fromFlag := s.remoteFromFlag
	port := s.listenPort
	lanAccessible := s.lanAccessible
	lastErr := s.tailscaleErr
	s.remoteMu.RUnlock()

	savedURL, _ := s.store.GetAppSetting(ctx, settingRemotePublicURL)
	ts := inspectTailscale(ctx, port)
	if ts.Installed && ts.Running && !ts.Serving && lastErr != "" {
		ts.Error = lastErr
		if isOperatorPermissionError(lastErr) {
			ts.NeedsSetup = "needs_operator"
			ts.OperatorCmd = operatorSetupCmd()
		}
	}
	lanURL := DetectLANURL(port)
	effectiveURL := savedURL
	if effectiveURL == "" {
		switch {
		case ts.Serving && ts.URL != "":
			effectiveURL = ts.URL
		case lanAccessible && lanURL != "":
			effectiveURL = lanURL
		case ts.URL != "":
			effectiveURL = ts.URL
		default:
			effectiveURL = lanURL
		}
	}
	source := "none"
	if tok != "" {
		if fromFlag {
			source = "flag"
		} else {
			source = "db"
		}
	}
	return RemotePairingInfo{
		Enabled:       tok != "",
		Source:        source,
		URL:           effectiveURL,
		LANURL:        lanURL,
		LANAccessible: lanAccessible,
		TailscaleURL:  ts.URL,
		Tailscale:     &ts,
		Token:         tok,
		QRPayload:     buildQRPayload(effectiveURL, tok),
	}
}

func (s *Server) handleGetRemotePairing(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildPairingInfo(r.Context()))
}

func (s *Server) handleStartTailscaleServe(w http.ResponseWriter, r *http.Request) {
	_ = s.EnsureTailscaleServe(r.Context())
	writeJSON(w, http.StatusOK, s.buildPairingInfo(r.Context()))
}

func (s *Server) handleGenerateRemoteToken(w http.ResponseWriter, r *http.Request) {
	_, fromFlag := s.currentRemoteToken()
	if fromFlag {
		writeError(w, http.StatusConflict, "remote token is managed by -remote-token flag or LITECODE_REMOTE_TOKEN")
		return
	}

	var req struct {
		URL *string `json:"url"`
	}
	if r.Body != nil {
		if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	if req.URL != nil {
		normalized, err := normalizeRemoteURL(*req.URL)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if normalized == "" {
			if err := s.store.DeleteAppSetting(r.Context(), settingRemotePublicURL); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		} else if err := s.store.SetAppSetting(r.Context(), settingRemotePublicURL, normalized); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	tok, err := generateRemoteToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "generate token: "+err.Error())
		return
	}
	if err := s.store.SetAppSetting(r.Context(), settingRemoteToken, tok); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.remoteMu.Lock()
	s.remoteToken = tok
	s.remoteMu.Unlock()

	_ = s.EnsureTailscaleServe(r.Context())

	writeJSON(w, http.StatusOK, s.buildPairingInfo(r.Context()))
}

func (s *Server) handleDeleteRemoteToken(w http.ResponseWriter, r *http.Request) {
	_, fromFlag := s.currentRemoteToken()
	if fromFlag {
		writeError(w, http.StatusConflict, "remote token is managed by -remote-token flag or LITECODE_REMOTE_TOKEN")
		return
	}
	if err := s.store.DeleteAppSetting(r.Context(), settingRemoteToken); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.remoteMu.Lock()
	s.remoteToken = ""
	s.remoteMu.Unlock()

	s.stopTailscaleServe(r.Context())

	writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
}

type pairedDeviceView struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

func toPairedDeviceView(d db.PairedDevice) pairedDeviceView {
	return pairedDeviceView{
		ID:         d.ID,
		Name:       d.Name,
		LastSeenAt: d.LastSeenAt,
		ExpiresAt:  d.ExpiresAt,
		CreatedAt:  d.CreatedAt,
	}
}

func (s *Server) handleListPairedDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.store.ListPairedDevices(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]pairedDeviceView, 0, len(devices))
	for _, d := range devices {
		out = append(out, toPairedDeviceView(d))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreatePairedDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string `json:"name"`
		ExpiresDays int    `json:"expires_days"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Paired Device"
	}
	rawToken, err := generateRemoteToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var expiresAt *time.Time
	if req.ExpiresDays > 0 {
		t := time.Now().UTC().Add(time.Duration(req.ExpiresDays) * 24 * time.Hour)
		expiresAt = &t
	}
	dev, err := s.store.CreatePairedDevice(r.Context(), db.PairedDevice{
		ID:        newID(),
		Name:      name,
		TokenHash: hashRemoteToken(rawToken),
		ExpiresAt: expiresAt,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	info := s.buildPairingInfo(r.Context())
	writeJSON(w, http.StatusCreated, map[string]any{
		"device":     toPairedDeviceView(dev),
		"token":      rawToken,
		"qr_payload": buildQRPayload(info.URL, rawToken),
	})
}

func (s *Server) handleDeletePairedDevice(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.DeletePairedDevice(r.Context(), id); errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "paired device not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
