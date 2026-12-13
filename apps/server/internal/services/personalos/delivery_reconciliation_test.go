package personalos

import (
	"testing"
	"time"
)

func TestDeliveryReconciliation_PartialSuccessAndRetryOnlyConfirmedFailures(t *testing.T) {
	now := time.Date(2026, 12, 13, 1, 30, 0, 0, time.UTC)

	dX := DestinationDelivery{
		ID:                   "del-x",
		SourcePublicationID:  "src-1",
		DestinationAccountID: "acc-x",
		Platform:             "x",
		IdempotencyKey:       BuildDestinationIdempotencyKey("src-1", "acc-x", "x", "2026-12-13T01:30Z"),
		State:                DeliveryDispatching,
		MaxAttempts:          3,
	}
	dIG := DestinationDelivery{
		ID:                   "del-ig",
		SourcePublicationID:  "src-1",
		DestinationAccountID: "acc-ig",
		Platform:             "instagram",
		IdempotencyKey:       BuildDestinationIdempotencyKey("src-1", "acc-ig", "instagram", "2026-12-13T01:30Z"),
		State:                DeliveryDispatching,
		MaxAttempts:          3,
	}

	// X publishes cleanly; Instagram hits a confirmed pre-publish error
	RecordDispatchOutcome(&dX, DispatchOutcome{ConfirmedPublished: true, ExternalPostID: "x_991"}, now)
	RecordDispatchOutcome(&dIG, DispatchOutcome{ConfirmedFailure: true, ErrorCode: "RATE_LIMIT", ErrorMessage: "429"}, now)

	if agg := SummarizeSourcePublication([]DestinationDelivery{dX, dIG}); agg != AggregatePartialSuccess {
		t.Fatalf("expected partial_success, got %s", agg)
	}
	if dIG.NextRetryAt == nil {
		t.Fatalf("expected exponential backoff NextRetryAt for confirmed failure")
	}

	// Retry only the confirmed failed destination; published X stays untouched
	if err := PrepareSafeRetry(&dIG); err != nil {
		t.Fatalf("expected safe retry on confirmed failure, got %v", err)
	}
	if dIG.State != DeliveryScheduled {
		t.Fatalf("expected scheduled after PrepareSafeRetry, got %s", dIG.State)
	}
	if err := PrepareSafeRetry(&dX); err == nil {
		t.Fatalf("expected retry on already-published destination to fail")
	}
}

func TestDeliveryReconciliation_ConservativeTimeoutBlocksAutoRetryUntilReconciled(t *testing.T) {
	now := time.Date(2026, 12, 13, 1, 30, 0, 0, time.UTC)
	d := DestinationDelivery{
		ID:          "del-th",
		Platform:    "threads",
		State:       DeliveryDispatching,
		MaxAttempts: 3,
	}

	RecordDispatchOutcome(&d, DispatchOutcome{
		UncertainTimeout: true,
		ErrorCode:        "CONTEXT_DEADLINE_EXCEEDED",
		ErrorMessage:     "upstream timed out after request send",
	}, now)

	if d.State != DeliveryUncertainTimeout || !d.ReconciliationRequired || d.NextRetryAt != nil {
		t.Fatalf("expected uncertain_timeout with reconciliation required and no auto-retry, got %+v", d)
	}
	if err := PrepareSafeRetry(&d); err == nil {
		t.Fatalf("expected PrepareSafeRetry to refuse uncertain_timeout")
	}

	// Reconcile conservatively as skipped (or confirmed external_post_id)
	if err := ReconcileUncertainDelivery(&d, "", true); err != nil {
		t.Fatalf("unexpected reconcile error: %v", err)
	}
	if d.State != DeliverySkipped || d.ReconciliationRequired {
		t.Fatalf("expected reconciled skipped state, got %+v", d)
	}
}

func TestIdempotencyKey_DeterministicPerDestination(t *testing.T) {
	k1 := BuildDestinationIdempotencyKey("src-1", "acc-x", "x", "slot-1")
	k2 := BuildDestinationIdempotencyKey("src-1", "acc-x", "x", "slot-1")
	k3 := BuildDestinationIdempotencyKey("src-1", "acc-th", "threads", "slot-1")
	if k1 != k2 {
		t.Fatalf("expected identical idempotency keys, got %s vs %s", k1, k2)
	}
	if k1 == k3 {
		t.Fatalf("expected distinct keys across destinations")
	}
}
