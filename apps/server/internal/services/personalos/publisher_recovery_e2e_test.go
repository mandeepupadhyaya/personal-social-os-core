package personalos

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"
	"time"

	"github.com/openpost/backend/internal/ai"
)

type e2eSQLRecorder struct {
	queries []string
}

func (r *e2eSQLRecorder) ExecContext(_ context.Context, query string, _ ...any) (sql.Result, error) {
	r.queries = append(r.queries, query)
	return driver.RowsAffected(1), nil
}

func (r *e2eSQLRecorder) QueryRowContext(_ context.Context, _ string, _ ...any) *sql.Row {
	return nil
}

type e2eDispatcher struct {
	calls    map[string]int
	outcomes map[string]DispatchOutcome
}

func (d *e2eDispatcher) Dispatch(_ context.Context, del DestinationDelivery) DispatchOutcome {
	d.calls[del.Platform]++
	if out, ok := d.outcomes[del.Platform]; ok {
		return out
	}
	return DispatchOutcome{
		ConfirmedPublished: true,
		ExternalPostID:     "ext_" + del.Platform + "_1",
	}
}

func TestPublisherRecoveryAndPause_EndToEndFlow(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	// 1. Optional Gemini AI provider (deterministic fallback when key absent) + cost ledger write.
	gem := &ai.GeminiClient{
		APIKey:                "",
		Model:                 ai.DefaultGeminiModel,
		DeterministicFallback: true,
	}
	draftResp, err := gem.DraftPlatformVariants(ctx, ai.TextVariantRequest{
		WorkspaceID:       "ws-e2e",
		PublicationID:     "pub-e2e-1",
		SourceTitle:       "Shipping Personal Social OS",
		SourceNotes:       "Built authentic-media preflight and conservative timeout reconciliation.",
		Platforms:         []string{"linkedin", "x", "threads", "instagram"},
		HasAuthenticMedia: false,
	})
	if err != nil {
		t.Fatalf("expected deterministic fallback draft to succeed, got %v", err)
	}
	if draftResp.Usage.ExecutionMode != ai.ExecutionModeFallback {
		t.Fatalf("expected deterministic_fallback mode, got %s", draftResp.Usage.ExecutionMode)
	}
	estUSD := ai.EstimateGeminiCostUSD(ai.DefaultGeminiModel, 1000, 500)
	if CostMicroUSD(estUSD) <= 0 {
		t.Fatalf("expected positive CostMicroUSD for non-zero tokens, got %d", CostMicroUSD(estUSD))
	}

	sqlRec := &e2eSQLRecorder{}
	repo := NewRepository(sqlRec)
	if err := repo.InsertAIUsageEvent(
		ctx,
		"ws-e2e",
		"pub-e2e-1",
		draftResp.Usage.Provider,
		draftResp.Usage.Model,
		draftResp.Usage.ExecutionMode,
		draftResp.Usage.PromptTokens,
		draftResp.Usage.OutputTokens,
		estUSD,
		draftResp.Usage.FallbackReason,
		now,
	); err != nil {
		t.Fatalf("failed to persist AI usage event: %v", err)
	}

	// 2. Build plans for LinkedIn, X, Threads, and Instagram (text-only -> blocked by preflight).
	plans := []DestinationPlan{
		{
			Delivery: DestinationDelivery{
				ID:                   "del-li",
				WorkspaceID:          "ws-e2e",
				SourcePublicationID:  "pub-e2e-1",
				DestinationAccountID: "acct-li",
				Platform:             "linkedin",
				IdempotencyKey:       BuildDestinationIdempotencyKey("pub-e2e-1", "acct-li", "linkedin", "slot-1"),
				State:                DeliveryPendingApproval,
				MaxAttempts:          3,
			},
			Caption: draftResp.Variants["linkedin"],
		},
		{
			Delivery: DestinationDelivery{
				ID:                   "del-x",
				WorkspaceID:          "ws-e2e",
				SourcePublicationID:  "pub-e2e-1",
				DestinationAccountID: "acct-x",
				Platform:             "x",
				IdempotencyKey:       BuildDestinationIdempotencyKey("pub-e2e-1", "acct-x", "x", "slot-1"),
				State:                DeliveryPendingApproval,
				MaxAttempts:          3,
			},
			Caption: draftResp.Variants["x"],
		},
		{
			Delivery: DestinationDelivery{
				ID:                   "del-threads",
				WorkspaceID:          "ws-e2e",
				SourcePublicationID:  "pub-e2e-1",
				DestinationAccountID: "acct-th",
				Platform:             "threads",
				IdempotencyKey:       BuildDestinationIdempotencyKey("pub-e2e-1", "acct-th", "threads", "slot-1"),
				State:                DeliveryPendingApproval,
				MaxAttempts:          3,
			},
			Caption: draftResp.Variants["threads"],
		},
		{
			Delivery: DestinationDelivery{
				ID:                   "del-ig",
				WorkspaceID:          "ws-e2e",
				SourcePublicationID:  "pub-e2e-1",
				DestinationAccountID: "acct-ig",
				Platform:             "instagram",
				IdempotencyKey:       BuildDestinationIdempotencyKey("pub-e2e-1", "acct-ig", "instagram", "slot-1"),
				State:                DeliveryPendingApproval,
				MaxAttempts:          3,
			},
			Caption: draftResp.Variants["instagram"],
			Media:   nil, // No authentic media -> Instagram must skip
		},
	}

	disp := &e2eDispatcher{
		calls: map[string]int{},
		outcomes: map[string]DispatchOutcome{
			"linkedin": {ConfirmedPublished: true, ExternalPostID: "urn:li:share:9001"},
			"threads":  {UncertainTimeout: true, ErrorCode: "HTTP_TIMEOUT", ErrorMessage: "context deadline exceeded"},
		},
	}
	coord := NewPipelineCoordinator(PipelineConfig{SandboxMode: false}, disp, nil)

	// 3. 0072 Workspace pause blocks all dispatches even after human approval.
	policy := DefaultWorkspacePolicy("ws-e2e")
	policy.WorkspacePaused = true
	approval := NewPublicationApproval("ws-e2e", "pub-e2e-1", policy)
	if err := approval.Approve("user-mandeep", "approved for release"); err != nil {
		t.Fatalf("human approval failed: %v", err)
	}
	pausedRes := coord.ExecutePublication(ctx, policy, approval, plans, now)
	if disp.calls["linkedin"] != 0 || disp.calls["x"] != 0 || disp.calls["threads"] != 0 {
		t.Fatalf("expected zero external calls when workspace is paused (0072), got %+v", disp.calls)
	}
	if len(pausedRes.BlockedByPreflight) == 0 {
		t.Fatal("expected blocked destinations when workspace is paused")
	}

	// 4. Unpause workspace (0072), pause X only (0073) -> LinkedIn publishes, Threads hits uncertain_timeout, Instagram skips, X blocked.
	policy.WorkspacePaused = false
	policy.PausedPlatforms["x"] = true
	res := coord.ExecutePublication(ctx, policy, approval, plans, now)
	if disp.calls["linkedin"] != 1 || disp.calls["x"] != 0 || disp.calls["threads"] != 1 || disp.calls["instagram"] != 0 {
		t.Fatalf("unexpected dispatch counts with X paused and IG text-only: %+v", disp.calls)
	}

	byPlatform := map[string]DestinationDelivery{}
	for _, d := range res.Deliveries {
		byPlatform[d.Platform] = d
	}
	if byPlatform["linkedin"].State != DeliveryPublished {
		t.Fatalf("expected linkedin published, got %s", byPlatform["linkedin"].State)
	}
	if byPlatform["instagram"].State != DeliverySkipped {
		t.Fatalf("expected instagram skipped without authentic media, got %s", byPlatform["instagram"].State)
	}
	if byPlatform["threads"].State != DeliveryUncertainTimeout || !byPlatform["threads"].ReconciliationRequired {
		t.Fatalf("expected threads uncertain_timeout requiring reconciliation, got %+v", byPlatform["threads"])
	}
	if byPlatform["x"].State != DeliveryFailedConfirmed {
		t.Fatalf("expected paused x delivery to be blocked/failed_confirmed, got %s", byPlatform["x"].State)
	}

	// 5. Stale publishrecovery lease transitions dispatching delivery conservatively to uncertain_timeout.
	staleFB := &DestinationDelivery{
		ID:           "del-fb-stale",
		WorkspaceID:  "ws-e2e",
		Platform:     "facebook",
		State:        DeliveryDispatching,
		AttemptCount: 1,
		MaxAttempts:  3,
	}
	if err := coord.ReconcileStaleLeaseJob(ctx, staleFB, now.Add(5*time.Minute)); err != nil {
		t.Fatalf("ReconcileStaleLeaseJob failed: %v", err)
	}
	if staleFB.State != DeliveryUncertainTimeout || !staleFB.ReconciliationRequired {
		t.Fatalf("expected stale lease job to hold at uncertain_timeout, got %+v", staleFB)
	}

	// 6. Unpause X and re-run publication: LinkedIn MUST NOT duplicate (idempotency), only X dispatches.
	policy.PausedPlatforms["x"] = false
	retryPlans := []DestinationPlan{
		{Delivery: byPlatform["linkedin"], Caption: draftResp.Variants["linkedin"]},
		{Delivery: byPlatform["x"], Caption: draftResp.Variants["x"]},
	}
	retryRes := coord.ExecutePublication(ctx, policy, approval, retryPlans, now.Add(10*time.Minute))
	if disp.calls["linkedin"] != 1 {
		t.Fatalf("duplicate publish detected on linkedin! expected 1 call, got %d", disp.calls["linkedin"])
	}
	if disp.calls["x"] != 1 {
		t.Fatalf("expected x to dispatch once after unpausing, got %d", disp.calls["x"])
	}
	if retryRes.Deliveries[1].State != DeliveryPublished {
		t.Fatalf("expected x to publish after unpausing, got %s", retryRes.Deliveries[1].State)
	}

	// 7. Only human caller can reconcile Threads uncertain_timeout; MCP caller is rejected.
	gw := NewAgentPublishGateway(nil)
	thDelivery := byPlatform["threads"]
	if err := gw.ReconcileByCaller(CallerMCPAgent, &thDelivery, "threads_remote_77", false); err == nil {
		t.Fatal("expected MCP caller reconciliation to be rejected")
	}
	if err := gw.ReconcileByCaller(CallerHumanWeb, &thDelivery, "threads_remote_77", false); err != nil {
		t.Fatalf("expected human reconciliation to succeed, got %v", err)
	}
	if thDelivery.State != DeliveryPublished || thDelivery.ReconciliationRequired {
		t.Fatalf("expected threads delivery to be reconciled as published, got %+v", thDelivery)
	}
}
