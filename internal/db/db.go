package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

// ResearchWorkspaceID is the reserved built-in workspace ID for standalone
// reasoning/research discussions that are not bound to any project directory.
const ResearchWorkspaceID = "__research__"

type Workspace struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	RepoPath  string    `json:"repo_path"`
	IsGitRepo bool      `json:"is_git_repo"`
	SubRepos  []string  `json:"sub_repos,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type Session struct {
	ID                   string    `json:"id"`
	WorkspaceID          string    `json:"workspace_id"`
	ParentSessionID      string    `json:"parent_session_id,omitempty"`
	Role                 string    `json:"role,omitempty"`
	RepoSubpath          string    `json:"repo_subpath,omitempty"`
	Title                string    `json:"title"`
	BranchName           string    `json:"branch_name"`
	WorktreePath         string    `json:"worktree_path"`
	AgentCommand         string    `json:"agent_command"`
	ModelID              string    `json:"model_id,omitempty"`
	Status               string    `json:"status"`
	IsWorking            bool      `json:"is_working"`
	PendingApproval      string    `json:"pending_approval,omitempty"`
	PendingApprovalCount int       `json:"pending_approval_count,omitempty"`
	CreatedAt            time.Time `json:"created_at"`
}

type CustomProvider struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	BaseURL   string    `json:"base_url"`
	APIKey    string    `json:"-"`
	Model     string    `json:"model"`
	CreatedAt time.Time `json:"created_at"`
}

type MCPKeyValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type MCPServer struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Transport   string    `json:"transport"` // stdio | http | sse
	Command     string    `json:"command"`
	ArgsJSON    string    `json:"-"`
	EnvJSON     string    `json:"-"`
	URL         string    `json:"url"`
	HeadersJSON string    `json:"-"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
}

type Store struct {
	db *sql.DB
}

func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create db directory: %w", err)
			}
		}
	}

	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite handles concurrent writers best through a single serialized connection in Go.
	conn.SetMaxOpenConns(1)

	s := &Store{db: conn}
	if err := s.migrate(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	const schema = `
PRAGMA foreign_keys = ON;
PRAGMA journal_mode = WAL;

CREATE TABLE IF NOT EXISTS workspaces (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    repo_path TEXT NOT NULL,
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
`
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}
	if err := s.migrateSessionColumns(); err != nil {
		return fmt.Errorf("migrate session columns: %w", err)
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_sessions_parent_id ON sessions(parent_session_id)`); err != nil {
		return fmt.Errorf("create parent index: %w", err)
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

func (s *Store) CreateWorkspace(ctx context.Context, w Workspace) (Workspace, error) {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO workspaces (id, name, repo_path) VALUES (?, ?, ?)`,
		w.ID, w.Name, w.RepoPath,
	)
	if err != nil {
		return Workspace{}, fmt.Errorf("insert workspace: %w", err)
	}
	return s.GetWorkspace(ctx, w.ID)
}

func (s *Store) GetWorkspace(ctx context.Context, id string) (Workspace, error) {
	var w Workspace
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, repo_path, created_at FROM workspaces WHERE id = ?`, id,
	).Scan(&w.ID, &w.Name, &w.RepoPath, &w.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Workspace{}, ErrNotFound
	}
	if err != nil {
		return Workspace{}, fmt.Errorf("get workspace: %w", err)
	}
	return w, nil
}

func (s *Store) ListWorkspaces(ctx context.Context) ([]Workspace, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, repo_path, created_at FROM workspaces ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()

	workspaces := make([]Workspace, 0)
	for rows.Next() {
		var w Workspace
		if err := rows.Scan(&w.ID, &w.Name, &w.RepoPath, &w.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan workspace: %w", err)
		}
		workspaces = append(workspaces, w)
	}
	return workspaces, rows.Err()
}

func (s *Store) DeleteWorkspace(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM workspaces WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete workspace: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreateSession(ctx context.Context, sess Session) (Session, error) {
	if sess.Status == "" {
		sess.Status = "idle"
	}
	var parentID sql.NullString
	if sess.ParentSessionID != "" {
		parentID = sql.NullString{String: sess.ParentSessionID, Valid: true}
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (id, workspace_id, parent_session_id, role, repo_subpath, title, branch_name, worktree_path, agent_command, model_id, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.WorkspaceID, parentID, sess.Role, sess.RepoSubpath, sess.Title, sess.BranchName, sess.WorktreePath, sess.AgentCommand, sess.ModelID, sess.Status,
	)
	if err != nil {
		return Session{}, fmt.Errorf("insert session: %w", err)
	}
	return s.GetSession(ctx, sess.ID)
}

func scanSession(scanner interface{ Scan(dest ...any) error }) (Session, error) {
	var sess Session
	var parentID, role, repoSubpath, title, modelID sql.NullString
	if err := scanner.Scan(
		&sess.ID, &sess.WorkspaceID, &parentID, &role, &repoSubpath, &title, &sess.BranchName,
		&sess.WorktreePath, &sess.AgentCommand, &modelID, &sess.Status, &sess.CreatedAt,
	); err != nil {
		return Session{}, err
	}
	sess.ParentSessionID = parentID.String
	sess.Role = role.String
	sess.RepoSubpath = repoSubpath.String
	sess.Title = title.String
	sess.ModelID = modelID.String
	return sess, nil
}

func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, workspace_id, parent_session_id, role, repo_subpath, title, branch_name, worktree_path, agent_command, model_id, status, created_at
		 FROM sessions WHERE id = ?`, id,
	)
	sess, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("get session: %w", err)
	}
	return sess, nil
}

func (s *Store) ListSessions(ctx context.Context, workspaceID string) ([]Session, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if workspaceID != "" {
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, workspace_id, parent_session_id, role, repo_subpath, title, branch_name, worktree_path, agent_command, model_id, status, created_at
			 FROM sessions WHERE workspace_id = ? ORDER BY created_at DESC`, workspaceID,
		)
	} else {
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, workspace_id, parent_session_id, role, repo_subpath, title, branch_name, worktree_path, agent_command, model_id, status, created_at
			 FROM sessions ORDER BY created_at DESC`,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()

	sessions := make([]Session, 0)
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}
		sessions = append(sessions, sess)
	}
	return sessions, rows.Err()
}

func (s *Store) ListChildSessions(ctx context.Context, parentID string) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, workspace_id, parent_session_id, role, repo_subpath, title, branch_name, worktree_path, agent_command, model_id, status, created_at
		 FROM sessions WHERE parent_session_id = ? ORDER BY created_at ASC`, parentID,
	)
	if err != nil {
		return nil, fmt.Errorf("list child sessions: %w", err)
	}
	defer rows.Close()

	children := make([]Session, 0)
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("scan child session: %w", err)
		}
		children = append(children, sess)
	}
	return children, rows.Err()
}

// ListDescendantSessions returns all descendants of parentID in bottom-up order
// (deepest children first) so callers can stop processes and clean worktrees safely.
func (s *Store) ListDescendantSessions(ctx context.Context, parentID string) ([]Session, error) {
	var result []Session
	queue := []string{parentID}
	visited := map[string]bool{parentID: true}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		children, err := s.ListChildSessions(ctx, cur)
		if err != nil {
			return nil, err
		}
		for _, c := range children {
			if visited[c.ID] {
				continue
			}
			visited[c.ID] = true
			result = append(result, c)
			queue = append(queue, c.ID)
		}
	}
	// Reverse so deepest descendants come first.
	for i, j := 0, len(result)-1; i < j; i, j = i+1, j-1 {
		result[i], result[j] = result[j], result[i]
	}
	return result, nil
}

func (s *Store) UpdateSessionStatus(ctx context.Context, id, status string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET status = ? WHERE id = ?`, status, id)
	if err != nil {
		return fmt.Errorf("update session status: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateSessionAgent(ctx context.Context, id, agentCommand, modelID, status string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET agent_command = ?, model_id = ?, status = ? WHERE id = ?`,
		agentCommand, modelID, status, id,
	)
	if err != nil {
		return fmt.Errorf("update session agent: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateSessionModel(ctx context.Context, id, modelID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET model_id = ? WHERE id = ?`, modelID, id)
	if err != nil {
		return fmt.Errorf("update session model: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateSessionTitle(ctx context.Context, id, title string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET title = ? WHERE id = ?`, title, id)
	if err != nil {
		return fmt.Errorf("update session title: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteSession(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) MarkRunningSessionsIdle(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET status = 'idle' WHERE status = 'running'`)
	if err != nil {
		return fmt.Errorf("mark running sessions idle: %w", err)
	}
	return nil
}

func (s *Store) AppendSessionEvent(ctx context.Context, sessionID, payload string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO session_events (session_id, payload) VALUES (?, ?)`,
		sessionID, payload,
	)
	if err != nil {
		return fmt.Errorf("insert session event: %w", err)
	}
	return nil
}

func (s *Store) ListSessionEvents(ctx context.Context, sessionID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT payload FROM session_events WHERE session_id = ? ORDER BY id ASC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("list session events: %w", err)
	}
	defer rows.Close()

	events := make([]string, 0)
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, fmt.Errorf("scan session event: %w", err)
		}
		events = append(events, payload)
	}
	return events, rows.Err()
}

func (s *Store) CreateCustomProvider(ctx context.Context, p CustomProvider) (CustomProvider, error) {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO custom_providers (id, name, base_url, api_key, model) VALUES (?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.BaseURL, p.APIKey, p.Model,
	)
	if err != nil {
		return CustomProvider{}, fmt.Errorf("insert custom provider: %w", err)
	}
	return s.GetCustomProvider(ctx, p.ID)
}

func (s *Store) GetCustomProvider(ctx context.Context, id string) (CustomProvider, error) {
	var p CustomProvider
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, base_url, api_key, model, created_at FROM custom_providers WHERE id = ?`,
		id,
	).Scan(&p.ID, &p.Name, &p.BaseURL, &p.APIKey, &p.Model, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return CustomProvider{}, ErrNotFound
	}
	if err != nil {
		return CustomProvider{}, fmt.Errorf("get custom provider: %w", err)
	}
	return p, nil
}

func (s *Store) ListCustomProviders(ctx context.Context) ([]CustomProvider, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, base_url, api_key, model, created_at FROM custom_providers ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list custom providers: %w", err)
	}
	defer rows.Close()

	out := make([]CustomProvider, 0)
	for rows.Next() {
		var p CustomProvider
		if err := rows.Scan(&p.ID, &p.Name, &p.BaseURL, &p.APIKey, &p.Model, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan custom provider: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) UpdateCustomProvider(ctx context.Context, p CustomProvider) (CustomProvider, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE custom_providers SET name = ?, base_url = ?, api_key = ?, model = ? WHERE id = ?`,
		p.Name, p.BaseURL, p.APIKey, p.Model, p.ID,
	)
	if err != nil {
		return CustomProvider{}, fmt.Errorf("update custom provider: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return CustomProvider{}, ErrNotFound
	}
	return s.GetCustomProvider(ctx, p.ID)
}

func (s *Store) DeleteCustomProvider(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM custom_providers WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete custom provider: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListSkillSettings(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT skill_id, enabled FROM skill_settings`)
	if err != nil {
		return nil, fmt.Errorf("list skill settings: %w", err)
	}
	defer rows.Close()

	out := make(map[string]bool)
	for rows.Next() {
		var id string
		var enabled int
		if err := rows.Scan(&id, &enabled); err != nil {
			return nil, fmt.Errorf("scan skill setting: %w", err)
		}
		out[id] = enabled != 0
	}
	return out, rows.Err()
}

func (s *Store) SetSkillEnabled(ctx context.Context, skillID string, enabled bool) error {
	val := 0
	if enabled {
		val = 1
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO skill_settings (skill_id, enabled, updated_at)
		 VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(skill_id) DO UPDATE SET enabled = excluded.enabled, updated_at = CURRENT_TIMESTAMP`,
		skillID, val,
	)
	if err != nil {
		return fmt.Errorf("set skill enabled: %w", err)
	}
	return nil
}

func (s *Store) DeleteSkillSetting(ctx context.Context, skillID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM skill_settings WHERE skill_id = ?`, skillID)
	if err != nil {
		return fmt.Errorf("delete skill setting: %w", err)
	}
	return nil
}

func (s *Store) CreateMCPServer(ctx context.Context, m MCPServer) (MCPServer, error) {
	if m.Transport == "" {
		m.Transport = "stdio"
	}
	if m.ArgsJSON == "" {
		m.ArgsJSON = "[]"
	}
	if m.EnvJSON == "" {
		m.EnvJSON = "[]"
	}
	if m.HeadersJSON == "" {
		m.HeadersJSON = "[]"
	}
	enabledVal := 0
	if m.Enabled {
		enabledVal = 1
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO mcp_servers (id, name, transport, command, args_json, env_json, url, headers_json, enabled)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.Name, m.Transport, m.Command, m.ArgsJSON, m.EnvJSON, m.URL, m.HeadersJSON, enabledVal,
	)
	if err != nil {
		return MCPServer{}, fmt.Errorf("insert mcp server: %w", err)
	}
	return s.GetMCPServer(ctx, m.ID)
}

func (s *Store) GetMCPServer(ctx context.Context, id string) (MCPServer, error) {
	var m MCPServer
	var enabledVal int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, transport, command, args_json, env_json, url, headers_json, enabled, created_at
		 FROM mcp_servers WHERE id = ?`, id,
	).Scan(&m.ID, &m.Name, &m.Transport, &m.Command, &m.ArgsJSON, &m.EnvJSON, &m.URL, &m.HeadersJSON, &enabledVal, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return MCPServer{}, ErrNotFound
	}
	if err != nil {
		return MCPServer{}, fmt.Errorf("get mcp server: %w", err)
	}
	m.Enabled = enabledVal != 0
	return m, nil
}

func (s *Store) ListMCPServers(ctx context.Context) ([]MCPServer, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, transport, command, args_json, env_json, url, headers_json, enabled, created_at
		 FROM mcp_servers ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list mcp servers: %w", err)
	}
	defer rows.Close()

	out := make([]MCPServer, 0)
	for rows.Next() {
		var m MCPServer
		var enabledVal int
		if err := rows.Scan(&m.ID, &m.Name, &m.Transport, &m.Command, &m.ArgsJSON, &m.EnvJSON, &m.URL, &m.HeadersJSON, &enabledVal, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan mcp server: %w", err)
		}
		m.Enabled = enabledVal != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) SetMCPServerEnabled(ctx context.Context, id string, enabled bool) (MCPServer, error) {
	val := 0
	if enabled {
		val = 1
	}
	res, err := s.db.ExecContext(ctx, `UPDATE mcp_servers SET enabled = ? WHERE id = ?`, val, id)
	if err != nil {
		return MCPServer{}, fmt.Errorf("toggle mcp server: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return MCPServer{}, ErrNotFound
	}
	return s.GetMCPServer(ctx, id)
}

func (s *Store) DeleteMCPServer(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mcp_servers WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete mcp server: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListAppSettings(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM app_settings`)
	if err != nil {
		return nil, fmt.Errorf("list app settings: %w", err)
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, fmt.Errorf("scan app setting: %w", err)
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *Store) GetAppSetting(ctx context.Context, key string) (string, error) {
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("get app setting: %w", err)
	}
	return val, nil
}

func (s *Store) SetAppSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO app_settings (key, value, updated_at)
		 VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`,
		key, value,
	)
	if err != nil {
		return fmt.Errorf("set app setting: %w", err)
	}
	return nil
}

func (s *Store) DeleteAppSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM app_settings WHERE key = ?`, key)
	if err != nil {
		return fmt.Errorf("delete app setting: %w", err)
	}
	return nil
}
