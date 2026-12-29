package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	bootCookieName       = "__lc_boot"
	csrfHeaderName       = "X-LiteCode-CSRF"
	localTokenHeaderName = "X-LiteCode-Local-Token"
	runtimeTokenFilename = "runtime.token"
)

func randomHex32() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// EnableLoopbackAuth activates opt-in CSRF + boot-cookie protection for
// loopback browser requests and writes a 0600 runtime.token file for local CLI
// callers in runtimeDir.
func (s *Server) EnableLoopbackAuth(runtimeDir string) error {
	runtimeDir = strings.TrimSpace(runtimeDir)
	if runtimeDir == "" {
		return errors.New("runtime directory is required")
	}
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return fmt.Errorf("create runtime directory: %w", err)
	}

	boot, err := randomHex32()
	if err != nil {
		return fmt.Errorf("generate boot secret: %w", err)
	}
	csrf, err := randomHex32()
	if err != nil {
		return fmt.Errorf("generate csrf token: %w", err)
	}
	localTok, err := randomHex32()
	if err != nil {
		return fmt.Errorf("generate local runtime token: %w", err)
	}

	tokenPath := filepath.Join(runtimeDir, runtimeTokenFilename)
	if err := writeSecretFileAtomic(tokenPath, localTok); err != nil {
		return fmt.Errorf("write runtime token: %w", err)
	}

	s.csrfMu.Lock()
	s.bootSecret = boot
	s.csrfToken = csrf
	s.localRuntimeToken = localTok
	s.loopbackAuthEnabled = true
	s.csrfMu.Unlock()
	return nil
}

func writeSecretFileAtomic(path, secret string) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".runtime.token.*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(secret); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *Server) ensureBootAndCSRFSecrets() (boot string, csrf string) {
	s.csrfMu.RLock()
	boot = s.bootSecret
	csrf = s.csrfToken
	s.csrfMu.RUnlock()
	if boot != "" && csrf != "" {
		return boot, csrf
	}

	s.csrfMu.Lock()
	defer s.csrfMu.Unlock()
	if s.bootSecret == "" {
		if v, err := randomHex32(); err == nil {
			s.bootSecret = v
		}
	}
	if s.csrfToken == "" {
		if v, err := randomHex32(); err == nil {
			s.csrfToken = v
		}
	}
	return s.bootSecret, s.csrfToken
}

func setBootCookie(w http.ResponseWriter, bootSecret string) {
	if bootSecret == "" {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     bootCookieName,
		Value:    bootSecret,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) ensureSPABootCookie(w http.ResponseWriter, r *http.Request) {
	s.csrfMu.RLock()
	enabled := s.loopbackAuthEnabled
	boot := s.bootSecret
	s.csrfMu.RUnlock()
	if !enabled || boot == "" {
		return
	}
	if c, err := r.Cookie(bootCookieName); err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(boot)) == 1 {
		return
	}
	setBootCookie(w, boot)
}

func (s *Server) handleGetCSRF(w http.ResponseWriter, _ *http.Request) {
	boot, csrf := s.ensureBootAndCSRFSecrets()
	setBootCookie(w, boot)
	writeJSON(w, http.StatusOK, map[string]string{"csrf_token": csrf})
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func (s *Server) requireLoopbackCSRF(r *http.Request) bool {
	s.csrfMu.RLock()
	enabled := s.loopbackAuthEnabled
	boot := s.bootSecret
	csrf := s.csrfToken
	localTok := s.localRuntimeToken
	s.csrfMu.RUnlock()

	if !enabled {
		return true
	}
	if !isMutatingMethod(r.Method) || !strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api/mcp/litecode" {
		return true
	}
	if s.validBearerToken(r) {
		return true
	}
	if gotLocal := strings.TrimSpace(r.Header.Get(localTokenHeaderName)); gotLocal != "" && localTok != "" {
		if subtle.ConstantTimeCompare([]byte(gotLocal), []byte(localTok)) == 1 {
			return true
		}
	}
	c, err := r.Cookie(bootCookieName)
	gotCSRF := strings.TrimSpace(r.Header.Get(csrfHeaderName))
	if err == nil && boot != "" && csrf != "" && gotCSRF != "" {
		if subtle.ConstantTimeCompare([]byte(c.Value), []byte(boot)) == 1 &&
			subtle.ConstantTimeCompare([]byte(gotCSRF), []byte(csrf)) == 1 {
			return true
		}
	}
	return false
}
