package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"litecode/internal/db"
)

const (
	settingActiveRemoteHostID = "_active_remote_host_id"
	defaultSSHPort            = 22
	defaultRemoteHTTPPort     = 27480
	maxSSHOutputBytes         = 64 * 1024
	maxSSHStderrBytes         = 8 * 1024
	maxSSHWriteBytes          = 512 * 1024
	defaultSSHExecTimeout     = 30 * time.Second
	maxSSHExecTimeout         = 120 * time.Second
	sshTestTimeout            = 8 * time.Second
	sshTunnelWaitTimeout      = 10 * time.Second
	sshBootstrapTimeout       = 60 * time.Second
)

type limitedBuffer struct {
	mu        sync.Mutex
	max       int
	buf       []byte
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if len(b.buf) < b.max {
		rem := b.max - len(b.buf)
		if len(p) > rem {
			p = p[:rem]
			b.truncated = true
		}
		b.buf = append(b.buf, p...)
	} else if len(p) > 0 {
		b.truncated = true
	}
	return n, nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

func (b *limitedBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func hasControlOrSpace(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

func validateRemoteHost(h *db.RemoteHost) error {
	h.Name = strings.TrimSpace(h.Name)
	h.Host = strings.TrimSpace(h.Host)
	h.User = strings.TrimSpace(h.User)
	h.IdentityFile = strings.TrimSpace(h.IdentityFile)

	if h.Name == "" || hasControl(h.Name) {
		return errors.New("valid name is required")
	}
	if h.Host == "" || hasControlOrSpace(h.Host) || strings.HasPrefix(h.Host, "-") {
		return errors.New("valid host is required")
	}
	if h.User != "" && (hasControlOrSpace(h.User) || strings.HasPrefix(h.User, "-")) {
		return errors.New("invalid ssh user")
	}
	if h.IdentityFile != "" && (hasControl(h.IdentityFile) || strings.HasPrefix(h.IdentityFile, "-")) {
		return errors.New("invalid identity file path")
	}
	if h.Port == 0 {
		h.Port = defaultSSHPort
	}
	if h.Port < 1 || h.Port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	if h.RemotePort == 0 {
		h.RemotePort = defaultRemoteHTTPPort
	}
	if h.RemotePort < 1 || h.RemotePort > 65535 {
		return errors.New("remote_port must be between 1 and 65535")
	}
	return nil
}

func sshDestination(h db.RemoteHost) string {
	if h.User != "" {
		return h.User + "@" + h.Host
	}
	return h.Host
}

func buildSSHBaseArgs(h db.RemoteHost) ([]string, error) {
	if err := validateRemoteHost(&h); err != nil {
		return nil, err
	}
	args := []string{
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=8",
		"-o", "StrictHostKeyChecking=accept-new",
	}
	if h.Port != defaultSSHPort {
		args = append(args, "-p", strconv.Itoa(h.Port))
	}
	if h.IdentityFile != "" {
		args = append(args, "-i", h.IdentityFile)
	}
	args = append(args, "--", sshDestination(h))
	return args, nil
}

func buildSSHTunnelArgs(h db.RemoteHost, localPort int) ([]string, error) {
	if err := validateRemoteHost(&h); err != nil {
		return nil, err
	}
	args := []string{
		"-N",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=8",
		"-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"-o", "StrictHostKeyChecking=accept-new",
		"-L", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", localPort, h.RemotePort),
	}
	if h.Port != defaultSSHPort {
		args = append(args, "-p", strconv.Itoa(h.Port))
	}
	if h.IdentityFile != "" {
		args = append(args, "-i", h.IdentityFile)
	}
	args = append(args, "--", sshDestination(h))
	return args, nil
}

type sshExecResult struct {
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr,omitempty"`
	ExitCode  int    `json:"exit_code"`
	Truncated bool   `json:"truncated,omitempty"`
}

func execSSHCommand(ctx context.Context, h db.RemoteHost, remoteCmd string, stdin io.Reader) (sshExecResult, error) {
	sshBin, err := exec.LookPath("ssh")
	if err != nil {
		return sshExecResult{}, errors.New("ssh client not found in PATH")
	}
	args, err := buildSSHBaseArgs(h)
	if err != nil {
		return sshExecResult{}, err
	}
	args = append(args, remoteCmd)

	cmd := exec.CommandContext(ctx, sshBin, args...)
	stdout := &limitedBuffer{max: maxSSHOutputBytes}
	stderr := &limitedBuffer{max: maxSSHStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if stdin != nil {
		cmd.Stdin = stdin
	}

	runErr := cmd.Run()
	res := sshExecResult{
		Stdout:    stdout.String(),
		Stderr:    strings.TrimSpace(stderr.String()),
		Truncated: stdout.Truncated() || stderr.Truncated(),
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
			return res, nil
		}
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		return res, runErr
	}
	return res, nil
}

func newRemoteHostID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "ssh_" + hex.EncodeToString(b[:])
}

func generateRemoteBearerToken() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func allocateLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

type remoteTunnel struct {
	hostID     string
	localPort  int
	remotePort int
	cmd        *exec.Cmd
	done       chan struct{}
	stderr     *limitedBuffer
	token      string
}

func (t *remoteTunnel) alive() bool {
	select {
	case <-t.done:
		return false
	default:
		return true
	}
}

func (t *remoteTunnel) stop() {
	if t.cmd != nil && t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
	select {
	case <-t.done:
	case <-time.After(2 * time.Second):
	}
}

type remoteTunnelManager struct {
	mu      sync.Mutex
	tunnels map[string]*remoteTunnel
}

func newRemoteTunnelManager() *remoteTunnelManager {
	return &remoteTunnelManager{tunnels: make(map[string]*remoteTunnel)}
}

func (m *remoteTunnelManager) closeAll() {
	m.mu.Lock()
	list := make([]*remoteTunnel, 0, len(m.tunnels))
	for id, t := range m.tunnels {
		list = append(list, t)
		delete(m.tunnels, id)
	}
	m.mu.Unlock()
	for _, t := range list {
		t.stop()
	}
}

func (m *remoteTunnelManager) get(hostID string) (*remoteTunnel, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tunnels[hostID]
	if !ok {
		return nil, false
	}
	if !t.alive() {
		delete(m.tunnels, hostID)
		return nil, false
	}
	return t, true
}

func (m *remoteTunnelManager) isConnected(hostID string) bool {
	_, ok := m.get(hostID)
	return ok
}

func (m *remoteTunnelManager) disconnect(hostID string) {
	m.mu.Lock()
	t, ok := m.tunnels[hostID]
	delete(m.tunnels, hostID)
	m.mu.Unlock()
	if ok {
		t.stop()
	}
}

func (m *remoteTunnelManager) connect(ctx context.Context, h db.RemoteHost) (*remoteTunnel, error) {
	if existing, ok := m.get(h.ID); ok && existing.remotePort == h.RemotePort {
		existing.token = h.RemoteToken
		return existing, nil
	}

	sshBin, err := exec.LookPath("ssh")
	if err != nil {
		return nil, errors.New("ssh client not found in PATH")
	}
	localPort, err := allocateLoopbackPort()
	if err != nil {
		return nil, fmt.Errorf("allocate local tunnel port: %w", err)
	}
	args, err := buildSSHTunnelArgs(h, localPort)
	if err != nil {
		return nil, err
	}

	stderr := &limitedBuffer{max: maxSSHStderrBytes}
	cmd := exec.Command(sshBin, args...)
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ssh tunnel: %w", err)
	}

	t := &remoteTunnel{
		hostID:     h.ID,
		localPort:  localPort,
		remotePort: h.RemotePort,
		cmd:        cmd,
		done:       make(chan struct{}),
		stderr:     stderr,
		token:      h.RemoteToken,
	}
	go func() {
		_ = cmd.Wait()
		close(t.done)
	}()

	waitCtx, cancel := context.WithTimeout(ctx, sshTunnelWaitTimeout)
	defer cancel()
	addr := fmt.Sprintf("127.0.0.1:%d", localPort)
	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()

	for {
		if !t.alive() {
			msg := strings.TrimSpace(t.stderr.String())
			if msg == "" {
				msg = "ssh tunnel exited unexpectedly"
			}
			return nil, errors.New(msg)
		}
		conn, dialErr := net.DialTimeout("tcp", addr, 250*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			break
		}
		select {
		case <-waitCtx.Done():
			t.stop()
			msg := strings.TrimSpace(t.stderr.String())
			if msg != "" {
				return nil, fmt.Errorf("ssh tunnel timed out: %s", msg)
			}
			return nil, fmt.Errorf("ssh tunnel timed out: %w", waitCtx.Err())
		case <-ticker.C:
		}
	}

	m.mu.Lock()
	if prev, ok := m.tunnels[h.ID]; ok {
		prev.stop()
	}
	m.tunnels[h.ID] = t
	m.mu.Unlock()
	return t, nil
}

func (s *Server) activeRemoteHostID(ctx context.Context) string {
	if s.store == nil {
		return ""
	}
	id, err := s.store.GetAppSetting(ctx, settingActiveRemoteHostID)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(id)
}

func (s *Server) activeRemoteHost(ctx context.Context) (db.RemoteHost, bool) {
	id := s.activeRemoteHostID(ctx)
	if id == "" || s.store == nil {
		return db.RemoteHost{}, false
	}
	h, err := s.store.GetRemoteHost(ctx, id)
	if err != nil {
		return db.RemoteHost{}, false
	}
	return h, true
}

func (s *Server) resolveRemoteHost(ctx context.Context, hostRef string) (db.RemoteHost, error) {
	hostRef = strings.TrimSpace(hostRef)
	if hostRef == "" {
		if h, ok := s.activeRemoteHost(ctx); ok {
			return h, nil
		}
		return db.RemoteHost{}, errors.New("no active SSH host selected; pass host_id or select an SSH host in LiteCode")
	}
	if h, err := s.store.GetRemoteHost(ctx, hostRef); err == nil {
		return h, nil
	}
	hosts, err := s.store.ListRemoteHosts(ctx)
	if err != nil {
		return db.RemoteHost{}, err
	}
	for _, h := range hosts {
		if strings.EqualFold(h.Name, hostRef) || strings.EqualFold(h.Host, hostRef) {
			return h, nil
		}
	}
	return db.RemoteHost{}, fmt.Errorf("SSH host %q not found", hostRef)
}

// buildActiveSSHContextPrefix is intentionally empty in T3 remote-daemon mode
// because switching to an SSH environment proxies sessions directly to the
// remote LiteCode server where the agent runs natively.
func (s *Server) buildActiveSSHContextPrefix(_ context.Context) string {
	return ""
}

// RemoteHostView is the JSON payload returned for a saved SSH environment.
type RemoteHostView struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Host         string    `json:"host"`
	Port         int       `json:"port"`
	User         string    `json:"user"`
	IdentityFile string    `json:"identity_file"`
	RemotePort   int       `json:"remote_port"`
	HasToken     bool      `json:"has_token"`
	Connected    bool      `json:"connected"`
	Active       bool      `json:"active"`
	CreatedAt    time.Time `json:"created_at"`
}

func (s *Server) toRemoteHostView(h db.RemoteHost, activeID string) RemoteHostView {
	connected := false
	if s.remoteTunnels != nil {
		connected = s.remoteTunnels.isConnected(h.ID)
	}
	return RemoteHostView{
		ID:           h.ID,
		Name:         h.Name,
		Host:         h.Host,
		Port:         h.Port,
		User:         h.User,
		IdentityFile: h.IdentityFile,
		RemotePort:   h.RemotePort,
		HasToken:     h.RemoteToken != "",
		Connected:    connected,
		Active:       activeID != "" && h.ID == activeID,
		CreatedAt:    h.CreatedAt,
	}
}

func toRemoteHostView(h db.RemoteHost, activeID string) RemoteHostView {
	return RemoteHostView{
		ID:           h.ID,
		Name:         h.Name,
		Host:         h.Host,
		Port:         h.Port,
		User:         h.User,
		IdentityFile: h.IdentityFile,
		RemotePort:   h.RemotePort,
		HasToken:     h.RemoteToken != "",
		Active:       activeID != "" && h.ID == activeID,
		CreatedAt:    h.CreatedAt,
	}
}

type remoteHostRequest struct {
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	User         string `json:"user"`
	IdentityFile string `json:"identity_file"`
	RemotePort   int    `json:"remote_port"`
	RemoteToken  string `json:"remote_token"`
}

func (s *Server) handleListRemoteHosts(w http.ResponseWriter, r *http.Request) {
	hosts, err := s.store.ListRemoteHosts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	activeID := s.activeRemoteHostID(r.Context())
	out := make([]RemoteHostView, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, s.toRemoteHostView(h, activeID))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateRemoteHost(w http.ResponseWriter, r *http.Request) {
	var req remoteHostRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	h := db.RemoteHost{
		ID:           newRemoteHostID(),
		Name:         req.Name,
		Host:         req.Host,
		Port:         req.Port,
		User:         req.User,
		IdentityFile: req.IdentityFile,
		RemotePort:   req.RemotePort,
		RemoteToken:  strings.TrimSpace(req.RemoteToken),
	}
	if err := validateRemoteHost(&h); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.store.CreateRemoteHost(r.Context(), h)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, s.toRemoteHostView(created, s.activeRemoteHostID(r.Context())))
}

func (s *Server) handleUpdateRemoteHost(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, err := s.store.GetRemoteHost(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "remote host not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var req remoteHostRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	token := existing.RemoteToken
	if strings.TrimSpace(req.RemoteToken) != "" {
		token = strings.TrimSpace(req.RemoteToken)
	}
	remotePort := req.RemotePort
	if remotePort == 0 {
		remotePort = existing.RemotePort
	}
	next := db.RemoteHost{
		ID:           existing.ID,
		Name:         req.Name,
		Host:         req.Host,
		Port:         req.Port,
		User:         req.User,
		IdentityFile: req.IdentityFile,
		RemotePort:   remotePort,
		RemoteToken:  token,
	}
	if err := validateRemoteHost(&next); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.store.UpdateRemoteHost(r.Context(), next)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.toRemoteHostView(updated, s.activeRemoteHostID(r.Context())))
}

func (s *Server) handleDeleteRemoteHost(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if s.remoteTunnels != nil {
		s.remoteTunnels.disconnect(id)
	}
	if err := s.store.DeleteRemoteHost(r.Context(), id); errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "remote host not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.activeRemoteHostID(r.Context()) == id {
		_ = s.store.SetAppSetting(r.Context(), settingActiveRemoteHostID, "")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetActiveRemoteHost(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"host_id": s.activeRemoteHostID(r.Context()),
	})
}

func (s *Server) handleSetActiveRemoteHost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		HostID string `json:"host_id"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := strings.TrimSpace(req.HostID)
	if id != "" {
		if _, err := s.store.GetRemoteHost(r.Context(), id); errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "remote host not found")
			return
		} else if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := s.store.SetAppSetting(r.Context(), settingActiveRemoteHostID, id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"host_id": id,
	})
}

func probeRemoteHealth(ctx context.Context, localPort int, token string) (bool, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/api/health", localPort), nil)
	if err != nil {
		return false, err.Error()
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return false, "remote LiteCode rejected token (401)"
	}
	if resp.StatusCode >= 400 {
		return false, fmt.Sprintf("remote LiteCode health returned HTTP %d", resp.StatusCode)
	}
	return true, ""
}

func (s *Server) handleTestRemoteHost(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	h, err := s.store.GetRemoteHost(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "remote host not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), sshTestTimeout)
	defer cancel()
	res, err := execSSHCommand(ctx, h, "uname -sm; (command -v litecode || [ -x \"$HOME/.litecode/bin/litecode\" ] && echo \"$HOME/.litecode/bin/litecode\") 2>/dev/null || true", nil)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if res.ExitCode != 0 {
		msg := res.Stderr
		if msg == "" {
			msg = fmt.Sprintf("ssh exited with code %d", res.ExitCode)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": msg})
		return
	}
	lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
	system := ""
	binPath := ""
	if len(lines) > 0 {
		system = strings.TrimSpace(lines[0])
	}
	if len(lines) > 1 {
		binPath = strings.TrimSpace(lines[1])
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"system":      system,
		"binary_path": binPath,
		"connected":   s.remoteTunnels != nil && s.remoteTunnels.isConnected(h.ID),
	})
}

func (s *Server) handleConnectRemoteHost(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	h, err := s.store.GetRemoteHost(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "remote host not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	t, err := s.remoteTunnels.connect(r.Context(), h)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	healthy, healthErr := probeRemoteHealth(r.Context(), t.localPort, h.RemoteToken)
	bootstrapped := false
	if !healthy {
		s.remoteTunnels.disconnect(h.ID)
		// T3-style auto-bootstrap: start or restart the remote daemon with our
		// stored port & bearer token, uploading the binary if OS/arch matches.
		var status string
		var code int
		h, status, code, err = s.bootstrapRemoteHost(r.Context(), h, true)
		if err != nil {
			if code == 0 {
				code = http.StatusBadGateway
			}
			writeError(w, code, fmt.Sprintf("auto-start remote LiteCode failed (previous health: %s): %v", healthErr, err))
			return
		}
		bootstrapped = status != ""
		t, err = s.remoteTunnels.connect(r.Context(), h)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		healthy, healthErr = probeRemoteHealth(r.Context(), t.localPort, h.RemoteToken)
		if !healthy {
			s.remoteTunnels.disconnect(h.ID)
			writeError(w, http.StatusBadGateway, fmt.Sprintf("SSH tunnel opened, but remote LiteCode server on 127.0.0.1:%d is not ready: %s", h.RemotePort, healthErr))
			return
		}
	}
	_ = s.store.SetAppSetting(r.Context(), settingActiveRemoteHostID, h.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"connected":    true,
		"bootstrapped": bootstrapped,
		"local_port":   t.localPort,
		"host":         s.toRemoteHostView(h, h.ID),
	})
}

func (s *Server) handleDisconnectRemoteHost(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if s.remoteTunnels != nil {
		s.remoteTunnels.disconnect(id)
	}
	if s.activeRemoteHostID(r.Context()) == id {
		_ = s.store.SetAppSetting(r.Context(), settingActiveRemoteHostID, "")
	}
	writeJSON(w, http.StatusOK, map[string]any{"connected": false})
}

func normalizeRemoteOSArch(unameSM string) (goos, goarch string) {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(unameSM)))
	if len(fields) < 2 {
		return "", ""
	}
	switch fields[0] {
	case "linux":
		goos = "linux"
	case "darwin":
		goos = "darwin"
	}
	switch fields[1] {
	case "x86_64", "amd64":
		goarch = "amd64"
	case "aarch64", "arm64":
		goarch = "arm64"
	}
	return goos, goarch
}

func uploadSelfBinaryToRemote(ctx context.Context, h db.RemoteHost, remoteOSArch string) (string, error) {
	rOS, rArch := normalizeRemoteOSArch(remoteOSArch)
	if rOS == "" || rArch == "" {
		return "", fmt.Errorf("unsupported remote platform %q; install litecode manually at ~/.litecode/bin/litecode", remoteOSArch)
	}
	if rOS != runtime.GOOS || rArch != runtime.GOARCH {
		return "", fmt.Errorf("remote platform %s/%s differs from local %s/%s; install matching litecode binary at ~/.litecode/bin/litecode", rOS, rArch, runtime.GOOS, runtime.GOARCH)
	}
	exePath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("resolve local binary: %w", err)
	}
	f, err := os.Open(exePath)
	if err != nil {
		return "", fmt.Errorf("open local binary: %w", err)
	}
	defer f.Close()

	installCmd := `mkdir -p "$HOME/.litecode/bin" && TMP="$HOME/.litecode/bin/litecode.tmp.$$" && cat > "$TMP" && chmod +x "$TMP" && mv -f "$TMP" "$HOME/.litecode/bin/litecode" && echo "$HOME/.litecode/bin/litecode"`
	res, err := execSSHCommand(ctx, h, "sh -c "+shellSingleQuote(installCmd), f)
	if err != nil {
		return "", fmt.Errorf("upload binary over SSH: %w", err)
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr + "\n" + res.Stdout)
		if msg == "" {
			msg = fmt.Sprintf("upload exited with code %d", res.ExitCode)
		}
		return "", fmt.Errorf("upload binary failed: %s", msg)
	}
	return strings.TrimSpace(res.Stdout), nil
}

func (s *Server) bootstrapRemoteHost(ctx context.Context, h db.RemoteHost, forceRestart bool) (db.RemoteHost, string, int, error) {
	// Ensure a persistent bearer token is stored before starting the remote daemon.
	if h.RemoteToken == "" {
		h.RemoteToken = generateRemoteBearerToken()
		var err error
		h, err = s.store.UpdateRemoteHost(ctx, h)
		if err != nil {
			return h, "", http.StatusInternalServerError, fmt.Errorf("save remote token: %v", err)
		}
	}

	bctx, cancel := context.WithTimeout(ctx, sshBootstrapTimeout)
	defer cancel()

	// Locate the remote binary and check platform. If missing and OS/arch matches local,
	// auto-upload our own binary atomically over SSH stdin.
	probeRes, err := execSSHCommand(bctx, h, `uname -sm; if command -v litecode >/dev/null 2>&1; then command -v litecode; elif [ -x "$HOME/.litecode/bin/litecode" ]; then echo "$HOME/.litecode/bin/litecode"; fi`, nil)
	if err != nil {
		return h, "", http.StatusBadGateway, err
	}
	if probeRes.ExitCode != 0 {
		msg := strings.TrimSpace(probeRes.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("ssh probe exited with code %d", probeRes.ExitCode)
		}
		return h, "", http.StatusBadGateway, errors.New(msg)
	}
	lines := strings.Split(strings.TrimSpace(probeRes.Stdout), "\n")
	remotePlatform := ""
	binPath := ""
	if len(lines) > 0 {
		remotePlatform = strings.TrimSpace(lines[0])
	}
	if len(lines) > 1 {
		binPath = strings.TrimSpace(lines[1])
	}
	if binPath == "" {
		binPath, err = uploadSelfBinaryToRemote(bctx, h, remotePlatform)
		if err != nil {
			return h, "", http.StatusPreconditionFailed, err
		}
	}

	restartFlag := 0
	if forceRestart {
		restartFlag = 1
	}

	// Launch LiteCode bound strictly to 127.0.0.1:<port>.
	// The bearer token is passed via stdin into a temp env assignment so it never appears in ps args.
	script := fmt.Sprintf(`set -e
mkdir -p "$HOME/.litecode/bin"
BIN=%s
PORT=%d
FORCE_RESTART=%d
read -r TOK
if [ -f "$HOME/.litecode/server.pid" ]; then
  OLD_PID="$(cat "$HOME/.litecode/server.pid" 2>/dev/null || true)"
  if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
    if [ "$FORCE_RESTART" -eq 0 ]; then
      echo "ALREADY_RUNNING:$OLD_PID:$BIN"
      exit 0
    fi
    kill "$OLD_PID" 2>/dev/null || true
    for _ in 1 2 3 4 5 6 7 8 9 10; do
      kill -0 "$OLD_PID" 2>/dev/null || break
      sleep 0.2
    done
    kill -9 "$OLD_PID" 2>/dev/null || true
  fi
fi
export LITECODE_REMOTE_TOKEN="$TOK"
nohup "$BIN" -addr "127.0.0.1:$PORT" -keep-alive </dev/null >>"$HOME/.litecode/server.log" 2>&1 &
NEW_PID=$!
echo "$NEW_PID" > "$HOME/.litecode/server.pid"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  if ! kill -0 "$NEW_PID" 2>/dev/null; then
    echo "FAILED_START"
    tail -n 15 "$HOME/.litecode/server.log" 2>/dev/null || true
    exit 13
  fi
  sleep 0.25
done
echo "STARTED:$NEW_PID:$BIN"
`, shellSingleQuote(binPath), h.RemotePort, restartFlag)

	// Pass script cleanly using sh -c so stdin carries only the secret token.
	res, err := execSSHCommand(bctx, h, "sh -c "+shellSingleQuote(script), strings.NewReader(h.RemoteToken+"\n"))
	if err != nil {
		return h, "", http.StatusBadGateway, err
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr + "\n" + res.Stdout)
		if msg == "" {
			msg = fmt.Sprintf("bootstrap exited with code %d", res.ExitCode)
		}
		return h, "", http.StatusBadGateway, errors.New(msg)
	}
	return h, strings.TrimSpace(res.Stdout), http.StatusOK, nil
}

func (s *Server) handleBootstrapRemoteHost(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	h, err := s.store.GetRemoteHost(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "remote host not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	h, status, code, err := s.bootstrapRemoteHost(r.Context(), h, r.URL.Query().Get("restart") == "1")
	if err != nil {
		if code == 0 {
			code = http.StatusBadGateway
		}
		writeError(w, code, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"status": status,
		"host":   s.toRemoteHostView(h, s.activeRemoteHostID(r.Context())),
	})
}

func (s *Server) handleListRemoteDirs(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	h, err := s.store.GetRemoteHost(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "remote host not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	reqPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if hasControl(reqPath) {
		writeError(w, http.StatusBadRequest, "invalid path")
		return
	}
	dirExpr := `"$HOME"`
	switch {
	case reqPath == "" || reqPath == "~":
		dirExpr = `"$HOME"`
	case strings.HasPrefix(reqPath, "~/"):
		dirExpr = `"$HOME/"` + shellSingleQuote(strings.TrimPrefix(reqPath, "~/"))
	default:
		dirExpr = shellSingleQuote(reqPath)
	}
	showHidden := "0"
	if r.URL.Query().Get("hidden") == "1" {
		showHidden = "1"
	}
	script := fmt.Sprintf(`DIR=%s
SHOW_HIDDEN=%s
CDPATH= cd -- "$DIR" 2>/dev/null || { echo "NOT_FOUND"; exit 2; }
pwd
HIDDEN=0
for e in .[!.]* ..?*; do
  [ -d "$e" ] && HIDDEN=$((HIDDEN + 1))
done
printf '%%d\n' "$HIDDEN"
i=0
for e in *; do
  [ -d "$e" ] || continue
  printf '%%s\n' "$e"
  i=$((i + 1))
  [ "$i" -ge 200 ] && break
done
if [ "$SHOW_HIDDEN" = 1 ]; then
  for e in .[!.]* ..?*; do
    [ -d "$e" ] || continue
    printf '%%s\n' "$e"
    i=$((i + 1))
    [ "$i" -ge 200 ] && break
  done
fi
`, dirExpr, showHidden)

	ctx, cancel := context.WithTimeout(r.Context(), sshTestTimeout)
	defer cancel()
	res, err := execSSHCommand(ctx, h, "sh -c "+shellSingleQuote(script), nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if res.ExitCode != 0 {
		target := reqPath
		if target == "" {
			target = "$HOME"
		}
		writeError(w, http.StatusBadRequest, fmt.Sprintf("cannot list remote directory %q", target))
		return
	}
	lines := strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n")
	cwd := "/"
	hiddenCount := 0
	dirs := make([]string, 0, len(lines))
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if i == 0 {
			if line != "" {
				cwd = line
			}
			continue
		}
		if i == 1 {
			if n, convErr := strconv.Atoi(line); convErr == nil && n > 0 {
				hiddenCount = n
			}
			continue
		}
		if line == "" || line == "." || line == ".." {
			continue
		}
		dirs = append(dirs, line)
	}
	parent := path.Dir(cwd)
	writeJSON(w, http.StatusOK, map[string]any{
		"path":         cwd,
		"parent":       parent,
		"dirs":         dirs,
		"hidden_count": hiddenCount,
	})
}

func newRemoteReverseProxy(target *url.URL, targetPath, token string) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = targetPath
			pr.Out.URL.RawPath = ""
			pr.Out.Host = target.Host
			// Never forward proxy headers: the remote daemon binds to 127.0.0.1 behind
			// an SSH tunnel, and its loopback guard rejects X-Forwarded-* / Forwarded.
			pr.Out.Header.Del("X-Forwarded-For")
			pr.Out.Header.Del("X-Forwarded-Host")
			pr.Out.Header.Del("Forwarded")
			pr.Out.Header.Del("Origin")
			pr.Out.Header.Del("Sec-Fetch-Site")
			if token != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+token)
			}
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, proxyErr error) {
			writeError(rw, http.StatusBadGateway, fmt.Sprintf("remote proxy error: %v", proxyErr))
		},
	}
}

func (s *Server) handleProxyRemoteHost(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	h, err := s.store.GetRemoteHost(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "remote host not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	t, err := s.remoteTunnels.connect(r.Context(), h)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	prefix := "/api/remote/hosts/" + id + "/proxy"
	targetPath := strings.TrimPrefix(r.URL.Path, prefix)
	if targetPath == "" {
		targetPath = "/"
	}
	if !strings.HasPrefix(targetPath, "/") {
		targetPath = "/" + targetPath
	}

	if websocket.IsWebSocketUpgrade(r) {
		s.proxyRemoteWebSocket(w, r, t.localPort, h.RemoteToken, targetPath)
		return
	}

	target := &url.URL{
		Scheme: "http",
		Host:   fmt.Sprintf("127.0.0.1:%d", t.localPort),
	}
	newRemoteReverseProxy(target, targetPath, h.RemoteToken).ServeHTTP(w, r)
}

func (s *Server) proxyRemoteWebSocket(w http.ResponseWriter, r *http.Request, localPort int, token string, targetPath string) {
	u := url.URL{
		Scheme:   "ws",
		Host:     fmt.Sprintf("127.0.0.1:%d", localPort),
		Path:     targetPath,
		RawQuery: r.URL.RawQuery,
	}
	hdr := http.Header{}
	if token != "" {
		hdr.Set("Authorization", "Bearer "+token)
	}
	upstream, resp, err := websocket.DefaultDialer.DialContext(r.Context(), u.String(), hdr)
	if err != nil {
		status := http.StatusBadGateway
		if resp != nil && resp.StatusCode >= 400 {
			status = resp.StatusCode
		}
		writeError(w, status, fmt.Sprintf("remote websocket dial failed: %v", err))
		return
	}
	defer upstream.Close()

	client, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer client.Close()

	done := make(chan struct{}, 2)
	pipe := func(dst, src *websocket.Conn) {
		defer func() { done <- struct{}{} }()
		for {
			mt, msg, err := src.ReadMessage()
			if err != nil {
				return
			}
			if err := dst.WriteMessage(mt, msg); err != nil {
				return
			}
		}
	}
	go pipe(client, upstream)
	go pipe(upstream, client)
	<-done
}
