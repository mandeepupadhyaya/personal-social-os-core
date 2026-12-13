package personalos

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

type spySQLExec struct {
	queries []string
	args    [][]any
}

type dummySQLResult struct{}

func (dummySQLResult) LastInsertId() (int64, error) { return 0, nil }
func (dummySQLResult) RowsAffected() (int64, error) { return 1, nil }

func (s *spySQLExec) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	s.queries = append(s.queries, query)
	s.args = append(s.args, args)
	return dummySQLResult{}, nil
}

func (s *spySQLExec) QueryRowContext(_ context.Context, _ string, _ ...any) *sql.Row {
	return nil
}

func TestRepository_PersistsMigrations0074Through0077(t *testing.T) {
	spy := &spySQLExec{}
	repo := NewRepository(spy)
	ctx := context.Background()

	if err := repo.UpsertWorkspacePolicy(ctx, DefaultWorkspacePolicy("ws-1"), "gemini", "gemini-2.5-flash", true); err != nil {
		t.Fatalf("UpsertWorkspacePolicy failed: %v", err)
	}
	if err := repo.UpsertPublicationApproval(ctx, NewPublicationApproval("ws-1", "pub-1", DefaultWorkspacePolicy("ws-1"))); err != nil {
		t.Fatalf("UpsertPublicationApproval failed: %v", err)
	}
	if err := repo.InsertOriginalMedia(ctx, OriginalMediaAsset{
		MediaID: "med-1", WorkspaceID: "ws-1", ContentSHA256: "abc123",
		Provenance: ProvenanceUserOriginal, IsImmutable: true,
		OriginalFilename: "desk.jpg", MimeType: "image/jpeg", ByteSize: 1024,
	}); err != nil {
		t.Fatalf("InsertOriginalMedia failed: %v", err)
	}
	if err := repo.InsertPreflightCheck(ctx, "ws-1", "pub-1", PreflightResult{
		Platform: "instagram", Passed: false, RecommendSkip: true, BlockingReasons: []string{"no authentic media"},
	}); err != nil {
		t.Fatalf("InsertPreflightCheck failed: %v", err)
	}
	if err := repo.UpsertDestinationDelivery(ctx, DestinationDelivery{
		ID: "del-1", WorkspaceID: "ws-1", SourcePublicationID: "pub-1",
		DestinationAccountID: "acc-1", Platform: "x", IdempotencyKey: "idem_x_123",
		State: DeliveryPendingApproval, MaxAttempts: 3,
	}); err != nil {
		t.Fatalf("UpsertDestinationDelivery failed: %v", err)
	}
	if err := repo.UpsertPlatformCadence(ctx, "ws-1", PlatformCadenceRule{
		Platform: "x", Enabled: true, MaxPostsPerWeek: 5, MinHoursBetweenPosts: 12,
		AllowedWeekdays: []time.Weekday{time.Monday, time.Wednesday}, PreferredStartHour: 9, PreferredEndHour: 20, Timezone: "Asia/Kolkata",
	}); err != nil {
		t.Fatalf("UpsertPlatformCadence failed: %v", err)
	}

	if len(spy.queries) != 6 {
		t.Fatalf("expected 6 SQL statements executed, got %d", len(spy.queries))
	}
	expectedTables := []string{
		"personal_os_workspace_policies",
		"personal_os_publication_approvals",
		"personal_os_original_media",
		"personal_os_preflight_checks",
		"personal_os_destination_deliveries",
		"personal_os_platform_cadence",
	}
	for i, tbl := range expectedTables {
		if !strings.Contains(spy.queries[i], tbl) {
			t.Fatalf("query %d missing table %q: %s", i, tbl, spy.queries[i])
		}
	}
}

func TestTemplatesAndHashtags_StrictVariablesAndPlatformCaps(t *testing.T) {
	tmpl := TextTemplate{
		Name:              "Build Log",
		Body:              "Shipped {{feature}} on {{repo}}. Key lesson: {{lesson}}.",
		RequiredVariables: []string{"feature", "repo", "lesson"},
		PillarLabel:       "build-in-public",
	}

	// Missing variable must fail (zero fabricated facts)
	if _, err := RenderTemplateStrict(tmpl, map[string]string{"feature": "Stage 5", "repo": "personal-social-os"}); err == nil {
		t.Fatalf("expected error for missing template variable 'lesson'")
	}

	rendered, err := RenderTemplateStrict(tmpl, map[string]string{
		"feature": "Stage 5 analytics",
		"repo":    "personal-social-os-core",
		"lesson":  "keep human approval default",
	})
	if err != nil {
		t.Fatalf("unexpected render error: %v", err)
	}

	// X enforces max 2 hashtags
	if _, err := ApplyHashtagGroup("x", rendered, HashtagGroup{
		Platform: "x", Name: "TooMany", Tags: []string{"#go", "#svelte", "#oss"},
	}); err == nil {
		t.Fatalf("expected X hashtag cap error for 3 tags")
	}

	withTags, err := ApplyHashtagGroup("x", rendered, HashtagGroup{
		Platform: "x", Name: "Dev", Tags: []string{"go", "#Go", "sveltekit"},
	})
	if err != nil {
		t.Fatalf("unexpected hashtag error: %v", err)
	}
	if !strings.Contains(withTags, "#go #sveltekit") {
		t.Fatalf("expected deduplicated normalized hashtags, got %q", withTags)
	}

	// Topic cadence queue must always be draft-only
	slot, err := EnqueueDraftTopicSlot("ws-1", "q-1", "build-in-public", "Weekly architecture note", []string{"x", "threads"}, nil)
	if err != nil || !slot.DraftOnly || slot.Status != "draft_queued" {
		t.Fatalf("expected draft-only topic queue item, got %+v err=%v", slot, err)
	}
}

func TestAnalyticsAndAutopilot_OfficialOnlyAndBoundedRevocableOptIn(t *testing.T) {
	// 1. Official-API-only analytics rejects scraped data
	collector := &OfficialAnalyticsCollector{}
	if err := collector.Record(OfficialMetricSnapshot{
		WorkspaceID: "ws-1", Platform: "x", ExternalPostID: "x_1", Source: "scraped_html", Impressions: 500,
	}); err == nil {
		t.Fatalf("expected scraped analytics source to be rejected")
	}
	if err := collector.Record(OfficialMetricSnapshot{
		WorkspaceID: "ws-1", Platform: "x", ExternalPostID: "x_1", Source: AnalyticsSourceOfficialAPI, Impressions: 420, Likes: 19,
	}); err != nil {
		t.Fatalf("unexpected error recording official analytics: %v", err)
	}
	if summary := collector.SummarizeByPlatform(); summary["x"].TotalImpressions != 420 {
		t.Fatalf("unexpected analytics summary: %+v", summary)
	}

	// 2. Autopilot is strictly OFF by default
	wsPolicy := DefaultWorkspacePolicy("ws-1")
	guard := NewAutopilotGuard()
	now := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)

	allowed, _ := guard.Evaluate(wsPolicy, "pub-1", "x", "build-log", nil, "Authentic note", 0, 0, now)
	if allowed {
		t.Fatalf("expected autopilot to be strictly off by default")
	}

	// 3. Explicit opt-in with category allowlist + daily cap
	pol := DefaultAutopilotPolicy("ws-1", "x")
	pol.Enabled = true
	pol.AllowedCategories = []string{"build-log"}
	pol.MaxAutoPerDay = 1
	pol.MaxAutoPerWeek = 3
	guard.SetPolicy(pol)

	// Disallowed category blocked
	if ok, _ := guard.Evaluate(wsPolicy, "pub-2", "x", "personal-opinion", nil, "Hot take", 0, 0, now); ok {
		t.Fatalf("expected disallowed category to be blocked")
	}
	// Allowed category under cap passes
	if ok, reason := guard.Evaluate(wsPolicy, "pub-3", "x", "build-log", nil, "Shipped Go tests", 0, 0, now); !ok {
		t.Fatalf("expected opted-in build-log under cap to pass, got %s", reason)
	}
	// Daily cap reached blocks
	if ok, _ := guard.Evaluate(wsPolicy, "pub-4", "x", "build-log", nil, "Second post today", 1, 1, now); ok {
		t.Fatalf("expected daily autopilot cap to block")
	}

	// 4. Instant revocation blocks immediately and logs audit trail
	guard.RevokeAll(now.Add(time.Minute))
	if ok, _ := guard.Evaluate(wsPolicy, "pub-5", "x", "build-log", nil, "After revoke", 0, 0, now.Add(2*time.Minute)); ok {
		t.Fatalf("expected instant revocation to block autopilot immediately")
	}
	if len(guard.AuditLog) != 5 {
		t.Fatalf("expected 5 audit trail entries, got %d", len(guard.AuditLog))
	}
}
