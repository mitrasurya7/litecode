package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type PromptTemplate struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

type SessionUsage struct {
	SessionID    string `json:"session_id"`
	WorkspaceID  string `json:"workspace_id"`
	ModelID      string `json:"model_id"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	CachedTokens int    `json:"cached_tokens"`
	TotalTokens  int    `json:"total_tokens"`
}

type ModelUsageSummary struct {
	ModelID      string `json:"model_id"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	CachedTokens int    `json:"cached_tokens"`
	TotalTokens  int    `json:"total_tokens"`
	Turns        int    `json:"turns"`
}

type UsageSummary struct {
	WorkspaceID  string              `json:"workspace_id,omitempty"`
	SessionID    string              `json:"session_id,omitempty"`
	InputTokens  int                 `json:"input_tokens"`
	OutputTokens int                 `json:"output_tokens"`
	CachedTokens int                 `json:"cached_tokens"`
	TotalTokens  int                 `json:"total_tokens"`
	Turns        int                 `json:"turns"`
	Sessions     int                 `json:"sessions,omitempty"`
	ByModel      []ModelUsageSummary `json:"by_model,omitempty"`
}

type WorkspaceUsageItem struct {
	WorkspaceID   string `json:"workspace_id"`
	WorkspaceName string `json:"workspace_name"`
	InputTokens   int    `json:"input_tokens"`
	OutputTokens  int    `json:"output_tokens"`
	CachedTokens  int    `json:"cached_tokens"`
	TotalTokens   int    `json:"total_tokens"`
	Turns         int    `json:"turns"`
	Sessions      int    `json:"sessions"`
}

type UsageSeriesPoint struct {
	Bucket      string `json:"bucket"`
	TotalTokens int    `json:"total_tokens"`
	Turns       int    `json:"turns"`
}

type UsageOverview struct {
	Period       string               `json:"period"`
	InputTokens  int                  `json:"input_tokens"`
	OutputTokens int                  `json:"output_tokens"`
	CachedTokens int                  `json:"cached_tokens"`
	TotalTokens  int                  `json:"total_tokens"`
	Turns        int                  `json:"turns"`
	Sessions     int                  `json:"sessions"`
	ByWorkspace  []WorkspaceUsageItem `json:"by_workspace"`
	ByModel      []ModelUsageSummary  `json:"by_model"`
	Series       []UsageSeriesPoint   `json:"series"`
}

func (s *Store) ListPromptTemplates(ctx context.Context) ([]PromptTemplate, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, title, content, created_at FROM prompt_templates ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list prompt templates: %w", err)
	}
	defer rows.Close()

	out := make([]PromptTemplate, 0)
	for rows.Next() {
		var t PromptTemplate
		if err := rows.Scan(&t.ID, &t.Title, &t.Content, &t.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan prompt template: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) GetPromptTemplate(ctx context.Context, id string) (PromptTemplate, error) {
	var t PromptTemplate
	err := s.db.QueryRowContext(ctx,
		`SELECT id, title, content, created_at FROM prompt_templates WHERE id = ?`, id,
	).Scan(&t.ID, &t.Title, &t.Content, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PromptTemplate{}, ErrNotFound
	}
	if err != nil {
		return PromptTemplate{}, fmt.Errorf("get prompt template: %w", err)
	}
	return t, nil
}

func (s *Store) CreatePromptTemplate(ctx context.Context, t PromptTemplate) (PromptTemplate, error) {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO prompt_templates (id, title, content) VALUES (?, ?, ?)`,
		t.ID, t.Title, t.Content,
	)
	if err != nil {
		return PromptTemplate{}, fmt.Errorf("insert prompt template: %w", err)
	}
	return s.GetPromptTemplate(ctx, t.ID)
}

func (s *Store) UpdatePromptTemplate(ctx context.Context, id, title, content string) (PromptTemplate, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE prompt_templates SET title = ?, content = ? WHERE id = ?`,
		title, content, id,
	)
	if err != nil {
		return PromptTemplate{}, fmt.Errorf("update prompt template: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return PromptTemplate{}, ErrNotFound
	}
	return s.GetPromptTemplate(ctx, id)
}

func (s *Store) DeletePromptTemplate(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM prompt_templates WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete prompt template: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) RecordSessionUsage(ctx context.Context, u SessionUsage) error {
	total := u.TotalTokens
	if total <= 0 {
		total = u.InputTokens + u.OutputTokens
	}
	if total <= 0 && u.InputTokens <= 0 && u.OutputTokens <= 0 && u.CachedTokens <= 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO session_usage (session_id, workspace_id, model_id, input_tokens, output_tokens, cached_tokens, total_tokens)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		u.SessionID, u.WorkspaceID, u.ModelID, u.InputTokens, u.OutputTokens, u.CachedTokens, total,
	)
	if err != nil {
		return fmt.Errorf("record session usage: %w", err)
	}
	return nil
}

func (s *Store) GetWorkspaceUsageSummary(ctx context.Context, workspaceID string) (UsageSummary, error) {
	summary := UsageSummary{
		WorkspaceID: workspaceID,
		ByModel:     make([]ModelUsageSummary, 0),
	}
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), COALESCE(SUM(cached_tokens),0),
		        COALESCE(SUM(total_tokens),0), COUNT(*), COUNT(DISTINCT session_id)
		 FROM session_usage WHERE workspace_id = ?`,
		workspaceID,
	).Scan(&summary.InputTokens, &summary.OutputTokens, &summary.CachedTokens, &summary.TotalTokens, &summary.Turns, &summary.Sessions)
	if err != nil {
		return UsageSummary{}, fmt.Errorf("workspace usage totals: %w", err)
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT COALESCE(model_id, ''), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
		        COALESCE(SUM(cached_tokens),0), COALESCE(SUM(total_tokens),0), COUNT(*)
		 FROM session_usage WHERE workspace_id = ?
		 GROUP BY model_id ORDER BY SUM(total_tokens) DESC`,
		workspaceID,
	)
	if err != nil {
		return UsageSummary{}, fmt.Errorf("workspace usage by model: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var m ModelUsageSummary
		if err := rows.Scan(&m.ModelID, &m.InputTokens, &m.OutputTokens, &m.CachedTokens, &m.TotalTokens, &m.Turns); err != nil {
			return UsageSummary{}, fmt.Errorf("scan model usage: %w", err)
		}
		summary.ByModel = append(summary.ByModel, m)
	}
	return summary, rows.Err()
}

func (s *Store) GetSessionUsageSummary(ctx context.Context, sessionID string) (UsageSummary, error) {
	summary := UsageSummary{SessionID: sessionID}
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), COALESCE(SUM(cached_tokens),0),
		        COALESCE(SUM(total_tokens),0), COUNT(*)
		 FROM session_usage WHERE session_id = ?`,
		sessionID,
	).Scan(&summary.InputTokens, &summary.OutputTokens, &summary.CachedTokens, &summary.TotalTokens, &summary.Turns)
	if err != nil {
		return UsageSummary{}, fmt.Errorf("session usage totals: %w", err)
	}
	return summary, nil
}

func (s *Store) GetUsageOverview(ctx context.Context, period string, since *time.Time) (UsageOverview, error) {
	overview := UsageOverview{
		Period:      period,
		ByWorkspace: make([]WorkspaceUsageItem, 0),
		ByModel:     make([]ModelUsageSummary, 0),
		Series:      make([]UsageSeriesPoint, 0),
	}
	var whereClause string
	var args []any
	if since != nil {
		whereClause = " WHERE u.created_at >= ?"
		args = append(args, since.UTC().Format("2006-01-02 15:04:05"))
	}

	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(u.input_tokens),0), COALESCE(SUM(u.output_tokens),0), COALESCE(SUM(u.cached_tokens),0),
		        COALESCE(SUM(u.total_tokens),0), COUNT(*), COUNT(DISTINCT u.session_id)
		 FROM session_usage u`+whereClause,
		args...,
	).Scan(&overview.InputTokens, &overview.OutputTokens, &overview.CachedTokens, &overview.TotalTokens, &overview.Turns, &overview.Sessions)
	if err != nil {
		return UsageOverview{}, fmt.Errorf("usage overview totals: %w", err)
	}

	wsRows, err := s.db.QueryContext(ctx,
		`SELECT u.workspace_id, COALESCE(w.name, u.workspace_id),
		        COALESCE(SUM(u.input_tokens),0), COALESCE(SUM(u.output_tokens),0), COALESCE(SUM(u.cached_tokens),0),
		        COALESCE(SUM(u.total_tokens),0), COUNT(*), COUNT(DISTINCT u.session_id)
		 FROM session_usage u
		 LEFT JOIN workspaces w ON w.id = u.workspace_id`+whereClause+`
		 GROUP BY u.workspace_id ORDER BY SUM(u.total_tokens) DESC`,
		args...,
	)
	if err != nil {
		return UsageOverview{}, fmt.Errorf("usage overview by workspace: %w", err)
	}
	defer wsRows.Close()
	for wsRows.Next() {
		var item WorkspaceUsageItem
		if err := wsRows.Scan(
			&item.WorkspaceID, &item.WorkspaceName,
			&item.InputTokens, &item.OutputTokens, &item.CachedTokens,
			&item.TotalTokens, &item.Turns, &item.Sessions,
		); err != nil {
			return UsageOverview{}, fmt.Errorf("scan workspace usage: %w", err)
		}
		overview.ByWorkspace = append(overview.ByWorkspace, item)
	}
	if err := wsRows.Err(); err != nil {
		return UsageOverview{}, err
	}

	modelRows, err := s.db.QueryContext(ctx,
		`SELECT COALESCE(u.model_id, ''), COALESCE(SUM(u.input_tokens),0), COALESCE(SUM(u.output_tokens),0),
		        COALESCE(SUM(u.cached_tokens),0), COALESCE(SUM(u.total_tokens),0), COUNT(*)
		 FROM session_usage u`+whereClause+`
		 GROUP BY u.model_id ORDER BY SUM(u.total_tokens) DESC`,
		args...,
	)
	if err != nil {
		return UsageOverview{}, fmt.Errorf("usage overview by model: %w", err)
	}
	defer modelRows.Close()
	for modelRows.Next() {
		var m ModelUsageSummary
		if err := modelRows.Scan(&m.ModelID, &m.InputTokens, &m.OutputTokens, &m.CachedTokens, &m.TotalTokens, &m.Turns); err != nil {
			return UsageOverview{}, fmt.Errorf("scan model usage: %w", err)
		}
		overview.ByModel = append(overview.ByModel, m)
	}
	if err := modelRows.Err(); err != nil {
		return UsageOverview{}, err
	}

	bucketFmt := "%Y-%m"
	switch period {
	case "day":
		bucketFmt = "%Y-%m-%d %H:00"
	case "month":
		bucketFmt = "%Y-%m-%d"
	}
	seriesRows, err := s.db.QueryContext(ctx,
		`SELECT strftime('`+bucketFmt+`', u.created_at, 'localtime') AS bucket,
		        COALESCE(SUM(u.total_tokens),0), COUNT(*)
		 FROM session_usage u`+whereClause+`
		 GROUP BY bucket ORDER BY bucket ASC`,
		args...,
	)
	if err != nil {
		return UsageOverview{}, fmt.Errorf("usage overview series: %w", err)
	}
	defer seriesRows.Close()
	for seriesRows.Next() {
		var pt UsageSeriesPoint
		if err := seriesRows.Scan(&pt.Bucket, &pt.TotalTokens, &pt.Turns); err != nil {
			return UsageOverview{}, fmt.Errorf("scan usage series: %w", err)
		}
		overview.Series = append(overview.Series, pt)
	}
	return overview, seriesRows.Err()
}

func (s *Store) ResetUsage(ctx context.Context, workspaceID string) (int64, error) {
	var (
		res sql.Result
		err error
	)
	if workspaceID == "" {
		res, err = s.db.ExecContext(ctx, `DELETE FROM session_usage`)
	} else {
		res, err = s.db.ExecContext(ctx, `DELETE FROM session_usage WHERE workspace_id = ?`, workspaceID)
	}
	if err != nil {
		return 0, fmt.Errorf("reset session usage: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}
