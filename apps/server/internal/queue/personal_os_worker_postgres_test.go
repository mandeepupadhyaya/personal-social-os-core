package queue

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/openpost/backend/internal/services/personalos"
)

func newQueueWorkerTestUUID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("generate uuid: %v", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func ensureQueueWorkerMigrationsApplied(t *testing.T, ctx context.Context, db *sql.DB) {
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

	schemaDir := filepath.Join("..", "database", "schema")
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

func TestPersonalOSWorker_RealPostgres_StaleJobRecoveryAndWebhook(t *testing.T) {
	pgURL := strings.TrimSpace(os.Getenv("OPENPOST_TEST_POSTGRES_URL"))
	if pgURL == "" {
		t.Skip("OPENPOST_TEST_POSTGRES_URL is unset; skipping real PostgreSQL queue worker recovery test")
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
	ensureQueueWorkerMigrationsApplied(t, ctx, db)

	workspaceID := newQueueWorkerTestUUID(t)
	pubID := newQueueWorkerTestUUID(t)
	igDeliveryID := newQueueWorkerTestUUID(t)
	xDeliveryID := newQueueWorkerTestUUID(t)
	igAcctID := newQueueWorkerTestUUID(t)
	xAcctID := newQueueWorkerTestUUID(t)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM personal_os_destination_deliveries WHERE workspace_id = $1", workspaceID)
	})

	repo := personalos.NewRepository(db)

	// Seed active dispatching Instagram delivery (with secret-bearing error) + already-published X delivery.
	igSeed := personalos.DestinationDelivery{
		ID:                   igDeliveryID,
		WorkspaceID:          workspaceID,
		SourcePublicationID:  pubID,
		DestinationAccountID: igAcctID,
		Platform:             "instagram",
		IdempotencyKey:       personalos.BuildDestinationIdempotencyKey(pubID, igAcctID, "instagram", "live"),
		State:                personalos.DeliveryDispatching,
		AttemptCount:         1,
		MaxAttempts:          3,
		LastErrorMessage:     "socket stalled with Bearer stale_secret_token_999",
	}
	xSeed := personalos.DestinationDelivery{
		ID:                   xDeliveryID,
		WorkspaceID:          workspaceID,
		SourcePublicationID:  pubID,
		DestinationAccountID: xAcctID,
		Platform:             "x",
		IdempotencyKey:       personalos.BuildDestinationIdempotencyKey(pubID, xAcctID, "x", "live"),
		State:                personalos.DeliveryPublished,
		AttemptCount:         1,
		MaxAttempts:          3,
		ExternalPostID:       "x_published_777",
	}
	if err := repo.UpsertDestinationDelivery(ctx, igSeed); err != nil {
		t.Fatalf("seed instagram delivery: %v", err)
	}
	if err := repo.UpsertDestinationDelivery(ctx, xSeed); err != nil {
		t.Fatalf("seed x delivery: %v", err)
	}

	var webhookHits atomic.Int32
	var lastMethod, lastContentType, lastBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookHits.Add(1)
		lastMethod = r.Method
		lastContentType = r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		lastBody = string(raw)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	cutoff := time.Date(2026, 12, 13, 6, 0, 0, 0, time.UTC)

	// Phase 1: SandboxMode=true makes 0 outbound HTTP calls while accurately recovering Postgres rows by publication ID
	// and safely ignoring unknown non-UUID job IDs.
	sandboxWebhook := &personalos.WebhookNotificationChannel{
		ChannelName: "webhook",
		EndpointURL: srv.URL + "/reconcile",
		SandboxMode: true,
		HTTPClient:  srv.Client(),
	}
	dryInApp := &personalos.DryRunNotificationChannel{ChannelName: "in_app"}
	coordSandbox := personalos.NewPipelineCoordinator(
		personalos.PipelineConfig{SandboxMode: true},
		nil,
		&personalos.SecretRedactingNotifier{Channels: []personalos.NotificationChannel{dryInApp, sandboxWebhook}},
	)
	coordSandbox.Repo = repo

	worker := &BackgroundWorker{}
	worker.SetPersonalOSCoordinator(coordSandbox)

	if err := worker.ReconcileStaleJobIDsWithPersonalOS(ctx, []string{pubID, "non-uuid-legacy-job"}, cutoff); err != nil {
		t.Fatalf("ReconcileStaleJobIDsWithPersonalOS(sandbox) failed: %v", err)
	}
	if webhookHits.Load() != 0 {
		t.Fatalf("expected 0 outbound webhook HTTP calls in SandboxMode, got %d", webhookHits.Load())
	}

	// Verify X delivery remained published untouched.
	xAfter, foundX, err := repo.GetDestinationDeliveryByID(ctx, xDeliveryID)
	if err != nil || !foundX {
		t.Fatalf("reload x delivery: found=%v err=%v", foundX, err)
	}
	if xAfter.State != personalos.DeliveryPublished || xAfter.ExternalPostID != "x_published_777" || xAfter.Platform != "x" {
		t.Fatalf("already-published X delivery was modified unexpectedly: %+v", xAfter)
	}

	// Verify Instagram delivery transitioned to uncertain_timeout with platform="instagram" and redacted error.
	igAfter, foundIG, err := repo.GetDestinationDeliveryByID(ctx, igDeliveryID)
	if err != nil || !foundIG {
		t.Fatalf("reload instagram delivery: found=%v err=%v", foundIG, err)
	}
	if igAfter.State != personalos.DeliveryUncertainTimeout || !igAfter.ReconciliationRequired || igAfter.Platform != "instagram" || igAfter.WorkspaceID != workspaceID || igAfter.DestinationAccountID != igAcctID {
		t.Fatalf("unexpected instagram delivery after stale recovery: %+v", igAfter)
	}
	if strings.Contains(igAfter.LastErrorMessage, "stale_secret_token_999") {
		t.Fatalf("instagram LastErrorMessage leaked secret: %s", igAfter.LastErrorMessage)
	}

	// Phase 2: Live non-sandbox WebhookNotificationChannel posts secret-redacted urgent reconciliation alert.
	igSeed.LastErrorMessage = "upstream reset with Bearer live_webhook_secret_888"
	if err := repo.UpsertDestinationDelivery(ctx, igSeed); err != nil {
		t.Fatalf("re-seed instagram delivery for live webhook phase: %v", err)
	}

	liveWebhook := &personalos.WebhookNotificationChannel{
		ChannelName: "webhook",
		EndpointURL: srv.URL + "/reconcile",
		SandboxMode: false,
		HTTPClient:  srv.Client(),
	}
	coordLive := personalos.NewPipelineCoordinator(
		personalos.PipelineConfig{SandboxMode: false},
		nil,
		&personalos.SecretRedactingNotifier{Channels: []personalos.NotificationChannel{liveWebhook}},
	)
	coordLive.Repo = repo
	worker.SetPersonalOSCoordinator(coordLive)

	if err := worker.ReconcileStaleJobIDsWithPersonalOS(ctx, []string{igDeliveryID}, cutoff.Add(5*time.Minute)); err != nil {
		t.Fatalf("ReconcileStaleJobIDsWithPersonalOS(live webhook) failed: %v", err)
	}
	if webhookHits.Load() != 1 || lastMethod != http.MethodPost || !strings.Contains(lastContentType, "application/json") {
		t.Fatalf("expected 1 live JSON POST webhook alert, got hits=%d method=%s ct=%s", webhookHits.Load(), lastMethod, lastContentType)
	}
	if strings.Contains(lastBody, "live_webhook_secret_888") {
		t.Fatalf("live webhook alert leaked secret: %s", lastBody)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(lastBody), &payload); err != nil {
		t.Fatalf("decode webhook JSON: %v (%s)", err, lastBody)
	}
	if payload["workspace_id"] != workspaceID || payload["event_type"] != string(personalos.NotifyReconciliationNeed) || payload["urgent"] != true {
		t.Fatalf("unexpected live webhook payload: %+v", payload)
	}
}
