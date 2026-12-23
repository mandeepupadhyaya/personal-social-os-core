package analytics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/uptrace/bun"
)

// ledgerRetentionDays retains 1 full year (plus 1 leap-day buffer) of decoupled
// metric history for disconnected/reconnected channels and deleted posts.
// Permanent account deletion explicitly wipes both ledger tables immediately.
const ledgerRetentionDays = 366

type ledgerPostMeta struct {
	ExternalAccountID string
	ExternalPostID    string
	Label             string
	ExternalURL       string
	PublishedAt       time.Time
}

type LedgerAccountEntry struct {
	Platform          string                   `json:"platform"`
	ExternalAccountID string                   `json:"external_account_id"`
	Day               string                   `json:"day"`
	Followers         *int64                   `json:"followers,omitempty"`
	Visibility        *int64                   `json:"visibility,omitempty"`
	Reach             *int64                   `json:"reach,omitempty"`
	Views             *int64                   `json:"views,omitempty"`
	Engagement        *int64                   `json:"engagement,omitempty"`
	Metrics           platform.AnalyticsValues `json:"metrics"`
	UpdatedAt         time.Time                `json:"updated_at"`
}

type LedgerPostEntry struct {
	Platform          string                   `json:"platform"`
	ExternalAccountID string                   `json:"external_account_id"`
	ExternalPostID    string                   `json:"external_post_id"`
	Day               string                   `json:"day"`
	PublishedAt       *time.Time               `json:"published_at,omitempty"`
	Label             string                   `json:"label,omitempty"`
	ExternalURL       string                   `json:"external_url,omitempty"`
	Likes             *int64                   `json:"likes,omitempty"`
	Comments          *int64                   `json:"comments,omitempty"`
	Shares            *int64                   `json:"shares,omitempty"`
	Saves             *int64                   `json:"saves,omitempty"`
	Clicks            *int64                   `json:"clicks,omitempty"`
	Views             *int64                   `json:"views,omitempty"`
	Reach             *int64                   `json:"reach,omitempty"`
	Engagement        *int64                   `json:"engagement,omitempty"`
	Metrics           platform.AnalyticsValues `json:"metrics"`
	UpdatedAt         time.Time                `json:"updated_at"`
}

type LedgerExport struct {
	FormatVersion string               `json:"format_version"`
	ExportedAt    time.Time            `json:"exported_at"`
	WorkspaceID   string               `json:"workspace_id"`
	RetentionDays int                  `json:"retention_days"`
	RangeDays     int                  `json:"range_days"`
	Accounts      []LedgerAccountEntry `json:"accounts"`
	Posts         []LedgerPostEntry    `json:"posts"`
}

// ledgerBucketDay applies tiered storage decay in UTC:
//   - 0..30 days old: exact daily bucket (YYYY-MM-DD)
//   - 31..90 days old: weekly bucket (Monday of that week)
//   - 91..365 days old: monthly bucket (1st of that month)
func ledgerBucketDay(now, publishedAt time.Time) time.Time {
	u := now.UTC()
	day := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	if publishedAt.IsZero() || !now.After(publishedAt) {
		return day
	}
	age := now.Sub(publishedAt)
	switch {
	case age <= 30*24*time.Hour:
		return day
	case age <= 90*24*time.Hour:
		offset := (int(day.Weekday()) + 6) % 7
		return day.AddDate(0, 0, -offset)
	default:
		return time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
}

func firstNonEmptyLedger(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func truncateLedgerLabel(raw string, maxRunes int) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if maxRunes <= 0 || len(s) == 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes]))
}

func nullableMetricPtr(values platform.AnalyticsValues, keys ...string) *int64 {
	for _, k := range keys {
		if v, ok := values[k]; ok {
			val := v
			return &val
		}
	}
	return nil
}

func nullableSharesPtr(values platform.AnalyticsValues) *int64 {
	var total int64
	found := false
	for _, k := range []string{"shares", "reposts", "quotes"} {
		if v, ok := values[k]; ok {
			total += v
			found = true
		}
	}
	if !found {
		return nil
	}
	return &total
}

func upsertAccountLedger(
	ctx context.Context,
	tx bun.Tx,
	account models.SocialAccount,
	values platform.AnalyticsValues,
	metricsJSON, metadataJSON string,
	now time.Time,
) error {
	extAccountID := firstNonEmptyLedger(account.AccountID, account.ID)
	if strings.TrimSpace(account.WorkspaceID) == "" || extAccountID == "" {
		return nil
	}
	day := now.UTC().Format("2006-01-02")
	followers := nullableMetricPtr(values, platform.MetricFollowers)
	visibility := nullableMetricPtr(values, "visibility", platform.MetricImpressions, platform.MetricReach, platform.MetricViews)
	reach := nullableMetricPtr(values, platform.MetricReach)
	views := nullableMetricPtr(values, platform.MetricViews)
	var engagement *int64
	if platform.HasEngagementMetric(values) {
		val := platform.EngagementTotal(values)
		engagement = &val
	}
	_, err := tx.NewRaw(`
INSERT INTO account_metric_ledger (
	workspace_id, platform, external_account_id, day,
	followers, visibility, reach, views, engagement,
	metrics_json, metric_metadata_json, updated_at
) VALUES (?, ?, ?, ?::date, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?)
ON CONFLICT (workspace_id, platform, external_account_id, day) DO UPDATE SET
	followers = COALESCE(EXCLUDED.followers, account_metric_ledger.followers),
	visibility = COALESCE(EXCLUDED.visibility, account_metric_ledger.visibility),
	reach = COALESCE(EXCLUDED.reach, account_metric_ledger.reach),
	views = COALESCE(EXCLUDED.views, account_metric_ledger.views),
	engagement = COALESCE(EXCLUDED.engagement, account_metric_ledger.engagement),
	metrics_json = EXCLUDED.metrics_json,
	metric_metadata_json = EXCLUDED.metric_metadata_json,
	updated_at = EXCLUDED.updated_at`,
		account.WorkspaceID,
		strings.ToLower(strings.TrimSpace(account.Platform)),
		extAccountID,
		day,
		followers, visibility, reach, views, engagement,
		metricsJSON, metadataJSON, now.UTC(),
	).Exec(ctx)
	if err != nil {
		return fmt.Errorf("upsert account metric ledger: %w", err)
	}
	return nil
}

func upsertPostLedger(
	ctx context.Context,
	tx bun.Tx,
	account models.SocialAccount,
	meta ledgerPostMeta,
	values platform.AnalyticsValues,
	metricsJSON, metadataJSON string,
	now time.Time,
) error {
	extPostID := strings.TrimSpace(meta.ExternalPostID)
	if strings.TrimSpace(account.WorkspaceID) == "" || extPostID == "" {
		return nil
	}
	extAccountID := firstNonEmptyLedger(meta.ExternalAccountID, account.AccountID, account.ID)
	day := ledgerBucketDay(now, meta.PublishedAt).Format("2006-01-02")
	var publishedAt *time.Time
	if !meta.PublishedAt.IsZero() {
		t := meta.PublishedAt.UTC()
		publishedAt = &t
	}
	label := truncateLedgerLabel(meta.Label, 200)
	externalURL := strings.TrimSpace(meta.ExternalURL)
	if !platform.IsSafeContentURL(externalURL) {
		externalURL = ""
	}
	likes := nullableMetricPtr(values, "likes")
	comments := nullableMetricPtr(values, "comments")
	shares := nullableSharesPtr(values)
	saves := nullableMetricPtr(values, "saves")
	clicks := nullableMetricPtr(values, "clicks")
	views := nullableMetricPtr(values, platform.MetricViews)
	reach := nullableMetricPtr(values, platform.MetricReach)
	var engagement *int64
	if platform.HasEngagementMetric(values) {
		val := platform.EngagementTotal(values)
		engagement = &val
	}
	_, err := tx.NewRaw(`
INSERT INTO post_metric_ledger (
	workspace_id, platform, external_account_id, external_post_id, day,
	published_at, label, external_url,
	likes, comments, shares, saves, clicks, views, reach, engagement,
	metrics_json, metric_metadata_json, updated_at
) VALUES (?, ?, ?, ?, ?::date, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?)
ON CONFLICT (workspace_id, platform, external_post_id, day) DO UPDATE SET
	external_account_id = CASE WHEN EXCLUDED.external_account_id <> '' THEN EXCLUDED.external_account_id ELSE post_metric_ledger.external_account_id END,
	published_at = COALESCE(EXCLUDED.published_at, post_metric_ledger.published_at),
	label = CASE WHEN EXCLUDED.label <> '' THEN EXCLUDED.label ELSE post_metric_ledger.label END,
	external_url = CASE WHEN EXCLUDED.external_url <> '' THEN EXCLUDED.external_url ELSE post_metric_ledger.external_url END,
	likes = COALESCE(EXCLUDED.likes, post_metric_ledger.likes),
	comments = COALESCE(EXCLUDED.comments, post_metric_ledger.comments),
	shares = COALESCE(EXCLUDED.shares, post_metric_ledger.shares),
	saves = COALESCE(EXCLUDED.saves, post_metric_ledger.saves),
	clicks = COALESCE(EXCLUDED.clicks, post_metric_ledger.clicks),
	views = COALESCE(EXCLUDED.views, post_metric_ledger.views),
	reach = COALESCE(EXCLUDED.reach, post_metric_ledger.reach),
	engagement = COALESCE(EXCLUDED.engagement, post_metric_ledger.engagement),
	metrics_json = EXCLUDED.metrics_json,
	metric_metadata_json = EXCLUDED.metric_metadata_json,
	updated_at = EXCLUDED.updated_at`,
		account.WorkspaceID,
		strings.ToLower(strings.TrimSpace(account.Platform)),
		extAccountID,
		extPostID,
		day,
		publishedAt,
		label,
		externalURL,
		likes, comments, shares, saves, clicks, views, reach, engagement,
		metricsJSON, metadataJSON, now.UTC(),
	).Exec(ctx)
	if err != nil {
		return fmt.Errorf("upsert post metric ledger: %w", err)
	}
	return nil
}

func (s *Service) pruneLedgerRetention(ctx context.Context, now time.Time) error {
	cutoff := now.UTC().AddDate(0, 0, -ledgerRetentionDays).Format("2006-01-02")
	var pruneErr error
	if _, err := s.db.NewRaw(`DELETE FROM account_metric_ledger WHERE day < ?::date`, cutoff).Exec(ctx); err != nil {
		pruneErr = errors.Join(pruneErr, fmt.Errorf("prune account_metric_ledger: %w", err))
	}
	if _, err := s.db.NewRaw(`DELETE FROM post_metric_ledger WHERE day < ?::date`, cutoff).Exec(ctx); err != nil {
		pruneErr = errors.Join(pruneErr, fmt.Errorf("prune post_metric_ledger: %w", err))
	}
	return pruneErr
}

// mergeLedgerFollowerHistory restores daily follower points from the decoupled
// ledger for active accounts matched by (platform, external_account_id) so
// disconnecting and reconnecting a channel recovers up to 1 year of history.
func (s *Service) mergeLedgerFollowerHistory(
	ctx context.Context,
	workspaceID string,
	start, end time.Time,
	accounts []models.SocialAccount,
	location *time.Location,
	existing map[string][]SeriesPoint,
) map[string][]SeriesPoint {
	if existing == nil {
		existing = make(map[string][]SeriesPoint)
	}
	if len(accounts) == 0 {
		return existing
	}
	accIDByExt := make(map[string]string, len(accounts))
	for _, acc := range accounts {
		plat := strings.ToLower(strings.TrimSpace(acc.Platform))
		ext := firstNonEmptyLedger(acc.AccountID, acc.ID)
		if plat != "" && ext != "" {
			accIDByExt[plat+"\x00"+ext] = acc.ID
		}
	}
	startDay := start.In(location).Format("2006-01-02")
	endDay := end.In(location).Format("2006-01-02")
	var rows []struct {
		Platform          string `bun:"platform"`
		ExternalAccountID string `bun:"external_account_id"`
		Day               string `bun:"day"`
		Followers         int64  `bun:"followers"`
	}
	if err := s.db.NewRaw(`
SELECT platform, external_account_id, to_char(day, 'YYYY-MM-DD') AS day, followers
FROM account_metric_ledger
WHERE workspace_id = ? AND day >= ?::date AND day <= ?::date AND followers IS NOT NULL
ORDER BY day ASC`, workspaceID, startDay, endDay).Scan(ctx, &rows); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("[analytics] merge ledger follower history skipped: %v", err)
		}
		return existing
	}
	if len(rows) == 0 {
		return existing
	}
	seen := make(map[string]map[string]bool, len(existing))
	for accID, pts := range existing {
		m := make(map[string]bool, len(pts))
		for _, p := range pts {
			m[p.Date] = true
		}
		seen[accID] = m
	}
	touched := make(map[string]bool)
	for _, row := range rows {
		accID, ok := accIDByExt[strings.ToLower(strings.TrimSpace(row.Platform))+"\x00"+strings.TrimSpace(row.ExternalAccountID)]
		if !ok {
			continue
		}
		if seen[accID] == nil {
			seen[accID] = make(map[string]bool)
		}
		if seen[accID][row.Day] {
			continue
		}
		seen[accID][row.Day] = true
		existing[accID] = append(existing[accID], SeriesPoint{Date: row.Day, Value: row.Followers})
		touched[accID] = true
	}
	for accID := range touched {
		pts := existing[accID]
		sort.Slice(pts, func(i, j int) bool { return pts[i].Date < pts[j].Date })
		existing[accID] = pts
	}
	return existing
}

type ledgerTrendRow struct {
	Platform           string       `bun:"platform"`
	ExternalAccountID  string       `bun:"external_account_id"`
	ExternalPostID     string       `bun:"external_post_id"`
	Day                string       `bun:"day"`
	PublishedAt        sql.NullTime `bun:"published_at"`
	Label              string       `bun:"label"`
	MetricsJSON        string       `bun:"metrics_json"`
	MetricMetadataJSON string       `bun:"metric_metadata_json"`
	Baseline           bool         `bun:"baseline"`
}

func breakdownToMap(points []DailyBreakdownPoint) map[string][]DailyBreakdownItem {
	m := make(map[string][]DailyBreakdownItem, len(points))
	for _, pt := range points {
		items := make([]DailyBreakdownItem, len(pt.Items))
		copy(items, pt.Items)
		m[pt.Date] = items
	}
	return m
}

// mergeLedgerDailyTrends restores trend history for imported posts, deleted posts,
// and disconnected/reconnected channels from post_metric_ledger without double-counting
// rows already present in analytics_rendition_snapshots.
func (s *Service) mergeLedgerDailyTrends(
	ctx context.Context,
	workspaceID string,
	start, end time.Time,
	selectedAccounts []AccountOverview,
	allAccounts []models.SocialAccount,
	filterAccounts bool,
	location *time.Location,
	engagement, views, visibility []DailyBreakdownPoint,
) ([]DailyBreakdownPoint, []DailyBreakdownPoint, []DailyBreakdownPoint) {
	allowedExt := make(map[string]bool)
	accIDByExt := make(map[string]string, len(allAccounts))
	for _, acc := range allAccounts {
		plat := strings.ToLower(strings.TrimSpace(acc.Platform))
		ext := firstNonEmptyLedger(acc.AccountID, acc.ID)
		if plat != "" && ext != "" {
			accIDByExt[plat+"\x00"+ext] = acc.ID
		}
	}
	if filterAccounts {
		selectedIDs := make(map[string]bool, len(selectedAccounts))
		for _, sa := range selectedAccounts {
			selectedIDs[sa.ID] = true
		}
		for _, acc := range allAccounts {
			if selectedIDs[acc.ID] {
				plat := strings.ToLower(strings.TrimSpace(acc.Platform))
				ext := firstNonEmptyLedger(acc.AccountID, acc.ID)
				if plat != "" && ext != "" {
					allowedExt[plat+"\x00"+ext] = true
				}
			}
		}
		if len(allowedExt) == 0 {
			return engagement, views, visibility
		}
	}
	startDay := start.In(location).Format("2006-01-02")
	endDay := end.In(location).Format("2006-01-02")
	var rows []ledgerTrendRow
	if err := s.db.NewRaw(`
WITH in_range AS (
	SELECT platform, external_account_id, external_post_id, to_char(day, 'YYYY-MM-DD') AS day,
		published_at, label, metrics_json::text AS metrics_json, metric_metadata_json::text AS metric_metadata_json,
		false AS baseline, day AS sort_day
	FROM post_metric_ledger
	WHERE workspace_id = ? AND day >= ?::date AND day <= ?::date
), baseline AS (
	SELECT DISTINCT ON (p.platform, p.external_post_id)
		p.platform, p.external_account_id, p.external_post_id, '' AS day,
		p.published_at, p.label, p.metrics_json::text AS metrics_json, p.metric_metadata_json::text AS metric_metadata_json,
		true AS baseline, p.day AS sort_day
	FROM post_metric_ledger AS p
	INNER JOIN (SELECT DISTINCT platform, external_post_id FROM in_range) AS r
		ON r.platform = p.platform AND r.external_post_id = p.external_post_id
	WHERE p.workspace_id = ? AND p.day < ?::date
	ORDER BY p.platform, p.external_post_id, p.day DESC
)
SELECT platform, external_account_id, external_post_id, day, published_at, label, metrics_json, metric_metadata_json, baseline
FROM (SELECT * FROM baseline UNION ALL SELECT * FROM in_range) AS combined
ORDER BY platform, external_post_id, baseline DESC, sort_day ASC`,
		workspaceID, startDay, endDay, workspaceID, startDay).Scan(ctx, &rows); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("[analytics] merge ledger daily trends skipped: %v", err)
		}
		return engagement, views, visibility
	}
	if len(rows) == 0 {
		return engagement, views, visibility
	}

	// Build collision keys from existing rendition snapshots so active renditions are never double-counted.
	rendIDSet := make(map[string]struct{})
	collectKeys := func(pts []DailyBreakdownPoint) {
		for _, pt := range pts {
			for _, it := range pt.Items {
				if it.Key != "" {
					rendIDSet[it.Key] = struct{}{}
				}
			}
		}
	}
	collectKeys(engagement)
	collectKeys(views)
	collectKeys(visibility)

	extByRendID := make(map[string]string, len(rendIDSet))
	if len(rendIDSet) > 0 {
		rendIDs := make([]string, 0, len(rendIDSet))
		for id := range rendIDSet {
			rendIDs = append(rendIDs, id)
		}
		var rends []struct {
			ID         string `bun:"id"`
			ExternalID string `bun:"external_id"`
		}
		if err := s.db.NewSelect().Table("renditions").
			Column("id", "external_id").
			Where("id IN (?)", bun.List(rendIDs)).
			Scan(ctx, &rends); err == nil {
			for _, r := range rends {
				if ext := strings.TrimSpace(r.ExternalID); ext != "" {
					extByRendID[r.ID] = ext
				}
			}
		}
	}

	buildSeen := func(pts []DailyBreakdownPoint) map[string]bool {
		seen := make(map[string]bool)
		for _, pt := range pts {
			for _, it := range pt.Items {
				if ext, ok := extByRendID[it.Key]; ok {
					seen[pt.Date+"\x00"+strings.ToLower(strings.TrimSpace(it.Platform))+"\x00"+ext] = true
				}
				if it.Key != "" {
					seen[pt.Date+"\x00"+strings.ToLower(strings.TrimSpace(it.Platform))+"\x00"+it.Key] = true
				}
			}
		}
		return seen
	}
	seenEng := buildSeen(engagement)
	seenViews := buildSeen(views)
	seenVis := buildSeen(visibility)

	engMap := breakdownToMap(engagement)
	viewsMap := breakdownToMap(views)
	visMap := breakdownToMap(visibility)
	added := false

	for first := 0; first < len(rows); {
		last := first + 1
		for last < len(rows) &&
			rows[last].Platform == rows[first].Platform &&
			rows[last].ExternalPostID == rows[first].ExternalPostID {
			last++
		}
		group := rows[first:last]
		first = last
		head := group[0]
		plat := strings.ToLower(strings.TrimSpace(head.Platform))
		extKey := plat + "\x00" + strings.TrimSpace(head.ExternalAccountID)
		if filterAccounts && !allowedExt[extKey] {
			continue
		}
		mappedAccountID := accIDByExt[extKey]
		var previous *decodedAnalyticsSnapshot
		for _, snap := range group {
			values, metadata := decodeAnalyticsMetrics(
				snap.MetricsJSON,
				snap.MetricMetadataJSON,
				platform.AnalyticsMetricSubjectContent,
				plat,
			)
			current := &decodedAnalyticsSnapshot{values: values, metadata: metadata}
			if snap.Baseline {
				previous = current
				continue
			}
			if previous == nil && snap.PublishedAt.Valid && snap.PublishedAt.Time.Before(start) {
				previous = current
				continue
			}
			dedupKey := snap.Day + "\x00" + plat + "\x00" + strings.TrimSpace(snap.ExternalPostID)
			item := DailyBreakdownItem{
				AccountID: mappedAccountID,
				Key:       "ledger:" + plat + ":" + strings.TrimSpace(snap.ExternalPostID),
				Label:     head.Label,
				Platform:  plat,
			}
			if !seenEng[dedupKey] {
				var engDelta int64
				engMeasured := false
				for _, metric := range engagementProjectionMetricNames(current.values) {
					if delta, measured := comparableContentMetricDelta(current.values, current.metadata, previous, metric); measured {
						engDelta += delta
						engMeasured = true
					}
				}
				if engMeasured {
					engMap[snap.Day] = append(engMap[snap.Day], withTrendValue(item, engDelta, plat))
					seenEng[dedupKey] = true
					added = true
				}
			}
			if !seenViews[dedupKey] {
				if viewsDelta, measured := comparableContentMetricDelta(current.values, current.metadata, previous, platform.MetricViews); measured {
					viewsMap[snap.Day] = append(viewsMap[snap.Day], withTrendValue(item, viewsDelta, plat))
					seenViews[dedupKey] = true
					added = true
				}
			}
			if !seenVis[dedupKey] {
				if delta, measured := visibilitySnapshotDelta(plat, current, previous); measured {
					visMap[snap.Day] = append(visMap[snap.Day], withTrendValue(item, delta, plat))
					seenVis[dedupKey] = true
					added = true
				}
			}
			previous = current
		}
	}
	if !added {
		return engagement, views, visibility
	}
	return orderedDailyBreakdown(engMap), orderedDailyBreakdown(viewsMap), orderedDailyBreakdown(visMap)
}

func (s *Service) ExportLedger(ctx context.Context, workspaceID string, days int) (LedgerExport, error) {
	if days <= 0 || days > ledgerRetentionDays {
		days = 365
	}
	now := s.now().UTC()
	cutoff := now.AddDate(0, 0, -days).Format("2006-01-02")
	export := LedgerExport{
		FormatVersion: "1.0",
		ExportedAt:    now,
		WorkspaceID:   workspaceID,
		RetentionDays: 365,
		RangeDays:     days,
		Accounts:      []LedgerAccountEntry{},
		Posts:         []LedgerPostEntry{},
	}
	var accRows []struct {
		Platform          string    `bun:"platform"`
		ExternalAccountID string    `bun:"external_account_id"`
		Day               string    `bun:"day"`
		Followers         *int64    `bun:"followers"`
		Visibility        *int64    `bun:"visibility"`
		Reach             *int64    `bun:"reach"`
		Views             *int64    `bun:"views"`
		Engagement        *int64    `bun:"engagement"`
		MetricsJSON       string    `bun:"metrics_json"`
		UpdatedAt         time.Time `bun:"updated_at"`
	}
	if err := s.db.NewRaw(`
SELECT platform, external_account_id, to_char(day, 'YYYY-MM-DD') AS day,
	followers, visibility, reach, views, engagement, metrics_json::text AS metrics_json, updated_at
FROM account_metric_ledger
WHERE workspace_id = ? AND day >= ?::date
ORDER BY day DESC, platform ASC, external_account_id ASC`, workspaceID, cutoff).Scan(ctx, &accRows); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return export, fmt.Errorf("export account metric ledger: %w", err)
	}
	for _, r := range accRows {
		values := platform.AnalyticsValues{}
		_ = json.Unmarshal([]byte(r.MetricsJSON), &values)
		export.Accounts = append(export.Accounts, LedgerAccountEntry{
			Platform:          r.Platform,
			ExternalAccountID: r.ExternalAccountID,
			Day:               r.Day,
			Followers:         r.Followers,
			Visibility:        r.Visibility,
			Reach:             r.Reach,
			Views:             r.Views,
			Engagement:        r.Engagement,
			Metrics:           values,
			UpdatedAt:         r.UpdatedAt,
		})
	}
	var postRows []struct {
		Platform          string       `bun:"platform"`
		ExternalAccountID string       `bun:"external_account_id"`
		ExternalPostID    string       `bun:"external_post_id"`
		Day               string       `bun:"day"`
		PublishedAt       sql.NullTime `bun:"published_at"`
		Label             string       `bun:"label"`
		ExternalURL       string       `bun:"external_url"`
		Likes             *int64       `bun:"likes"`
		Comments          *int64       `bun:"comments"`
		Shares            *int64       `bun:"shares"`
		Saves             *int64       `bun:"saves"`
		Clicks            *int64       `bun:"clicks"`
		Views             *int64       `bun:"views"`
		Reach             *int64       `bun:"reach"`
		Engagement        *int64       `bun:"engagement"`
		MetricsJSON       string       `bun:"metrics_json"`
		UpdatedAt         time.Time    `bun:"updated_at"`
	}
	if err := s.db.NewRaw(`
SELECT platform, external_account_id, external_post_id, to_char(day, 'YYYY-MM-DD') AS day,
	published_at, label, external_url,
	likes, comments, shares, saves, clicks, views, reach, engagement,
	metrics_json::text AS metrics_json, updated_at
FROM post_metric_ledger
WHERE workspace_id = ? AND day >= ?::date
ORDER BY day DESC, published_at DESC NULLS LAST, platform ASC, external_post_id ASC`, workspaceID, cutoff).Scan(ctx, &postRows); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return export, fmt.Errorf("export post metric ledger: %w", err)
	}
	for _, r := range postRows {
		values := platform.AnalyticsValues{}
		_ = json.Unmarshal([]byte(r.MetricsJSON), &values)
		var pubAt *time.Time
		if r.PublishedAt.Valid {
			t := r.PublishedAt.Time.UTC()
			pubAt = &t
		}
		export.Posts = append(export.Posts, LedgerPostEntry{
			Platform:          r.Platform,
			ExternalAccountID: r.ExternalAccountID,
			ExternalPostID:    r.ExternalPostID,
			Day:               r.Day,
			PublishedAt:       pubAt,
			Label:             r.Label,
			ExternalURL:       r.ExternalURL,
			Likes:             r.Likes,
			Comments:          r.Comments,
			Shares:            r.Shares,
			Saves:             r.Saves,
			Clicks:            r.Clicks,
			Views:             r.Views,
			Reach:             r.Reach,
			Engagement:        r.Engagement,
			Metrics:           values,
			UpdatedAt:         r.UpdatedAt,
		})
	}
	return export, nil
}
