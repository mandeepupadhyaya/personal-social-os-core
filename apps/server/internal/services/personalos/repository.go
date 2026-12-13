package personalos

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// SQLExecutor is satisfied directly by OpenPost's *sql.DB (db.DB on *bun.DB) and *sql.Tx.
type SQLExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// SQLQuerier is an optional multi-row query interface satisfied by *sql.DB and *sql.Tx.
type SQLQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// WorkspaceSummaryCounts aggregates persisted guardrail and Gemini usage totals from migrations 0074-0078.
type WorkspaceSummaryCounts struct {
	PendingApprovals     int     `json:"pending_approvals"`
	UncertainTimeouts    int     `json:"uncertain_timeouts"`
	ActiveAutopilotCount int     `json:"active_autopilot_count"`
	GeminiTotalCalls     int     `json:"gemini_total_calls"`
	GeminiTotalTokens    int64   `json:"gemini_total_tokens"`
	GeminiTotalCostUSD   float64 `json:"gemini_total_cost_usd"`
}

// Repository provides concrete PostgreSQL persistence for migrations 0074–0080
// matching OpenPost's UTC timestamptz + pgx/v5 parameter conventions.
type Repository struct {
	exec SQLExecutor
}

func NewRepository(exec SQLExecutor) *Repository {
	return &Repository{exec: exec}
}

// GetWorkspaceSummary reads persisted Gemini token/USD totals, pending approvals,
// uncertain_timeout deliveries, and active autopilot grants from migrations 0074-0078.
func (r *Repository) GetWorkspaceSummary(ctx context.Context, workspaceID string) (WorkspaceSummaryCounts, error) {
	if r.exec == nil {
		return WorkspaceSummaryCounts{}, errors.New("sql executor is nil")
	}
	if strings.TrimSpace(workspaceID) == "" {
		return WorkspaceSummaryCounts{}, errors.New("workspace_id is required")
	}
	const q = `
SELECT
    (SELECT COUNT(*) FROM personal_os_publication_approvals WHERE workspace_id = $1 AND approval_state = 'pending_approval'),
    (SELECT COUNT(*) FROM personal_os_destination_deliveries WHERE workspace_id = $1 AND (delivery_state = 'uncertain_timeout' OR reconciliation_required = TRUE)),
    (SELECT COUNT(*) FROM personal_os_autopilot_policies WHERE workspace_id = $1 AND enabled = TRUE AND revoked_at IS NULL),
    (SELECT COUNT(*) FROM personal_os_ai_usage_events WHERE workspace_id = $1),
    (SELECT COALESCE(SUM(prompt_tokens + output_tokens), 0) FROM personal_os_ai_usage_events WHERE workspace_id = $1),
    (SELECT COALESCE(SUM(estimated_cost_usd), 0)::double precision FROM personal_os_ai_usage_events WHERE workspace_id = $1);`
	row := r.exec.QueryRowContext(ctx, q, workspaceID)
	if row == nil {
		return WorkspaceSummaryCounts{}, errors.New("sql query row returned nil")
	}
	var out WorkspaceSummaryCounts
	if err := row.Scan(
		&out.PendingApprovals,
		&out.UncertainTimeouts,
		&out.ActiveAutopilotCount,
		&out.GeminiTotalCalls,
		&out.GeminiTotalTokens,
		&out.GeminiTotalCostUSD,
	); err != nil {
		return WorkspaceSummaryCounts{}, fmt.Errorf("scan workspace summary: %w", err)
	}
	return out, nil
}

// ListPublicationApprovals reads pending/approved/rejected publications from personal_os_publication_approvals (migration 0074).
func (r *Repository) ListPublicationApprovals(ctx context.Context, workspaceID, stateFilter string) ([]PublicationApproval, error) {
	if r.exec == nil {
		return nil, errors.New("sql executor is nil")
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return nil, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT publication_id::text, workspace_id::text, approval_state, COALESCE(approved_by_user_id::text, ''), approved_at, COALESCE(decision_reason, '')
FROM personal_os_publication_approvals
WHERE workspace_id = $1 AND ($2 = '' OR approval_state = $2)
ORDER BY updated_at DESC;`
	rows, err := q.QueryContext(ctx, query, workspaceID, strings.TrimSpace(stateFilter))
	if err != nil {
		return nil, fmt.Errorf("query publication approvals: %w", err)
	}
	defer rows.Close()

	out := make([]PublicationApproval, 0)
	for rows.Next() {
		var a PublicationApproval
		var stateStr string
		var approvedAt sql.NullTime
		if err := rows.Scan(&a.PublicationID, &a.WorkspaceID, &stateStr, &a.ApprovedByUserID, &approvedAt, &a.Reason); err != nil {
			return nil, fmt.Errorf("scan publication approval: %w", err)
		}
		a.State = ApprovalState(stateStr)
		if approvedAt.Valid {
			t := approvedAt.Time.UTC()
			a.ApprovedAt = &t
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListDestinationDeliveries reads per-destination deliveries from personal_os_destination_deliveries (migration 0076).
func (r *Repository) ListDestinationDeliveries(ctx context.Context, workspaceID, stateFilter string) ([]DestinationDelivery, error) {
	if r.exec == nil {
		return nil, errors.New("sql executor is nil")
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return nil, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT id::text, workspace_id::text, source_publication_id::text, destination_account_id::text, platform,
       idempotency_key, delivery_state, attempt_count, max_attempts,
       COALESCE(external_post_id, ''), COALESCE(last_error_code, ''), COALESCE(last_error_message, ''),
       reconciliation_required
FROM personal_os_destination_deliveries
WHERE workspace_id = $1 AND ($2 = '' OR delivery_state = $2)
ORDER BY updated_at DESC;`
	rows, err := q.QueryContext(ctx, query, workspaceID, strings.TrimSpace(stateFilter))
	if err != nil {
		return nil, fmt.Errorf("query destination deliveries: %w", err)
	}
	defer rows.Close()

	out := make([]DestinationDelivery, 0)
	for rows.Next() {
		var d DestinationDelivery
		var stateStr string
		if err := rows.Scan(
			&d.ID, &d.WorkspaceID, &d.SourcePublicationID, &d.DestinationAccountID, &d.Platform,
			&d.IdempotencyKey, &stateStr, &d.AttemptCount, &d.MaxAttempts,
			&d.ExternalPostID, &d.LastErrorCode, &d.LastErrorMessage,
			&d.ReconciliationRequired,
		); err != nil {
			return nil, fmt.Errorf("scan destination delivery: %w", err)
		}
		d.State = DeliveryState(stateStr)
		out = append(out, d)
	}
	return out, rows.Err()
}

// InsertOfficialAnalytics persists an official_api analytics snapshot in personal_os_official_analytics (migration 0078).
func (r *Repository) InsertOfficialAnalytics(ctx context.Context, snap OfficialMetricSnapshot) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	if snap.Source != AnalyticsSourceOfficialAPI {
		return fmt.Errorf("analytics source %q rejected: only %q is allowed", snap.Source, AnalyticsSourceOfficialAPI)
	}
	ts := snap.CollectedAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	const q = `
INSERT INTO personal_os_official_analytics (
    workspace_id, publication_id, platform, external_post_id, source,
    impressions, likes, comments, shares, collected_at
) VALUES ($1, $2, $3, $4, 'official_api', $5, $6, $7, $8, $9);`
	_, err := r.exec.ExecContext(
		ctx, q,
		snap.WorkspaceID, snap.PublicationID, snap.Platform, snap.ExternalPostID,
		snap.Impressions, snap.Likes, snap.Comments, snap.Shares, ts.UTC(),
	)
	return err
}

// ListOfficialAnalytics reads official_api metrics from personal_os_official_analytics (migration 0078).
func (r *Repository) ListOfficialAnalytics(ctx context.Context, workspaceID, platform string) ([]OfficialMetricSnapshot, error) {
	if r.exec == nil {
		return nil, errors.New("sql executor is nil")
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return nil, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT workspace_id::text, publication_id::text, platform, external_post_id, source,
       impressions, likes, comments, shares, collected_at
FROM personal_os_official_analytics
WHERE workspace_id = $1 AND ($2 = '' OR platform = $2) AND source = 'official_api'
ORDER BY collected_at DESC;`
	rows, err := q.QueryContext(ctx, query, workspaceID, strings.TrimSpace(platform))
	if err != nil {
		return nil, fmt.Errorf("query official analytics: %w", err)
	}
	defer rows.Close()

	out := make([]OfficialMetricSnapshot, 0)
	for rows.Next() {
		var s OfficialMetricSnapshot
		if err := rows.Scan(
			&s.WorkspaceID, &s.PublicationID, &s.Platform, &s.ExternalPostID, &s.Source,
			&s.Impressions, &s.Likes, &s.Comments, &s.Shares, &s.CollectedAt,
		); err != nil {
			return nil, fmt.Errorf("scan official analytics: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// UpsertAutopilotPolicy persists an opt-in bounded autopilot policy grant in personal_os_autopilot_policies (migration 0078).
func (r *Repository) UpsertAutopilotPolicy(ctx context.Context, p AutopilotPolicy) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	const q = `
INSERT INTO personal_os_autopilot_policies (
    workspace_id, platform, enabled, allowed_categories, max_auto_per_day, max_auto_per_week, revoked_at, updated_at
) VALUES ($1, $2, $3, $4::text[], $5, $6, $7, NOW())
ON CONFLICT (workspace_id, platform) DO UPDATE SET
    enabled = EXCLUDED.enabled,
    allowed_categories = EXCLUDED.allowed_categories,
    max_auto_per_day = EXCLUDED.max_auto_per_day,
    max_auto_per_week = EXCLUDED.max_auto_per_week,
    revoked_at = EXCLUDED.revoked_at,
    updated_at = NOW();`
	_, err := r.exec.ExecContext(
		ctx, q,
		p.WorkspaceID, p.Platform, p.Enabled, pgTextArray(p.AllowedCategories), p.MaxAutoPerDay, p.MaxAutoPerWeek, p.RevokedAt,
	)
	return err
}

// ListAutopilotPolicies reads bounded autopilot grants from personal_os_autopilot_policies (migration 0078).
func (r *Repository) ListAutopilotPolicies(ctx context.Context, workspaceID string) ([]AutopilotPolicy, error) {
	if r.exec == nil {
		return nil, errors.New("sql executor is nil")
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return nil, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT workspace_id::text, platform, enabled, COALESCE(array_to_string(allowed_categories, ','), ''),
       max_auto_per_day, max_auto_per_week, revoked_at
FROM personal_os_autopilot_policies
WHERE workspace_id = $1
ORDER BY platform ASC;`
	rows, err := q.QueryContext(ctx, query, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("query autopilot policies: %w", err)
	}
	defer rows.Close()

	out := make([]AutopilotPolicy, 0)
	for rows.Next() {
		var p AutopilotPolicy
		var catsCSV string
		var revokedAt sql.NullTime
		if err := rows.Scan(
			&p.WorkspaceID, &p.Platform, &p.Enabled, &catsCSV,
			&p.MaxAutoPerDay, &p.MaxAutoPerWeek, &revokedAt,
		); err != nil {
			return nil, fmt.Errorf("scan autopilot policy: %w", err)
		}
		if strings.TrimSpace(catsCSV) != "" {
			for _, part := range strings.Split(catsCSV, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					p.AllowedCategories = append(p.AllowedCategories, trimmed)
				}
			}
		}
		if revokedAt.Valid {
			t := revokedAt.Time.UTC()
			p.RevokedAt = &t
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// InsertAutopilotAuditEntry appends an immutable audit record in personal_os_autopilot_audit_log (migration 0078).
func (r *Repository) InsertAutopilotAuditEntry(ctx context.Context, entry AutopilotAuditEntry) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	ts := entry.DecidedAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	const q = `
INSERT INTO personal_os_autopilot_audit_log (
    workspace_id, publication_id, platform, category, allowed, decision_reason, decided_at
) VALUES ($1, $2, $3, $4, $5, $6, $7);`
	_, err := r.exec.ExecContext(
		ctx, q,
		entry.WorkspaceID, entry.PublicationID, entry.Platform, entry.Category,
		entry.Allowed, entry.DecisionReason, ts.UTC(),
	)
	return err
}

// ListAutopilotAuditLog reads immutable autopilot audit entries from personal_os_autopilot_audit_log (migration 0078).
func (r *Repository) ListAutopilotAuditLog(ctx context.Context, workspaceID, platform string) ([]AutopilotAuditEntry, error) {
	if r.exec == nil {
		return nil, errors.New("sql executor is nil")
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return nil, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT workspace_id::text, publication_id::text, platform, category, allowed, decision_reason, decided_at
FROM personal_os_autopilot_audit_log
WHERE workspace_id = $1 AND ($2 = '' OR platform = $2)
ORDER BY decided_at DESC;`
	rows, err := q.QueryContext(ctx, query, workspaceID, strings.TrimSpace(platform))
	if err != nil {
		return nil, fmt.Errorf("query autopilot audit log: %w", err)
	}
	defer rows.Close()

	out := make([]AutopilotAuditEntry, 0)
	for rows.Next() {
		var e AutopilotAuditEntry
		if err := rows.Scan(
			&e.WorkspaceID, &e.PublicationID, &e.Platform, &e.Category,
			&e.Allowed, &e.DecisionReason, &e.DecidedAt,
		); err != nil {
			return nil, fmt.Errorf("scan autopilot audit entry: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RevokeAutopilotPolicy persists immediate autopilot revocation in personal_os_autopilot_policies (migration 0078).
func (r *Repository) RevokeAutopilotPolicy(ctx context.Context, workspaceID, platform string, revokedAt time.Time) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	if strings.TrimSpace(platform) != "" {
		const q = `
UPDATE personal_os_autopilot_policies
SET enabled = FALSE, revoked_at = $3, updated_at = NOW()
WHERE workspace_id = $1 AND platform = $2;`
		_, err := r.exec.ExecContext(ctx, q, workspaceID, platform, revokedAt.UTC())
		return err
	}
	const q = `
UPDATE personal_os_autopilot_policies
SET enabled = FALSE, revoked_at = $2, updated_at = NOW()
WHERE workspace_id = $1;`
	_, err := r.exec.ExecContext(ctx, q, workspaceID, revokedAt.UTC())
	return err
}

// UpsertMediaLibraryAsset persists SHA-256 deduplicated reusable media metadata (migration 0079).
func (r *Repository) UpsertMediaLibraryAsset(ctx context.Context, asset MediaLibraryAsset) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	const q = `
INSERT INTO personal_os_media_library_items (
    id, workspace_id, media_id, content_sha256, provenance, is_immutable,
    original_filename, mime_type, byte_size, tags, collection_name,
    is_favorite, source_attribution, updated_at
) VALUES (
    COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2, COALESCE(NULLIF($3, '')::uuid, gen_random_uuid()),
    $4, $5, TRUE, $6, $7, $8, $9::text[], $10, $11, $12, NOW()
)
ON CONFLICT (workspace_id, content_sha256) DO UPDATE SET
    tags = EXCLUDED.tags,
    collection_name = EXCLUDED.collection_name,
    is_favorite = EXCLUDED.is_favorite,
    source_attribution = EXCLUDED.source_attribution,
    updated_at = NOW();`
	_, err := r.exec.ExecContext(
		ctx, q,
		asset.ID, asset.WorkspaceID, asset.MediaID, asset.ContentSHA256, string(asset.Provenance),
		asset.OriginalFilename, asset.MimeType, asset.ByteSize, pgTextArray(asset.Tags), asset.CollectionName,
		asset.IsFavorite, asset.SourceAttribution,
	)
	return err
}

// OrganizeMediaLibraryAsset updates tags, collection, favorite, and source attribution (migration 0079).
func (r *Repository) OrganizeMediaLibraryAsset(ctx context.Context, workspaceID, assetID string, tags []string, collectionName string, isFavorite bool, sourceAttribution string) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	const q = `
UPDATE personal_os_media_library_items
SET tags = $3::text[], collection_name = $4, is_favorite = $5, source_attribution = $6, updated_at = NOW()
WHERE workspace_id = $1 AND id = $2;`
	_, err := r.exec.ExecContext(ctx, q, workspaceID, assetID, pgTextArray(tags), collectionName, isFavorite, sourceAttribution)
	return err
}

// UpsertNotificationConfig persists notification channels, quiet hours, and minimum severity (migrations 0077/0079).
func (r *Repository) UpsertNotificationConfig(ctx context.Context, cfg NotificationConfig) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	minSeverity := strings.TrimSpace(cfg.MinSeverity)
	if minSeverity == "" {
		minSeverity = "warning"
	}
	const q = `
INSERT INTO personal_os_notification_prefs (
    workspace_id, sandbox_mode, quiet_hours_enabled, quiet_start_hour, quiet_end_hour,
    timezone, enabled_channels, min_severity, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7::text[], $8, NOW())
ON CONFLICT (workspace_id) DO UPDATE SET
    sandbox_mode = EXCLUDED.sandbox_mode,
    quiet_hours_enabled = EXCLUDED.quiet_hours_enabled,
    quiet_start_hour = EXCLUDED.quiet_start_hour,
    quiet_end_hour = EXCLUDED.quiet_end_hour,
    timezone = EXCLUDED.timezone,
    enabled_channels = EXCLUDED.enabled_channels,
    min_severity = EXCLUDED.min_severity,
    updated_at = NOW();`
	_, err := r.exec.ExecContext(
		ctx, q,
		cfg.WorkspaceID, cfg.SandboxMode, cfg.QuietHours.Enabled, cfg.QuietHours.StartHour, cfg.QuietHours.EndHour,
		cfg.QuietHours.Timezone, pgTextArray(cfg.EnabledChannels), minSeverity,
	)
	return err
}

// GetNotificationConfig loads persisted notification preferences from personal_os_notification_prefs (migrations 0077 + 0079).
// Returns (DefaultNotificationConfig(workspaceID), false, nil) when no row exists yet.
func (r *Repository) GetNotificationConfig(ctx context.Context, workspaceID string) (NotificationConfig, bool, error) {
	if r.exec == nil {
		return NotificationConfig{}, false, errors.New("sql executor is nil")
	}
	ws := strings.TrimSpace(workspaceID)
	if ws == "" {
		return DefaultNotificationConfig(""), false, nil
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return NotificationConfig{}, false, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT workspace_id::text, sandbox_mode, quiet_hours_enabled, quiet_start_hour, quiet_end_hour,
       timezone, COALESCE(array_to_string(enabled_channels, ','), ''), min_severity
FROM personal_os_notification_prefs
WHERE workspace_id::text = $1;`
	rows, err := q.QueryContext(ctx, query, ws)
	if err != nil {
		return NotificationConfig{}, false, fmt.Errorf("query notification config: %w", err)
	}
	defer rows.Close()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return NotificationConfig{}, false, err
		}
		return DefaultNotificationConfig(ws), false, nil
	}
	var out NotificationConfig
	var channelsCSV string
	if err := rows.Scan(
		&out.WorkspaceID,
		&out.SandboxMode,
		&out.QuietHours.Enabled,
		&out.QuietHours.StartHour,
		&out.QuietHours.EndHour,
		&out.QuietHours.Timezone,
		&channelsCSV,
		&out.MinSeverity,
	); err != nil {
		return NotificationConfig{}, false, fmt.Errorf("scan notification config: %w", err)
	}
	out.EnabledChannels = make([]string, 0)
	if strings.TrimSpace(channelsCSV) != "" {
		for _, ch := range strings.Split(channelsCSV, ",") {
			if trimmed := strings.TrimSpace(ch); trimmed != "" {
				out.EnabledChannels = append(out.EnabledChannels, trimmed)
			}
		}
	}
	return out, true, rows.Err()
}

// UpsertTemplate persists a reusable template in personal_os_templates (migration 0078).
func (r *Repository) UpsertTemplate(ctx context.Context, tmpl TextTemplate) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	const q = `
INSERT INTO personal_os_templates (
    workspace_id, name, body, required_variables, pillar_label, updated_at
) VALUES ($1, $2, $3, $4::text[], NULLIF($5, ''), NOW())
ON CONFLICT (workspace_id, name) DO UPDATE SET
    body = EXCLUDED.body,
    required_variables = EXCLUDED.required_variables,
    pillar_label = EXCLUDED.pillar_label,
    updated_at = NOW();`
	_, err := r.exec.ExecContext(ctx, q, tmpl.WorkspaceID, tmpl.Name, tmpl.Body, pgTextArray(tmpl.RequiredVariables), tmpl.PillarLabel)
	return err
}

// UpsertHashtagGroup persists a per-platform hashtag group in personal_os_hashtag_groups (migration 0078).
func (r *Repository) UpsertHashtagGroup(ctx context.Context, workspaceID string, group HashtagGroup) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	const q = `
INSERT INTO personal_os_hashtag_groups (
    workspace_id, platform, name, tags
) VALUES ($1, $2, $3, $4::text[])
ON CONFLICT (workspace_id, platform, name) DO UPDATE SET
    tags = EXCLUDED.tags;`
	_, err := r.exec.ExecContext(ctx, q, workspaceID, group.Platform, group.Name, pgTextArray(group.Tags))
	return err
}

// InsertDraftTopicSlot persists a strictly draft-only topic cadence entry in personal_os_topic_cadence_queue (migration 0078).
func (r *Repository) InsertDraftTopicSlot(ctx context.Context, item DraftTopicQueueItem) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	const q = `
INSERT INTO personal_os_topic_cadence_queue (
    id, workspace_id, pillar_label, topic_prompt, target_platforms, draft_only, status, target_slot_at
) VALUES (COALESCE(NULLIF($1, '')::uuid, gen_random_uuid()), $2, $3, $4, $5::text[], TRUE, $6, $7);`
	status := item.Status
	if status == "" {
		status = "draft_queued"
	}
	_, err := r.exec.ExecContext(ctx, q, item.ID, item.WorkspaceID, item.PillarLabel, item.TopicPrompt, pgTextArray(item.TargetPlatforms), status, item.TargetSlotAt)
	return err
}

// SkipDraftTopicSlot marks a draft topic queue slot skipped in personal_os_topic_cadence_queue (migration 0078).
func (r *Repository) SkipDraftTopicSlot(ctx context.Context, workspaceID, slotID string) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	const q = `
UPDATE personal_os_topic_cadence_queue
SET status = 'skipped'
WHERE workspace_id = $1 AND id = $2;`
	_, err := r.exec.ExecContext(ctx, q, workspaceID, slotID)
	return err
}

// UpsertWorkspacePolicy persists personal_os_workspace_policies (migrations 0074 + 0081).
func (r *Repository) UpsertWorkspacePolicy(ctx context.Context, p WorkspacePolicy, aiProvider, aiModel string, fallback bool) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	pausedList := make([]string, 0, len(p.PausedPlatforms))
	for plat, paused := range p.PausedPlatforms {
		if paused {
			if norm := strings.ToLower(strings.TrimSpace(plat)); norm != "" {
				pausedList = append(pausedList, norm)
			}
		}
	}
	sort.Strings(pausedList)
	const q = `
INSERT INTO personal_os_workspace_policies (
    workspace_id, human_approval_required, allow_synthetic_media,
    ai_provider, ai_model, ai_deterministic_fallback,
    workspace_paused, paused_platforms, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8::text[], NOW())
ON CONFLICT (workspace_id) DO UPDATE SET
    human_approval_required = EXCLUDED.human_approval_required,
    allow_synthetic_media = EXCLUDED.allow_synthetic_media,
    ai_provider = EXCLUDED.ai_provider,
    ai_model = EXCLUDED.ai_model,
    ai_deterministic_fallback = EXCLUDED.ai_deterministic_fallback,
    workspace_paused = EXCLUDED.workspace_paused,
    paused_platforms = EXCLUDED.paused_platforms,
    updated_at = NOW();`
	_, err := r.exec.ExecContext(ctx, q, p.WorkspaceID, p.HumanApprovalRequired, p.AllowSyntheticMedia, aiProvider, aiModel, fallback, p.WorkspacePaused, pgTextArray(pausedList))
	return err
}

// GetWorkspacePolicy loads persisted workspace safety & pause settings (migrations 0074 + 0081).
// Returns (DefaultWorkspacePolicy(workspaceID), false, nil) when no row exists yet.
func (r *Repository) GetWorkspacePolicy(ctx context.Context, workspaceID string) (WorkspacePolicy, bool, error) {
	if r.exec == nil {
		return WorkspacePolicy{}, false, errors.New("sql executor is nil")
	}
	wsID := strings.TrimSpace(workspaceID)
	if wsID == "" {
		return DefaultWorkspacePolicy(""), false, nil
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return WorkspacePolicy{}, false, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT workspace_id::text, human_approval_required, allow_synthetic_media,
       workspace_paused, COALESCE(array_to_string(paused_platforms, ','), '')
FROM personal_os_workspace_policies
WHERE workspace_id::text = $1;`
	rows, err := q.QueryContext(ctx, query, wsID)
	if err != nil {
		return WorkspacePolicy{}, false, fmt.Errorf("query workspace policy: %w", err)
	}
	defer rows.Close()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return WorkspacePolicy{}, false, err
		}
		return DefaultWorkspacePolicy(wsID), false, nil
	}
	var out WorkspacePolicy
	var pausedCSV string
	if err := rows.Scan(
		&out.WorkspaceID,
		&out.HumanApprovalRequired,
		&out.AllowSyntheticMedia,
		&out.WorkspacePaused,
		&pausedCSV,
	); err != nil {
		return WorkspacePolicy{}, false, fmt.Errorf("scan workspace policy: %w", err)
	}
	out.PausedPlatforms = make(map[string]bool)
	if strings.TrimSpace(pausedCSV) != "" {
		for _, part := range strings.Split(pausedCSV, ",") {
			if norm := strings.ToLower(strings.TrimSpace(part)); norm != "" {
				out.PausedPlatforms[norm] = true
			}
		}
	}
	return out, true, rows.Err()
}

// UpsertPublicationApproval persists personal_os_publication_approvals (migration 0074).
func (r *Repository) UpsertPublicationApproval(ctx context.Context, a PublicationApproval) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	const q = `
INSERT INTO personal_os_publication_approvals (
    publication_id, workspace_id, approval_state, approved_by_user_id, approved_at, decision_reason, updated_at
) VALUES ($1, $2, $3, NULLIF($4, '')::uuid, $5, $6, NOW())
ON CONFLICT (publication_id) DO UPDATE SET
    approval_state = EXCLUDED.approval_state,
    approved_by_user_id = EXCLUDED.approved_by_user_id,
    approved_at = EXCLUDED.approved_at,
    decision_reason = EXCLUDED.decision_reason,
    updated_at = NOW();`
	approvedByUUID := strings.TrimSpace(a.ApprovedByUserID)
	if _, err := uuid.Parse(approvedByUUID); err != nil {
		approvedByUUID = ""
	}
	_, err := r.exec.ExecContext(ctx, q, a.PublicationID, a.WorkspaceID, string(a.State), approvedByUUID, a.ApprovedAt, a.Reason)
	return err
}

// InsertOriginalMedia persists personal_os_original_media with SHA-256 deduplication (migration 0075).
func (r *Repository) InsertOriginalMedia(ctx context.Context, m OriginalMediaAsset) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	const q = `
INSERT INTO personal_os_original_media (
    media_id, workspace_id, content_sha256, provenance, is_immutable,
    original_filename, mime_type, byte_size
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (workspace_id, content_sha256) DO NOTHING;`
	_, err := r.exec.ExecContext(ctx, q, m.MediaID, m.WorkspaceID, m.ContentSHA256, string(m.Provenance), m.IsImmutable, m.OriginalFilename, m.MimeType, m.ByteSize)
	return err
}

// InsertPreflightCheck persists personal_os_preflight_checks (migration 0075).
func (r *Repository) InsertPreflightCheck(ctx context.Context, workspaceID, publicationID string, res PreflightResult) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	reasons := res.BlockingReasons
	if reasons == nil {
		reasons = []string{}
	}
	reasonsJSON, err := json.Marshal(reasons)
	if err != nil {
		return fmt.Errorf("marshal blocking reasons: %w", err)
	}
	const q = `
INSERT INTO personal_os_preflight_checks (
    workspace_id, publication_id, platform, passed, recommend_skip, blocking_reasons, checked_at
) VALUES ($1, $2, $3, $4, $5, $6::jsonb, NOW());`
	_, err = r.exec.ExecContext(ctx, q, workspaceID, publicationID, res.Platform, res.Passed, res.RecommendSkip, string(reasonsJSON))
	return err
}

// UpsertDestinationDelivery persists personal_os_destination_deliveries (migration 0076).
func (r *Repository) UpsertDestinationDelivery(ctx context.Context, d DestinationDelivery) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	const q = `
INSERT INTO personal_os_destination_deliveries (
    id, workspace_id, source_publication_id, destination_account_id, platform,
    idempotency_key, delivery_state, attempt_count, max_attempts,
    external_post_id, last_error_code, last_error_message,
    reconciliation_required, next_retry_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NULLIF($10, ''), NULLIF($11, ''), NULLIF($12, ''), $13, $14, NOW())
ON CONFLICT (idempotency_key) DO UPDATE SET
    delivery_state = EXCLUDED.delivery_state,
    attempt_count = EXCLUDED.attempt_count,
    external_post_id = COALESCE(EXCLUDED.external_post_id, personal_os_destination_deliveries.external_post_id),
    last_error_code = EXCLUDED.last_error_code,
    last_error_message = EXCLUDED.last_error_message,
    reconciliation_required = EXCLUDED.reconciliation_required,
    next_retry_at = EXCLUDED.next_retry_at,
    updated_at = NOW();`
	_, err := r.exec.ExecContext(
		ctx, q,
		d.ID, d.WorkspaceID, d.SourcePublicationID, d.DestinationAccountID, d.Platform,
		d.IdempotencyKey, string(d.State), d.AttemptCount, d.MaxAttempts,
		d.ExternalPostID, d.LastErrorCode, d.LastErrorMessage,
		d.ReconciliationRequired, d.NextRetryAt,
	)
	return err
}

// UpsertPlatformCadence persists personal_os_platform_cadence (migrations 0077 + 0081).
func (r *Repository) UpsertPlatformCadence(ctx context.Context, workspaceID string, rule PlatformCadenceRule) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	weekdays := make([]int, 0, len(rule.AllowedWeekdays))
	for _, wd := range rule.AllowedWeekdays {
		weekdays = append(weekdays, int(wd))
	}
	tz := strings.TrimSpace(rule.Timezone)
	if tz == "" {
		tz = "Asia/Kolkata"
	}
	const q = `
INSERT INTO personal_os_platform_cadence (
    workspace_id, platform, enabled, max_posts_per_week, min_hours_between_posts,
    allowed_weekdays, preferred_start_hour, preferred_end_hour, timezone, rate_limited_until, updated_at
) VALUES ($1, $2, $3, $4, $5, $6::integer[], $7, $8, $9, $10, NOW())
ON CONFLICT (workspace_id, platform) DO UPDATE SET
    enabled = EXCLUDED.enabled,
    max_posts_per_week = EXCLUDED.max_posts_per_week,
    min_hours_between_posts = EXCLUDED.min_hours_between_posts,
    allowed_weekdays = EXCLUDED.allowed_weekdays,
    preferred_start_hour = EXCLUDED.preferred_start_hour,
    preferred_end_hour = EXCLUDED.preferred_end_hour,
    timezone = EXCLUDED.timezone,
    rate_limited_until = EXCLUDED.rate_limited_until,
    updated_at = NOW();`
	_, err := r.exec.ExecContext(
		ctx, q,
		workspaceID, rule.Platform, rule.Enabled, rule.MaxPostsPerWeek, rule.MinHoursBetweenPosts,
		pgIntArray(weekdays), rule.PreferredStartHour, rule.PreferredEndHour, tz, rule.RateLimitedUntil,
	)
	return err
}

// InsertAIUsageEvent persists personal_os_ai_usage_events (migration 0074).
func (r *Repository) InsertAIUsageEvent(ctx context.Context, workspaceID, publicationID, provider, model, mode string, promptTokens, outputTokens int, costUSD float64, fallbackReason string, recordedAt time.Time) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	const q = `
INSERT INTO personal_os_ai_usage_events (
    workspace_id, publication_id, provider, model, execution_mode,
    prompt_tokens, output_tokens, estimated_cost_usd, fallback_reason, created_at
) VALUES ($1, NULLIF($2, '')::uuid, $3, $4, $5, $6, $7, $8, NULLIF($9, ''), $10);`
	_, err := r.exec.ExecContext(ctx, q, workspaceID, publicationID, provider, model, mode, promptTokens, outputTokens, costUSD, fallbackReason, recordedAt.UTC())
	return err
}

// ListTemplates reads persisted reusable templates from personal_os_templates (migration 0078).
func (r *Repository) ListTemplates(ctx context.Context, workspaceID string) ([]TextTemplate, error) {
	if r.exec == nil {
		return nil, errors.New("sql executor is nil")
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return nil, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT workspace_id::text, name, body, COALESCE(array_to_string(required_variables, ','), ''), COALESCE(pillar_label, '')
FROM personal_os_templates
WHERE workspace_id = $1
ORDER BY updated_at DESC, name ASC;`
	rows, err := q.QueryContext(ctx, query, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("query templates: %w", err)
	}
	defer rows.Close()

	out := make([]TextTemplate, 0)
	for rows.Next() {
		var t TextTemplate
		var varsCSV string
		if err := rows.Scan(&t.WorkspaceID, &t.Name, &t.Body, &varsCSV, &t.PillarLabel); err != nil {
			return nil, fmt.Errorf("scan template: %w", err)
		}
		if strings.TrimSpace(varsCSV) != "" {
			for _, part := range strings.Split(varsCSV, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					t.RequiredVariables = append(t.RequiredVariables, trimmed)
				}
			}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListHashtagGroups reads persisted per-platform hashtag groups from personal_os_hashtag_groups (migration 0078).
func (r *Repository) ListHashtagGroups(ctx context.Context, workspaceID, platform string) ([]HashtagGroup, error) {
	if r.exec == nil {
		return nil, errors.New("sql executor is nil")
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return nil, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT platform, name, COALESCE(array_to_string(tags, ','), '')
FROM personal_os_hashtag_groups
WHERE workspace_id = $1 AND ($2 = '' OR platform = $2)
ORDER BY platform ASC, name ASC;`
	rows, err := q.QueryContext(ctx, query, workspaceID, strings.TrimSpace(platform))
	if err != nil {
		return nil, fmt.Errorf("query hashtag groups: %w", err)
	}
	defer rows.Close()

	out := make([]HashtagGroup, 0)
	for rows.Next() {
		var g HashtagGroup
		var tagsCSV string
		if err := rows.Scan(&g.Platform, &g.Name, &tagsCSV); err != nil {
			return nil, fmt.Errorf("scan hashtag group: %w", err)
		}
		if strings.TrimSpace(tagsCSV) != "" {
			for _, part := range strings.Split(tagsCSV, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					g.Tags = append(g.Tags, trimmed)
				}
			}
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ListDraftTopicSlots reads persisted draft-only topic slots from personal_os_topic_cadence_queue (migration 0078).
func (r *Repository) ListDraftTopicSlots(ctx context.Context, workspaceID, status string) ([]DraftTopicQueueItem, error) {
	if r.exec == nil {
		return nil, errors.New("sql executor is nil")
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return nil, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT id::text, workspace_id::text, pillar_label, topic_prompt,
       COALESCE(array_to_string(target_platforms, ','), ''), draft_only, status, target_slot_at
FROM personal_os_topic_cadence_queue
WHERE workspace_id = $1 AND ($2 = '' OR status = $2)
ORDER BY created_at DESC;`
	rows, err := q.QueryContext(ctx, query, workspaceID, strings.TrimSpace(status))
	if err != nil {
		return nil, fmt.Errorf("query draft topic slots: %w", err)
	}
	defer rows.Close()

	out := make([]DraftTopicQueueItem, 0)
	for rows.Next() {
		var item DraftTopicQueueItem
		var platsCSV string
		var targetAt sql.NullTime
		if err := rows.Scan(
			&item.ID, &item.WorkspaceID, &item.PillarLabel, &item.TopicPrompt,
			&platsCSV, &item.DraftOnly, &item.Status, &targetAt,
		); err != nil {
			return nil, fmt.Errorf("scan draft topic slot: %w", err)
		}
		if strings.TrimSpace(platsCSV) != "" {
			for _, part := range strings.Split(platsCSV, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					item.TargetPlatforms = append(item.TargetPlatforms, trimmed)
				}
			}
		}
		if targetAt.Valid {
			t := targetAt.Time.UTC()
			item.TargetSlotAt = &t
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListPlatformCadences reads per-platform weekly caps and preferred windows from personal_os_platform_cadence (migration 0077).
func (r *Repository) ListPlatformCadences(ctx context.Context, workspaceID string) ([]PlatformCadenceRule, error) {
	if r.exec == nil {
		return nil, errors.New("sql executor is nil")
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return nil, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT platform, enabled, max_posts_per_week, min_hours_between_posts,
       COALESCE(array_to_string(allowed_weekdays, ','), ''),
       preferred_start_hour, preferred_end_hour, timezone, rate_limited_until
FROM personal_os_platform_cadence
WHERE workspace_id = $1
ORDER BY platform ASC;`
	rows, err := q.QueryContext(ctx, query, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("query platform cadences: %w", err)
	}
	defer rows.Close()

	out := make([]PlatformCadenceRule, 0)
	for rows.Next() {
		var rule PlatformCadenceRule
		var daysCSV string
		var rateLimitedUntil sql.NullTime
		if err := rows.Scan(
			&rule.Platform, &rule.Enabled, &rule.MaxPostsPerWeek, &rule.MinHoursBetweenPosts,
			&daysCSV, &rule.PreferredStartHour, &rule.PreferredEndHour, &rule.Timezone, &rateLimitedUntil,
		); err != nil {
			return nil, fmt.Errorf("scan platform cadence: %w", err)
		}
		if rateLimitedUntil.Valid {
			ts := rateLimitedUntil.Time.UTC()
			rule.RateLimitedUntil = &ts
		}
		if strings.TrimSpace(daysCSV) != "" {
			for _, part := range strings.Split(daysCSV, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					if wd, err := strconv.Atoi(trimmed); err == nil && wd >= 0 && wd <= 6 {
						rule.AllowedWeekdays = append(rule.AllowedWeekdays, time.Weekday(wd))
					}
				}
			}
		}
		out = append(out, rule)
	}
	return out, rows.Err()
}

// pgTextArray formats a Go []string as a PostgreSQL TEXT[] literal so standard database/sql
// drivers (including pgx/v5/stdlib) bind array parameters cleanly without driver-specific wrappers.
func pgTextArray(items []string) string {
	if len(items) == 0 {
		return "{}"
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, item := range items {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('"')
		escaped := strings.ReplaceAll(item, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `"`)
		b.WriteString(escaped)
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}

// pgIntArray formats a Go []int as a PostgreSQL INTEGER[] literal for database/sql compatibility.
func pgIntArray(items []int) string {
	if len(items) == 0 {
		return "{}"
	}
	parts := make([]string, len(items))
	for i, v := range items {
		parts[i] = strconv.Itoa(v)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// HTTPIdempotencyRecord mirrors personal_os_http_idempotency (migration 0080).
type HTTPIdempotencyRecord struct {
	Scope          string
	IdempotencyKey string
	RequestHash    string
	ResponseJSON   []byte
	CreatedAt      time.Time
}

// UpsertHTTPIdempotency durably persists an HTTP Idempotency-Key response payload (migration 0080).
// Uses ON CONFLICT DO NOTHING so the first committed response remains immutable across retries/restarts.
func (r *Repository) UpsertHTTPIdempotency(ctx context.Context, scope, idempotencyKey, requestHash string, responseJSON []byte) error {
	if r.exec == nil {
		return errors.New("sql executor is nil")
	}
	if strings.TrimSpace(scope) == "" || strings.TrimSpace(idempotencyKey) == "" || strings.TrimSpace(requestHash) == "" {
		return errors.New("scope, idempotency_key, and request_hash are required")
	}
	const query = `
INSERT INTO personal_os_http_idempotency (scope, idempotency_key, request_hash, response_json, created_at)
VALUES ($1, $2, $3, $4::jsonb, NOW())
ON CONFLICT (scope, idempotency_key) DO NOTHING;`
	_, err := r.exec.ExecContext(ctx, query, strings.TrimSpace(scope), strings.TrimSpace(idempotencyKey), strings.TrimSpace(requestHash), string(responseJSON))
	return err
}

// GetHTTPIdempotency loads a previously persisted HTTP Idempotency-Key entry (migration 0080).
func (r *Repository) GetHTTPIdempotency(ctx context.Context, scope, idempotencyKey string) (*HTTPIdempotencyRecord, bool, error) {
	if r.exec == nil {
		return nil, false, errors.New("sql executor is nil")
	}
	const query = `
SELECT scope, idempotency_key, request_hash, response_json::text, created_at
FROM personal_os_http_idempotency
WHERE scope = $1 AND idempotency_key = $2;`
	var rec HTTPIdempotencyRecord
	var rawJSON string
	err := r.exec.QueryRowContext(ctx, query, strings.TrimSpace(scope), strings.TrimSpace(idempotencyKey)).Scan(
		&rec.Scope, &rec.IdempotencyKey, &rec.RequestHash, &rawJSON, &rec.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("query http idempotency: %w", err)
	}
	rec.ResponseJSON = []byte(rawJSON)
	return &rec, true, nil
}

// ListMediaLibraryAssets reads immutable original media library assets from personal_os_media_library_items (migration 0079).
func (r *Repository) ListMediaLibraryAssets(ctx context.Context, workspaceID, tag, collection string, favoriteOnly bool) ([]MediaLibraryAsset, error) {
	if r.exec == nil {
		return nil, errors.New("sql executor is nil")
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return nil, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT id::text, workspace_id::text, media_id::text, content_sha256, provenance, is_immutable,
       original_filename, mime_type, byte_size, COALESCE(array_to_string(tags, ','), ''),
       collection_name, is_favorite, source_attribution, updated_at
FROM personal_os_media_library_items
WHERE workspace_id = $1
  AND ($2 = '' OR $2 = ANY(tags))
  AND ($3 = '' OR collection_name = $3)
  AND (NOT $4 OR is_favorite = TRUE)
ORDER BY is_favorite DESC, updated_at DESC;`
	rows, err := q.QueryContext(ctx, query, workspaceID, strings.ToLower(strings.TrimSpace(tag)), strings.TrimSpace(collection), favoriteOnly)
	if err != nil {
		return nil, fmt.Errorf("query media library assets: %w", err)
	}
	defer rows.Close()

	out := make([]MediaLibraryAsset, 0)
	for rows.Next() {
		var a MediaLibraryAsset
		var prov, tagsCSV string
		if err := rows.Scan(
			&a.ID, &a.WorkspaceID, &a.MediaID, &a.ContentSHA256, &prov, &a.IsImmutable,
			&a.OriginalFilename, &a.MimeType, &a.ByteSize, &tagsCSV,
			&a.CollectionName, &a.IsFavorite, &a.SourceAttribution, &a.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan media library asset: %w", err)
		}
		a.Provenance = MediaProvenance(prov)
		if strings.TrimSpace(tagsCSV) != "" {
			for _, part := range strings.Split(tagsCSV, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					a.Tags = append(a.Tags, trimmed)
				}
			}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetDestinationDeliveryByID loads the authoritative per-destination delivery row by ID (migration 0076).
func (r *Repository) GetDestinationDeliveryByID(ctx context.Context, id string) (DestinationDelivery, bool, error) {
	if r.exec == nil {
		return DestinationDelivery{}, false, errors.New("sql executor is nil")
	}
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return DestinationDelivery{}, false, nil
	}
	const query = `
SELECT id::text, workspace_id::text, source_publication_id::text, destination_account_id::text, platform,
       idempotency_key, delivery_state, attempt_count, max_attempts,
       COALESCE(external_post_id, ''), COALESCE(last_error_code, ''), COALESCE(last_error_message, ''),
       reconciliation_required, next_retry_at
FROM personal_os_destination_deliveries
WHERE id::text = $1;`
	var d DestinationDelivery
	var stateStr string
	var nextRetry sql.NullTime
	err := r.exec.QueryRowContext(ctx, query, trimmed).Scan(
		&d.ID, &d.WorkspaceID, &d.SourcePublicationID, &d.DestinationAccountID, &d.Platform,
		&d.IdempotencyKey, &stateStr, &d.AttemptCount, &d.MaxAttempts,
		&d.ExternalPostID, &d.LastErrorCode, &d.LastErrorMessage,
		&d.ReconciliationRequired, &nextRetry,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return DestinationDelivery{}, false, nil
	}
	if err != nil {
		return DestinationDelivery{}, false, fmt.Errorf("query destination delivery by id: %w", err)
	}
	d.State = DeliveryState(stateStr)
	if nextRetry.Valid {
		t := nextRetry.Time.UTC()
		d.NextRetryAt = &t
	}
	return d, true, nil
}


// ListDestinationDeliveriesByPublicationID loads all per-destination delivery rows for a source publication (migration 0076).
func (r *Repository) ListDestinationDeliveriesByPublicationID(ctx context.Context, sourcePublicationID string) ([]DestinationDelivery, error) {
	if r.exec == nil {
		return nil, errors.New("sql executor is nil")
	}
	trimmed := strings.TrimSpace(sourcePublicationID)
	if trimmed == "" {
		return []DestinationDelivery{}, nil
	}
	q, ok := r.exec.(SQLQuerier)
	if !ok {
		return nil, errors.New("sql executor does not support QueryContext")
	}
	const query = `
SELECT id::text, workspace_id::text, source_publication_id::text, destination_account_id::text, platform,
       idempotency_key, delivery_state, attempt_count, max_attempts,
       COALESCE(external_post_id, ''), COALESCE(last_error_code, ''), COALESCE(last_error_message, ''),
       reconciliation_required, next_retry_at
FROM personal_os_destination_deliveries
WHERE source_publication_id::text = $1
ORDER BY created_at ASC, id ASC;`
	rows, err := q.QueryContext(ctx, query, trimmed)
	if err != nil {
		return nil, fmt.Errorf("query destination deliveries by publication id: %w", err)
	}
	defer rows.Close()

	out := make([]DestinationDelivery, 0)
	for rows.Next() {
		var d DestinationDelivery
		var stateStr string
		var nextRetry sql.NullTime
		if err := rows.Scan(
			&d.ID, &d.WorkspaceID, &d.SourcePublicationID, &d.DestinationAccountID, &d.Platform,
			&d.IdempotencyKey, &stateStr, &d.AttemptCount, &d.MaxAttempts,
			&d.ExternalPostID, &d.LastErrorCode, &d.LastErrorMessage,
			&d.ReconciliationRequired, &nextRetry,
		); err != nil {
			return nil, fmt.Errorf("scan destination delivery by publication id: %w", err)
		}
		d.State = DeliveryState(stateStr)
		if nextRetry.Valid {
			t := nextRetry.Time.UTC()
			d.NextRetryAt = &t
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
