package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

// ResearchWorkspaceID is the reserved built-in workspace ID for standalone
// reasoning/research discussions that are not bound to any project directory.
const ResearchWorkspaceID = "__research__"

type Workspace struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	RepoPath      string    `json:"repo_path"`
	VerifyCommand string    `json:"verify_command,omitempty"`
	IsGitRepo     bool      `json:"is_git_repo"`
	SubRepos      []string  `json:"sub_repos,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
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
	Category  string    `json:"category"`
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
	db  *sql.DB
	box *SecretBox
}

func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, fmt.Errorf("create db directory: %w", err)
			}
			_ = os.Chmod(dir, 0o700)
		}
	}

	box, err := LoadOrCreateSecretBox(path)
	if err != nil {
		return nil, fmt.Errorf("init secret box: %w", err)
	}

	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite handles concurrent writers best through a single serialized connection in Go.
	conn.SetMaxOpenConns(1)

	s := &Store{db: conn, box: box}
	if err := s.migrate(path); err != nil {
		_ = conn.Close()
		return nil, err
	}
	hardenDBFilePermissions(path)
	return s, nil
}

func hardenDBFilePermissions(path string) {
	if path == "" || path == ":memory:" {
		return
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		_ = os.Chmod(p, 0o600)
	}
}

func (s *Store) encrypt(v string) (string, error) {
	if s.box == nil {
		return v, nil
	}
	return s.box.Encrypt(v)
}

func (s *Store) decrypt(v string) (string, error) {
	if s.box == nil {
		return v, nil
	}
	return s.box.Decrypt(v)
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) CreateWorkspace(ctx context.Context, w Workspace) (Workspace, error) {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO workspaces (id, name, repo_path, verify_command) VALUES (?, ?, ?, ?)`,
		w.ID, w.Name, w.RepoPath, w.VerifyCommand,
	)
	if err != nil {
		return Workspace{}, fmt.Errorf("insert workspace: %w", err)
	}
	return s.GetWorkspace(ctx, w.ID)
}

func (s *Store) UpdateWorkspaceVerifyCommand(ctx context.Context, id, verifyCommand string) (Workspace, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE workspaces SET verify_command = ? WHERE id = ?`,
		verifyCommand, id,
	)
	if err != nil {
		return Workspace{}, fmt.Errorf("update workspace verify_command: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return Workspace{}, ErrNotFound
	}
	return s.GetWorkspace(ctx, id)
}

func (s *Store) GetWorkspace(ctx context.Context, id string) (Workspace, error) {
	var w Workspace
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, repo_path, verify_command, created_at FROM workspaces WHERE id = ?`, id,
	).Scan(&w.ID, &w.Name, &w.RepoPath, &w.VerifyCommand, &w.CreatedAt)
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
		`SELECT id, name, repo_path, verify_command, created_at FROM workspaces ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()

	workspaces := make([]Workspace, 0)
	for rows.Next() {
		var w Workspace
		if err := rows.Scan(&w.ID, &w.Name, &w.RepoPath, &w.VerifyCommand, &w.CreatedAt); err != nil {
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
	var err error
	if !sess.CreatedAt.IsZero() {
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO sessions (id, workspace_id, parent_session_id, role, repo_subpath, title, branch_name, worktree_path, agent_command, model_id, status, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sess.ID, sess.WorkspaceID, parentID, sess.Role, sess.RepoSubpath, sess.Title, sess.BranchName, sess.WorktreePath, sess.AgentCommand, sess.ModelID, sess.Status, sess.CreatedAt.UTC().Format("2006-01-02 15:04:05"),
		)
	} else {
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO sessions (id, workspace_id, parent_session_id, role, repo_subpath, title, branch_name, worktree_path, agent_command, model_id, status)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sess.ID, sess.WorkspaceID, parentID, sess.Role, sess.RepoSubpath, sess.Title, sess.BranchName, sess.WorktreePath, sess.AgentCommand, sess.ModelID, sess.Status,
		)
	}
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
	_, err := s.AppendSessionEventWithID(ctx, sessionID, payload)
	return err
}

func (s *Store) AppendSessionEventWithID(ctx context.Context, sessionID, payload string) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO session_events (session_id, payload) VALUES (?, ?)`,
		sessionID, payload,
	)
	if err != nil {
		return 0, fmt.Errorf("insert session event: %w", err)
	}
	id, _ := res.LastInsertId()
	return id, nil
}

// UpdateSessionPermissionStatus persists the resolution status/text on the most
// recent unresolved permission_request event matching rawID for sessionID.
func (s *Store) UpdateSessionPermissionStatus(ctx context.Context, sessionID string, rawID json.RawMessage, status, text string) error {
	targetKey := normalizeRawIDKey(rawID)
	if targetKey == "" || status == "" {
		return nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, payload FROM session_events WHERE session_id = ? AND payload LIKE '%"permission_request"%' ORDER BY id DESC`,
		sessionID,
	)
	if err != nil {
		return fmt.Errorf("query permission events: %w", err)
	}
	defer rows.Close()

	var (
		matchID      int64
		matchPayload map[string]any
	)
	for rows.Next() {
		var id int64
		var payload string
		if err := rows.Scan(&id, &payload); err != nil {
			return fmt.Errorf("scan permission event: %w", err)
		}
		var obj map[string]any
		dec := json.NewDecoder(strings.NewReader(payload))
		dec.UseNumber()
		if err := dec.Decode(&obj); err != nil {
			continue
		}
		if typ, _ := obj["type"].(string); typ != "permission_request" {
			continue
		}
		if curStatus, _ := obj["status"].(string); curStatus != "" {
			continue
		}
		rawVal, ok := obj["raw_id"]
		if !ok {
			continue
		}
		rawBytes, err := json.Marshal(rawVal)
		if err != nil {
			continue
		}
		if normalizeRawIDKey(rawBytes) != targetKey {
			continue
		}
		matchID = id
		matchPayload = obj
		break
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate permission events: %w", err)
	}
	if matchID == 0 {
		return nil
	}
	_ = rows.Close()

	matchPayload["status"] = status
	if text != "" {
		matchPayload["text"] = text
	}
	updated, err := json.Marshal(matchPayload)
	if err != nil {
		return fmt.Errorf("marshal permission event: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE session_events SET payload = ? WHERE id = ?`, string(updated), matchID); err != nil {
		return fmt.Errorf("update permission event: %w", err)
	}
	return nil
}

func normalizeRawIDKey(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if json.Unmarshal([]byte(trimmed), &s) == nil {
		return s
	}
	return trimmed
}

func (s *Store) CountRunningSessions(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM sessions WHERE status = 'running'`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count running sessions: %w", err)
	}
	return n, nil
}

func (s *Store) IsAttachmentReferenced(ctx context.Context, filename string) (bool, error) {
	filename = strings.TrimSpace(filename)
	if filename == "" {
		return false, nil
	}
	var exists int
	if err := s.db.QueryRowContext(ctx,
		`SELECT 1 FROM session_events WHERE payload LIKE ? LIMIT 1`,
		"%"+filename+"%",
	).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("check attachment reference: %w", err)
	}
	return true, nil
}

func (s *Store) ListSessionEventsWithID(ctx context.Context, sessionID string) ([]SessionEventRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, payload, created_at FROM session_events WHERE session_id = ? ORDER BY id ASC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("list session events with id: %w", err)
	}
	defer rows.Close()

	records := make([]SessionEventRecord, 0)
	for rows.Next() {
		var r SessionEventRecord
		if err := rows.Scan(&r.ID, &r.Payload, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan session event record: %w", err)
		}
		records = append(records, r)
	}
	return records, rows.Err()
}

type SessionEventRecord struct {
	ID        int64     `json:"id"`
	Payload   string    `json:"payload"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) ListSessionEventsPage(ctx context.Context, sessionID string, beforeID, afterID int64, limit int) ([]SessionEventRecord, error) {
	if limit <= 0 {
		limit = 100
	}

	var (
		rows    *sql.Rows
		err     error
		reverse bool
	)
	switch {
	case afterID > 0 && beforeID > 0:
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, payload, created_at FROM session_events WHERE session_id = ? AND id > ? AND id < ? ORDER BY id ASC LIMIT ?`,
			sessionID, afterID, beforeID, limit,
		)
	case afterID > 0:
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, payload, created_at FROM session_events WHERE session_id = ? AND id > ? ORDER BY id ASC LIMIT ?`,
			sessionID, afterID, limit,
		)
	case beforeID > 0:
		reverse = true
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, payload, created_at FROM session_events WHERE session_id = ? AND id < ? ORDER BY id DESC LIMIT ?`,
			sessionID, beforeID, limit,
		)
	default:
		reverse = true
		rows, err = s.db.QueryContext(ctx,
			`SELECT id, payload, created_at FROM session_events WHERE session_id = ? ORDER BY id DESC LIMIT ?`,
			sessionID, limit,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("list session events page: %w", err)
	}
	defer rows.Close()

	records := make([]SessionEventRecord, 0)
	for rows.Next() {
		var r SessionEventRecord
		if err := rows.Scan(&r.ID, &r.Payload, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan session event record: %w", err)
		}
		records = append(records, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if reverse {
		for i, j := 0, len(records)-1; i < j; i, j = i+1, j-1 {
			records[i], records[j] = records[j], records[i]
		}
	}
	return records, nil
}

func isCompactableChunkType(evType string) bool {
	return evType == "assistant_chunk" || evType == "thought" || evType == "thought_chunk" || evType == "thinking_chunk"
}

func sameEventAttributesExceptText(a, b map[string]any) bool {
	if len(a) != len(b) {
		// Allow one map to have "text" and the other to omit it? Both chunk events typically have "text",
		// but let's compare all keys excluding "text" accurately.
	}
	for k, va := range a {
		if k == "text" {
			continue
		}
		vb, ok := b[k]
		if !ok || !reflect.DeepEqual(va, vb) {
			return false
		}
	}
	for k := range b {
		if k == "text" {
			continue
		}
		if _, ok := a[k]; !ok {
			return false
		}
	}
	return true
}

type compactRawEvent struct {
	id      int64
	payload string
	parsed  map[string]any
	evType  string
	text    string
	hasText bool
	valid   bool
}

func loadSessionEventsForCompaction(ctx context.Context, tx *sql.Tx, sessionID string, minID int64) ([]compactRawEvent, int, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, payload FROM session_events WHERE session_id = ? AND id >= ? ORDER BY id ASC`,
		sessionID, minID,
	)
	if err != nil {
		return nil, -1, fmt.Errorf("query session events for compaction: %w", err)
	}

	var events []compactRawEvent
	lastUserIdx := -1
	for rows.Next() {
		var ev compactRawEvent
		if err := rows.Scan(&ev.id, &ev.payload); err != nil {
			rows.Close()
			return nil, -1, fmt.Errorf("scan session event for compaction: %w", err)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(ev.payload), &m); err == nil && m != nil {
			ev.parsed = m
			ev.evType, _ = m["type"].(string)
			if t, ok := m["text"].(string); ok {
				ev.text = t
				ev.hasText = true
			} else if _, exists := m["text"]; !exists {
				ev.hasText = true
			}
			ev.valid = true
			if ev.evType == "user" {
				lastUserIdx = len(events)
			}
		}
		events = append(events, ev)
	}
	if err := rows.Close(); err != nil {
		return nil, -1, fmt.Errorf("close session events rows: %w", err)
	}
	if err := rows.Err(); err != nil {
		return nil, -1, fmt.Errorf("iterate session events rows: %w", err)
	}
	return events, lastUserIdx, nil
}

func (s *Store) CompactSessionTurnEvents(ctx context.Context, sessionID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin compact session events: %w", err)
	}
	defer tx.Rollback()

	var minID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(id), 0) FROM session_events WHERE session_id = ? AND payload LIKE '%"user"%'`,
		sessionID,
	).Scan(&minID); err != nil {
		return fmt.Errorf("find last user event for compaction: %w", err)
	}

	events, lastUserIdx, err := loadSessionEventsForCompaction(ctx, tx, sessionID, minID)
	if err != nil {
		return err
	}
	if minID > 0 && (len(events) == 0 || !events[0].valid || events[0].evType != "user") {
		events, lastUserIdx, err = loadSessionEventsForCompaction(ctx, tx, sessionID, 0)
		if err != nil {
			return err
		}
	}

	startIdx := lastUserIdx + 1
	if startIdx >= len(events) {
		return tx.Commit()
	}

	var deleteIDs []int64
	i := startIdx
	for i < len(events) {
		cur := events[i]
		if !cur.valid || !cur.hasText || !isCompactableChunkType(cur.evType) {
			i++
			continue
		}

		j := i + 1
		for j < len(events) {
			nxt := events[j]
			if !nxt.valid || !nxt.hasText || nxt.evType != cur.evType || !sameEventAttributesExceptText(cur.parsed, nxt.parsed) {
				break
			}
			j++
		}

		if j-i > 1 {
			var sb strings.Builder
			for k := i; k < j; k++ {
				sb.WriteString(events[k].text)
			}
			cur.parsed["text"] = sb.String()
			merged, err := json.Marshal(cur.parsed)
			if err != nil {
				return fmt.Errorf("marshal compacted event: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE session_events SET payload = ? WHERE id = ?`, string(merged), cur.id); err != nil {
				return fmt.Errorf("update compacted event: %w", err)
			}
			for k := i + 1; k < j; k++ {
				deleteIDs = append(deleteIDs, events[k].id)
			}
		}
		i = j
	}

	if len(deleteIDs) > 0 {
		stmt, err := tx.PrepareContext(ctx, `DELETE FROM session_events WHERE id = ?`)
		if err != nil {
			return fmt.Errorf("prepare delete compacted events: %w", err)
		}
		defer stmt.Close()
		for _, id := range deleteIDs {
			if _, err := stmt.ExecContext(ctx, id); err != nil {
				return fmt.Errorf("delete compacted event %d: %w", id, err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit compact session events: %w", err)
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

func normalizeCustomProviderCategory(c string) string {
	switch c {
	case "other":
		return "other"
	default:
		return "custom"
	}
}

func (s *Store) CreateCustomProvider(ctx context.Context, p CustomProvider) (CustomProvider, error) {
	encKey, err := s.encrypt(p.APIKey)
	if err != nil {
		return CustomProvider{}, fmt.Errorf("encrypt custom provider api key: %w", err)
	}
	category := normalizeCustomProviderCategory(p.Category)
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO custom_providers (id, name, base_url, api_key, model, category) VALUES (?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.BaseURL, encKey, p.Model, category,
	)
	if err != nil {
		return CustomProvider{}, fmt.Errorf("insert custom provider: %w", err)
	}
	return s.GetCustomProvider(ctx, p.ID)
}

func (s *Store) GetCustomProvider(ctx context.Context, id string) (CustomProvider, error) {
	var p CustomProvider
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, base_url, api_key, model, category, created_at FROM custom_providers WHERE id = ?`,
		id,
	).Scan(&p.ID, &p.Name, &p.BaseURL, &p.APIKey, &p.Model, &p.Category, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return CustomProvider{}, ErrNotFound
	}
	if err != nil {
		return CustomProvider{}, fmt.Errorf("get custom provider: %w", err)
	}
	p.APIKey, err = s.decrypt(p.APIKey)
	if err != nil {
		return CustomProvider{}, fmt.Errorf("decrypt custom provider api key: %w", err)
	}
	p.Category = normalizeCustomProviderCategory(p.Category)
	return p, nil
}

func (s *Store) ListCustomProviders(ctx context.Context) ([]CustomProvider, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, base_url, api_key, model, category, created_at FROM custom_providers ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list custom providers: %w", err)
	}
	defer rows.Close()

	out := make([]CustomProvider, 0)
	for rows.Next() {
		var p CustomProvider
		if err := rows.Scan(&p.ID, &p.Name, &p.BaseURL, &p.APIKey, &p.Model, &p.Category, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan custom provider: %w", err)
		}
		p.APIKey, err = s.decrypt(p.APIKey)
		if err != nil {
			return nil, fmt.Errorf("decrypt custom provider api key: %w", err)
		}
		p.Category = normalizeCustomProviderCategory(p.Category)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) UpdateCustomProvider(ctx context.Context, p CustomProvider) (CustomProvider, error) {
	encKey, err := s.encrypt(p.APIKey)
	if err != nil {
		return CustomProvider{}, fmt.Errorf("encrypt custom provider api key: %w", err)
	}
	category := normalizeCustomProviderCategory(p.Category)
	res, err := s.db.ExecContext(ctx,
		`UPDATE custom_providers SET name = ?, base_url = ?, api_key = ?, model = ?, category = ? WHERE id = ?`,
		p.Name, p.BaseURL, encKey, p.Model, category, p.ID,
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
	encEnv, err := s.encrypt(m.EnvJSON)
	if err != nil {
		return MCPServer{}, fmt.Errorf("encrypt mcp env: %w", err)
	}
	encHeaders, err := s.encrypt(m.HeadersJSON)
	if err != nil {
		return MCPServer{}, fmt.Errorf("encrypt mcp headers: %w", err)
	}
	enabledVal := 0
	if m.Enabled {
		enabledVal = 1
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO mcp_servers (id, name, transport, command, args_json, env_json, url, headers_json, enabled)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.Name, m.Transport, m.Command, m.ArgsJSON, encEnv, m.URL, encHeaders, enabledVal,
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
	m.EnvJSON, err = s.decrypt(m.EnvJSON)
	if err != nil {
		return MCPServer{}, fmt.Errorf("decrypt mcp env: %w", err)
	}
	m.HeadersJSON, err = s.decrypt(m.HeadersJSON)
	if err != nil {
		return MCPServer{}, fmt.Errorf("decrypt mcp headers: %w", err)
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
		m.EnvJSON, err = s.decrypt(m.EnvJSON)
		if err != nil {
			return nil, fmt.Errorf("decrypt mcp env: %w", err)
		}
		m.HeadersJSON, err = s.decrypt(m.HeadersJSON)
		if err != nil {
			return nil, fmt.Errorf("decrypt mcp headers: %w", err)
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
		if isSecretSettingKey(k) {
			v, err = s.decrypt(v)
			if err != nil {
				return nil, fmt.Errorf("decrypt app setting %q: %w", k, err)
			}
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
	if isSecretSettingKey(key) {
		val, err = s.decrypt(val)
		if err != nil {
			return "", fmt.Errorf("decrypt app setting %q: %w", key, err)
		}
	}
	return val, nil
}

func (s *Store) SetAppSetting(ctx context.Context, key, value string) error {
	storeVal := value
	if isSecretSettingKey(key) {
		var err error
		storeVal, err = s.encrypt(value)
		if err != nil {
			return fmt.Errorf("encrypt app setting %q: %w", key, err)
		}
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO app_settings (key, value, updated_at)
		 VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`,
		key, storeVal,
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

type PairedDevice struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	TokenHash  string     `json:"-"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

func (d PairedDevice) IsExpired(now time.Time) bool {
	return d.ExpiresAt != nil && !d.ExpiresAt.IsZero() && now.After(*d.ExpiresAt)
}

func scanPairedDevice(scanner interface{ Scan(dest ...any) error }) (PairedDevice, error) {
	var d PairedDevice
	var lastSeen, expires sql.NullTime
	if err := scanner.Scan(&d.ID, &d.Name, &d.TokenHash, &lastSeen, &expires, &d.CreatedAt); err != nil {
		return PairedDevice{}, err
	}
	if lastSeen.Valid {
		t := lastSeen.Time
		d.LastSeenAt = &t
	}
	if expires.Valid {
		t := expires.Time
		d.ExpiresAt = &t
	}
	return d, nil
}

func (s *Store) CreatePairedDevice(ctx context.Context, d PairedDevice) (PairedDevice, error) {
	var lastSeen, expires sql.NullTime
	if d.LastSeenAt != nil {
		lastSeen = sql.NullTime{Time: d.LastSeenAt.UTC(), Valid: true}
	}
	if d.ExpiresAt != nil {
		expires = sql.NullTime{Time: d.ExpiresAt.UTC(), Valid: true}
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO paired_devices (id, name, token_hash, last_seen_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		d.ID, d.Name, d.TokenHash, lastSeen, expires,
	)
	if err != nil {
		return PairedDevice{}, fmt.Errorf("insert paired device: %w", err)
	}
	return s.GetPairedDeviceByTokenHash(ctx, d.TokenHash)
}

func (s *Store) ListPairedDevices(ctx context.Context) ([]PairedDevice, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, token_hash, last_seen_at, expires_at, created_at FROM paired_devices ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list paired devices: %w", err)
	}
	defer rows.Close()

	out := make([]PairedDevice, 0)
	for rows.Next() {
		d, err := scanPairedDevice(rows)
		if err != nil {
			return nil, fmt.Errorf("scan paired device: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) GetPairedDeviceByTokenHash(ctx context.Context, tokenHash string) (PairedDevice, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, name, token_hash, last_seen_at, expires_at, created_at FROM paired_devices WHERE token_hash = ?`,
		tokenHash,
	)
	d, err := scanPairedDevice(row)
	if errors.Is(err, sql.ErrNoRows) {
		return PairedDevice{}, ErrNotFound
	}
	if err != nil {
		return PairedDevice{}, fmt.Errorf("get paired device: %w", err)
	}
	return d, nil
}

func (s *Store) TouchPairedDeviceLastSeen(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE paired_devices SET last_seen_at = CURRENT_TIMESTAMP WHERE id = ?`,
		id,
	)
	if err != nil {
		return fmt.Errorf("touch paired device: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeletePairedDevice(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM paired_devices WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete paired device: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

type SpawnProposalState struct {
	Status string `json:"status"`
	Count  int    `json:"count"`
}

func (s *Store) ListSpawnProposalStates(ctx context.Context, sessionID string) (map[string]SpawnProposalState, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT proposal_key, status, spawned_count FROM spawn_proposal_states WHERE session_id = ?`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("list spawn proposal states: %w", err)
	}
	defer rows.Close()

	out := make(map[string]SpawnProposalState)
	for rows.Next() {
		var key string
		var st SpawnProposalState
		if err := rows.Scan(&key, &st.Status, &st.Count); err != nil {
			return nil, fmt.Errorf("scan spawn proposal state: %w", err)
		}
		out[key] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate spawn proposal states: %w", err)
	}
	return out, nil
}

func (s *Store) UpsertSpawnProposalState(ctx context.Context, sessionID, proposalKey string, st SpawnProposalState) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO spawn_proposal_states (session_id, proposal_key, status, spawned_count, updated_at)
		VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(session_id, proposal_key) DO UPDATE SET
			status = excluded.status,
			spawned_count = excluded.spawned_count,
			updated_at = CURRENT_TIMESTAMP`,
		sessionID, proposalKey, st.Status, st.Count,
	)
	if err != nil {
		return fmt.Errorf("upsert spawn proposal state: %w", err)
	}
	return nil
}
