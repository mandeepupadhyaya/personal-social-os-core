package publisher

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
	"github.com/openpost/backend/internal/services/personalos"
)

func newPublisherHookTestUUID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("generate uuid: %v", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func ensurePublisherHookMigrationsApplied(t *testing.T, ctx context.Context, db *sql.DB) {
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

func TestPersonalOSPublisherHook_RealPostgres(t *testing.T) {
	pgURL := strings.TrimSpace(os.Getenv("OPENPOST_TEST_POSTGRES_URL"))
	if pgURL == "" {
		t.Skip("OPENPOST_TEST_POSTGRES_URL is unset; skipping real PostgreSQL publisher hook test")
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

	ensurePublisherHookMigrationsApplied(t, ctx, db)

	workspaceID := newPublisherHookTestUUID(t)
	pubMissingID := newPublisherHookTestUUID(t)
	pubLiveID := newPublisherHookTestUUID(t)
	pubSkippedID := newPublisherHookTestUUID(t)
	pubRejectedID := newPublisherHookTestUUID(t)
	userID := newPublisherHookTestUUID(t)
	sandboxDeliveryID := newPublisherHookTestUUID(t)
	sandboxAcctID := newPublisherHookTestUUID(t)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		for _, tbl := range []string{
			"personal_os_destination_deliveries",
			"personal_os_platform_cadence",
			"personal_os_publication_approvals",
			"personal_os_workspace_policies",
		} {
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM "+tbl+" WHERE workspace_id = $1", workspaceID)
		}
	})

	repo := personalos.NewRepository(db)
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: false}, nil, nil)
	coord.Repo = repo
	svc := &Service{}
	svc.SetPersonalOSCoordinator(coord)

	caption := resolvePersonalOSCaption("   ", "Shipping Slice 47 live publisher guardrails on PostgreSQL 17.", "Fallback title")
	if caption != "Shipping Slice 47 live publisher guardrails on PostgreSQL 17." {
		t.Fatalf("unexpected resolved caption: %q", caption)
	}

	// 1. FAIL-CLOSED: missing approval row must block when HumanApprovalRequired is true (default policy).
	allowed, pre, err := svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubMissingID, "linkedin", caption, nil, nil)
	if allowed || !pre.Passed || err == nil || !strings.Contains(err.Error(), "no approval record") {
		t.Fatalf("expected missing approval to fail closed, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}

	// 2. FAIL-CLOSED: pending_approval row must block live dispatch.
	if err := repo.UpsertPublicationApproval(ctx, personalos.PublicationApproval{
		PublicationID: pubLiveID,
		WorkspaceID:   workspaceID,
		State:         personalos.ApprovalPending,
		Reason:        "awaiting human review",
	}); err != nil {
		t.Fatalf("UpsertPublicationApproval(pending) failed: %v", err)
	}
	allowed, _, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubLiveID, "linkedin", caption, nil, nil)
	if allowed || err == nil {
		t.Fatalf("expected pending_approval to block live dispatch, got allowed=%v err=%v", allowed, err)
	}

	// 3. Approved publication + real caption passes; empty caption still fails preflight.
	now := time.Now().UTC()
	if err := repo.UpsertPublicationApproval(ctx, personalos.PublicationApproval{
		PublicationID:    pubLiveID,
		WorkspaceID:      workspaceID,
		State:            personalos.ApprovalApproved,
		ApprovedByUserID: userID,
		ApprovedAt:       &now,
		Reason:           "approved for live publish",
	}); err != nil {
		t.Fatalf("UpsertPublicationApproval(approved) failed: %v", err)
	}
	allowed, pre, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubLiveID, "linkedin", "", nil, nil)
	if allowed || pre.Passed || err != nil {
		t.Fatalf("expected empty caption to fail preflight, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}
	allowed, pre, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubLiveID, "linkedin", caption, nil, nil)
	if !allowed || !pre.Passed || err != nil {
		t.Fatalf("expected approved live rendition with real caption to pass, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}

	// 4. Persisted GlobalPaused (WorkspacePaused=true) blocks even approved publications.
	pausedPolicy := personalos.DefaultWorkspacePolicy(workspaceID)
	pausedPolicy.WorkspacePaused = true
	if err := repo.UpsertWorkspacePolicy(ctx, pausedPolicy, "gemini", "gemini-2.5-flash", true); err != nil {
		t.Fatalf("UpsertWorkspacePolicy(paused) failed: %v", err)
	}
	allowed, pre, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubLiveID, "linkedin", caption, nil, nil)
	if allowed || pre.Passed || err != nil {
		t.Fatalf("expected persisted WorkspacePaused to block approved publication, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}

	// 5. Persisted per-platform pause blocks only the paused platform.
	platPausedPolicy := personalos.DefaultWorkspacePolicy(workspaceID)
	platPausedPolicy.PausedPlatforms = map[string]bool{"x": true}
	if err := repo.UpsertWorkspacePolicy(ctx, platPausedPolicy, "gemini", "gemini-2.5-flash", true); err != nil {
		t.Fatalf("UpsertWorkspacePolicy(paused x) failed: %v", err)
	}
	allowed, pre, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubLiveID, "x", caption, nil, nil)
	if allowed || pre.Passed || err != nil {
		t.Fatalf("expected persisted paused platform x to be blocked, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}
	allowed, pre, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubLiveID, "linkedin", caption, nil, nil)
	if !allowed || !pre.Passed || err != nil {
		t.Fatalf("expected unpaused platform linkedin to pass, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}

	// 6. Persisted platform 429 rate-limit cooldown defers only the throttled platform until expired.
	futureCooldown := time.Now().UTC().Add(15 * time.Minute)
	if err := repo.UpsertPlatformCadence(ctx, workspaceID, personalos.PlatformCadenceRule{
		Platform:             "linkedin",
		Enabled:              true,
		MaxPostsPerWeek:      5,
		MinHoursBetweenPosts: 12,
		AllowedWeekdays:      []time.Weekday{time.Sunday, time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday},
		PreferredStartHour:   0,
		PreferredEndHour:     23,
		Timezone:             "Asia/Kolkata",
		RateLimitedUntil:     &futureCooldown,
	}); err != nil {
		t.Fatalf("UpsertPlatformCadence(cooldown) failed: %v", err)
	}
	allowed, _, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubLiveID, "linkedin", caption, nil, nil)
	if allowed || err == nil || !strings.Contains(err.Error(), "rate-limit cooldown") {
		t.Fatalf("expected active 429 cooldown to defer linkedin, got allowed=%v err=%v", allowed, err)
	}
	// Unthrottled threads stays allowed.
	allowed, pre, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubLiveID, "threads", caption, nil, nil)
	if !allowed || !pre.Passed || err != nil {
		t.Fatalf("expected unthrottled threads to remain allowed during linkedin cooldown, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}
	// Once cooldown expires, linkedin passes again.
	pastCooldown := time.Now().UTC().Add(-2 * time.Minute)
	if err := repo.UpsertPlatformCadence(ctx, workspaceID, personalos.PlatformCadenceRule{
		Platform:             "linkedin",
		Enabled:              true,
		MaxPostsPerWeek:      5,
		MinHoursBetweenPosts: 12,
		AllowedWeekdays:      []time.Weekday{time.Sunday, time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday},
		PreferredStartHour:   0,
		PreferredEndHour:     23,
		Timezone:             "Asia/Kolkata",
		RateLimitedUntil:     &pastCooldown,
	}); err != nil {
		t.Fatalf("UpsertPlatformCadence(expired cooldown) failed: %v", err)
	}
	allowed, pre, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubLiveID, "linkedin", caption, nil, nil)
	if !allowed || !pre.Passed || err != nil {
		t.Fatalf("expected linkedin to pass after cooldown expiry, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}

	// 7. Sandbox dispatch persistence writes published sandbox_ record into Postgres.
	outcome := svc.recordPersonalOSSandboxDispatch(ctx, personalos.DestinationDelivery{
		ID:                   sandboxDeliveryID,
		WorkspaceID:          workspaceID,
		SourcePublicationID:  pubLiveID,
		DestinationAccountID: sandboxAcctID,
		Platform:             "linkedin",
		IdempotencyKey:       personalos.BuildDestinationIdempotencyKey(pubLiveID, sandboxAcctID, "linkedin", "sandbox"),
	})
	if !outcome.ConfirmedPublished || !strings.HasPrefix(outcome.ExternalPostID, "sandbox_") {
		t.Fatalf("expected sandbox dispatch confirmation, got %+v", outcome)
	}
	persisted, found, err := repo.GetDestinationDeliveryByID(ctx, sandboxDeliveryID)
	if err != nil || !found {
		t.Fatalf("expected sandbox delivery to be persisted in Postgres, found=%v err=%v", found, err)
	}
	if persisted.State != personalos.DeliveryPublished || !strings.HasPrefix(persisted.ExternalPostID, "sandbox_") {
		t.Fatalf("unexpected persisted sandbox delivery: %+v", persisted)
	}

	// 8. Persisted skipped and rejected publications are unconditionally blocked, even when HumanApprovalRequired is false.
	if err := repo.UpsertPublicationApproval(ctx, personalos.PublicationApproval{
		PublicationID: pubSkippedID,
		WorkspaceID:   workspaceID,
		State:         personalos.ApprovalSkipped,
		Reason:        "intentionally skipped slot",
	}); err != nil {
		t.Fatalf("UpsertPublicationApproval(skipped) failed: %v", err)
	}
	if err := repo.UpsertPublicationApproval(ctx, personalos.PublicationApproval{
		PublicationID: pubRejectedID,
		WorkspaceID:   workspaceID,
		State:         personalos.ApprovalRejected,
		Reason:        "explicitly rejected by human reviewer",
	}); err != nil {
		t.Fatalf("UpsertPublicationApproval(rejected) failed: %v", err)
	}
	allowed, _, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubSkippedID, "linkedin", caption, nil, nil)
	if allowed || err == nil || !strings.Contains(err.Error(), "skipped") {
		t.Fatalf("expected persisted skipped publication to be blocked, got allowed=%v err=%v", allowed, err)
	}
	allowed, _, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubRejectedID, "linkedin", caption, nil, nil)
	if allowed || err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("expected persisted rejected publication to be blocked, got allowed=%v err=%v", allowed, err)
	}

	autoPolicy := personalos.DefaultWorkspacePolicy(workspaceID)
	autoPolicy.HumanApprovalRequired = false
	if err := repo.UpsertWorkspacePolicy(ctx, autoPolicy, "gemini", "gemini-2.5-flash", true); err != nil {
		t.Fatalf("UpsertWorkspacePolicy(human_approval_required=false) failed: %v", err)
	}
	allowed, _, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubSkippedID, "linkedin", caption, nil, nil)
	if allowed || err == nil || !strings.Contains(err.Error(), "skipped") {
		t.Fatalf("expected persisted skipped publication to stay blocked when HumanApprovalRequired=false, got allowed=%v err=%v", allowed, err)
	}
	allowed, _, err = svc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubRejectedID, "linkedin", caption, nil, nil)
	if allowed || err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("expected persisted rejected publication to stay blocked when HumanApprovalRequired=false, got allowed=%v err=%v", allowed, err)
	}
}
