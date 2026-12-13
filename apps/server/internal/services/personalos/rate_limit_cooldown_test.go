package personalos

import (
	"testing"
	"time"
)

func TestParseRetryAfterHeader(t *testing.T) {
	now := time.Date(2026, 12, 13, 6, 0, 0, 0, time.UTC)

	if dur, ok := ParseRetryAfterHeader("120", now); !ok || dur != 120*time.Second {
		t.Fatalf("expected 120s, got %v (ok=%v)", dur, ok)
	}
	if dur, ok := ParseRetryAfterHeader("Sun, 13 Dec 2026 06:05:00 GMT", now); !ok || dur != 5*time.Minute {
		t.Fatalf("expected 5m from HTTP-date, got %v (ok=%v)", dur, ok)
	}
	if _, ok := ParseRetryAfterHeader("invalid-header", now); ok {
		t.Fatal("expected invalid Retry-After header to return ok=false")
	}
	if _, ok := ParseRetryAfterHeader("0", now); ok {
		t.Fatal("expected non-positive Retry-After seconds to return ok=false")
	}
}

func TestRateLimit429CooldownAndPartialSuccessIsolation(t *testing.T) {
	now := time.Date(2026, 12, 13, 6, 0, 0, 0, time.UTC)

	linkedin := DestinationDelivery{
		ID:                   "del-li",
		WorkspaceID:          "ws-1",
		SourcePublicationID:  "pub-1",
		DestinationAccountID: "acct-li",
		Platform:             "linkedin",
		IdempotencyKey:       BuildDestinationIdempotencyKey("pub-1", "acct-li", "linkedin", "slot-1"),
		State:                DeliveryDispatching,
		MaxAttempts:          3,
	}
	xDelivery := DestinationDelivery{
		ID:                   "del-x",
		WorkspaceID:          "ws-1",
		SourcePublicationID:  "pub-1",
		DestinationAccountID: "acct-x",
		Platform:             "x",
		IdempotencyKey:       BuildDestinationIdempotencyKey("pub-1", "acct-x", "x", "slot-1"),
		State:                DeliveryDispatching,
		MaxAttempts:          3,
	}
	threads := DestinationDelivery{
		ID:                   "del-th",
		WorkspaceID:          "ws-1",
		SourcePublicationID:  "pub-1",
		DestinationAccountID: "acct-th",
		Platform:             "threads",
		IdempotencyKey:       BuildDestinationIdempotencyKey("pub-1", "acct-th", "threads", "slot-1"),
		State:                DeliveryDispatching,
		MaxAttempts:          3,
	}

	// LinkedIn publishes cleanly; X hits HTTP 429 with Retry-After: 600; Threads times out uncertainly.
	RecordDispatchOutcome(&linkedin, DispatchOutcome{
		ConfirmedPublished: true,
		ExternalPostID:     "urn:li:share:12345",
	}, now)

	retryDur, ok := ParseRetryAfterHeader("600", now)
	if !ok {
		t.Fatal("expected Retry-After: 600 to parse")
	}
	RecordDispatchOutcome(&xDelivery, DispatchOutcome{
		ConfirmedFailure: true,
		RateLimited:      true,
		RetryAfter:       retryDur,
		ErrorCode:        "RATE_LIMIT_429",
		ErrorMessage:     "HTTP 429 rate limited",
	}, now)

	RecordDispatchOutcome(&threads, DispatchOutcome{
		UncertainTimeout: true,
		ErrorCode:        "GATEWAY_TIMEOUT",
		ErrorMessage:     "timed out awaiting upstream response",
	}, now)

	// Aggregate outcome reflects partial success without re-sending LinkedIn or auto-retrying Threads.
	agg := SummarizeSourcePublication([]DestinationDelivery{linkedin, xDelivery, threads})
	if agg != AggregatePartialSuccess {
		t.Fatalf("expected AggregatePartialSuccess, got %s", agg)
	}
	if linkedin.State != DeliveryPublished || PrepareSafeRetryAt(&linkedin, now.Add(time.Hour)) == nil {
		t.Fatal("published sibling destination must never be retried")
	}
	if threads.State != DeliveryUncertainTimeout || PrepareSafeRetryAt(&threads, now.Add(time.Hour)) == nil {
		t.Fatal("uncertain_timeout sibling destination must never auto-retry")
	}

	// X is deferred during cooldown and becomes retryable strictly after cooldown expires.
	if !IsRateLimitCooldownActive(xDelivery, now.Add(5*time.Minute)) {
		t.Fatal("expected X 429 cooldown to be active at +5m")
	}
	if err := PrepareSafeRetryAt(&xDelivery, now.Add(5*time.Minute)); err == nil {
		t.Fatal("expected retry during active 429 cooldown to be blocked")
	}
	if IsRateLimitCooldownActive(xDelivery, now.Add(10*time.Minute)) {
		t.Fatal("expected X 429 cooldown to have expired at +10m")
	}
	if err := PrepareSafeRetryAt(&xDelivery, now.Add(10*time.Minute)); err != nil {
		t.Fatalf("expected post-cooldown retry of confirmed 429 failure to succeed, got err=%v", err)
	}
	if xDelivery.State != DeliveryScheduled {
		t.Fatalf("expected X delivery to transition to scheduled after cooldown, got %s", xDelivery.State)
	}
}

func TestEvaluateCadenceSlotWithCooldown_IsolatesRateLimitedPlatform(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC) // Monday 10:00 UTC
	cooldown := now.Add(45 * time.Minute)

	xRule := PlatformCadenceRule{
		Platform:             "x",
		Enabled:              true,
		MaxPostsPerWeek:      5,
		MinHoursBetweenPosts: 2,
		AllowedWeekdays:      []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday},
		PreferredStartHour:   8,
		PreferredEndHour:     20,
		Timezone:             "UTC",
	}
	liRule := xRule
	liRule.Platform = "linkedin"

	xEval := EvaluateCadenceSlotWithCooldown(xRule, now, nil, true, &cooldown)
	if xEval.Decision != SlotScheduled || xEval.RecommendedTime == nil || xEval.RecommendedTime.Before(cooldown) {
		t.Fatalf("expected X slot to be deferred at/after cooldown %v, got %+v", cooldown, xEval)
	}

	liEval := EvaluateCadenceSlotWithCooldown(liRule, now, nil, true, nil)
	if liEval.Decision != SlotScheduled || liEval.RecommendedTime == nil || !liEval.RecommendedTime.Equal(now) {
		t.Fatalf("expected sibling LinkedIn slot to schedule immediately at %v, got %+v", now, liEval)
	}
}
