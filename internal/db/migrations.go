package db

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
)

type migration struct {
	version int
	up      func(tx *sql.Tx, box *SecretBox) error
}

var schemaMigrations = []migration{
	{
		version: 1,
		up: func(tx *sql.Tx, _ *SecretBox) error {
			_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS paired_devices (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    last_seen_at DATETIME,
    expires_at DATETIME,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);`)
			return err
		},
	},
	{
		version: 2,
		up: func(tx *sql.Tx, box *SecretBox) error {
			if box == nil {
				return nil
			}
			if err := encryptProviderAPIKeys(tx, box); err != nil {
				return err
			}
			if err := encryptMCPServerSecrets(tx, box); err != nil {
				return err
			}
			return encryptAppSettingSecrets(tx, box)
		},
	},
	{
		version: 3,
		up: func(tx *sql.Tx, _ *SecretBox) error {
			rows, err := tx.Query(`PRAGMA table_info(custom_providers)`)
			if err != nil {
				return err
			}
			hasCategory := false
			for rows.Next() {
				var cid int
				var name, ctype string
				var notnull int
				var dflt sql.NullString
				var pk int
				if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
					rows.Close()
					return err
				}
				if name == "category" {
					hasCategory = true
				}
			}
			if err := rows.Close(); err != nil {
				return err
			}
			if err := rows.Err(); err != nil {
				return err
			}
			if !hasCategory {
				if _, err := tx.Exec(`ALTER TABLE custom_providers ADD COLUMN category TEXT NOT NULL DEFAULT 'custom'`); err != nil {
					return err
				}
			}
			return nil
		},
	},
	{
		version: 4,
		up: func(tx *sql.Tx, _ *SecretBox) error {
			rows, err := tx.Query(`PRAGMA table_info(workspaces)`)
			if err != nil {
				return err
			}
			hasVerifyCmd := false
			for rows.Next() {
				var cid int
				var name, ctype string
				var notnull int
				var dflt sql.NullString
				var pk int
				if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
					rows.Close()
					return err
				}
				if name == "verify_command" {
					hasVerifyCmd = true
				}
			}
			if err := rows.Close(); err != nil {
				return err
			}
			if err := rows.Err(); err != nil {
				return err
			}
			if !hasVerifyCmd {
				if _, err := tx.Exec(`ALTER TABLE workspaces ADD COLUMN verify_command TEXT NOT NULL DEFAULT ''`); err != nil {
					return err
				}
			}
			return nil
		},
	},
	{
		version: 5,
		up: func(tx *sql.Tx, _ *SecretBox) error {
			_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS prompt_templates (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL,
    content TEXT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS session_usage (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    model_id TEXT NOT NULL DEFAULT '',
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    cached_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE,
    FOREIGN KEY(workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_session_usage_workspace ON session_usage(workspace_id);
CREATE INDEX IF NOT EXISTS idx_session_usage_session ON session_usage(session_id);`)
			return err
		},
	},
	{
		version: 6,
		up: func(tx *sql.Tx, _ *SecretBox) error {
			_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS spawn_proposal_states (
    session_id TEXT NOT NULL,
    proposal_key TEXT NOT NULL,
    status TEXT NOT NULL CHECK(status IN ('spawned', 'dismissed')),
    spawned_count INTEGER NOT NULL DEFAULT 0,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (session_id, proposal_key),
    FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE
);`)
			return err
		},
	},
	{
		version: 7,
		up: func(tx *sql.Tx, _ *SecretBox) error {
			_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS remote_hosts (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    host TEXT NOT NULL,
    port INTEGER NOT NULL DEFAULT 22,
    user TEXT NOT NULL DEFAULT '',
    identity_file TEXT NOT NULL DEFAULT '',
    remote_port INTEGER NOT NULL DEFAULT 27480,
    remote_token TEXT NOT NULL DEFAULT '',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);`)
			return err
		},
	},
}

func encryptProviderAPIKeys(tx *sql.Tx, box *SecretBox) error {
	type row struct {
		id, apiKey string
	}
	rows, err := tx.Query(`SELECT id, api_key FROM custom_providers WHERE api_key != '' AND api_key NOT LIKE 'enc:v1:%'`)
	if err != nil {
		return err
	}
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.apiKey); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, r)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range pending {
		enc, err := box.Encrypt(r.apiKey)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE custom_providers SET api_key = ? WHERE id = ?`, enc, r.id); err != nil {
			return err
		}
	}
	return nil
}

func encryptMCPServerSecrets(tx *sql.Tx, box *SecretBox) error {
	type row struct {
		id, envJSON, headersJSON string
	}
	rows, err := tx.Query(`SELECT id, env_json, headers_json FROM mcp_servers`)
	if err != nil {
		return err
	}
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.envJSON, &r.headersJSON); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, r)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range pending {
		newEnv := r.envJSON
		if newEnv != "" && newEnv != "[]" && !strings.HasPrefix(newEnv, encPrefix) {
			var err error
			if newEnv, err = box.Encrypt(newEnv); err != nil {
				return err
			}
		}
		newHeaders := r.headersJSON
		if newHeaders != "" && newHeaders != "[]" && !strings.HasPrefix(newHeaders, encPrefix) {
			var err error
			if newHeaders, err = box.Encrypt(newHeaders); err != nil {
				return err
			}
		}
		if newEnv != r.envJSON || newHeaders != r.headersJSON {
			if _, err := tx.Exec(`UPDATE mcp_servers SET env_json = ?, headers_json = ? WHERE id = ?`, newEnv, newHeaders, r.id); err != nil {
				return err
			}
		}
	}
	return nil
}

func encryptAppSettingSecrets(tx *sql.Tx, box *SecretBox) error {
	type row struct {
		key, value string
	}
	rows, err := tx.Query(`SELECT key, value FROM app_settings WHERE value != '' AND value NOT LIKE 'enc:v1:%'`)
	if err != nil {
		return err
	}
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.key, &r.value); err != nil {
			rows.Close()
			return err
		}
		if isSecretSettingKey(r.key) {
			pending = append(pending, r)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range pending {
		enc, err := box.Encrypt(r.value)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE app_settings SET value = ? WHERE key = ?`, enc, r.key); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) migrate(dbPath string) error {
	const baseSchema = `
PRAGMA foreign_keys = ON;
PRAGMA journal_mode = WAL;
PRAGMA busy_timeout = 5000;
PRAGMA synchronous = NORMAL;

CREATE TABLE IF NOT EXISTS workspaces (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    repo_path TEXT NOT NULL,
    verify_command TEXT NOT NULL DEFAULT '',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS sessions (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    parent_session_id TEXT,
    role TEXT NOT NULL DEFAULT '',
    repo_subpath TEXT NOT NULL DEFAULT '',
    title TEXT,
    branch_name TEXT NOT NULL,
    worktree_path TEXT NOT NULL,
    agent_command TEXT NOT NULL,
    model_id TEXT NOT NULL DEFAULT '',
    status TEXT CHECK(status IN ('running', 'idle', 'completed', 'error')),
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY(workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
    FOREIGN KEY(parent_session_id) REFERENCES sessions(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS session_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL,
    payload TEXT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_session_events_session_id ON session_events(session_id, id);

CREATE TABLE IF NOT EXISTS custom_providers (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    base_url TEXT NOT NULL,
    api_key TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL,
    category TEXT NOT NULL DEFAULT 'custom',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS skill_settings (
    skill_id TEXT PRIMARY KEY,
    enabled INTEGER NOT NULL DEFAULT 0,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS mcp_servers (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    transport TEXT NOT NULL CHECK(transport IN ('stdio', 'http', 'sse')) DEFAULT 'stdio',
    command TEXT NOT NULL DEFAULT '',
    args_json TEXT NOT NULL DEFAULT '[]',
    env_json TEXT NOT NULL DEFAULT '[]',
    url TEXT NOT NULL DEFAULT '',
    headers_json TEXT NOT NULL DEFAULT '[]',
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS app_settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS prompt_templates (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL,
    content TEXT NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS session_usage (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    model_id TEXT NOT NULL DEFAULT '',
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    cached_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE,
    FOREIGN KEY(workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_session_usage_workspace ON session_usage(workspace_id);
CREATE INDEX IF NOT EXISTS idx_session_usage_session ON session_usage(session_id);

CREATE TABLE IF NOT EXISTS spawn_proposal_states (
    session_id TEXT NOT NULL,
    proposal_key TEXT NOT NULL,
    status TEXT NOT NULL CHECK(status IN ('spawned', 'dismissed')),
    spawned_count INTEGER NOT NULL DEFAULT 0,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (session_id, proposal_key),
    FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS remote_hosts (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    host TEXT NOT NULL,
    port INTEGER NOT NULL DEFAULT 22,
    user TEXT NOT NULL DEFAULT '',
    identity_file TEXT NOT NULL DEFAULT '',
    remote_port INTEGER NOT NULL DEFAULT 27480,
    remote_token TEXT NOT NULL DEFAULT '',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
`
	if _, err := s.db.Exec(baseSchema); err != nil {
		return fmt.Errorf("run base schema: %w", err)
	}
	if err := s.migrateSessionColumns(); err != nil {
		return fmt.Errorf("migrate session columns: %w", err)
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_sessions_parent_id ON sessions(parent_session_id)`); err != nil {
		return fmt.Errorf("create parent index: %w", err)
	}

	return s.runVersionedMigrations(dbPath)
}

func (s *Store) hasExistingData() bool {
	tables := []string{
		"workspaces",
		"sessions",
		"custom_providers",
		"mcp_servers",
		"app_settings",
	}
	for _, tbl := range tables {
		var exists int
		query := fmt.Sprintf("SELECT 1 FROM %s LIMIT 1", tbl)
		if err := s.db.QueryRow(query).Scan(&exists); err == nil && exists == 1 {
			return true
		}
	}
	return false
}

func (s *Store) runVersionedMigrations(dbPath string) error {
	var currentVersion int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&currentVersion); err != nil {
		return fmt.Errorf("read user_version: %w", err)
	}

	latestVersion := 0
	if len(schemaMigrations) > 0 {
		latestVersion = schemaMigrations[len(schemaMigrations)-1].version
	}

	if currentVersion < latestVersion && dbPath != "" && dbPath != ":memory:" && (currentVersion > 0 || s.hasExistingData()) {
		bakPath := fmt.Sprintf("%s.bak-v%d", dbPath, currentVersion)
		_ = os.Remove(bakPath)
		escaped := strings.ReplaceAll(bakPath, "'", "''")
		if _, err := s.db.Exec(fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
			return fmt.Errorf("backup db before migration: %w", err)
		}
		_ = os.Chmod(bakPath, 0o600)
	}

	for _, m := range schemaMigrations {
		if m.version <= currentVersion {
			continue
		}
		tx, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("begin migration v%d: %w", m.version, err)
		}
		if err := m.up(tx, s.box); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration v%d: %w", m.version, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", m.version)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("set user_version v%d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration v%d: %w", m.version, err)
		}
	}
	return nil
}

func (s *Store) migrateSessionColumns() error {
	rows, err := s.db.Query(`PRAGMA table_info(sessions)`)
	if err != nil {
		return err
	}
	cols := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		cols[name] = true
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if !cols["parent_session_id"] {
		if _, err := s.db.Exec(`ALTER TABLE sessions ADD COLUMN parent_session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE`); err != nil {
			return err
		}
	}
	if !cols["role"] {
		if _, err := s.db.Exec(`ALTER TABLE sessions ADD COLUMN role TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if !cols["repo_subpath"] {
		if _, err := s.db.Exec(`ALTER TABLE sessions ADD COLUMN repo_subpath TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if !cols["model_id"] {
		if _, err := s.db.Exec(`ALTER TABLE sessions ADD COLUMN model_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	return nil
}
