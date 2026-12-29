package db

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	encPrefix     = "enc:v1:"
	masterKeySize = 32
)

// SecretBox provides AES-256-GCM authenticated encryption for secrets stored at rest.
type SecretBox struct {
	aead cipher.AEAD
}

// NewSecretBox constructs a SecretBox from a 32-byte AES-256 key.
func NewSecretBox(key []byte) (*SecretBox, error) {
	if len(key) != masterKeySize {
		return nil, fmt.Errorf("invalid master key length: got %d, want %d", len(key), masterKeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return &SecretBox{aead: aead}, nil
}

// LoadOrCreateSecretBox loads the 32-byte master key alongside dbPath or creates
// one atomically with 0600 permissions. For ":memory:", an ephemeral key is used.
func LoadOrCreateSecretBox(dbPath string) (*SecretBox, error) {
	if dbPath == "" || dbPath == ":memory:" {
		key := make([]byte, masterKeySize)
		if _, err := io.ReadFull(rand.Reader, key); err != nil {
			return nil, fmt.Errorf("generate ephemeral master key: %w", err)
		}
		return NewSecretBox(key)
	}

	dir := filepath.Dir(dbPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create key directory: %w", err)
		}
		_ = os.Chmod(dir, 0o700)
	}

	keyPath := filepath.Join(dir, "master.key")
	if key, err := os.ReadFile(keyPath); err == nil {
		_ = os.Chmod(keyPath, 0o600)
		return NewSecretBox(key)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read master key: %w", err)
	}

	key := make([]byte, masterKeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}

	if err := writeKeyAtomically(dir, keyPath, key); err != nil {
		return nil, err
	}
	return NewSecretBox(key)
}

func writeKeyAtomically(dir, keyPath string, key []byte) error {
	tmp, err := os.CreateTemp(dir, "master.key.*.tmp")
	if err != nil {
		return fmt.Errorf("create temp master key: %w", err)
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
		return fmt.Errorf("chmod temp master key: %w", err)
	}
	if _, err := tmp.Write(key); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp master key: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp master key: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp master key: %w", err)
	}
	if err := os.Rename(tmpPath, keyPath); err != nil {
		return fmt.Errorf("rename master key: %w", err)
	}
	cleanup = false
	return nil
}

// Encrypt encrypts plaintext with AES-256-GCM and returns an "enc:v1:" prefixed string.
// Empty strings and already-encrypted values are returned unchanged.
func (s *SecretBox) Encrypt(plaintext string) (string, error) {
	if plaintext == "" || strings.HasPrefix(plaintext, encPrefix) {
		return plaintext, nil
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	sealed := s.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return encPrefix + base64.RawStdEncoding.EncodeToString(sealed), nil
}

// Decrypt decrypts an "enc:v1:" prefixed string. Empty strings and legacy
// plaintext values without the prefix are returned as-is.
func (s *SecretBox) Decrypt(stored string) (string, error) {
	if stored == "" || !strings.HasPrefix(stored, encPrefix) {
		return stored, nil
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(stored, encPrefix))
	if err != nil {
		return "", fmt.Errorf("decode encrypted value: %w", err)
	}
	nonceSize := s.aead.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("ciphertext too short")
	}
	plain, err := s.aead.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt value: %w", err)
	}
	return string(plain), nil
}

func isSecretSettingKey(key string) bool {
	return key == "_remote_auth_token" ||
		strings.HasSuffix(key, "_token") ||
		strings.HasSuffix(key, "_secret") ||
		strings.HasSuffix(key, "_api_key")
}
