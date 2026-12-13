package handlers

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/openpost/backend/internal/services/personalos"
	"github.com/openpost/backend/internal/services/publisher"
	"github.com/openpost/backend/internal/services/publishrecovery"
)

func newHandlerTestUUID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("generate uuid: %v", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func ensureHandlerPostgresMigrations(t *testing.T, ctx context.Context, db *sql.DB) {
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
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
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

func TestPersonalOSHandler_RealPostgres(t *testing.T) {
	pgURL := strings.TrimSpace(os.Getenv("OPENPOST_TEST_POSTGRES_URL"))
	if pgURL == "" {
		t.Skip("OPENPOST_TEST_POSTGRES_URL is unset; skipping real PostgreSQL HTTP handler E2E test")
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

	ensureHandlerPostgresMigrations(t, ctx, db)

	workspaceID := newHandlerTestUUID(t)
	pubApproveID := newHandlerTestUUID(t)
	pubRejectID := newHandlerTestUUID(t)
	userID := newHandlerTestUUID(t)
	mediaID := newHandlerTestUUID(t)
	assetID := newHandlerTestUUID(t)
	accountID := newHandlerTestUUID(t)
	deliveryID := newHandlerTestUUID(t)
	slotID := newHandlerTestUUID(t)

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

	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	coord.Repo = personalos.NewRepository(db)

	_, api := humatest.New(t)
	h := NewPersonalOSHandler(nil, coord)
	h.registerRoutes(api, func(hctx huma.Context, next func(huma.Context)) {
		next(hctx)
	})

	// 1. AI Variants (persisted to personal_os_ai_usage_events)
	aiResp := api.Post("/api/v1/personal-os/ai/variants",
		"Idempotency-Key: pg-ai-"+workspaceID,
		map[string]any{
			"workspace_id":        workspaceID,
			"publication_id":      pubApproveID,
			"source_title":        "Postgres E2E milestone",
			"source_notes":        "Verified real Postgres HTTP handler round-trip",
			"platforms":           []string{"linkedin", "x"},
			"has_authentic_media": true,
		},
	)
	if aiResp.Code != http.StatusOK {
		t.Fatalf("POST /ai/variants expected 200, got %d: %s", aiResp.Code, aiResp.Body.String())
	}

	// 2. Human Approval / Rejection + fail-closed 403 enforcement for agent_mcp, mcp_agent, and unknown callers
	for _, blockedCaller := range []string{"agent_mcp", "mcp_agent", "unknown_automation_bot"} {
		blockedResp := api.Post("/api/v1/personal-os/posts/"+pubApproveID+"/approve",
			"X-OpenPost-Caller: "+blockedCaller,
			map[string]any{
				"workspace_id": workspaceID,
				"user_id":      userID,
				"reason":       "blocked caller attempt",
			},
		)
		if blockedResp.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s approve, got %d: %s", blockedCaller, blockedResp.Code, blockedResp.Body.String())
		}
	}

	humanApprove := api.Post("/api/v1/personal-os/posts/"+pubApproveID+"/approve",
		"X-OpenPost-Caller: human_web",
		map[string]any{
			"workspace_id": workspaceID,
			"user_id":      userID,
			"reason":       "looks great",
		},
	)
	if humanApprove.Code != http.StatusOK {
		t.Fatalf("expected 200 for human_web approve, got %d: %s", humanApprove.Code, humanApprove.Body.String())
	}

	mcpReject := api.Post("/api/v1/personal-os/posts/"+pubRejectID+"/reject",
		"X-OpenPost-Caller: agent_mcp",
		map[string]any{
			"workspace_id": workspaceID,
			"user_id":      userID,
			"reason":       "agent reject",
		},
	)
	if mcpReject.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for agent_mcp reject, got %d: %s", mcpReject.Code, mcpReject.Body.String())
	}

	humanReject := api.Post("/api/v1/personal-os/posts/"+pubRejectID+"/reject",
		"X-OpenPost-Caller: human_web",
		map[string]any{
			"workspace_id": workspaceID,
			"user_id":      userID,
			"reason":       "needs revision",
		},
	)
	if humanReject.Code != http.StatusOK {
		t.Fatalf("expected 200 for human_web reject, got %d: %s", humanReject.Code, humanReject.Body.String())
	}

	listApprovals := api.Get("/api/v1/personal-os/approvals?workspace_id=" + workspaceID)
	if listApprovals.Code != http.StatusOK {
		t.Fatalf("GET /approvals expected 200, got %d: %s", listApprovals.Code, listApprovals.Body.String())
	}
	var approvalsPayload struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(listApprovals.Body.Bytes(), &approvalsPayload); err != nil || approvalsPayload.Total != 2 {
		t.Fatalf("expected 2 persisted approvals, got %s (err=%v)", listApprovals.Body.String(), err)
	}

	// 3. Immutable Media Registration / Organization + Instagram Preflight
	sha := strings.Repeat("d", 64)
	regMedia := api.Post("/api/v1/personal-os/media/assets", map[string]any{
		"id":                 assetID,
		"workspace_id":       workspaceID,
		"media_id":           mediaID,
		"content_sha256":     sha,
		"provenance":         "user_original",
		"is_immutable":       true,
		"original_filename":  "brahmaputra.jpg",
		"mime_type":          "image/jpeg",
		"byte_size":          409600,
		"tags":               []string{"assam"},
		"collection_name":    "field-notes",
		"source_attribution": "personal camera",
	})
	if regMedia.Code != http.StatusOK {
		t.Fatalf("POST /media/assets expected 200, got %d: %s", regMedia.Code, regMedia.Body.String())
	}

	orgMedia := api.Patch("/api/v1/personal-os/media/assets/"+assetID+"/organize", map[string]any{
		"workspace_id":       workspaceID,
		"tags":               []string{"assam", "sunset"},
		"collection_name":    "featured",
		"is_favorite":        true,
		"source_attribution": "iphone-raw",
	})
	if orgMedia.Code != http.StatusOK {
		t.Fatalf("PATCH /media/assets/{id}/organize expected 200, got %d: %s", orgMedia.Code, orgMedia.Body.String())
	}

	igBlocked := api.Post("/api/v1/personal-os/preflight", map[string]any{
		"workspace_id": workspaceID,
		"platform":     "instagram",
		"caption":      "Missing authentic media",
		"media":        []any{},
	})
	if igBlocked.Code != http.StatusOK {
		t.Fatalf("POST /preflight (no media) expected 200, got %d: %s", igBlocked.Code, igBlocked.Body.String())
	}
	var pfBlocked struct {
		Passed bool `json:"passed"`
	}
	if err := json.Unmarshal(igBlocked.Body.Bytes(), &pfBlocked); err != nil || pfBlocked.Passed {
		t.Fatalf("expected Instagram preflight without authentic media to fail, got %s", igBlocked.Body.String())
	}

	igPassed := api.Post("/api/v1/personal-os/preflight", map[string]any{
		"workspace_id": workspaceID,
		"platform":     "instagram",
		"caption":      "With authentic original upload",
		"media": []map[string]any{
			{
				"media_id":          mediaID,
				"workspace_id":      workspaceID,
				"content_sha256":    sha,
				"provenance":        "user_original",
				"is_immutable":      true,
				"original_filename": "brahmaputra.jpg",
				"mime_type":         "image/jpeg",
				"byte_size":         409600,
			},
		},
	})
	if igPassed.Code != http.StatusOK {
		t.Fatalf("POST /preflight (authentic media) expected 200, got %d: %s", igPassed.Code, igPassed.Body.String())
	}
	var pfPassed struct {
		Passed bool `json:"passed"`
	}
	if err := json.Unmarshal(igPassed.Body.Bytes(), &pfPassed); err != nil || !pfPassed.Passed {
		t.Fatalf("expected Instagram preflight with authentic media to pass, got %s", igPassed.Body.String())
	}

	// 4. Cadence Rules + Idempotency-Key Replay (200) & Conflict (409)
	cadenceKey := "Idempotency-Key: pg-cadence-" + workspaceID
	cadencePayload := map[string]any{
		"workspace_id":            workspaceID,
		"platform":                "linkedin",
		"enabled":                 true,
		"max_posts_per_week":      3,
		"min_hours_between_posts": 24,
		"allowed_weekdays":        []int{1, 3, 5},
		"preferred_start_hour":    9,
		"preferred_end_hour":      19,
		"timezone":                "Asia/Kolkata",
	}
	cad1 := api.Post("/api/v1/personal-os/cadence/rules", cadenceKey, cadencePayload)
	if cad1.Code != http.StatusOK {
		t.Fatalf("POST /cadence/rules (1st) expected 200, got %d: %s", cad1.Code, cad1.Body.String())
	}
	cad2 := api.Post("/api/v1/personal-os/cadence/rules", cadenceKey, cadencePayload)
	if cad2.Code != http.StatusOK {
		t.Fatalf("POST /cadence/rules (replay) expected 200, got %d: %s", cad2.Code, cad2.Body.String())
	}
	cadMutated := map[string]any{
		"workspace_id":            workspaceID,
		"platform":                "linkedin",
		"enabled":                 true,
		"max_posts_per_week":      5,
		"min_hours_between_posts": 12,
		"allowed_weekdays":        []int{1, 2, 3, 4, 5},
		"preferred_start_hour":    9,
		"preferred_end_hour":      19,
		"timezone":                "Asia/Kolkata",
	}
	cadConflict := api.Post("/api/v1/personal-os/cadence/rules", cadenceKey, cadMutated)
	if cadConflict.Code != http.StatusConflict {
		t.Fatalf("POST /cadence/rules (conflict) expected 409, got %d: %s", cadConflict.Code, cadConflict.Body.String())
	}
	listCadence := api.Get("/api/v1/personal-os/cadence/rules?workspace_id=" + workspaceID)
	if listCadence.Code != http.StatusOK {
		t.Fatalf("GET /cadence/rules expected 200, got %d: %s", listCadence.Code, listCadence.Body.String())
	}

	// 5. Deliveries + uncertain_timeout Reconciliation (agent_mcp 403, human_web 200)
	uncertainDelivery := map[string]any{
		"id":                      deliveryID,
		"workspace_id":            workspaceID,
		"source_publication_id":   pubApproveID,
		"destination_account_id":  accountID,
		"platform":                "threads",
		"idempotency_key":         "pg-http-del-" + workspaceID,
		"state":                   "uncertain_timeout",
		"attempt_count":           1,
		"max_attempts":            3,
		"reconciliation_required": true,
	}
	mcpReconcile := api.Post("/api/v1/personal-os/deliveries/"+deliveryID+"/reconcile",
		"X-OpenPost-Caller: agent_mcp",
		map[string]any{
			"delivery":                 uncertainDelivery,
			"confirmed_remote_post_id": "threads-remote-1",
		},
	)
	if mcpReconcile.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for agent_mcp reconcile, got %d: %s", mcpReconcile.Code, mcpReconcile.Body.String())
	}
	humanReconcile := api.Post("/api/v1/personal-os/deliveries/"+deliveryID+"/reconcile",
		"X-OpenPost-Caller: human_web",
		map[string]any{
			"delivery":                 uncertainDelivery,
			"confirmed_remote_post_id": "threads-remote-1",
		},
	)
	if humanReconcile.Code != http.StatusOK {
		t.Fatalf("expected 200 for human_web reconcile, got %d: %s", humanReconcile.Code, humanReconcile.Body.String())
	}
	listDeliveries := api.Get("/api/v1/personal-os/deliveries?workspace_id=" + workspaceID)
	if listDeliveries.Code != http.StatusOK {
		t.Fatalf("GET /deliveries expected 200, got %d: %s", listDeliveries.Code, listDeliveries.Body.String())
	}

	// 6. Templates, Hashtags, and Draft-Only Pillars
	tmplResp := api.Post("/api/v1/personal-os/templates",
		"Idempotency-Key: pg-tmpl-"+workspaceID,
		map[string]any{
			"workspace_id": workspaceID,
			"name":         "pg-build-log",
			"body":         "Shipped {{feature}} on {{stack}}",
			"pillar_label": "engineering",
		},
	)
	if tmplResp.Code != http.StatusOK {
		t.Fatalf("POST /templates expected 200, got %d: %s", tmplResp.Code, tmplResp.Body.String())
	}
	if resp := api.Get("/api/v1/personal-os/templates?workspace_id=" + workspaceID); resp.Code != http.StatusOK {
		t.Fatalf("GET /templates expected 200, got %d: %s", resp.Code, resp.Body.String())
	}

	hashResp := api.Post("/api/v1/personal-os/hashtags", map[string]any{
		"workspace_id": workspaceID,
		"platform":     "linkedin",
		"name":         "backend",
		"tags":         []string{"#golang", "#postgres"},
	})
	if hashResp.Code != http.StatusOK {
		t.Fatalf("POST /hashtags expected 200, got %d: %s", hashResp.Code, hashResp.Body.String())
	}
	if resp := api.Get("/api/v1/personal-os/hashtags?workspace_id=" + workspaceID + "&platform=linkedin"); resp.Code != http.StatusOK {
		t.Fatalf("GET /hashtags expected 200, got %d: %s", resp.Code, resp.Body.String())
	}

	pillarResp := api.Post("/api/v1/personal-os/pillars",
		"Idempotency-Key: pg-pillar-"+workspaceID,
		map[string]any{
			"id":               slotID,
			"workspace_id":     workspaceID,
			"pillar_label":     "engineering",
			"topic_prompt":     "Share real Postgres E2E results",
			"target_platforms": []string{"linkedin", "x"},
		},
	)
	if pillarResp.Code != http.StatusOK {
		t.Fatalf("POST /pillars expected 200, got %d: %s", pillarResp.Code, pillarResp.Body.String())
	}
	if resp := api.Post("/api/v1/personal-os/pillars/slots/"+slotID+"/skip", map[string]any{
		"workspace_id": workspaceID,
		"reason":       "defer to next week",
	}); resp.Code != http.StatusOK {
		t.Fatalf("POST /pillars/slots/{id}/skip expected 200, got %d: %s", resp.Code, resp.Body.String())
	}
	if resp := api.Get("/api/v1/personal-os/pillars?workspace_id=" + workspaceID); resp.Code != http.StatusOK {
		t.Fatalf("GET /pillars expected 200, got %d: %s", resp.Code, resp.Body.String())
	}
	skippedPillarsResp := api.Get("/api/v1/personal-os/pillars?workspace_id=" + workspaceID + "&status=skipped")
	if skippedPillarsResp.Code != http.StatusOK {
		t.Fatalf("GET /pillars?status=skipped expected 200, got %d: %s", skippedPillarsResp.Code, skippedPillarsResp.Body.String())
	}
	var skippedPillars struct {
		Slots []personalos.DraftTopicQueueItem `json:"slots"`
		Total int                              `json:"total"`
	}
	if err := json.Unmarshal(skippedPillarsResp.Body.Bytes(), &skippedPillars); err != nil {
		t.Fatalf("unmarshal GET /pillars?status=skipped: %v", err)
	}
	foundSkippedSlot := false
	for _, s := range skippedPillars.Slots {
		if s.ID == slotID && s.Status == "skipped" {
			foundSkippedSlot = true
			break
		}
	}
	if skippedPillars.Total < 1 || !foundSkippedSlot {
		t.Fatalf("expected skipped slot %s in GET /pillars?status=skipped, got %+v", slotID, skippedPillars)
	}

	// 7. Official Analytics Ingest + Recommendations
	analyticsResp := api.Post("/api/v1/personal-os/analytics/ingest", map[string]any{
		"workspace_id":     workspaceID,
		"publication_id":   pubApproveID,
		"platform":         "linkedin",
		"external_post_id": "urn:li:share:pg-e2e-1",
		"source":           "official_api",
		"impressions":      1800,
		"likes":            95,
		"comments":         14,
		"shares":           7,
	})
	if analyticsResp.Code != http.StatusOK {
		t.Fatalf("POST /analytics/ingest expected 200, got %d: %s", analyticsResp.Code, analyticsResp.Body.String())
	}
	if resp := api.Get("/api/v1/personal-os/analytics/metrics?workspace_id=" + workspaceID + "&platform=linkedin"); resp.Code != http.StatusOK {
		t.Fatalf("GET /analytics/metrics expected 200, got %d: %s", resp.Code, resp.Body.String())
	}
	recResp := api.Post("/api/v1/personal-os/recommendations", map[string]any{
		"workspace_id": workspaceID,
		"platform":     "linkedin",
		"metrics": []map[string]any{
			{
				"pillar_label": "engineering",
				"snapshot": map[string]any{
					"workspace_id":     workspaceID,
					"publication_id":   pubApproveID,
					"platform":         "linkedin",
					"external_post_id": "urn:li:share:pg-e2e-1",
					"source":           "official_api",
					"impressions":      1800,
					"likes":            95,
					"comments":         14,
					"shares":           7,
				},
			},
		},
		"deliveries": []any{},
		"min_sample": 1,
	})
	if recResp.Code != http.StatusOK {
		t.Fatalf("POST /recommendations expected 200, got %d: %s", recResp.Code, recResp.Body.String())
	}

	// 8. Bounded Autopilot Grant (agent_mcp 403, human_web 200), Audit, and Instant Revoke
	mcpGrant := api.Post("/api/v1/personal-os/autopilot/grants",
		"X-OpenPost-Caller: agent_mcp",
		map[string]any{
			"workspace_id":       workspaceID,
			"platform":           "linkedin",
			"enabled":            true,
			"allowed_categories": []string{"engineering"},
			"max_auto_per_day":   1,
			"max_auto_per_week":  2,
		},
	)
	if mcpGrant.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for agent_mcp autopilot grant, got %d: %s", mcpGrant.Code, mcpGrant.Body.String())
	}
	humanGrant := api.Post("/api/v1/personal-os/autopilot/grants",
		"X-OpenPost-Caller: human_web",
		map[string]any{
			"workspace_id":       workspaceID,
			"platform":           "linkedin",
			"enabled":            true,
			"allowed_categories": []string{"engineering"},
			"max_auto_per_day":   1,
			"max_auto_per_week":  2,
			"reason":             "bounded opt-in test",
		},
	)
	if humanGrant.Code != http.StatusOK {
		t.Fatalf("expected 200 for human_web autopilot grant, got %d: %s", humanGrant.Code, humanGrant.Body.String())
	}
	if resp := api.Get("/api/v1/personal-os/autopilot/grants?workspace_id=" + workspaceID); resp.Code != http.StatusOK {
		t.Fatalf("GET /autopilot/grants expected 200, got %d: %s", resp.Code, resp.Body.String())
	}
	if resp := api.Get("/api/v1/personal-os/autopilot/audit?workspace_id=" + workspaceID); resp.Code != http.StatusOK {
		t.Fatalf("GET /autopilot/audit expected 200, got %d: %s", resp.Code, resp.Body.String())
	}
	if resp := api.Post("/api/v1/personal-os/autopilot/revoke", map[string]any{
		"workspace_id": workspaceID,
		"reason":       "end of E2E verification",
	}); resp.Code != http.StatusOK {
		t.Fatalf("POST /autopilot/revoke expected 200, got %d: %s", resp.Code, resp.Body.String())
	}

	// 9. Workspace Summary reflects real Postgres persisted counts
	summaryResp := api.Get("/api/v1/personal-os/summary?workspace_id=" + workspaceID)
	if summaryResp.Code != http.StatusOK {
		t.Fatalf("GET /summary expected 200, got %d: %s", summaryResp.Code, summaryResp.Body.String())
	}
	var summary struct {
		ActiveAutopilotCount int `json:"active_autopilot_count"`
		GeminiTotalCalls     int `json:"gemini_total_calls"`
	}
	if err := json.Unmarshal(summaryResp.Body.Bytes(), &summary); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if summary.ActiveAutopilotCount != 0 {
		t.Fatalf("expected active_autopilot_count=0 after revoke, got %d", summary.ActiveAutopilotCount)
	}
	if summary.GeminiTotalCalls < 1 {
		t.Fatalf("expected gemini_total_calls >= 1 from Postgres, got %d", summary.GeminiTotalCalls)
	}
}

func TestPersonalOSHandler_RealPostgres_ConcurrencyAndIdempotency(t *testing.T) {
	pgURL := strings.TrimSpace(os.Getenv("OPENPOST_TEST_POSTGRES_URL"))
	if pgURL == "" {
		t.Skip("OPENPOST_TEST_POSTGRES_URL is unset; skipping real PostgreSQL -race concurrency test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db, err := sql.Open("pgx", pgURL)
	if err != nil {
		t.Fatalf("sql.Open(pgx) failed: %v", err)
	}
	db.SetMaxOpenConns(16)
	t.Cleanup(func() { _ = db.Close() })

	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("ping PostgreSQL failed: %v", err)
	}

	ensureHandlerPostgresMigrations(t, ctx, db)

	workspaceID := newHandlerTestUUID(t)
	pubID := newHandlerTestUUID(t)
	accountID := newHandlerTestUUID(t)
	deliveryID := newHandlerTestUUID(t)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		for _, tbl := range []string{
			"personal_os_destination_deliveries",
			"personal_os_platform_cadence",
		} {
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM "+tbl+" WHERE workspace_id = $1", workspaceID)
		}
	})

	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	coord.Repo = personalos.NewRepository(db)

	_, api := humatest.New(t)
	h := NewPersonalOSHandler(nil, coord)
	h.registerRoutes(api, func(hctx huma.Context, next func(huma.Context)) {
		next(hctx)
	})

	// A. 8 concurrent identical POST /cadence/rules requests with the same Idempotency-Key -> all 200, 1 row in Postgres
	const identicalWorkers = 8
	idemHeader := "Idempotency-Key: pg-race-cadence-" + workspaceID
	basePayload := map[string]any{
		"workspace_id":            workspaceID,
		"platform":                "linkedin",
		"enabled":                 true,
		"max_posts_per_week":      3,
		"min_hours_between_posts": 24,
		"allowed_weekdays":        []int{1, 3, 5},
		"preferred_start_hour":    9,
		"preferred_end_hour":      19,
		"timezone":                "Asia/Kolkata",
	}

	start := make(chan struct{})
	codes := make([]int, identicalWorkers)
	bodies := make([]string, identicalWorkers)
	var wg sync.WaitGroup
	for i := 0; i < identicalWorkers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			resp := api.Post("/api/v1/personal-os/cadence/rules", idemHeader, basePayload)
			codes[idx] = resp.Code
			bodies[idx] = resp.Body.String()
		}(i)
	}
	close(start)
	wg.Wait()

	for i, code := range codes {
		if code != http.StatusOK {
			t.Fatalf("concurrent identical request %d expected 200, got %d (body=%s)", i, code, bodies[i])
		}
	}

	rules, err := coord.Repo.ListPlatformCadences(ctx, workspaceID)
	if err != nil || len(rules) != 1 {
		t.Fatalf("expected exactly 1 persisted cadence row after %d concurrent identical calls, got %d (err=%v)", identicalWorkers, len(rules), err)
	}

	// B. 4 concurrent conflicting requests with the same Idempotency-Key -> all 409 Conflict
	const conflictWorkers = 4
	conflictPayload := map[string]any{
		"workspace_id":            workspaceID,
		"platform":                "linkedin",
		"enabled":                 true,
		"max_posts_per_week":      7,
		"min_hours_between_posts": 6,
		"allowed_weekdays":        []int{1, 2, 3, 4, 5},
		"preferred_start_hour":    8,
		"preferred_end_hour":      20,
		"timezone":                "Asia/Kolkata",
	}
	conflictStart := make(chan struct{})
	conflictCodes := make([]int, conflictWorkers)
	conflictBodies := make([]string, conflictWorkers)
	for i := 0; i < conflictWorkers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-conflictStart
			resp := api.Post("/api/v1/personal-os/cadence/rules", idemHeader, conflictPayload)
			conflictCodes[idx] = resp.Code
			conflictBodies[idx] = resp.Body.String()
		}(i)
	}
	close(conflictStart)
	wg.Wait()

	for i, code := range conflictCodes {
		if code != http.StatusConflict {
			t.Fatalf("concurrent conflicting request %d expected 409, got %d (body=%s)", i, code, conflictBodies[i])
		}
	}

	// C. 6 concurrent stale-lease worker recoveries against the same delivery idempotency key ->
	// zero duplicate publishes, zero duplicate rows, conservative uncertain_timeout state in Postgres.
	seedDelivery := personalos.DestinationDelivery{
		ID:                   deliveryID,
		WorkspaceID:          workspaceID,
		SourcePublicationID:  pubID,
		DestinationAccountID: accountID,
		Platform:             "x",
		IdempotencyKey:       "pg-race-recovery-" + workspaceID,
		State:                personalos.DeliveryDispatching,
		AttemptCount:         1,
		MaxAttempts:          3,
	}
	if err := coord.Repo.UpsertDestinationDelivery(ctx, seedDelivery); err != nil {
		t.Fatalf("seed dispatching delivery failed: %v", err)
	}

	const recoveryWorkers = 6
	recStart := make(chan struct{})
	recErrs := make([]error, recoveryWorkers)
	cutoff := time.Now().UTC().Add(-15 * time.Minute)
	for i := 0; i < recoveryWorkers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-recStart
			d := seedDelivery
			if err := publishrecovery.RecoverWithPersonalOS(ctx, coord, []*personalos.DestinationDelivery{&d}, cutoff); err != nil {
				recErrs[idx] = err
				return
			}
			recErrs[idx] = coord.Repo.UpsertDestinationDelivery(ctx, d)
		}(i)
	}
	close(recStart)
	wg.Wait()

	for i, recErr := range recErrs {
		if recErr != nil {
			t.Fatalf("concurrent recovery worker %d failed: %v", i, recErr)
		}
	}

	deliveries, err := coord.Repo.ListDestinationDeliveries(ctx, workspaceID, "")
	if err != nil || len(deliveries) != 1 {
		t.Fatalf("expected exactly 1 delivery row after %d concurrent recoveries, got %d (err=%v)", recoveryWorkers, len(deliveries), err)
	}
	if deliveries[0].State != personalos.DeliveryUncertainTimeout || !deliveries[0].ReconciliationRequired {
		t.Fatalf("expected conservative uncertain_timeout + reconciliation_required=true, got %+v", deliveries[0])
	}
}

func TestPersonalOSHandler_RealPostgres_IdempotencySurvivesRestart(t *testing.T) {
	pgURL := strings.TrimSpace(os.Getenv("OPENPOST_TEST_POSTGRES_URL"))
	if pgURL == "" {
		t.Skip("OPENPOST_TEST_POSTGRES_URL is unset; skipping real PostgreSQL restart idempotency test")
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
	ensureHandlerPostgresMigrations(t, ctx, db)

	workspaceID := newHandlerTestUUID(t)
	cadKey := "pg-restart-cad-" + workspaceID
	tplKey := "pg-restart-tpl-" + workspaceID

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM personal_os_http_idempotency WHERE idempotency_key IN ($1, $2)`, cadKey, tplKey)
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM personal_os_platform_cadence WHERE workspace_id = $1`, workspaceID)
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM personal_os_templates WHERE workspace_id = $1`, workspaceID)
	})

	newTestAPI := func() humatest.TestAPI {
		repo := personalos.NewRepository(db)
		coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
		coord.Repo = repo
		h := NewPersonalOSHandler(nil, coord)
		_, api := humatest.New(t)
		h.registerRoutes(api, func(hctx huma.Context, next func(huma.Context)) {
			next(hctx)
		})
		return api
	}

	// Instance 1 (h1): create cadence rule and template with Idempotency-Key
	api1 := newTestAPI()
	cadPayload := map[string]any{
		"workspace_id":            workspaceID,
		"platform":                "linkedin",
		"enabled":                 true,
		"max_posts_per_week":      4,
		"min_hours_between_posts": 18,
		"preferred_start_hour":    9,
		"preferred_end_hour":      20,
		"timezone":                "Asia/Kolkata",
	}
	tplPayload := map[string]any{
		"workspace_id": workspaceID,
		"name":         "restart-safe-template",
		"body":         "Shipped {{feature}} safely.",
		"pillar_label": "engineering",
	}

	r1Cad := api1.Post("/api/v1/personal-os/cadence/rules", "Idempotency-Key: "+cadKey, cadPayload)
	if r1Cad.Code != http.StatusOK {
		t.Fatalf("h1 POST /cadence/rules expected 200, got %d (body=%s)", r1Cad.Code, r1Cad.Body.String())
	}
	r1Tpl := api1.Post("/api/v1/personal-os/templates", "Idempotency-Key: "+tplKey, tplPayload)
	if r1Tpl.Code != http.StatusOK {
		t.Fatalf("h1 POST /templates expected 200, got %d (body=%s)", r1Tpl.Code, r1Tpl.Body.String())
	}

	// Discard h1 completely; spin up brand-new handler instance h2 against the same Postgres DB
	api1 = nil
	api2 := newTestAPI()

	// Replay identical payloads on h2 -> exact cached 200 response
	r2Cad := api2.Post("/api/v1/personal-os/cadence/rules", "Idempotency-Key: "+cadKey, cadPayload)
	if r2Cad.Code != http.StatusOK {
		t.Fatalf("h2 replay POST /cadence/rules expected 200, got %d (body=%s)", r2Cad.Code, r2Cad.Body.String())
	}
	if strings.TrimSpace(r2Cad.Body.String()) != strings.TrimSpace(r1Cad.Body.String()) {
		t.Fatalf("h2 cadence replay body mismatch:\nwant: %s\ngot:  %s", r1Cad.Body.String(), r2Cad.Body.String())
	}

	r2Tpl := api2.Post("/api/v1/personal-os/templates", "Idempotency-Key: "+tplKey, tplPayload)
	if r2Tpl.Code != http.StatusOK {
		t.Fatalf("h2 replay POST /templates expected 200, got %d (body=%s)", r2Tpl.Code, r2Tpl.Body.String())
	}
	if strings.TrimSpace(r2Tpl.Body.String()) != strings.TrimSpace(r1Tpl.Body.String()) {
		t.Fatalf("h2 template replay body mismatch:\nwant: %s\ngot:  %s", r1Tpl.Body.String(), r2Tpl.Body.String())
	}

	// Verify zero duplicate rows in Postgres
	repo := personalos.NewRepository(db)
	cadRules, err := repo.ListPlatformCadences(ctx, workspaceID)
	if err != nil || len(cadRules) != 1 {
		t.Fatalf("expected exactly 1 cadence rule row after restart replay, got %d (err=%v)", len(cadRules), err)
	}
	templates, err := repo.ListTemplates(ctx, workspaceID)
	if err != nil || len(templates) != 1 {
		t.Fatalf("expected exactly 1 template row after restart replay, got %d (err=%v)", len(templates), err)
	}

	// Replay same keys on h2 with mismatched payloads -> 409 Conflict
	cadMismatch := map[string]any{
		"workspace_id":            workspaceID,
		"platform":                "linkedin",
		"enabled":                 true,
		"max_posts_per_week":      9,
		"min_hours_between_posts": 18,
		"preferred_start_hour":    9,
		"preferred_end_hour":      20,
		"timezone":                "Asia/Kolkata",
	}
	tplMismatch := map[string]any{
		"workspace_id": workspaceID,
		"name":         "restart-safe-template",
		"body":         "Mutated {{feature}} body.",
		"pillar_label": "engineering",
	}

	r2CadConflict := api2.Post("/api/v1/personal-os/cadence/rules", "Idempotency-Key: "+cadKey, cadMismatch)
	if r2CadConflict.Code != http.StatusConflict {
		t.Fatalf("h2 mismatched cadence replay expected 409, got %d (body=%s)", r2CadConflict.Code, r2CadConflict.Body.String())
	}
	r2TplConflict := api2.Post("/api/v1/personal-os/templates", "Idempotency-Key: "+tplKey, tplMismatch)
	if r2TplConflict.Code != http.StatusConflict {
		t.Fatalf("h2 mismatched template replay expected 409, got %d (body=%s)", r2TplConflict.Code, r2TplConflict.Body.String())
	}
}

func TestPersonalOSMCP_RealPostgres(t *testing.T) {
	pgURL := strings.TrimSpace(os.Getenv("OPENPOST_TEST_POSTGRES_URL"))
	if pgURL == "" {
		t.Skip("OPENPOST_TEST_POSTGRES_URL is unset; skipping real PostgreSQL MCP E2E test")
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
	ensureHandlerPostgresMigrations(t, ctx, db)

	workspaceID := newHandlerTestUUID(t)
	pubID := newHandlerTestUUID(t)
	accountID := newHandlerTestUUID(t)
	failedDelID := newHandlerTestUUID(t)
	uncertainDelID := newHandlerTestUUID(t)
	mediaID := newHandlerTestUUID(t)
	assetID := newHandlerTestUUID(t)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		tables := []string{
			"personal_os_publication_approvals",
			"personal_os_destination_deliveries",
			"personal_os_media_library_items",
			"personal_os_official_analytics",
			"personal_os_platform_cadence",
		}
		for _, tbl := range tables {
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM "+tbl+" WHERE workspace_id = $1", workspaceID)
		}
	})

	repo := personalos.NewRepository(db)
	mcp := NewMCPHandler(bun.NewDB(db, pgdialect.New()), nil)

	callMCP := func(name string, args map[string]any) (string, *mcpError) {
		raw, err := json.Marshal(map[string]any{"name": name, "arguments": args})
		if err != nil {
			t.Fatalf("marshal mcp params: %v", err)
		}
		res, handled, mcpErr := mcp.tryCallPersonalOSMCPTool(raw)
		if !handled {
			t.Fatalf("expected MCP tool %s to be handled", name)
		}
		if mcpErr != nil {
			return "", mcpErr
		}
		m, ok := res.(map[string]any)
		if !ok {
			t.Fatalf("unexpected MCP result type %T", res)
		}
		content, _ := m["content"].([]map[string]any)
		if len(content) == 0 {
			t.Fatalf("empty MCP content for %s", name)
		}
		txt, _ := content[0]["text"].(string)
		return txt, nil
	}

	// 1. Human-only MCP tools stay strictly blocked (-32602)
	for _, blocked := range []string{"personal_os.approve", "personal_os.post_reject", "personal_os.reconcile", "personal_os.autopilot_grant"} {
		if _, mcpErr := callMCP(blocked, map[string]any{"workspace_id": workspaceID}); mcpErr == nil || mcpErr.Code != -32602 {
			t.Fatalf("expected %s to be blocked with -32602, got %+v", blocked, mcpErr)
		}
	}

	// 2. submit_draft rejects empty caption and Instagram without authentic media, then persists valid LinkedIn draft
	if _, mcpErr := callMCP("personal_os.submit_draft", map[string]any{
		"workspace_id":   workspaceID,
		"publication_id": pubID,
		"platform":       "linkedin",
		"caption":        "",
	}); mcpErr == nil || mcpErr.Code != -32602 {
		t.Fatalf("expected empty caption submit_draft to return -32602, got %+v", mcpErr)
	}
	if _, mcpErr := callMCP("personal_os.submit_draft", map[string]any{
		"workspace_id":   workspaceID,
		"publication_id": pubID,
		"platform":       "instagram",
		"caption":        "Missing authentic photo",
	}); mcpErr == nil || mcpErr.Code != -32602 {
		t.Fatalf("expected Instagram text-only submit_draft to be blocked with -32602, got %+v", mcpErr)
	}
	draftText, mcpErr := callMCP("personal_os.submit_draft", map[string]any{
		"workspace_id":   workspaceID,
		"publication_id": pubID,
		"platform":       "linkedin",
		"caption":        "Shipped database-backed MCP tools in Personal Social OS.",
	})
	if mcpErr != nil || !strings.Contains(draftText, `"pending_approval"`) {
		t.Fatalf("expected valid submit_draft to persist pending_approval, got text=%s err=%+v", draftText, mcpErr)
	}

	// 3. list_approvals reads the persisted pending_approval from Postgres
	approvalsText, mcpErr := callMCP("personal_os.list_approvals", map[string]any{
		"workspace_id": workspaceID,
		"status":       "pending_approval",
	})
	if mcpErr != nil || !strings.Contains(approvalsText, pubID) || !strings.Contains(approvalsText, `"total":1`) {
		t.Fatalf("expected list_approvals to return persisted approval, got text=%s err=%+v", approvalsText, mcpErr)
	}

	// Seed deliveries (failed_confirmed + uncertain_timeout), media asset, official analytics, and cadence rule in Postgres
	if err := repo.UpsertDestinationDelivery(ctx, personalos.DestinationDelivery{
		ID:                   failedDelID,
		WorkspaceID:          workspaceID,
		SourcePublicationID:  pubID,
		DestinationAccountID: accountID,
		Platform:             "linkedin",
		IdempotencyKey:       "mcp-pg-fail-" + workspaceID,
		State:                personalos.DeliveryFailedConfirmed,
		AttemptCount:         1,
		MaxAttempts:          3,
		LastErrorCode:        "UPSTREAM_500",
	}); err != nil {
		t.Fatalf("seed failed_confirmed delivery: %v", err)
	}
	if err := repo.UpsertDestinationDelivery(ctx, personalos.DestinationDelivery{
		ID:                     uncertainDelID,
		WorkspaceID:            workspaceID,
		SourcePublicationID:    pubID,
		DestinationAccountID:   accountID,
		Platform:               "threads",
		IdempotencyKey:         "mcp-pg-unc-" + workspaceID,
		State:                  personalos.DeliveryUncertainTimeout,
		AttemptCount:           1,
		MaxAttempts:            3,
		ReconciliationRequired: true,
		LastErrorCode:          "GATEWAY_TIMEOUT",
	}); err != nil {
		t.Fatalf("seed uncertain_timeout delivery: %v", err)
	}
	asset, err := personalos.ValidateMediaLibraryAsset(personalos.MediaLibraryAsset{
		ID:                assetID,
		WorkspaceID:       workspaceID,
		MediaID:           mediaID,
		ContentSHA256:     strings.Repeat("c", 64),
		Provenance:        personalos.ProvenanceUserOriginal,
		IsImmutable:       true,
		OriginalFilename:  "mcp-photo.jpg",
		MimeType:          "image/jpeg",
		ByteSize:          12345,
		Tags:              []string{"mcp", "real-pg"},
		CollectionName:    "verified",
		IsFavorite:        true,
		SourceAttribution: "camera",
	})
	if err != nil {
		t.Fatalf("ValidateMediaLibraryAsset: %v", err)
	}
	if err := repo.UpsertMediaLibraryAsset(ctx, asset); err != nil {
		t.Fatalf("seed media library asset: %v", err)
	}
	if err := repo.InsertOfficialAnalytics(ctx, personalos.OfficialMetricSnapshot{
		WorkspaceID:    workspaceID,
		PublicationID:  pubID,
		Platform:       "linkedin",
		ExternalPostID: "li-mcp-1",
		Source:         personalos.AnalyticsSourceOfficialAPI,
		Impressions:    1200,
		Likes:          65,
		Comments:       10,
		Shares:         5,
		CollectedAt:     time.Now().UTC(),
	}); err != nil {
		t.Fatalf("seed official analytics: %v", err)
	}
	if err := repo.UpsertPlatformCadence(ctx, workspaceID, personalos.PlatformCadenceRule{
		Platform:             "linkedin",
		Enabled:              true,
		MaxPostsPerWeek:      5,
		MinHoursBetweenPosts: 2,
		AllowedWeekdays:      []time.Weekday{time.Sunday, time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday},
		PreferredStartHour:   0,
		PreferredEndHour:     23,
		Timezone:             "UTC",
	}); err != nil {
		t.Fatalf("seed platform cadence: %v", err)
	}

	// 4. list_deliveries returns both persisted deliveries
	delText, mcpErr := callMCP("personal_os.list_deliveries", map[string]any{"workspace_id": workspaceID})
	if mcpErr != nil || !strings.Contains(delText, `"total":2`) {
		t.Fatalf("expected list_deliveries total=2, got text=%s err=%+v", delText, mcpErr)
	}

	// 5. inspect_status reports retryable vs requires_human_reconciliation accurately
	inspectText, mcpErr := callMCP("personal_os.inspect_status", map[string]any{
		"workspace_id":   workspaceID,
		"publication_id": pubID,
	})
	if mcpErr != nil || !strings.Contains(inspectText, `"retryable":true`) || !strings.Contains(inspectText, `"requires_human_reconciliation":true`) {
		t.Fatalf("unexpected inspect_status output: text=%s err=%+v", inspectText, mcpErr)
	}

	// 6. list_media_assets queries Postgres with tag/collection/favorite filters
	mediaText, mcpErr := callMCP("personal_os.list_media_assets", map[string]any{
		"workspace_id":  workspaceID,
		"tag":           "mcp",
		"collection":    "verified",
		"favorite_only": true,
	})
	if mcpErr != nil || !strings.Contains(mediaText, `"total":1`) || !strings.Contains(mediaText, "mcp-photo.jpg") {
		t.Fatalf("unexpected list_media_assets output: text=%s err=%+v", mediaText, mcpErr)
	}

	// 7. evaluate_cadence loads saved rule from Postgres when rule arg is omitted and honors rate_limited_until
	cooldown := time.Now().UTC().Add(30 * time.Minute).Truncate(time.Second)
	cadText, mcpErr := callMCP("personal_os.evaluate_cadence", map[string]any{
		"workspace_id":           workspaceID,
		"platform":               "linkedin",
		"has_qualifying_content": true,
		"rate_limited_until":     cooldown.Format(time.RFC3339),
	})
	if mcpErr != nil || !strings.Contains(cadText, `"scheduled"`) {
		t.Fatalf("unexpected evaluate_cadence output: text=%s err=%+v", cadText, mcpErr)
	}

	// 8. official_recommendations loads persisted official_api metrics from Postgres when metrics arg is omitted
	recText, mcpErr := callMCP("personal_os.official_recommendations", map[string]any{
		"workspace_id": workspaceID,
		"platform":     "linkedin",
	})
	if mcpErr != nil || !strings.Contains(recText, `"linkedin"`) {
		t.Fatalf("unexpected official_recommendations output: text=%s err=%+v", recText, mcpErr)
	}

	// 9. sandbox_dry_run runs with zero external network calls
	sbText, mcpErr := callMCP("personal_os.sandbox_dry_run", map[string]any{
		"workspace_id":   workspaceID,
		"publication_id": pubID,
		"platform":       "linkedin",
		"caption":        "Sandbox dry-run via MCP",
		"approval_state": "approved",
	})
	if mcpErr != nil || !strings.Contains(sbText, `"external_network_calls":0`) || !strings.Contains(sbText, `"sandbox_mode":true`) {
		t.Fatalf("unexpected sandbox_dry_run output: text=%s err=%+v", sbText, mcpErr)
	}

	// 10. Persisted WorkspacePolicy (workspace_paused & paused_platforms) is honored by MCP preflight, submit_draft, and sandbox_dry_run
	pausedPolicy := personalos.DefaultWorkspacePolicy(workspaceID)
	pausedPolicy.WorkspacePaused = true
	if err := repo.UpsertWorkspacePolicy(ctx, pausedPolicy, "gemini", "gemini-2.5-flash", true); err != nil {
		t.Fatalf("UpsertWorkspacePolicy(workspace_paused) failed: %v", err)
	}
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM personal_os_workspace_policies WHERE workspace_id = $1", workspaceID)
	})

	pfPausedText, mcpErr := callMCP("personal_os.preflight", map[string]any{
		"workspace_id": workspaceID,
		"platform":     "linkedin",
		"caption":      "Check while globally paused",
	})
	if mcpErr != nil || !strings.Contains(pfPausedText, `"Passed":false`) || !strings.Contains(pfPausedText, "workspace publishing is paused") {
		t.Fatalf("expected MCP preflight to fail when workspace_paused=true, got text=%s err=%+v", pfPausedText, mcpErr)
	}

	_, submitPausedErr := callMCP("personal_os.submit_draft", map[string]any{
		"workspace_id":   workspaceID,
		"publication_id": newHandlerTestUUID(t),
		"platform":       "linkedin",
		"caption":        "Should be blocked while paused",
	})
	if submitPausedErr == nil || submitPausedErr.Code != -32602 || !strings.Contains(submitPausedErr.Message, "workspace publishing is paused") {
		t.Fatalf("expected MCP submit_draft -32602 while workspace_paused=true, got err=%+v", submitPausedErr)
	}

	sbPausedText, mcpErr := callMCP("personal_os.sandbox_dry_run", map[string]any{
		"workspace_id":   workspaceID,
		"publication_id": pubID,
		"platform":       "linkedin",
		"caption":        "Sandbox while globally paused",
		"approval_state": "approved",
	})
	if mcpErr != nil || !strings.Contains(sbPausedText, `"dispatched":false`) || !strings.Contains(sbPausedText, `"Passed":false`) {
		t.Fatalf("expected MCP sandbox_dry_run to block dispatch while workspace_paused=true, got text=%s err=%+v", sbPausedText, mcpErr)
	}

	// Unpause workspace globally while pausing only platform "x"
	platPaused := personalos.DefaultWorkspacePolicy(workspaceID)
	platPaused.PausedPlatforms = map[string]bool{"x": true}
	if err := repo.UpsertWorkspacePolicy(ctx, platPaused, "gemini", "gemini-2.5-flash", true); err != nil {
		t.Fatalf("UpsertWorkspacePolicy(paused x) failed: %v", err)
	}
	pfXText, mcpErr := callMCP("personal_os.preflight", map[string]any{
		"workspace_id": workspaceID,
		"platform":     "x",
		"caption":      "Paused X update",
	})
	if mcpErr != nil || !strings.Contains(pfXText, `"Passed":false`) || !strings.Contains(pfXText, "x publishing is paused") {
		t.Fatalf("expected MCP preflight to fail for paused platform x, got text=%s err=%+v", pfXText, mcpErr)
	}
	pfLIText, mcpErr := callMCP("personal_os.preflight", map[string]any{
		"workspace_id": workspaceID,
		"platform":     "linkedin",
		"caption":      "Unpaused LinkedIn update",
	})
	if mcpErr != nil || !strings.Contains(pfLIText, `"Passed":true`) {
		t.Fatalf("expected MCP preflight to pass for unpaused linkedin, got text=%s err=%+v", pfLIText, mcpErr)
	}
	_, submitXErr := callMCP("personal_os.submit_draft", map[string]any{
		"workspace_id":   workspaceID,
		"publication_id": newHandlerTestUUID(t),
		"platform":       "x",
		"caption":        "Should block paused X draft",
	})
	if submitXErr == nil || submitXErr.Code != -32602 || !strings.Contains(submitXErr.Message, "x publishing is paused") {
		t.Fatalf("expected MCP submit_draft -32602 for paused platform x, got err=%+v", submitXErr)
	}

	// 11. Persisted approval + persisted rate_limited_until cooldown govern sandbox_dry_run across BOTH MCP and HTTP when omitted
	approvedPubID := newHandlerTestUUID(t)
	rejectedPubID := newHandlerTestUUID(t)
	nowApproved := time.Now().UTC()
	if err := repo.UpsertPublicationApproval(ctx, personalos.PublicationApproval{
		PublicationID:    approvedPubID,
		WorkspaceID:      workspaceID,
		State:            personalos.ApprovalApproved,
		ApprovedByUserID: newHandlerTestUUID(t),
		ApprovedAt:       &nowApproved,
		Reason:           "persisted approval for sandbox parity",
	}); err != nil {
		t.Fatalf("UpsertPublicationApproval(approvedPubID) failed: %v", err)
	}
	if err := repo.UpsertPublicationApproval(ctx, personalos.PublicationApproval{
		PublicationID: rejectedPubID,
		WorkspaceID:   workspaceID,
		State:         personalos.ApprovalRejected,
		Reason:        "persisted rejection for sandbox parity",
	}); err != nil {
		t.Fatalf("UpsertPublicationApproval(rejectedPubID) failed: %v", err)
	}
	futureCooldown := time.Now().UTC().Add(25 * time.Minute).Truncate(time.Second)
	if err := repo.UpsertPlatformCadence(ctx, workspaceID, personalos.PlatformCadenceRule{
		Platform:             "linkedin",
		Enabled:              true,
		MaxPostsPerWeek:      5,
		MinHoursBetweenPosts: 1,
		AllowedWeekdays:      []time.Weekday{time.Sunday, time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday},
		PreferredStartHour:   0,
		PreferredEndHour:     23,
		Timezone:             "UTC",
		RateLimitedUntil:     &futureCooldown,
	}); err != nil {
		t.Fatalf("UpsertPlatformCadence(futureCooldown) failed: %v", err)
	}
	notifyCfg := personalos.DefaultNotificationConfig(workspaceID)
	notifyCfg.QuietHours.Timezone = "Asia/Kolkata"
	if err := repo.UpsertNotificationConfig(ctx, notifyCfg); err != nil {
		t.Fatalf("UpsertNotificationConfig failed: %v", err)
	}

	// MCP sandbox_dry_run omitting approval_state and rule loads persisted ApprovalApproved + RateLimitedUntil
	mcpPersistedText, mcpErr := callMCP("personal_os.sandbox_dry_run", map[string]any{
		"workspace_id":   workspaceID,
		"publication_id": approvedPubID,
		"platform":       "linkedin",
		"caption":        "Persisted approval + cooldown MCP sandbox check",
	})
	if mcpErr != nil {
		t.Fatalf("MCP sandbox_dry_run (persisted approved) failed: %+v", mcpErr)
	}
	var mcpSandboxResp struct {
		SandboxMode          bool                         `json:"sandbox_mode"`
		ExternalNetworkCalls int                          `json:"external_network_calls"`
		ApprovalAllowed      bool                         `json:"approval_allowed"`
		Cadence              personalos.CadenceEvaluation `json:"cadence"`
		Dispatched           bool                         `json:"dispatched"`
	}
	if err := json.Unmarshal([]byte(mcpPersistedText), &mcpSandboxResp); err != nil {
		t.Fatalf("unmarshal MCP sandbox_dry_run response: %v (raw=%s)", err, mcpPersistedText)
	}
	if !mcpSandboxResp.SandboxMode || mcpSandboxResp.ExternalNetworkCalls != 0 || !mcpSandboxResp.ApprovalAllowed {
		t.Fatalf("expected MCP sandbox_dry_run to honor persisted approval with 0 network calls, got %+v", mcpSandboxResp)
	}
	if mcpSandboxResp.Cadence.RecommendedTime == nil || mcpSandboxResp.Cadence.RecommendedTime.Before(futureCooldown) {
		t.Fatalf("expected MCP sandbox_dry_run to defer to persisted rate_limited_until >= %s, got %+v", futureCooldown.Format(time.RFC3339), mcpSandboxResp.Cadence)
	}

	// MCP sandbox_dry_run omitting approval_state blocks persisted rejected publication
	mcpRejectedText, mcpErr := callMCP("personal_os.sandbox_dry_run", map[string]any{
		"workspace_id":   workspaceID,
		"publication_id": rejectedPubID,
		"platform":       "linkedin",
		"caption":        "Persisted rejected MCP sandbox check",
	})
	if mcpErr != nil || !strings.Contains(mcpRejectedText, `"approval_allowed":false`) || !strings.Contains(mcpRejectedText, `"dispatched":false`) {
		t.Fatalf("expected MCP sandbox_dry_run to block persisted rejected pub, got text=%s err=%+v", mcpRejectedText, mcpErr)
	}

	// HTTP POST /sandbox/publish-dry-run omitting approval_state and rule matches MCP behavior
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	coord.Repo = repo
	_, httpAPI := humatest.New(t)
	posHandler := NewPersonalOSHandler(nil, coord)
	posHandler.registerRoutes(httpAPI, func(hctx huma.Context, next func(huma.Context)) {
		next(hctx)
	})
	httpResp := httpAPI.Post("/api/v1/personal-os/sandbox/publish-dry-run", map[string]any{
		"workspace_id":   workspaceID,
		"publication_id": approvedPubID,
		"platform":       "linkedin",
		"caption":        "Persisted approval + cooldown HTTP sandbox check",
	})
	if httpResp.Code != http.StatusOK {
		t.Fatalf("HTTP POST /sandbox/publish-dry-run expected 200, got %d (body=%s)", httpResp.Code, httpResp.Body.String())
	}
	var httpSandboxResp struct {
		SandboxMode          bool                         `json:"sandbox_mode"`
		ExternalNetworkCalls int                          `json:"external_network_calls"`
		ApprovalAllowed      bool                         `json:"approval_allowed"`
		Cadence              personalos.CadenceEvaluation `json:"cadence"`
		Dispatched           bool                         `json:"dispatched"`
	}
	if err := json.Unmarshal(httpResp.Body.Bytes(), &httpSandboxResp); err != nil {
		t.Fatalf("unmarshal HTTP sandbox response: %v", err)
	}
	if !httpSandboxResp.SandboxMode || httpSandboxResp.ExternalNetworkCalls != 0 || !httpSandboxResp.ApprovalAllowed {
		t.Fatalf("expected HTTP sandbox dry-run to honor persisted approval with 0 network calls, got %+v", httpSandboxResp)
	}
	if httpSandboxResp.Cadence.RecommendedTime == nil || httpSandboxResp.Cadence.RecommendedTime.Before(futureCooldown) {
		t.Fatalf("expected HTTP sandbox dry-run to defer to persisted rate_limited_until >= %s, got %+v", futureCooldown.Format(time.RFC3339), httpSandboxResp.Cadence)
	}

	httpRejResp := httpAPI.Post("/api/v1/personal-os/sandbox/publish-dry-run", map[string]any{
		"workspace_id":   workspaceID,
		"publication_id": rejectedPubID,
		"platform":       "linkedin",
		"caption":        "Persisted rejected HTTP sandbox check",
	})
	if httpRejResp.Code != http.StatusOK || !strings.Contains(httpRejResp.Body.String(), `"approval_allowed":false`) || !strings.Contains(httpRejResp.Body.String(), `"dispatched":false`) {
		t.Fatalf("expected HTTP sandbox dry-run to block persisted rejected pub, got code=%d body=%s", httpRejResp.Code, httpRejResp.Body.String())
	}
}

func TestPersonalOSHandler_RealPostgres_DeliveryAuthoritativeStateAndCooldown(t *testing.T) {
	pgURL := strings.TrimSpace(os.Getenv("OPENPOST_TEST_POSTGRES_URL"))
	if pgURL == "" {
		t.Skip("OPENPOST_TEST_POSTGRES_URL is unset; skipping real PostgreSQL authoritative delivery test")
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
	ensureHandlerPostgresMigrations(t, ctx, db)

	workspaceID := newHandlerTestUUID(t)
	pubID := newHandlerTestUUID(t)
	accountID := newHandlerTestUUID(t)
	uncertainID := newHandlerTestUUID(t)
	publishedID := newHandlerTestUUID(t)
	cooldownID := newHandlerTestUUID(t)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM personal_os_destination_deliveries WHERE workspace_id = $1`, workspaceID)
	})

	repo := personalos.NewRepository(db)
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	coord.Repo = repo
	h := NewPersonalOSHandler(nil, coord)
	_, api := humatest.New(t)
	h.registerRoutes(api, func(hctx huma.Context, next func(huma.Context)) {
		next(hctx)
	})
	mcp := NewMCPHandler(bun.NewDB(db, pgdialect.New()), nil)

	futureRetry := time.Now().UTC().Add(30 * time.Minute)
	seedRows := []personalos.DestinationDelivery{
		{
			ID:                     uncertainID,
			WorkspaceID:            workspaceID,
			SourcePublicationID:    pubID,
			DestinationAccountID:   accountID,
			Platform:               "threads",
			IdempotencyKey:         "auth-unc-" + workspaceID,
			State:                  personalos.DeliveryUncertainTimeout,
			AttemptCount:           1,
			MaxAttempts:            3,
			ReconciliationRequired: true,
			LastErrorCode:          "GATEWAY_TIMEOUT",
		},
		{
			ID:                   publishedID,
			WorkspaceID:          workspaceID,
			SourcePublicationID:  pubID,
			DestinationAccountID: accountID,
			Platform:             "linkedin",
			IdempotencyKey:       "auth-pub-" + workspaceID,
			State:                personalos.DeliveryPublished,
			AttemptCount:         1,
			MaxAttempts:          3,
			ExternalPostID:       "urn:li:share:auth-1",
		},
		{
			ID:                   cooldownID,
			WorkspaceID:          workspaceID,
			SourcePublicationID:  pubID,
			DestinationAccountID: accountID,
			Platform:             "x",
			IdempotencyKey:       "auth-429-" + workspaceID,
			State:                personalos.DeliveryFailedConfirmed,
			AttemptCount:         1,
			MaxAttempts:          3,
			LastErrorCode:        "RATE_LIMIT_429",
			NextRetryAt:          &futureRetry,
		},
	}
	for _, row := range seedRows {
		if err := repo.UpsertDestinationDelivery(ctx, row); err != nil {
			t.Fatalf("seed delivery %s: %v", row.ID, err)
		}
	}

	// 1. State-spoofing attempts (claiming delivery.state=failed_confirmed) against uncertain_timeout & published MUST fail (HTTP 409 & MCP -32602)
	for _, targetID := range []string{uncertainID, publishedID} {
		spoofBody := map[string]any{
			"delivery": map[string]any{
				"id":                     targetID,
				"workspace_id":           workspaceID,
				"source_publication_id":  pubID,
				"destination_account_id": accountID,
				"platform":               "threads",
				"idempotency_key":        "spoof-key",
				"state":                  "failed_confirmed",
				"attempt_count":          1,
				"max_attempts":           3,
			},
			"inspected_state": "failed_confirmed",
		}
		r := api.Post("/api/v1/personal-os/deliveries/"+targetID+"/retry-failed", "X-OpenPost-Caller: human_web", spoofBody)
		if r.Code != http.StatusConflict {
			t.Fatalf("HTTP spoof retry against %s expected 409, got %d (body=%s)", targetID, r.Code, r.Body.String())
		}

		rawMCP, _ := json.Marshal(map[string]any{
			"name": "personal_os.retry_confirmed_failure",
			"arguments": map[string]any{
				"delivery_id":     targetID,
				"delivery":        spoofBody["delivery"],
				"inspected_state": "failed_confirmed",
			},
		})
		if _, handled, mcpErr := mcp.tryCallPersonalOSMCPTool(rawMCP); !handled || mcpErr == nil || mcpErr.Code != -32602 {
			t.Fatalf("MCP spoof retry against %s expected -32602, got handled=%v err=%+v", targetID, handled, mcpErr)
		}
	}

	// 2. Active 429 cooldown blocks retry on both HTTP (409) and MCP (-32602) without needing delivery in body
	rCooldown := api.Post("/api/v1/personal-os/deliveries/"+cooldownID+"/retry-failed", "X-OpenPost-Caller: human_web", map[string]any{
		"inspected_state": "failed_confirmed",
	})
	if rCooldown.Code != http.StatusConflict || !strings.Contains(rCooldown.Body.String(), "cooldown") {
		t.Fatalf("HTTP retry during active 429 cooldown expected 409, got %d (body=%s)", rCooldown.Code, rCooldown.Body.String())
	}
	rawMCPCooldown, _ := json.Marshal(map[string]any{
		"name": "personal_os.retry_confirmed_failure",
		"arguments": map[string]any{
			"delivery_id":     cooldownID,
			"inspected_state": "failed_confirmed",
		},
	})
	if _, handled, mcpErr := mcp.tryCallPersonalOSMCPTool(rawMCPCooldown); !handled || mcpErr == nil || mcpErr.Code != -32602 || !strings.Contains(mcpErr.Message, "cooldown") {
		t.Fatalf("MCP retry during active 429 cooldown expected -32602 cooldown error, got handled=%v err=%+v", handled, mcpErr)
	}

	// 3. Expire 429 cooldown in Postgres -> retry now succeeds (200) and persists scheduled state
	expiredRetry := time.Now().UTC().Add(-5 * time.Minute)
	seedRows[2].NextRetryAt = &expiredRetry
	if err := repo.UpsertDestinationDelivery(ctx, seedRows[2]); err != nil {
		t.Fatalf("expire cooldown in Postgres: %v", err)
	}
	rRetryOK := api.Post("/api/v1/personal-os/deliveries/"+cooldownID+"/retry-failed", "X-OpenPost-Caller: human_web", map[string]any{
		"inspected_state": "failed_confirmed",
	})
	if rRetryOK.Code != http.StatusOK || !strings.Contains(rRetryOK.Body.String(), `"scheduled"`) {
		t.Fatalf("HTTP retry after cooldown expiry expected 200 scheduled, got %d (body=%s)", rRetryOK.Code, rRetryOK.Body.String())
	}
	persisted, found, err := repo.GetDestinationDeliveryByID(ctx, cooldownID)
	if err != nil || !found || persisted.State != personalos.DeliveryScheduled {
		t.Fatalf("expected persisted state=scheduled after post-cooldown retry, got d=%+v found=%v err=%v", persisted, found, err)
	}
}


func TestPersonalOSHandler_RealPostgres_WorkspacePolicyControls(t *testing.T) {
	pgURL := strings.TrimSpace(os.Getenv("OPENPOST_TEST_POSTGRES_URL"))
	if pgURL == "" {
		t.Skip("OPENPOST_TEST_POSTGRES_URL is unset; skipping real PostgreSQL workspace policy E2E test")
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
	ensureHandlerPostgresMigrations(t, ctx, db)

	workspaceID := newHandlerTestUUID(t)
	pubID := newHandlerTestUUID(t)
	userID := newHandlerTestUUID(t)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		for _, tbl := range []string{
			"personal_os_publication_approvals",
			"personal_os_workspace_policies",
		} {
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM "+tbl+" WHERE workspace_id = $1", workspaceID)
		}
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM personal_os_http_idempotency WHERE scope = $1", "policy:"+workspaceID)
	})

	repo := personalos.NewRepository(db)
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: false}, nil, nil)
	coord.Repo = repo
	h := NewPersonalOSHandler(nil, coord)

	_, api := humatest.New(t)
	h.registerRoutes(api, func(hctx huma.Context, next func(huma.Context)) { next(hctx) })

	// 1. GET /policy returns safe defaults before any row exists.
	getDefault := api.Get("/api/v1/personal-os/policy?workspace_id=" + workspaceID)
	if getDefault.Code != http.StatusOK {
		t.Fatalf("expected 200 on default GET /policy, got %d: %s", getDefault.Code, getDefault.Body.String())
	}
	var defaultPol struct {
		HumanApprovalRequired bool     `json:"human_approval_required"`
		AllowSyntheticMedia   bool     `json:"allow_synthetic_media"`
		WorkspacePaused       bool     `json:"workspace_paused"`
		PausedPlatforms       []string `json:"paused_platforms"`
	}
	if err := json.Unmarshal(getDefault.Body.Bytes(), &defaultPol); err != nil {
		t.Fatalf("unmarshal default policy: %v", err)
	}
	if !defaultPol.HumanApprovalRequired || defaultPol.AllowSyntheticMedia || defaultPol.WorkspacePaused || len(defaultPol.PausedPlatforms) != 0 {
		t.Fatalf("unexpected default policy: %+v", defaultPol)
	}

	// 2. Non-human callers (agent_mcp, cli) receive 403 Forbidden on POST /policy.
	for _, blockedCaller := range []string{"agent_mcp", "cli"} {
		resp := api.Post("/api/v1/personal-os/policy",
			"X-OpenPost-Caller: "+blockedCaller,
			map[string]any{
				"workspace_id":     workspaceID,
				"workspace_paused": true,
			},
		)
		if resp.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for caller=%s on POST /policy, got %d: %s", blockedCaller, resp.Code, resp.Body.String())
		}
	}

	// 3. Human web caller persists workspace_paused=true and paused_platforms=["x","instagram"].
	postPaused := api.Post("/api/v1/personal-os/policy",
		"X-OpenPost-Caller: human_web",
		map[string]any{
			"workspace_id":     workspaceID,
			"workspace_paused": true,
			"paused_platforms": []string{"x", "instagram"},
		},
	)
	if postPaused.Code != http.StatusOK {
		t.Fatalf("expected 200 on human_web POST /policy, got %d: %s", postPaused.Code, postPaused.Body.String())
	}

	// 4. GET /summary reflects persisted workspace_paused and paused_platforms.
	sumResp := api.Get("/api/v1/personal-os/summary?workspace_id=" + workspaceID)
	if sumResp.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /summary, got %d: %s", sumResp.Code, sumResp.Body.String())
	}
	var sumBody struct {
		WorkspacePaused       bool     `json:"workspace_paused"`
		PausedPlatforms       []string `json:"paused_platforms"`
		HumanApprovalRequired bool     `json:"human_approval_required"`
	}
	if err := json.Unmarshal(sumResp.Body.Bytes(), &sumBody); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if !sumBody.WorkspacePaused || !sumBody.HumanApprovalRequired || len(sumBody.PausedPlatforms) != 2 || sumBody.PausedPlatforms[0] != "instagram" || sumBody.PausedPlatforms[1] != "x" {
		t.Fatalf("expected summary to reflect persisted pause state, got %+v", sumBody)
	}

	// 5. Publisher hook immediately honors persisted workspace_paused and paused_platforms.
	now := time.Now().UTC()
	if err := repo.UpsertPublicationApproval(ctx, personalos.PublicationApproval{
		PublicationID:    pubID,
		WorkspaceID:      workspaceID,
		State:            personalos.ApprovalApproved,
		ApprovedByUserID: userID,
		ApprovedAt:       &now,
		Reason:           "approved for policy e2e",
	}); err != nil {
		t.Fatalf("UpsertPublicationApproval failed: %v", err)
	}

	pubSvc := &publisher.Service{}
	pubSvc.SetPersonalOSCoordinator(coord)

	allowed, pre, err := pubSvc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubID, "linkedin", "Slice 48 live check", nil, nil)
	if allowed || pre.Passed || err != nil {
		t.Fatalf("expected publisher hook to block linkedin while workspace_paused=true, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}

	// Unpause workspace globally while keeping x paused.
	postUnpause := api.Post("/api/v1/personal-os/policy",
		"X-OpenPost-Caller: human_web",
		map[string]any{
			"workspace_id":     workspaceID,
			"workspace_paused": false,
			"paused_platforms": []string{"x"},
		},
	)
	if postUnpause.Code != http.StatusOK {
		t.Fatalf("expected 200 on unpause POST /policy, got %d: %s", postUnpause.Code, postUnpause.Body.String())
	}

	allowed, pre, err = pubSvc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubID, "x", "Slice 48 live check", nil, nil)
	if allowed || pre.Passed || err != nil {
		t.Fatalf("expected publisher hook to block paused platform x, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}
	allowed, pre, err = pubSvc.EvaluatePersonalOSLiveRendition(ctx, workspaceID, pubID, "linkedin", "Slice 48 live check", nil, nil)
	if !allowed || !pre.Passed || err != nil {
		t.Fatalf("expected publisher hook to allow unpaused linkedin, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}
}


func TestPersonalOSHandler_RealPostgres_MediaAndNotificationsSurviveRestart(t *testing.T) {
	pgURL := strings.TrimSpace(os.Getenv("OPENPOST_TEST_POSTGRES_URL"))
	if pgURL == "" {
		t.Skip("OPENPOST_TEST_POSTGRES_URL is unset; skipping real PostgreSQL media/notification restart test")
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
	ensureHandlerPostgresMigrations(t, ctx, db)

	workspaceID := newHandlerTestUUID(t)
	assetID := newHandlerTestUUID(t)
	mediaID := newHandlerTestUUID(t)
	sha := strings.Repeat("d", 64)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		for _, tbl := range []string{
			"personal_os_media_library_items",
			"personal_os_notification_prefs",
		} {
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM "+tbl+" WHERE workspace_id = $1", workspaceID)
		}
	})

	repo := personalos.NewRepository(db)

	// Instance 1: register immutable media asset & persist notification config with deterministic UTC quiet hours (08:00-12:00)
	coord1 := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	coord1.Repo = repo
	h1 := NewPersonalOSHandler(nil, coord1)
	_, api1 := humatest.New(t)
	h1.registerRoutes(api1, func(hctx huma.Context, next func(huma.Context)) { next(hctx) })

	regResp := api1.Post("/api/v1/personal-os/media/assets", map[string]any{
		"id":                 assetID,
		"workspace_id":       workspaceID,
		"media_id":           mediaID,
		"content_sha256":     sha,
		"provenance":         "user_original",
		"is_immutable":       true,
		"original_filename":  "sunrise-assam.jpg",
		"mime_type":          "image/jpeg",
		"byte_size":          4096,
		"tags":               []string{"assam", "morning"},
		"collection_name":    "field-notes",
		"is_favorite":        false,
		"source_attribution": "Original camera",
	})
	if regResp.Code != http.StatusOK {
		t.Fatalf("h1 POST /media/assets failed (%d): %s", regResp.Code, regResp.Body.String())
	}

	notifResp := api1.Post("/api/v1/personal-os/notifications/config", map[string]any{
		"workspace_id": workspaceID,
		"sandbox_mode": true,
		"quiet_hours": map[string]any{
			"enabled":    true,
			"start_hour": 8,
			"end_hour":   12,
			"timezone":   "UTC",
		},
		"enabled_channels": []string{"in_app", "email"},
		"min_severity":     "info",
	})
	if notifResp.Code != http.StatusOK {
		t.Fatalf("h1 POST /notifications/config failed (%d): %s", notifResp.Code, notifResp.Body.String())
	}

	// Simulate server restart: discard h1 and spin up fresh h2 with empty in-memory maps against same Postgres Repo
	coord2 := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	coord2.Repo = repo
	h2 := NewPersonalOSHandler(nil, coord2)
	_, api2 := humatest.New(t)
	h2.registerRoutes(api2, func(hctx huma.Context, next func(huma.Context)) { next(hctx) })

	// 1. GET /media/assets on h2 reloads persisted asset from Postgres
	listResp := api2.Get("/api/v1/personal-os/media/assets?workspace_id=" + workspaceID + "&tag=assam&collection=field-notes")
	if listResp.Code != http.StatusOK {
		t.Fatalf("h2 GET /media/assets failed (%d): %s", listResp.Code, listResp.Body.String())
	}
	var listBody struct {
		Assets []personalos.MediaLibraryAsset `json:"assets"`
		Total  int                            `json:"total"`
	}
	if err := json.Unmarshal(listResp.Body.Bytes(), &listBody); err != nil {
		t.Fatalf("unmarshal h2 GET /media/assets: %v", err)
	}
	if listBody.Total != 1 || listBody.Assets[0].ContentSHA256 != sha || listBody.Assets[0].OriginalFilename != "sunrise-assam.jpg" {
		t.Fatalf("unexpected h2 persisted media list: %+v", listBody)
	}

	// 2. PATCH /media/assets/{id}/organize on h2 preserves immutable SHA256/filename/mime_type from Postgres
	orgResp := api2.Patch("/api/v1/personal-os/media/assets/"+assetID+"/organize", map[string]any{
		"workspace_id":       workspaceID,
		"tags":               []string{"assam", "verified"},
		"collection_name":    "highlights",
		"is_favorite":        true,
		"source_attribution": "Pixel camera",
	})
	if orgResp.Code != http.StatusOK {
		t.Fatalf("h2 PATCH /media/assets/organize failed (%d): %s", orgResp.Code, orgResp.Body.String())
	}
	var orgBody personalos.MediaLibraryAsset
	if err := json.Unmarshal(orgResp.Body.Bytes(), &orgBody); err != nil {
		t.Fatalf("unmarshal h2 PATCH organize: %v", err)
	}
	if orgBody.ContentSHA256 != sha || orgBody.OriginalFilename != "sunrise-assam.jpg" || orgBody.MimeType != "image/jpeg" || !orgBody.IsFavorite || orgBody.CollectionName != "highlights" {
		t.Fatalf("h2 organize lost persisted metadata or failed update: %+v", orgBody)
	}

	// 3. GET /notifications/config on h2 reloads persisted quiet hours and channels
	getNotifResp := api2.Get("/api/v1/personal-os/notifications/config?workspace_id=" + workspaceID)
	if getNotifResp.Code != http.StatusOK {
		t.Fatalf("h2 GET /notifications/config failed (%d): %s", getNotifResp.Code, getNotifResp.Body.String())
	}
	var loadedNotif personalos.NotificationConfig
	if err := json.Unmarshal(getNotifResp.Body.Bytes(), &loadedNotif); err != nil {
		t.Fatalf("unmarshal h2 GET /notifications/config: %v", err)
	}
	if !loadedNotif.QuietHours.Enabled || loadedNotif.QuietHours.StartHour != 8 || loadedNotif.QuietHours.EndHour != 12 || loadedNotif.QuietHours.Timezone != "UTC" || len(loadedNotif.EnabledChannels) != 2 || loadedNotif.MinSeverity != "info" {
		t.Fatalf("unexpected h2 persisted notification config: %+v", loadedNotif)
	}

	// 4. POST /notifications/test-dispatch on h2 suppresses non-urgent during persisted quiet hours (10:00 UTC) and dispatches urgent across 2 channels with redaction
	quietTS := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	suppressedResp := api2.Post("/api/v1/personal-os/notifications/test-dispatch", map[string]any{
		"workspace_id": workspaceID,
		"title":        "Non-urgent check",
		"body":         "Contains Bearer secret_abc_123",
		"urgent":       false,
		"occurred_at":  quietTS.Format(time.RFC3339),
	})
	if suppressedResp.Code != http.StatusOK {
		t.Fatalf("h2 POST /notifications/test-dispatch (quiet) failed (%d): %s", suppressedResp.Code, suppressedResp.Body.String())
	}
	var supBody struct {
		Suppressed   bool   `json:"suppressed"`
		SentCount    int    `json:"sent_count"`
		RedactedBody string `json:"redacted_body"`
	}
	if err := json.Unmarshal(suppressedResp.Body.Bytes(), &supBody); err != nil {
		t.Fatalf("unmarshal h2 quiet dispatch: %v", err)
	}
	if !supBody.Suppressed || supBody.SentCount != 0 || strings.Contains(supBody.RedactedBody, "secret_abc_123") {
		t.Fatalf("expected non-urgent dispatch to be suppressed by persisted quiet hours, got %+v", supBody)
	}

	urgentResp := api2.Post("/api/v1/personal-os/notifications/test-dispatch", map[string]any{
		"workspace_id": workspaceID,
		"title":        "Urgent alert",
		"body":         "Contains Bearer secret_abc_123",
		"urgent":       true,
		"occurred_at":  quietTS.Format(time.RFC3339),
	})
	if urgentResp.Code != http.StatusOK {
		t.Fatalf("h2 POST /notifications/test-dispatch (urgent) failed (%d): %s", urgentResp.Code, urgentResp.Body.String())
	}
	var urgBody struct {
		Suppressed   bool   `json:"suppressed"`
		SentCount    int    `json:"sent_count"`
		RedactedBody string `json:"redacted_body"`
	}
	if err := json.Unmarshal(urgentResp.Body.Bytes(), &urgBody); err != nil {
		t.Fatalf("unmarshal h2 urgent dispatch: %v", err)
	}
	if urgBody.Suppressed || urgBody.SentCount != 2 || strings.Contains(urgBody.RedactedBody, "secret_abc_123") {
		t.Fatalf("expected urgent dispatch across 2 persisted channels with redaction, got %+v", urgBody)
	}
}
