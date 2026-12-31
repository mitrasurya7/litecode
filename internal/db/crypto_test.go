package db

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSecretBoxRoundTripAndFallbacks(t *testing.T) {
	if _, err := NewSecretBox([]byte("too-short")); err == nil {
		t.Fatal("expected error for invalid key length")
	}

	box, err := LoadOrCreateSecretBox(":memory:")
	if err != nil {
		t.Fatalf("LoadOrCreateSecretBox(:memory:): %v", err)
	}

	if got, err := box.Encrypt(""); err != nil || got != "" {
		t.Fatalf("Encrypt empty: got %q, err=%v", got, err)
	}
	if got, err := box.Decrypt(""); err != nil || got != "" {
		t.Fatalf("Decrypt empty: got %q, err=%v", got, err)
	}

	// Legacy plaintext fallback.
	if got, err := box.Decrypt("legacy-plaintext-secret"); err != nil || got != "legacy-plaintext-secret" {
		t.Fatalf("Decrypt plaintext fallback: got %q, err=%v", got, err)
	}

	enc, err := box.Encrypt("sk-live-123456")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if !strings.HasPrefix(enc, encPrefix) {
		t.Fatalf("expected %q prefix, got %q", encPrefix, enc)
	}

	// Encrypting an already encrypted value is idempotent.
	enc2, err := box.Encrypt(enc)
	if err != nil || enc2 != enc {
		t.Fatalf("Encrypt idempotency: got %q, err=%v", enc2, err)
	}

	dec, err := box.Decrypt(enc)
	if err != nil || dec != "sk-live-123456" {
		t.Fatalf("Decrypt: got %q, err=%v", dec, err)
	}

	// Tampered ciphertext must fail authentication.
	tampered := enc[:len(enc)-1] + "X"
	if tampered == enc {
		tampered = enc[:len(enc)-1] + "Y"
	}
	if _, err := box.Decrypt(tampered); err == nil {
		t.Fatal("expected error decrypting tampered ciphertext")
	}
}

func TestEncryptionAtRestAndPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "dbdir")
	dbPath := filepath.Join(dir, "litecode.db")

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	// Verify directory 0700 and DB + master.key 0600 permissions.
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat db dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o700 {
		t.Fatalf("expected dir perm 0700, got %04o", perm)
	}

	keyPath := filepath.Join(dir, "master.key")
	keyInfo, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat master.key: %v", err)
	}
	if perm := keyInfo.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Fatalf("expected master.key perm 0600, got %04o", perm)
	}

	dbInfo, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("stat db file: %v", err)
	}
	if perm := dbInfo.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Fatalf("expected db perm 0600, got %04o", perm)
	}

	ctx := context.Background()
	const apiKey = "sk-ant-super-secret"
	const authToken = "tok-remote-999"
	const envJSON = `[{"name":"GITHUB_TOKEN","value":"ghp_secret"}]`
	const headersJSON = `[{"name":"Authorization","value":"Bearer abc"}]`

	if _, err := store.CreateCustomProvider(ctx, CustomProvider{
		ID:      "prov-1",
		Name:    "Anthropic",
		BaseURL: "https://api.anthropic.com",
		APIKey:  apiKey,
		Model:   "claude-sonnet",
	}); err != nil {
		t.Fatalf("CreateCustomProvider: %v", err)
	}

	if _, err := store.CreateMCPServer(ctx, MCPServer{
		ID:          "mcp-1",
		Name:        "github",
		Transport:   "stdio",
		Command:     "npx",
		EnvJSON:     envJSON,
		HeadersJSON: headersJSON,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("CreateMCPServer: %v", err)
	}

	if err := store.SetAppSetting(ctx, "_remote_auth_token", authToken); err != nil {
		t.Fatalf("SetAppSetting token: %v", err)
	}
	if err := store.SetAppSetting(ctx, "theme", "dark"); err != nil {
		t.Fatalf("SetAppSetting theme: %v", err)
	}

	// Verify Store methods return decrypted plaintext.
	gotProv, err := store.GetCustomProvider(ctx, "prov-1")
	if err != nil || gotProv.APIKey != apiKey {
		t.Fatalf("GetCustomProvider: got %q, err=%v", gotProv.APIKey, err)
	}
	gotMCP, err := store.GetMCPServer(ctx, "mcp-1")
	if err != nil || gotMCP.EnvJSON != envJSON || gotMCP.HeadersJSON != headersJSON {
		t.Fatalf("GetMCPServer: got env=%q headers=%q, err=%v", gotMCP.EnvJSON, gotMCP.HeadersJSON, err)
	}
	gotTok, err := store.GetAppSetting(ctx, "_remote_auth_token")
	if err != nil || gotTok != authToken {
		t.Fatalf("GetAppSetting token: got %q, err=%v", gotTok, err)
	}

	// Verify raw SQLite rows on disk are encrypted, not plaintext.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	defer rawDB.Close()

	var rawAPIKey, rawEnv, rawHeaders, rawToken, rawTheme string
	if err := rawDB.QueryRow(`SELECT api_key FROM custom_providers WHERE id = 'prov-1'`).Scan(&rawAPIKey); err != nil {
		t.Fatalf("raw query custom_providers: %v", err)
	}
	if !strings.HasPrefix(rawAPIKey, encPrefix) || strings.Contains(rawAPIKey, apiKey) {
		t.Fatalf("expected encrypted api_key on disk, got %q", rawAPIKey)
	}

	if err := rawDB.QueryRow(`SELECT env_json, headers_json FROM mcp_servers WHERE id = 'mcp-1'`).Scan(&rawEnv, &rawHeaders); err != nil {
		t.Fatalf("raw query mcp_servers: %v", err)
	}
	if !strings.HasPrefix(rawEnv, encPrefix) || !strings.HasPrefix(rawHeaders, encPrefix) {
		t.Fatalf("expected encrypted mcp secrets on disk, got env=%q headers=%q", rawEnv, rawHeaders)
	}

	if err := rawDB.QueryRow(`SELECT value FROM app_settings WHERE key = '_remote_auth_token'`).Scan(&rawToken); err != nil {
		t.Fatalf("raw query app_settings token: %v", err)
	}
	if !strings.HasPrefix(rawToken, encPrefix) || strings.Contains(rawToken, authToken) {
		t.Fatalf("expected encrypted _remote_auth_token on disk, got %q", rawToken)
	}

	if err := rawDB.QueryRow(`SELECT value FROM app_settings WHERE key = 'theme'`).Scan(&rawTheme); err != nil {
		t.Fatalf("raw query app_settings theme: %v", err)
	}
	if rawTheme != "dark" {
		t.Fatalf("expected non-secret setting unencrypted, got %q", rawTheme)
	}
}

func TestLegacyPlaintextMigrationAndBackup(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legacy.db")

	// Seed a legacy v1 database with plaintext secrets.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	_, err = rawDB.Exec(`
CREATE TABLE custom_providers (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    base_url TEXT NOT NULL,
    api_key TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE mcp_servers (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    transport TEXT NOT NULL DEFAULT 'stdio',
    command TEXT NOT NULL DEFAULT '',
    args_json TEXT NOT NULL DEFAULT '[]',
    env_json TEXT NOT NULL DEFAULT '[]',
    url TEXT NOT NULL DEFAULT '',
    headers_json TEXT NOT NULL DEFAULT '[]',
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE app_settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO custom_providers (id, name, base_url, api_key, model) VALUES ('p1', 'OpenAI', 'https://api.openai.com', 'sk-legacy-plain', 'gpt-4');
INSERT INTO mcp_servers (id, name, env_json, headers_json) VALUES ('m1', 'srv', '[{"name":"K","value":"V"}]', '[]');
INSERT INTO app_settings (key, value) VALUES ('_remote_auth_token', 'legacy-tok-123');
PRAGMA user_version = 1;
`)
	if err != nil {
		rawDB.Close()
		t.Fatalf("seed legacy db: %v", err)
	}
	rawDB.Close()

	// Open with Store to trigger backup + v2 encryption migration.
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open legacy db: %v", err)
	}
	defer store.Close()

	// Backup file must exist with 0600 permissions.
	bakPath := dbPath + ".bak-v1"
	bakInfo, err := os.Stat(bakPath)
	if err != nil {
		t.Fatalf("expected backup file %s: %v", bakPath, err)
	}
	if perm := bakInfo.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Fatalf("expected backup perm 0600, got %04o", perm)
	}

	// Verify decrypted values through Store.
	ctx := context.Background()
	p, err := store.GetCustomProvider(ctx, "p1")
	if err != nil || p.APIKey != "sk-legacy-plain" {
		t.Fatalf("GetCustomProvider after migration: got %q, err=%v", p.APIKey, err)
	}
	m, err := store.GetMCPServer(ctx, "m1")
	if err != nil || m.EnvJSON != `[{"name":"K","value":"V"}]` || m.HeadersJSON != "[]" {
		t.Fatalf("GetMCPServer after migration: got env=%q headers=%q, err=%v", m.EnvJSON, m.HeadersJSON, err)
	}
	tok, err := store.GetAppSetting(ctx, "_remote_auth_token")
	if err != nil || tok != "legacy-tok-123" {
		t.Fatalf("GetAppSetting after migration: got %q, err=%v", tok, err)
	}

	// Verify raw SQLite rows are now encrypted (except empty "[]").
	checkDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("reopen raw sqlite: %v", err)
	}
	defer checkDB.Close()

	var version int
	if err := checkDB.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	wantVersion := schemaMigrations[len(schemaMigrations)-1].version
	if version != wantVersion {
		t.Fatalf("expected user_version=%d, got %d", wantVersion, version)
	}

	var rawKey, rawEnv, rawHeaders, rawTok string
	if err := checkDB.QueryRow(`SELECT api_key FROM custom_providers WHERE id = 'p1'`).Scan(&rawKey); err != nil {
		t.Fatalf("raw api_key: %v", err)
	}
	if !strings.HasPrefix(rawKey, encPrefix) {
		t.Fatalf("expected migrated api_key to be encrypted, got %q", rawKey)
	}
	if err := checkDB.QueryRow(`SELECT env_json, headers_json FROM mcp_servers WHERE id = 'm1'`).Scan(&rawEnv, &rawHeaders); err != nil {
		t.Fatalf("raw mcp: %v", err)
	}
	if !strings.HasPrefix(rawEnv, encPrefix) || rawHeaders != "[]" {
		t.Fatalf("unexpected migrated mcp values: env=%q headers=%q", rawEnv, rawHeaders)
	}
	if err := checkDB.QueryRow(`SELECT value FROM app_settings WHERE key = '_remote_auth_token'`).Scan(&rawTok); err != nil {
		t.Fatalf("raw token: %v", err)
	}
	if !strings.HasPrefix(rawTok, encPrefix) {
		t.Fatalf("expected migrated token to be encrypted, got %q", rawTok)
	}
}

func TestVersion0ExistingDataBackupAndEmptyNoBackup(t *testing.T) {
	dir := t.TempDir()

	// 1. Existing v0.1.9-style DB (user_version == 0 with existing rows) must produce .bak-v0.
	existingPath := filepath.Join(dir, "existing-v0.db")
	rawDB, err := sql.Open("sqlite", existingPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	_, err = rawDB.Exec(`
CREATE TABLE workspaces (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    repo_path TEXT NOT NULL UNIQUE,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO workspaces (id, name, repo_path) VALUES ('w1', 'demo', '/tmp/demo');
PRAGMA user_version = 0;
`)
	if err != nil {
		rawDB.Close()
		t.Fatalf("seed v0 db: %v", err)
	}
	rawDB.Close()

	storeExisting, err := Open(existingPath)
	if err != nil {
		t.Fatalf("Open existing v0 db: %v", err)
	}
	storeExisting.Close()

	bakPath := existingPath + ".bak-v0"
	bakInfo, err := os.Stat(bakPath)
	if err != nil {
		t.Fatalf("expected backup file %s for existing v0 db: %v", bakPath, err)
	}
	if perm := bakInfo.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Fatalf("expected backup perm 0600, got %04o", perm)
	}

	// 2. Brand-new empty DB must NOT produce .bak-v0.
	freshPath := filepath.Join(dir, "fresh.db")
	storeFresh, err := Open(freshPath)
	if err != nil {
		t.Fatalf("Open fresh db: %v", err)
	}
	storeFresh.Close()

	if _, err := os.Stat(freshPath + ".bak-v0"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no .bak-v0 for brand-new empty db, got err=%v", err)
	}
}
