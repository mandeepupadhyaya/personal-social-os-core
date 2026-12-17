package personalos

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const createWorkspaceClientStateTableSQL = `
CREATE TABLE IF NOT EXISTS personal_os_workspace_client_state (
    workspace_id TEXT PRIMARY KEY,
    state_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
)`

// GetWorkspaceClientState loads the cloud-persisted UI workspace state (drafts, templates,
// theme, preferences, notifications, audit log) for a workspace from PostgreSQL.
func (r *Repository) GetWorkspaceClientState(ctx context.Context, workspaceID string) (map[string]any, time.Time, error) {
	if r.exec == nil {
		return nil, time.Time{}, errors.New("sql executor is nil")
	}
	ws := strings.TrimSpace(workspaceID)
	if ws == "" {
		return nil, time.Time{}, errors.New("workspace_id is required")
	}
	if _, err := r.exec.ExecContext(ctx, createWorkspaceClientStateTableSQL); err != nil {
		return nil, time.Time{}, err
	}
	var raw []byte
	var updatedAt time.Time
	err := r.exec.QueryRowContext(
		ctx,
		`SELECT state_json, updated_at FROM personal_os_workspace_client_state WHERE workspace_id = $1`,
		ws,
	).Scan(&raw, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]any{}, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	out := make(map[string]any)
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			return map[string]any{}, updatedAt, nil
		}
	}
	return out, updatedAt, nil
}

// UpsertWorkspaceClientState persists the full cloud workspace UI state into PostgreSQL.
func (r *Repository) UpsertWorkspaceClientState(ctx context.Context, workspaceID string, state map[string]any) (time.Time, error) {
	if r.exec == nil {
		return time.Time{}, errors.New("sql executor is nil")
	}
	ws := strings.TrimSpace(workspaceID)
	if ws == "" {
		return time.Time{}, errors.New("workspace_id is required")
	}
	if _, err := r.exec.ExecContext(ctx, createWorkspaceClientStateTableSQL); err != nil {
		return time.Time{}, err
	}
	if state == nil {
		state = map[string]any{}
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return time.Time{}, err
	}
	now := time.Now().UTC()
	_, err = r.exec.ExecContext(
		ctx,
		`INSERT INTO personal_os_workspace_client_state (workspace_id, state_json, updated_at)
		 VALUES ($1, $2::jsonb, $3)
		 ON CONFLICT (workspace_id) DO UPDATE SET state_json = EXCLUDED.state_json, updated_at = EXCLUDED.updated_at`,
		ws,
		string(raw),
		now,
	)
	if err != nil {
		return time.Time{}, err
	}
	return now, nil
}
