package personalos

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

type recordedSQLCall struct {
	query string
	args  []any
}

type recordingExecutor struct {
	calls []recordedSQLCall
}

func (r *recordingExecutor) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	r.calls = append(r.calls, recordedSQLCall{query: query, args: args})
	return driver.RowsAffected(1), nil
}

func (r *recordingExecutor) QueryRowContext(_ context.Context, _ string, _ ...any) *sql.Row {
	return nil
}

var pgPlaceholderRe = regexp.MustCompile(`\$(\d+)`)

func maxPlaceholderIndex(query string) int {
	matches := pgPlaceholderRe.FindAllStringSubmatch(query, -1)
	maxIdx := 0
	for _, m := range matches {
		n, err := strconv.Atoi(m[1])
		if err == nil && n > maxIdx {
			maxIdx = n
		}
	}
	return maxIdx
}

func TestRepository_SQLQueriesAndParameterCounts(t *testing.T) {
	rec := &recordingExecutor{}
	repo := NewRepository(rec)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

	if err := repo.UpsertWorkspacePolicy(ctx, DefaultWorkspacePolicy("ws-1"), "gemini", "gemini-2.5-flash", true); err != nil {
		t.Fatalf("UpsertWorkspacePolicy failed: %v", err)
	}
	if err := repo.UpsertPublicationApproval(ctx, PublicationApproval{
		PublicationID:    "pub-1",
		WorkspaceID:      "ws-1",
		State:            ApprovalApproved,
		ApprovedByUserID: "user-1",
		ApprovedAt:       &now,
		Reason:           "looks good",
	}); err != nil {
		t.Fatalf("UpsertPublicationApproval failed: %v", err)
	}
	if err := repo.InsertOriginalMedia(ctx, OriginalMediaAsset{
		MediaID:          "media-1",
		WorkspaceID:      "ws-1",
		ContentSHA256:    strings.Repeat("c", 64),
		Provenance:       ProvenanceUserOriginal,
		IsImmutable:      true,
		OriginalFilename: "photo.jpg",
		MimeType:         "image/jpeg",
		ByteSize:         1024,
	}); err != nil {
		t.Fatalf("InsertOriginalMedia failed: %v", err)
	}
	if err := repo.InsertPreflightCheck(ctx, "ws-1", "pub-1", PreflightResult{
		Platform:        "instagram",
		Passed:          false,
		RecommendSkip:   true,
		BlockingReasons: []string{"instagram requires authentic media"},
	}); err != nil {
		t.Fatalf("InsertPreflightCheck failed: %v", err)
	}
	if err := repo.UpsertDestinationDelivery(ctx, DestinationDelivery{
		ID:                     "del-1",
		WorkspaceID:            "ws-1",
		SourcePublicationID:    "pub-1",
		DestinationAccountID:   "acct-1",
		Platform:               "x",
		IdempotencyKey:         "idem-1",
		State:                  DeliveryUncertainTimeout,
		AttemptCount:           1,
		MaxAttempts:            3,
		ReconciliationRequired: true,
	}); err != nil {
		t.Fatalf("UpsertDestinationDelivery failed: %v", err)
	}
	if err := repo.UpsertPlatformCadence(ctx, "ws-1", PlatformCadenceRule{
		Platform:             "linkedin",
		Enabled:              true,
		MaxPostsPerWeek:      3,
		MinHoursBetweenPosts: 24,
		AllowedWeekdays:      []time.Weekday{time.Monday, time.Wednesday, time.Friday},
		PreferredStartHour:   9,
		PreferredEndHour:     18,
		Timezone:             "Asia/Kolkata",
	}); err != nil {
		t.Fatalf("UpsertPlatformCadence failed: %v", err)
	}
	if err := repo.InsertAIUsageEvent(ctx, "ws-1", "pub-1", "gemini", "gemini-2.5-flash", "live", 120, 45, 0.00015, "", now); err != nil {
		t.Fatalf("InsertAIUsageEvent failed: %v", err)
	}

	if len(rec.calls) != 7 {
		t.Fatalf("expected 7 SQL calls, got %d", len(rec.calls))
	}
	for idx, call := range rec.calls {
		if maxPh := maxPlaceholderIndex(call.query); maxPh != len(call.args) {
			t.Fatalf("call %d placeholder count mismatch: max $%d != len(args)=%d", idx, maxPh, len(call.args))
		}
	}
	rawJSON, ok := rec.calls[3].args[5].(string)
	if !ok {
		t.Fatalf("expected blocking_reasons arg to be JSON string, got %T", rec.calls[3].args[5])
	}
	var decoded []string
	if err := json.Unmarshal([]byte(rawJSON), &decoded); err != nil || len(decoded) != 1 {
		t.Fatalf("expected valid 1-item JSON array for blocking_reasons, got %q (err=%v)", rawJSON, err)
	}
}

func TestRepository_TemplatesHashtagsMediaNotifyAnalyticsAndAutopilot(t *testing.T) {
	rec := &recordingExecutor{}
	repo := NewRepository(rec)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	if err := repo.UpsertTemplate(ctx, TextTemplate{WorkspaceID: "ws-1", Name: "t1", Body: "Hi {{x}}", RequiredVariables: []string{"x"}}); err != nil {
		t.Fatalf("UpsertTemplate failed: %v", err)
	}
	if err := repo.UpsertHashtagGroup(ctx, "ws-1", HashtagGroup{Platform: "linkedin", Name: "g1", Tags: []string{"#go"}}); err != nil {
		t.Fatalf("UpsertHashtagGroup failed: %v", err)
	}
	if err := repo.InsertDraftTopicSlot(ctx, DraftTopicQueueItem{ID: "s1", WorkspaceID: "ws-1", PillarLabel: "build", TopicPrompt: "Notes", TargetPlatforms: []string{"linkedin"}, DraftOnly: true}); err != nil {
		t.Fatalf("InsertDraftTopicSlot failed: %v", err)
	}
	if err := repo.SkipDraftTopicSlot(ctx, "ws-1", "s1"); err != nil {
		t.Fatalf("SkipDraftTopicSlot failed: %v", err)
	}
	asset, err := ValidateMediaLibraryAsset(MediaLibraryAsset{
		ID: "a1", WorkspaceID: "ws-1", MediaID: "m1", ContentSHA256: strings.Repeat("a", 64),
		OriginalFilename: "pic.jpg", MimeType: "image/jpeg", Tags: []string{"assam"},
	})
	if err != nil {
		t.Fatalf("ValidateMediaLibraryAsset failed: %v", err)
	}
	if err := repo.UpsertMediaLibraryAsset(ctx, asset); err != nil {
		t.Fatalf("UpsertMediaLibraryAsset failed: %v", err)
	}
	if err := repo.OrganizeMediaLibraryAsset(ctx, "ws-1", "a1", []string{"assam"}, "col", true, "camera"); err != nil {
		t.Fatalf("OrganizeMediaLibraryAsset failed: %v", err)
	}
	if err := repo.UpsertNotificationConfig(ctx, DefaultNotificationConfig("ws-1")); err != nil {
		t.Fatalf("UpsertNotificationConfig failed: %v", err)
	}
	if err := repo.InsertOfficialAnalytics(ctx, OfficialMetricSnapshot{
		WorkspaceID: "ws-1", PublicationID: "pub-1", Platform: "linkedin", ExternalPostID: "li-99",
		Source: AnalyticsSourceOfficialAPI, Impressions: 500, Likes: 25, Comments: 4, Shares: 2, CollectedAt: now,
	}); err != nil {
		t.Fatalf("InsertOfficialAnalytics failed: %v", err)
	}
	if err := repo.InsertOfficialAnalytics(ctx, OfficialMetricSnapshot{
		WorkspaceID: "ws-1", PublicationID: "pub-1", Platform: "linkedin", ExternalPostID: "li-99",
		Source: "scraped_html",
	}); err == nil {
		t.Fatal("expected non-official_api analytics insert to be rejected")
	}
	if err := repo.UpsertAutopilotPolicy(ctx, AutopilotPolicy{
		WorkspaceID: "ws-1", Platform: "linkedin", Enabled: true, AllowedCategories: []string{"build-in-public"},
		MaxAutoPerDay: 1, MaxAutoPerWeek: 2,
	}); err != nil {
		t.Fatalf("UpsertAutopilotPolicy failed: %v", err)
	}
	if err := repo.InsertAutopilotAuditEntry(ctx, AutopilotAuditEntry{
		WorkspaceID: "ws-1", PublicationID: "grant-update", Platform: "linkedin", Category: "build-in-public",
		Allowed: true, DecisionReason: "human_web granted bounded autopilot", DecidedAt: now,
	}); err != nil {
		t.Fatalf("InsertAutopilotAuditEntry failed: %v", err)
	}

	if len(rec.calls) != 10 {
		t.Fatalf("expected 10 SQL exec calls, got %d", len(rec.calls))
	}
	for idx, call := range rec.calls {
		if maxPh := maxPlaceholderIndex(call.query); maxPh != len(call.args) {
			t.Fatalf("call %d placeholder count mismatch: max $%d != len(args)=%d", idx, maxPh, len(call.args))
		}
	}
}

type fakeScanRows struct {
	cols []string
	vals []driver.Value
	done bool
}

func (r *fakeScanRows) Columns() []string { return r.cols }
func (r *fakeScanRows) Close() error      { return nil }
func (r *fakeScanRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	copy(dest, r.vals)
	r.done = true
	return nil
}

type listScanDriver struct{}
type listScanConn struct{}

func (listScanDriver) Open(_ string) (driver.Conn, error) { return listScanConn{}, nil }
func (listScanConn) Prepare(_ string) (driver.Stmt, error) {
	return nil, driver.ErrSkip
}
func (listScanConn) Close() error              { return nil }
func (listScanConn) Begin() (driver.Tx, error) { return nil, driver.ErrSkip }
func (listScanConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	switch {
	case strings.Contains(query, "personal_os_publication_approvals") && strings.Contains(query, "ORDER BY"):
		return &fakeScanRows{
			cols: []string{"publication_id", "workspace_id", "approval_state", "approved_by_user_id", "approved_at", "decision_reason"},
			vals: []driver.Value{"pub-1", "ws-1", string(ApprovalPending), "", nil, "awaiting review"},
		}, nil
	case strings.Contains(query, "personal_os_destination_deliveries") && strings.Contains(query, "ORDER BY"):
		return &fakeScanRows{
			cols: []string{"id", "workspace_id", "source_publication_id", "destination_account_id", "platform", "idempotency_key", "delivery_state", "attempt_count", "max_attempts", "external_post_id", "last_error_code", "last_error_message", "reconciliation_required"},
			vals: []driver.Value{"del-1", "ws-1", "pub-1", "acct-1", "threads", "idem-1", string(DeliveryUncertainTimeout), int64(1), int64(3), "", "timeout", "gateway timeout", true},
		}, nil
	case strings.Contains(query, "personal_os_official_analytics"):
		return &fakeScanRows{
			cols: []string{"workspace_id", "publication_id", "platform", "external_post_id", "source", "impressions", "likes", "comments", "shares", "collected_at"},
			vals: []driver.Value{"ws-1", "pub-1", "linkedin", "li-101", AnalyticsSourceOfficialAPI, int64(1000), int64(40), int64(8), int64(5), now},
		}, nil
	case strings.Contains(query, "personal_os_autopilot_policies") && strings.Contains(query, "ORDER BY"):
		return &fakeScanRows{
			cols: []string{"workspace_id", "platform", "enabled", "allowed_categories", "max_auto_per_day", "max_auto_per_week", "revoked_at"},
			vals: []driver.Value{"ws-1", "linkedin", true, "build-in-public,notes", int64(1), int64(3), nil},
		}, nil
	case strings.Contains(query, "personal_os_workspace_policies"):
		return &fakeScanRows{
			cols: []string{"workspace_id", "human_approval_required", "allow_synthetic_media", "workspace_paused", "paused_platforms"},
			vals: []driver.Value{"ws-1", true, false, true, "x,instagram"},
		}, nil
	case strings.Contains(query, "personal_os_notification_prefs"):
		return &fakeScanRows{
			cols: []string{"workspace_id", "sandbox_mode", "quiet_hours_enabled", "quiet_start_hour", "quiet_end_hour", "timezone", "enabled_channels", "min_severity"},
			vals: []driver.Value{"ws-1", true, true, int64(22), int64(8), "Asia/Kolkata", "in_app,email", "warning"},
		}, nil
	case strings.Contains(query, "personal_os_platform_cadence"):
		return &fakeScanRows{
			cols: []string{"platform", "enabled", "max_posts_per_week", "min_hours_between_posts", "allowed_weekdays", "preferred_start_hour", "preferred_end_hour", "timezone", "rate_limited_until"},
			vals: []driver.Value{"linkedin", true, int64(3), int64(18), "1,3,5", int64(9), int64(21), "Asia/Kolkata", nil},
		}, nil
	case strings.Contains(query, "personal_os_templates"):
		return &fakeScanRows{
			cols: []string{"workspace_id", "name", "body", "required_variables", "pillar_label"},
			vals: []driver.Value{"ws-1", "weekly-build", "Shipped {{milestone}}", "milestone", "engineering"},
		}, nil
	case strings.Contains(query, "personal_os_hashtag_groups"):
		return &fakeScanRows{
			cols: []string{"platform", "name", "tags"},
			vals: []driver.Value{"linkedin", "core-tags", "#golang,#buildinpublic"},
		}, nil
	case strings.Contains(query, "personal_os_topic_cadence_queue"):
		return &fakeScanRows{
			cols: []string{"id", "workspace_id", "pillar_label", "topic_prompt", "target_platforms", "draft_only", "status", "target_slot_at"},
			vals: []driver.Value{"slot-1", "ws-1", "engineering", "Zero-duplicate retries", "linkedin,x", true, "draft_queued", now},
		}, nil
	case strings.Contains(query, "personal_os_autopilot_audit_log"):
		return &fakeScanRows{
			cols: []string{"workspace_id", "publication_id", "platform", "category", "allowed", "decision_reason", "decided_at"},
			vals: []driver.Value{"ws-1", "pub-1", "linkedin", "build-in-public", true, "allowed by opt-in bounded autopilot policy", now},
		}, nil
	case strings.Contains(query, "personal_os_http_idempotency"):
		return &fakeScanRows{
			cols: []string{"scope", "idempotency_key", "request_hash", "response_json", "created_at"},
			vals: []driver.Value{"templates", "idem-key-1", "hash-123", `{"Body":{"name":"weekly"}}`, now},
		}, nil
	case strings.Contains(query, "personal_os_media_library_items"):
		return &fakeScanRows{
			cols: []string{"id", "workspace_id", "media_id", "content_sha256", "provenance", "is_immutable", "original_filename", "mime_type", "byte_size", "tags", "collection_name", "is_favorite", "source_attribution", "updated_at"},
			vals: []driver.Value{"asset-1", "ws-1", "media-1", strings.Repeat("b", 64), string(ProvenanceUserOriginal), true, "sunrise.jpg", "image/jpeg", int64(204800), "assam,sunrise", "featured", true, "iphone-raw", now},
		}, nil
	default:
		return &fakeScanRows{
			cols: []string{"pending_approvals", "uncertain_timeouts", "active_autopilot_count", "gemini_total_calls", "gemini_total_tokens", "gemini_total_cost_usd"},
			vals: []driver.Value{int64(3), int64(1), int64(0), int64(7), int64(4250), float64(0.0125)},
		}, nil
	}
}

func TestRepository_ListApprovalsDeliveriesAnalyticsAutopilotAndSummary(t *testing.T) {
	const drvName = "personal_os_list_scan_driver"
	sql.Register(drvName, listScanDriver{})
	db, err := sql.Open(drvName, "")
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	repo := NewRepository(db)

	sum, err := repo.GetWorkspaceSummary(ctx, "ws-1")
	if err != nil || sum.PendingApprovals != 3 || sum.GeminiTotalTokens != 4250 {
		t.Fatalf("GetWorkspaceSummary failed: %+v err=%v", sum, err)
	}

	approvals, err := repo.ListPublicationApprovals(ctx, "ws-1", "pending_approval")
	if err != nil || len(approvals) != 1 || approvals[0].PublicationID != "pub-1" {
		t.Fatalf("ListPublicationApprovals failed: %+v err=%v", approvals, err)
	}

	deliveries, err := repo.ListDestinationDeliveries(ctx, "ws-1", "uncertain_timeout")
	if err != nil || len(deliveries) != 1 || deliveries[0].State != DeliveryUncertainTimeout {
		t.Fatalf("ListDestinationDeliveries failed: %+v err=%v", deliveries, err)
	}

	metrics, err := repo.ListOfficialAnalytics(ctx, "ws-1", "linkedin")
	if err != nil || len(metrics) != 1 || metrics[0].Impressions != 1000 {
		t.Fatalf("ListOfficialAnalytics failed: %+v err=%v", metrics, err)
	}

	grants, err := repo.ListAutopilotPolicies(ctx, "ws-1")
	if err != nil || len(grants) != 1 || !grants[0].Enabled || len(grants[0].AllowedCategories) != 2 {
		t.Fatalf("ListAutopilotPolicies failed: %+v err=%v", grants, err)
	}

	audit, err := repo.ListAutopilotAuditLog(ctx, "ws-1", "linkedin")
	if err != nil || len(audit) != 1 || !audit[0].Allowed {
		t.Fatalf("ListAutopilotAuditLog failed: %+v err=%v", audit, err)
	}
}

func TestMigrations_0074Through0079SchemaContracts(t *testing.T) {
	schemaDir := filepath.Join("..", "..", "database", "schema")
	expectedFiles := []struct {
		prefix   string
		contains []string
	}{
		{prefix: "0074_", contains: []string{"CREATE TABLE IF NOT EXISTS personal_os_workspace_policies", "CREATE TABLE IF NOT EXISTS personal_os_publication_approvals", "CREATE TABLE IF NOT EXISTS personal_os_ai_usage_events"}},
		{prefix: "0075_", contains: []string{"CREATE TABLE IF NOT EXISTS personal_os_original_media", "CREATE TABLE IF NOT EXISTS personal_os_preflight_checks"}},
		{prefix: "0076_", contains: []string{"CREATE TABLE IF NOT EXISTS personal_os_destination_deliveries", "'uncertain_timeout'"}},
		{prefix: "0077_", contains: []string{"CREATE TABLE IF NOT EXISTS personal_os_platform_cadence", "CREATE TABLE IF NOT EXISTS personal_os_notification_prefs"}},
		{prefix: "0078_", contains: []string{"CREATE TABLE IF NOT EXISTS personal_os_templates", "CREATE TABLE IF NOT EXISTS personal_os_official_analytics", "CHECK (source = 'official_api')", "CREATE TABLE IF NOT EXISTS personal_os_autopilot_policies", "CREATE TABLE IF NOT EXISTS personal_os_autopilot_audit_log"}},
		{prefix: "0079_", contains: []string{"CREATE TABLE IF NOT EXISTS personal_os_media_library_items", "CHECK (is_immutable = TRUE)", "ADD COLUMN IF NOT EXISTS min_severity"}},
		{prefix: "0080_", contains: []string{"CREATE TABLE IF NOT EXISTS personal_os_http_idempotency", "PRIMARY KEY (scope, idempotency_key)", "idx_personal_os_http_idempotency_created_at"}},
		{prefix: "0081_", contains: []string{"ALTER TABLE personal_os_workspace_policies", "workspace_paused", "paused_platforms", "ALTER TABLE personal_os_platform_cadence", "rate_limited_until"}},
	}

	for _, ef := range expectedFiles {
		matches, err := filepath.Glob(filepath.Join(schemaDir, ef.prefix+"*.sql"))
		if err != nil || len(matches) == 0 {
			t.Fatalf("expected migration file matching %s*.sql in %s", ef.prefix, schemaDir)
		}
		raw, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatalf("failed reading %s: %v", matches[0], err)
		}
		sqlText := string(raw)
		if strings.Count(sqlText, "(") != strings.Count(sqlText, ")") {
			t.Fatalf("unbalanced parentheses in %s", matches[0])
		}
		for _, snippet := range ef.contains {
			if !strings.Contains(sqlText, snippet) {
				t.Fatalf("migration %s missing required schema contract %q", matches[0], snippet)
			}
		}
	}
}

func TestRepository_ListTemplatesHashtagsAndPillars(t *testing.T) {
	ctx := context.Background()
	const drvName = "personal_os_list_0078_driver"
	sql.Register(drvName, listScanDriver{})
	db, err := sql.Open(drvName, "")
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}
	defer db.Close()

	repo := NewRepository(db)

	tmpls, err := repo.ListTemplates(ctx, "ws-1")
	if err != nil || len(tmpls) != 1 || tmpls[0].Name != "weekly-build" || len(tmpls[0].RequiredVariables) != 1 {
		t.Fatalf("unexpected ListTemplates result: tmpls=%+v err=%v", tmpls, err)
	}

	groups, err := repo.ListHashtagGroups(ctx, "ws-1", "linkedin")
	if err != nil || len(groups) != 1 || groups[0].Name != "core-tags" || len(groups[0].Tags) != 2 {
		t.Fatalf("unexpected ListHashtagGroups result: groups=%+v err=%v", groups, err)
	}

	slots, err := repo.ListDraftTopicSlots(ctx, "ws-1", "draft_queued")
	if err != nil || len(slots) != 1 || slots[0].ID != "slot-1" || !slots[0].DraftOnly || len(slots[0].TargetPlatforms) != 2 {
		t.Fatalf("unexpected ListDraftTopicSlots result: slots=%+v err=%v", slots, err)
	}
}

func TestRepository_ListPlatformCadences(t *testing.T) {
	ctx := context.Background()
	const drvName = "personal_os_list_cadence_driver"
	sql.Register(drvName, listScanDriver{})
	db, err := sql.Open(drvName, "")
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}
	defer db.Close()

	repo := NewRepository(db)
	rules, err := repo.ListPlatformCadences(ctx, "ws-1")
	if err != nil || len(rules) != 1 {
		t.Fatalf("expected 1 cadence rule, got rules=%+v err=%v", rules, err)
	}
	r := rules[0]
	if r.Platform != "linkedin" || !r.Enabled || r.MaxPostsPerWeek != 3 || r.MinHoursBetweenPosts != 18 || len(r.AllowedWeekdays) != 3 || r.PreferredStartHour != 9 || r.PreferredEndHour != 21 || r.Timezone != "Asia/Kolkata" {
		t.Fatalf("unexpected scanned cadence rule: %+v", r)
	}
}

func TestRepository_GetDestinationDeliveryByID_NilAndEmptyGuards(t *testing.T) {
	nilRepo := NewRepository(nil)
	if _, _, err := nilRepo.GetDestinationDeliveryByID(context.Background(), "del-1"); err == nil {
		t.Fatal("expected error when sql executor is nil")
	}
	repo := NewRepository(&recordingExecutor{})
	if _, found, err := repo.GetDestinationDeliveryByID(context.Background(), "   "); err != nil || found {
		t.Fatalf("expected empty id to return found=false, err=nil; got found=%v err=%v", found, err)
	}
}

func TestRepository_GetWorkspacePolicy_GuardsAndScan(t *testing.T) {
	nilRepo := NewRepository(nil)
	if _, _, err := nilRepo.GetWorkspacePolicy(context.Background(), "ws-1"); err == nil {
		t.Fatal("expected error when sql executor is nil")
	}
	emptyRepo := NewRepository(&recordingExecutor{})
	pol, found, err := emptyRepo.GetWorkspacePolicy(context.Background(), "   ")
	if err != nil || found || !pol.HumanApprovalRequired {
		t.Fatalf("expected empty workspaceID to return default policy + found=false, got pol=%+v found=%v err=%v", pol, found, err)
	}
	const drvName = "personal_os_get_policy_driver"
	sql.Register(drvName, listScanDriver{})
	db, err := sql.Open(drvName, "")
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}
	defer db.Close()

	repo := NewRepository(db)
	loaded, found, err := repo.GetWorkspacePolicy(context.Background(), "ws-1")
	if err != nil || !found {
		t.Fatalf("expected GetWorkspacePolicy to find row, got found=%v err=%v", found, err)
	}
	if !loaded.WorkspacePaused || !loaded.HumanApprovalRequired || loaded.AllowSyntheticMedia || !loaded.PausedPlatforms["x"] || !loaded.PausedPlatforms["instagram"] {
		t.Fatalf("unexpected scanned workspace policy: %+v", loaded)
	}
}


func TestRepository_GetNotificationConfig_GuardsAndScan(t *testing.T) {
	nilRepo := NewRepository(nil)
	if _, _, err := nilRepo.GetNotificationConfig(context.Background(), "ws-1"); err == nil {
		t.Fatal("expected error when sql executor is nil")
	}
	emptyRepo := NewRepository(&recordingExecutor{})
	defCfg, found, err := emptyRepo.GetNotificationConfig(context.Background(), "   ")
	if err != nil || found || !defCfg.SandboxMode {
		t.Fatalf("expected empty workspaceID to return default config + found=false, got cfg=%+v found=%v err=%v", defCfg, found, err)
	}
	const drvName = "personal_os_get_notif_cfg_driver"
	sql.Register(drvName, listScanDriver{})
	db, err := sql.Open(drvName, "")
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}
	defer db.Close()

	repo := NewRepository(db)
	loaded, found, err := repo.GetNotificationConfig(context.Background(), "ws-1")
	if err != nil || !found {
		t.Fatalf("expected GetNotificationConfig to find row, got found=%v err=%v", found, err)
	}
	if !loaded.SandboxMode || !loaded.QuietHours.Enabled || loaded.QuietHours.StartHour != 22 || loaded.QuietHours.EndHour != 8 || loaded.QuietHours.Timezone != "Asia/Kolkata" || len(loaded.EnabledChannels) != 2 || loaded.MinSeverity != "warning" {
		t.Fatalf("unexpected scanned notification config: %+v", loaded)
	}
}

func TestRepository_ListDestinationDeliveriesByPublicationID_Guards(t *testing.T) {
	nilRepo := NewRepository(nil)
	if _, err := nilRepo.ListDestinationDeliveriesByPublicationID(context.Background(), "pub-1"); err == nil {
		t.Fatal("expected error when sql executor is nil")
	}
	emptyRepo := NewRepository(&recordingExecutor{})
	items, err := emptyRepo.ListDestinationDeliveriesByPublicationID(context.Background(), "   ")
	if err != nil || len(items) != 0 {
		t.Fatalf("expected empty publication id to return empty slice, got items=%+v err=%v", items, err)
	}
}

func TestRepository_RevokeAutopilotIdempotencyAndMediaLibrarySQL(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 12, 30, 0, 0, time.UTC)

	rec := &recordingExecutor{}
	repoExec := NewRepository(rec)

	if err := repoExec.RevokeAutopilotPolicy(ctx, "ws-1", "linkedin", now); err != nil {
		t.Fatalf("RevokeAutopilotPolicy(platform) failed: %v", err)
	}
	if err := repoExec.RevokeAutopilotPolicy(ctx, "ws-1", "", now); err != nil {
		t.Fatalf("RevokeAutopilotPolicy(workspace) failed: %v", err)
	}
	if err := repoExec.UpsertHTTPIdempotency(ctx, "templates", "idem-key-1", "hash-123", []byte(`{"ok":true}`)); err != nil {
		t.Fatalf("UpsertHTTPIdempotency failed: %v", err)
	}
	if err := repoExec.UpsertHTTPIdempotency(ctx, "", "idem-key-1", "hash-123", []byte(`{}`)); err == nil {
		t.Fatal("expected UpsertHTTPIdempotency to reject empty scope")
	}

	if len(rec.calls) != 3 {
		t.Fatalf("expected 3 SQL exec calls, got %d", len(rec.calls))
	}
	for idx, call := range rec.calls {
		if maxPh := maxPlaceholderIndex(call.query); maxPh != len(call.args) {
			t.Fatalf("call %d placeholder count mismatch: max $%d != len(args)=%d", idx, maxPh, len(call.args))
		}
	}
	if !strings.Contains(rec.calls[0].query, "personal_os_autopilot_policies") || !strings.Contains(rec.calls[2].query, "personal_os_http_idempotency") {
		t.Fatalf("unexpected SQL targets in recorded calls: %+v", rec.calls)
	}

	nilRepo := NewRepository(nil)
	if _, _, err := nilRepo.GetHTTPIdempotency(ctx, "templates", "idem-key-1"); err == nil {
		t.Fatal("expected GetHTTPIdempotency nil executor error")
	}
	if _, err := nilRepo.ListMediaLibraryAssets(ctx, "ws-1", "", "", false); err == nil {
		t.Fatal("expected ListMediaLibraryAssets nil executor error")
	}

	const drvName = "personal_os_idem_media_scan_driver"
	sql.Register(drvName, listScanDriver{})
	db, err := sql.Open(drvName, "")
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}
	defer db.Close()

	repoDB := NewRepository(db)
	idemRec, found, err := repoDB.GetHTTPIdempotency(ctx, "templates", "idem-key-1")
	if err != nil || !found || idemRec == nil || idemRec.Scope != "templates" || idemRec.IdempotencyKey != "idem-key-1" || idemRec.RequestHash != "hash-123" || !strings.Contains(string(idemRec.ResponseJSON), "weekly") {
		t.Fatalf("unexpected GetHTTPIdempotency scan result: rec=%+v found=%v err=%v", idemRec, found, err)
	}

	assets, err := repoDB.ListMediaLibraryAssets(ctx, "ws-1", "sunrise", "featured", true)
	if err != nil || len(assets) != 1 || assets[0].ID != "asset-1" || assets[0].OriginalFilename != "sunrise.jpg" || !assets[0].IsImmutable || !assets[0].IsFavorite || assets[0].CollectionName != "featured" || len(assets[0].Tags) != 2 {
		t.Fatalf("unexpected ListMediaLibraryAssets scan result: assets=%+v err=%v", assets, err)
	}
}
