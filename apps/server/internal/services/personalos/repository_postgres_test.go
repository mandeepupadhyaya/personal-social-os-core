package personalos

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func newTestUUID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("generate test uuid: %v", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant RFC 4122
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func ensurePersonalOSMigrationsApplied(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()

	var has0081 bool
	var has0080, has0079, hasCore sql.NullString
	if err := db.QueryRowContext(
		ctx,
		`SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_name = 'personal_os_platform_cadence' AND column_name = 'rate_limited_until'
		), to_regclass('personal_os_http_idempotency')::text, to_regclass('personal_os_media_library_items')::text, to_regclass('workspaces')::text`,
	).Scan(&has0081, &has0080, &has0079, &hasCore); err != nil {
		t.Fatalf("inspect schema state: %v", err)
	}

	if has0081 {
		t.Log("migrations 0001-0081 already present in test database")
		return
	}

	schemaDir := filepath.Join("..", "..", "database", "schema")
	entries, err := os.ReadDir(schemaDir)
	if err != nil {
		t.Fatalf("read schema directory %s: %v", schemaDir, err)
	}

	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)

	for _, name := range files {
		if has0080.Valid && name < "0081_" {
			continue
		}
		if has0079.Valid && name < "0080_" {
			continue
		}
		if hasCore.Valid && name < "0074_" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(schemaDir, name))
		if err != nil {
			t.Fatalf("read migration %s: %v", name, err)
		}
		if _, err := db.ExecContext(ctx, string(raw)); err != nil {
			t.Fatalf("apply migration %s: %v", name, err)
		}
	}
}

func TestRepository_RealPostgres_FullRoundTrip(t *testing.T) {
	pgURL := strings.TrimSpace(os.Getenv("OPENPOST_TEST_POSTGRES_URL"))
	if pgURL == "" {
		t.Skip("OPENPOST_TEST_POSTGRES_URL is unset; skipping real PostgreSQL Repository integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db, err := sql.Open("pgx", pgURL)
	if err != nil {
		t.Fatalf("sql.Open(pgx) failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("ping PostgreSQL failed: %v", err)
	}

	ensurePersonalOSMigrationsApplied(t, ctx, db)

	workspaceID := newTestUUID(t)
	pubPendingID := newTestUUID(t)
	pubApprovedID := newTestUUID(t)
	userID := newTestUUID(t)
	mediaID := newTestUUID(t)
	accountID := newTestUUID(t)
	deliveryUncertainID := newTestUUID(t)
	deliveryPublishedID := newTestUUID(t)
	slotID := newTestUUID(t)
	assetID := newTestUUID(t)
	auditPubID := newTestUUID(t)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		tables := []string{
			"personal_os_original_media",
			"personal_os_preflight_checks",
			"personal_os_destination_deliveries",
			"personal_os_platform_cadence",
			"personal_os_notification_prefs",
			"personal_os_templates",
			"personal_os_hashtag_groups",
			"personal_os_topic_cadence_queue",
			"personal_os_official_analytics",
			"personal_os_autopilot_audit_log",
			"personal_os_autopilot_policies",
			"personal_os_media_library_items",
			"personal_os_ai_usage_events",
			"personal_os_publication_approvals",
			"personal_os_workspace_policies",
		}
		for _, tbl := range tables {
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM "+tbl+" WHERE workspace_id = $1", workspaceID)
		}
	})

	repo := NewRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)

	// 1. UpsertWorkspacePolicy + GetWorkspacePolicy (0074 + 0081)
	wsPolicy := DefaultWorkspacePolicy(workspaceID)
	wsPolicy.PausedPlatforms = map[string]bool{"x": true}
	if err := repo.UpsertWorkspacePolicy(ctx, wsPolicy, "gemini", "gemini-2.5-flash", true); err != nil {
		t.Fatalf("UpsertWorkspacePolicy failed: %v", err)
	}
	loadedPolicy, foundPolicy, err := repo.GetWorkspacePolicy(ctx, workspaceID)
	if err != nil || !foundPolicy || !loadedPolicy.HumanApprovalRequired || loadedPolicy.AllowSyntheticMedia || !loadedPolicy.PausedPlatforms["x"] {
		t.Fatalf("GetWorkspacePolicy round-trip mismatch: policy=%+v found=%v err=%v", loadedPolicy, foundPolicy, err)
	}

	// 2. UpsertPublicationApproval + ListPublicationApprovals (0074)
	if err := repo.UpsertPublicationApproval(ctx, PublicationApproval{
		PublicationID: pubPendingID,
		WorkspaceID:   workspaceID,
		State:         ApprovalPending,
		Reason:        "awaiting human sign-off",
	}); err != nil {
		t.Fatalf("UpsertPublicationApproval(pending) failed: %v", err)
	}
	if err := repo.UpsertPublicationApproval(ctx, PublicationApproval{
		PublicationID:    pubApprovedID,
		WorkspaceID:      workspaceID,
		State:            ApprovalApproved,
		ApprovedByUserID: userID,
		ApprovedAt:       &now,
		Reason:           "reviewed and approved",
	}); err != nil {
		t.Fatalf("UpsertPublicationApproval(approved) failed: %v", err)
	}
	allApprovals, err := repo.ListPublicationApprovals(ctx, workspaceID, "")
	if err != nil || len(allApprovals) != 2 {
		t.Fatalf("ListPublicationApprovals(all) expected 2, got %d (err=%v)", len(allApprovals), err)
	}
	pendingApprovals, err := repo.ListPublicationApprovals(ctx, workspaceID, string(ApprovalPending))
	if err != nil || len(pendingApprovals) != 1 || pendingApprovals[0].PublicationID != pubPendingID {
		t.Fatalf("ListPublicationApprovals(pending) unexpected result: %+v (err=%v)", pendingApprovals, err)
	}

	// 3. InsertOriginalMedia (0075) — idempotent on duplicate SHA-256
	shaOriginal := strings.Repeat("a", 64)
	origMedia := OriginalMediaAsset{
		MediaID:          mediaID,
		WorkspaceID:      workspaceID,
		ContentSHA256:    shaOriginal,
		Provenance:       ProvenanceUserOriginal,
		IsImmutable:      true,
		OriginalFilename: "assam-sunrise.jpg",
		MimeType:         "image/jpeg",
		ByteSize:         204800,
	}
	if err := repo.InsertOriginalMedia(ctx, origMedia); err != nil {
		t.Fatalf("InsertOriginalMedia(1st) failed: %v", err)
	}
	if err := repo.InsertOriginalMedia(ctx, origMedia); err != nil {
		t.Fatalf("InsertOriginalMedia(dedup) failed: %v", err)
	}

	// 4. InsertPreflightCheck (0075)
	if err := repo.InsertPreflightCheck(ctx, workspaceID, pubPendingID, PreflightResult{
		Platform:        "instagram",
		Passed:          false,
		RecommendSkip:   true,
		BlockingReasons: []string{"instagram requires authentic user-uploaded media"},
	}); err != nil {
		t.Fatalf("InsertPreflightCheck failed: %v", err)
	}

	// 5. UpsertDestinationDelivery + ListDestinationDeliveries (0076)
	if err := repo.UpsertDestinationDelivery(ctx, DestinationDelivery{
		ID:                     deliveryUncertainID,
		WorkspaceID:            workspaceID,
		SourcePublicationID:    pubPendingID,
		DestinationAccountID:   accountID,
		Platform:               "threads",
		IdempotencyKey:         "pg-test-uncertain-" + workspaceID,
		State:                  DeliveryUncertainTimeout,
		AttemptCount:           1,
		MaxAttempts:            3,
		LastErrorCode:          "gateway_timeout",
		LastErrorMessage:       "upstream timed out; human verification required",
		ReconciliationRequired: true,
	}); err != nil {
		t.Fatalf("UpsertDestinationDelivery(uncertain) failed: %v", err)
	}
	if err := repo.UpsertDestinationDelivery(ctx, DestinationDelivery{
		ID:                   deliveryPublishedID,
		WorkspaceID:          workspaceID,
		SourcePublicationID:  pubApprovedID,
		DestinationAccountID: accountID,
		Platform:             "linkedin",
		IdempotencyKey:       "pg-test-published-" + workspaceID,
		State:                DeliveryPublished,
		AttemptCount:         1,
		MaxAttempts:          3,
		ExternalPostID:       "urn:li:share:999001",
	}); err != nil {
		t.Fatalf("UpsertDestinationDelivery(published) failed: %v", err)
	}
	deliveries, err := repo.ListDestinationDeliveries(ctx, workspaceID, "")
	if err != nil || len(deliveries) != 2 {
		t.Fatalf("ListDestinationDeliveries(all) expected 2, got %d (err=%v)", len(deliveries), err)
	}
	uncertainDeliveries, err := repo.ListDestinationDeliveries(ctx, workspaceID, string(DeliveryUncertainTimeout))
	if err != nil || len(uncertainDeliveries) != 1 || !uncertainDeliveries[0].ReconciliationRequired {
		t.Fatalf("ListDestinationDeliveries(uncertain) unexpected result: %+v (err=%v)", uncertainDeliveries, err)
	}
	fetchedDel, foundDel, err := repo.GetDestinationDeliveryByID(ctx, deliveryUncertainID)
	if err != nil || !foundDel || fetchedDel.State != DeliveryUncertainTimeout || !fetchedDel.ReconciliationRequired {
		t.Fatalf("GetDestinationDeliveryByID(uncertain) unexpected result: d=%+v found=%v err=%v", fetchedDel, foundDel, err)
	}
	if _, foundMiss, err := repo.GetDestinationDeliveryByID(ctx, newTestUUID(t)); err != nil || foundMiss {
		t.Fatalf("GetDestinationDeliveryByID(missing) expected found=false, got found=%v err=%v", foundMiss, err)
	}
	byPub, err := repo.ListDestinationDeliveriesByPublicationID(ctx, pubApprovedID)
	if err != nil || len(byPub) != 1 || byPub[0].ID != deliveryPublishedID || byPub[0].State != DeliveryPublished {
		t.Fatalf("ListDestinationDeliveriesByPublicationID(pubApprovedID) unexpected result: %+v (err=%v)", byPub, err)
	}
	if emptyByPub, err := repo.ListDestinationDeliveriesByPublicationID(ctx, newTestUUID(t)); err != nil || len(emptyByPub) != 0 {
		t.Fatalf("ListDestinationDeliveriesByPublicationID(missing) expected empty, got %+v (err=%v)", emptyByPub, err)
	}

	// 6. UpsertPlatformCadence + ListPlatformCadences (0077)
	if err := repo.UpsertPlatformCadence(ctx, workspaceID, PlatformCadenceRule{
		Platform:             "linkedin",
		Enabled:              true,
		MaxPostsPerWeek:      3,
		MinHoursBetweenPosts: 24,
		AllowedWeekdays:      []time.Weekday{time.Monday, time.Wednesday, time.Friday},
		PreferredStartHour:   9,
		PreferredEndHour:     19,
		Timezone:             "Asia/Kolkata",
	}); err != nil {
		t.Fatalf("UpsertPlatformCadence failed: %v", err)
	}
	cadences, err := repo.ListPlatformCadences(ctx, workspaceID)
	if err != nil || len(cadences) != 1 || len(cadences[0].AllowedWeekdays) != 3 || cadences[0].MaxPostsPerWeek != 3 {
		t.Fatalf("ListPlatformCadences unexpected result: %+v (err=%v)", cadences, err)
	}

	// 7. UpsertNotificationConfig (0077 + 0079)
	notifyCfg := DefaultNotificationConfig(workspaceID)
	notifyCfg.EnabledChannels = []string{"in_app", "email"}
	notifyCfg.MinSeverity = "warning"
	if err := repo.UpsertNotificationConfig(ctx, notifyCfg); err != nil {
		t.Fatalf("UpsertNotificationConfig failed: %v", err)
	}
	loadedNotifyCfg, foundNotifyCfg, err := repo.GetNotificationConfig(ctx, workspaceID)
	if err != nil || !foundNotifyCfg || len(loadedNotifyCfg.EnabledChannels) != 2 || loadedNotifyCfg.MinSeverity != "warning" {
		t.Fatalf("GetNotificationConfig(workspaceID) unexpected result: cfg=%+v found=%v err=%v", loadedNotifyCfg, foundNotifyCfg, err)
	}
	if _, foundMissingCfg, err := repo.GetNotificationConfig(ctx, newTestUUID(t)); err != nil || foundMissingCfg {
		t.Fatalf("GetNotificationConfig(missing) expected found=false, got found=%v err=%v", foundMissingCfg, err)
	}

	// 8. InsertAIUsageEvent (0074)
	if err := repo.InsertAIUsageEvent(ctx, workspaceID, pubPendingID, "gemini", "gemini-2.5-flash", "live", 150, 50, 0.00025, "", now); err != nil {
		t.Fatalf("InsertAIUsageEvent(live) failed: %v", err)
	}
	if err := repo.InsertAIUsageEvent(ctx, workspaceID, pubApprovedID, "gemini", "gemini-2.5-flash", "deterministic_fallback", 80, 20, 0.00000, "api_key_unset", now); err != nil {
		t.Fatalf("InsertAIUsageEvent(fallback) failed: %v", err)
	}

	// 9. UpsertTemplate + ListTemplates (0078)
	if err := repo.UpsertTemplate(ctx, TextTemplate{
		WorkspaceID:       workspaceID,
		Name:              "weekly-build-log",
		Body:              "Shipped {{feature}} on {{repo}}",
		RequiredVariables: []string{"feature", "repo"},
		PillarLabel:       "build-in-public",
	}); err != nil {
		t.Fatalf("UpsertTemplate failed: %v", err)
	}
	templates, err := repo.ListTemplates(ctx, workspaceID)
	if err != nil || len(templates) != 1 || len(templates[0].RequiredVariables) != 2 {
		t.Fatalf("ListTemplates unexpected result: %+v (err=%v)", templates, err)
	}

	// 10. UpsertHashtagGroup + ListHashtagGroups (0078)
	if err := repo.UpsertHashtagGroup(ctx, workspaceID, HashtagGroup{
		Platform: "linkedin",
		Name:     "go-engineering",
		Tags:     []string{"#golang", "#postgres", "#openpost"},
	}); err != nil {
		t.Fatalf("UpsertHashtagGroup failed: %v", err)
	}
	groups, err := repo.ListHashtagGroups(ctx, workspaceID, "linkedin")
	if err != nil || len(groups) != 1 || len(groups[0].Tags) != 3 {
		t.Fatalf("ListHashtagGroups unexpected result: %+v (err=%v)", groups, err)
	}

	// 11. InsertDraftTopicSlot + ListDraftTopicSlots + SkipDraftTopicSlot (0078)
	targetSlot := now.Add(24 * time.Hour)
	if err := repo.InsertDraftTopicSlot(ctx, DraftTopicQueueItem{
		ID:              slotID,
		WorkspaceID:     workspaceID,
		PillarLabel:     "build-in-public",
		TopicPrompt:     "Share real Postgres integration milestone",
		TargetPlatforms: []string{"linkedin", "x"},
		DraftOnly:       true,
		Status:          "draft_queued",
		TargetSlotAt:    &targetSlot,
	}); err != nil {
		t.Fatalf("InsertDraftTopicSlot failed: %v", err)
	}
	queuedSlots, err := repo.ListDraftTopicSlots(ctx, workspaceID, "draft_queued")
	if err != nil || len(queuedSlots) != 1 || !queuedSlots[0].DraftOnly {
		t.Fatalf("ListDraftTopicSlots(draft_queued) unexpected result: %+v (err=%v)", queuedSlots, err)
	}
	if err := repo.SkipDraftTopicSlot(ctx, workspaceID, slotID); err != nil {
		t.Fatalf("SkipDraftTopicSlot failed: %v", err)
	}
	skippedSlots, err := repo.ListDraftTopicSlots(ctx, workspaceID, "skipped")
	if err != nil || len(skippedSlots) != 1 || skippedSlots[0].ID != slotID {
		t.Fatalf("ListDraftTopicSlots(skipped) unexpected result: %+v (err=%v)", skippedSlots, err)
	}

	// 12. InsertOfficialAnalytics + ListOfficialAnalytics (0078)
	if err := repo.InsertOfficialAnalytics(ctx, OfficialMetricSnapshot{
		WorkspaceID:    workspaceID,
		PublicationID:  pubApprovedID,
		Platform:       "linkedin",
		ExternalPostID: "urn:li:share:999001",
		Source:         AnalyticsSourceOfficialAPI,
		Impressions:    1250,
		Likes:          64,
		Comments:       9,
		Shares:         5,
		CollectedAt:    now,
	}); err != nil {
		t.Fatalf("InsertOfficialAnalytics failed: %v", err)
	}
	analytics, err := repo.ListOfficialAnalytics(ctx, workspaceID, "linkedin")
	if err != nil || len(analytics) != 1 || analytics[0].Impressions != 1250 {
		t.Fatalf("ListOfficialAnalytics unexpected result: %+v (err=%v)", analytics, err)
	}

	// 13. UpsertAutopilotPolicy + ListAutopilotPolicies (0078)
	if err := repo.UpsertAutopilotPolicy(ctx, AutopilotPolicy{
		WorkspaceID:       workspaceID,
		Platform:          "linkedin",
		Enabled:           true,
		AllowedCategories: []string{"build-in-public", "notes"},
		MaxAutoPerDay:     1,
		MaxAutoPerWeek:    3,
	}); err != nil {
		t.Fatalf("UpsertAutopilotPolicy(linkedin) failed: %v", err)
	}
	if err := repo.UpsertAutopilotPolicy(ctx, AutopilotPolicy{
		WorkspaceID:       workspaceID,
		Platform:          "x",
		Enabled:           true,
		AllowedCategories: []string{"build-in-public"},
		MaxAutoPerDay:     1,
		MaxAutoPerWeek:    2,
	}); err != nil {
		t.Fatalf("UpsertAutopilotPolicy(x) failed: %v", err)
	}
	policies, err := repo.ListAutopilotPolicies(ctx, workspaceID)
	if err != nil || len(policies) != 2 {
		t.Fatalf("ListAutopilotPolicies expected 2, got %d (err=%v)", len(policies), err)
	}

	// 14. InsertAutopilotAuditEntry + ListAutopilotAuditLog (0078)
	if err := repo.InsertAutopilotAuditEntry(ctx, AutopilotAuditEntry{
		WorkspaceID:    workspaceID,
		PublicationID:  auditPubID,
		Platform:       "linkedin",
		Category:       "build-in-public",
		Allowed:        true,
		DecisionReason: "human_web granted bounded autopilot",
		DecidedAt:      now,
	}); err != nil {
		t.Fatalf("InsertAutopilotAuditEntry failed: %v", err)
	}
	auditLog, err := repo.ListAutopilotAuditLog(ctx, workspaceID, "linkedin")
	if err != nil || len(auditLog) != 1 || !auditLog[0].Allowed {
		t.Fatalf("ListAutopilotAuditLog unexpected result: %+v (err=%v)", auditLog, err)
	}

	// 15. UpsertMediaLibraryAsset + OrganizeMediaLibraryAsset (0079)
	asset, err := ValidateMediaLibraryAsset(MediaLibraryAsset{
		ID:                assetID,
		WorkspaceID:       workspaceID,
		MediaID:           mediaID,
		ContentSHA256:     strings.Repeat("b", 64),
		Provenance:        ProvenanceUserOriginal,
		IsImmutable:       true,
		OriginalFilename:  "assam-sunrise.jpg",
		MimeType:          "image/jpeg",
		ByteSize:          204800,
		Tags:              []string{"assam"},
		CollectionName:    "field-notes",
		IsFavorite:        false,
		SourceAttribution: "personal camera",
	})
	if err != nil {
		t.Fatalf("ValidateMediaLibraryAsset failed: %v", err)
	}
	if err := repo.UpsertMediaLibraryAsset(ctx, asset); err != nil {
		t.Fatalf("UpsertMediaLibraryAsset failed: %v", err)
	}
	if err := repo.OrganizeMediaLibraryAsset(ctx, workspaceID, assetID, []string{"assam", "sunrise"}, "featured", true, "iphone-raw"); err != nil {
		t.Fatalf("OrganizeMediaLibraryAsset failed: %v", err)
	}
	mediaMatched, err := repo.ListMediaLibraryAssets(ctx, workspaceID, "sunrise", "featured", true)
	if err != nil || len(mediaMatched) != 1 || mediaMatched[0].ID != assetID || !mediaMatched[0].IsFavorite || mediaMatched[0].CollectionName != "featured" || mediaMatched[0].SourceAttribution != "iphone-raw" || len(mediaMatched[0].Tags) != 2 {
		t.Fatalf("ListMediaLibraryAssets(matched) unexpected result: %+v (err=%v)", mediaMatched, err)
	}
	if mediaMissTag, err := repo.ListMediaLibraryAssets(ctx, workspaceID, "nonexistent", "", false); err != nil || len(mediaMissTag) != 0 {
		t.Fatalf("ListMediaLibraryAssets(miss tag) expected 0, got %+v (err=%v)", mediaMissTag, err)
	}
	if mediaMissCol, err := repo.ListMediaLibraryAssets(ctx, workspaceID, "", "other-collection", false); err != nil || len(mediaMissCol) != 0 {
		t.Fatalf("ListMediaLibraryAssets(miss collection) expected 0, got %+v (err=%v)", mediaMissCol, err)
	}

	// 16. GetWorkspaceSummary (aggregates 0074, 0076, 0078)
	summary, err := repo.GetWorkspaceSummary(ctx, workspaceID)
	if err != nil {
		t.Fatalf("GetWorkspaceSummary failed: %v", err)
	}
	if summary.PendingApprovals != 1 {
		t.Fatalf("expected PendingApprovals=1, got %d", summary.PendingApprovals)
	}
	if summary.UncertainTimeouts != 1 {
		t.Fatalf("expected UncertainTimeouts=1, got %d", summary.UncertainTimeouts)
	}
	if summary.ActiveAutopilotCount != 2 {
		t.Fatalf("expected ActiveAutopilotCount=2, got %d", summary.ActiveAutopilotCount)
	}
	if summary.GeminiTotalCalls != 2 || summary.GeminiTotalTokens != 300 {
		t.Fatalf("unexpected Gemini usage totals: %+v", summary)
	}
	if summary.GeminiTotalCostUSD <= 0 {
		t.Fatalf("expected positive GeminiTotalCostUSD, got %f", summary.GeminiTotalCostUSD)
	}

	// 17. RevokeAutopilotPolicy (per-platform + workspace-wide instant kill-switch)
	if err := repo.RevokeAutopilotPolicy(ctx, workspaceID, "x", now); err != nil {
		t.Fatalf("RevokeAutopilotPolicy(x) failed: %v", err)
	}
	summaryAfterOne, err := repo.GetWorkspaceSummary(ctx, workspaceID)
	if err != nil || summaryAfterOne.ActiveAutopilotCount != 1 {
		t.Fatalf("expected ActiveAutopilotCount=1 after revoking x, got %d (err=%v)", summaryAfterOne.ActiveAutopilotCount, err)
	}
	if err := repo.RevokeAutopilotPolicy(ctx, workspaceID, "", now); err != nil {
		t.Fatalf("RevokeAutopilotPolicy(all) failed: %v", err)
	}
	summaryAfterAll, err := repo.GetWorkspaceSummary(ctx, workspaceID)
	if err != nil || summaryAfterAll.ActiveAutopilotCount != 0 {
		t.Fatalf("expected ActiveAutopilotCount=0 after workspace revoke, got %d (err=%v)", summaryAfterAll.ActiveAutopilotCount, err)
	}

	// 18. UpsertHTTPIdempotency + GetHTTPIdempotency (0080)
	idemKey := "repo-idem-" + workspaceID
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM personal_os_http_idempotency WHERE scope = $1 AND idempotency_key = $2`, "templates", idemKey)
	})
	if _, found, err := repo.GetHTTPIdempotency(ctx, "templates", idemKey); err != nil || found {
		t.Fatalf("expected initial GetHTTPIdempotency miss, got found=%v err=%v", found, err)
	}
	if err := repo.UpsertHTTPIdempotency(ctx, "templates", idemKey, "hash-abc", []byte(`{"Body":{"name":"weekly"}}`)); err != nil {
		t.Fatalf("UpsertHTTPIdempotency failed: %v", err)
	}
	// Second upsert with different hash must be ignored (ON CONFLICT DO NOTHING)
	if err := repo.UpsertHTTPIdempotency(ctx, "templates", idemKey, "hash-other", []byte(`{"Body":{"name":"mutated"}}`)); err != nil {
		t.Fatalf("second UpsertHTTPIdempotency failed: %v", err)
	}
	rec, found, err := repo.GetHTTPIdempotency(ctx, "templates", idemKey)
	if err != nil || !found || rec.RequestHash != "hash-abc" || !strings.Contains(string(rec.ResponseJSON), "weekly") {
		t.Fatalf("GetHTTPIdempotency unexpected record: rec=%+v found=%v err=%v", rec, found, err)
	}
}
