package personalos

import (
	"context"
	"strings"
	"testing"
	"time"
)

type spyChannel struct {
	name     string
	messages []NotificationMessage
}

func (s *spyChannel) Name() string { return s.name }
func (s *spyChannel) Send(_ context.Context, msg NotificationMessage) error {
	s.messages = append(s.messages, msg)
	return nil
}

type spyLiveDispatcher struct {
	calls     int
	outcomes  map[string]DispatchOutcome
	callOrder []string
}

func (s *spyLiveDispatcher) Dispatch(_ context.Context, d DestinationDelivery) DispatchOutcome {
	s.calls++
	s.callOrder = append(s.callOrder, d.Platform)
	if out, ok := s.outcomes[d.Platform]; ok {
		return out
	}
	return DispatchOutcome{ConfirmedPublished: true, ExternalPostID: "live_" + d.Platform}
}

// 1. Secret-redaction + quiet hours test
func TestNotifier_SecretRedactionAndQuietHours(t *testing.T) {
	ch := &spyChannel{name: "in_app"}
	notifier := &SecretRedactingNotifier{
		Channels: []NotificationChannel{ch},
		QuietHours: QuietHoursConfig{
			Enabled:   true,
			StartHour: 22,
			EndHour:   8,
			Timezone:  "UTC",
		},
	}

	// Non-urgent during quiet hours (23:30 UTC) must be suppressed
	_, suppressed, _ := notifier.Dispatch(context.Background(), NotificationMessage{
		WorkspaceID: "ws-1",
		EventType:   NotifyApprovalRequested,
		Title:       "Approval requested",
		Body:        "Review post",
		Urgent:      false,
		OccurredAt:  time.Date(2026, 12, 13, 23, 30, 0, 0, time.UTC),
	})
	if !suppressed || len(ch.messages) != 0 {
		t.Fatalf("expected non-urgent message to be suppressed during quiet hours")
	}

	// Urgent failure with leaked secrets must dispatch AND scrub every secret
	leakedBody := "Auth failed with AIzaSyD-1234567890abcdefghijklmno and Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig and api_key=supersecret99"
	sent, suppressed, errs := notifier.Dispatch(context.Background(), NotificationMessage{
		WorkspaceID: "ws-1",
		EventType:   NotifyDeliveryFailed,
		Title:       "Error oauth_token=tok_live_998877",
		Body:        leakedBody,
		Urgent:      true,
		OccurredAt:  time.Date(2026, 12, 13, 23, 35, 0, 0, time.UTC),
	})
	if suppressed || sent != 1 || len(errs) != 0 {
		t.Fatalf("expected 1 urgent dispatch, got sent=%d suppressed=%v errs=%v", sent, suppressed, errs)
	}
	got := ch.messages[0]
	for _, secret := range []string{"AIzaSyD", "eyJhbGci", "supersecret99", "tok_live_998877"} {
		if strings.Contains(got.Body, secret) || strings.Contains(got.Title, secret) {
			t.Fatalf("secret %q leaked into notification: title=%q body=%q", secret, got.Title, got.Body)
		}
	}
	if !strings.Contains(got.Body, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] placeholder in body, got %q", got.Body)
	}
}

// 2. Sandbox zero-external-call test
func TestPipeline_SandboxZeroExternalCall(t *testing.T) {
	liveSpy := &spyLiveDispatcher{}
	coord := NewPipelineCoordinator(PipelineConfig{SandboxMode: true}, liveSpy, nil)

	policy := DefaultWorkspacePolicy("ws-1")
	approval := NewPublicationApproval("ws-1", "pub-sandbox", policy)
	_ = approval.Approve("user-mandeep", "approved for sandbox")

	res := coord.ExecutePublication(context.Background(), policy, approval, []DestinationPlan{{
		Delivery: DestinationDelivery{
			ID:             "del-x",
			Platform:       "x",
			IdempotencyKey: BuildDestinationIdempotencyKey("pub-sandbox", "acc-x", "x", "slot-1"),
			MaxAttempts:    3,
		},
		Caption: "Testing sandbox zero-external-call mode.",
	}}, time.Now().UTC())

	if liveSpy.calls != 0 {
		t.Fatalf("expected 0 external live calls in sandbox mode, got %d", liveSpy.calls)
	}
	if len(coord.Sandbox.RecordedDeliveries) != 1 {
		t.Fatalf("expected 1 sandbox delivery recorded, got %d", len(coord.Sandbox.RecordedDeliveries))
	}
	if res.Aggregate != AggregateAllPublished || !strings.HasPrefix(res.Deliveries[0].ExternalPostID, "sandbox_") {
		t.Fatalf("expected sandbox published outcome, got %+v", res)
	}
}

// 3. Partial-retry-no-duplicate test
func TestPipeline_PartialRetryNoDuplicate(t *testing.T) {
	now := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)
	liveSpy := &spyLiveDispatcher{
		outcomes: map[string]DispatchOutcome{
			"x":       {ConfirmedPublished: true, ExternalPostID: "x_post_101"},
			"threads": {ConfirmedFailure: true, ErrorCode: "TEMPORARY_503", ErrorMessage: "upstream 503"},
		},
	}
	coord := NewPipelineCoordinator(PipelineConfig{SandboxMode: false}, liveSpy, nil)

	policy := DefaultWorkspacePolicy("ws-1")
	approval := NewPublicationApproval("ws-1", "pub-partial", policy)
	_ = approval.Approve("user-mandeep", "approved")

	plans := []DestinationPlan{
		{
			Delivery: DestinationDelivery{
				ID:             "del-x",
				Platform:       "x",
				IdempotencyKey: BuildDestinationIdempotencyKey("pub-partial", "acc-x", "x", "slot-1"),
				MaxAttempts:    3,
			},
			Caption: "X caption",
		},
		{
			Delivery: DestinationDelivery{
				ID:             "del-th",
				Platform:       "threads",
				IdempotencyKey: BuildDestinationIdempotencyKey("pub-partial", "acc-th", "threads", "slot-1"),
				MaxAttempts:    3,
			},
			Caption: "Threads caption",
		},
	}

	// Run 1: X succeeds, Threads fails -> partial_success
	first := coord.ExecutePublication(context.Background(), policy, approval, plans, now)
	if first.Aggregate != AggregatePartialSuccess {
		t.Fatalf("expected partial_success on first run, got %s", first.Aggregate)
	}
	if liveSpy.calls != 2 {
		t.Fatalf("expected 2 initial calls, got %d", liveSpy.calls)
	}

	// Prepare safe retry on Threads only; now Threads succeeds
	if err := PrepareSafeRetry(&first.Deliveries[1]); err != nil {
		t.Fatalf("expected safe retry on confirmed Threads failure: %v", err)
	}
	liveSpy.outcomes["threads"] = DispatchOutcome{ConfirmedPublished: true, ExternalPostID: "th_post_202"}

	retryPlans := []DestinationPlan{
		{Delivery: first.Deliveries[0], Caption: "X caption"},
		{Delivery: first.Deliveries[1], Caption: "Threads caption"},
	}
	second := coord.ExecutePublication(context.Background(), policy, approval, retryPlans, now.Add(5*time.Minute))
	if second.Aggregate != AggregateAllPublished {
		t.Fatalf("expected all_published after partial retry, got %s", second.Aggregate)
	}
	// Critical assertion: X was NOT called a second time (total calls == 3, not 4)
	if liveSpy.calls != 3 {
		t.Fatalf("expected 3 total live calls (no duplicate send to X), got %d (%v)", liveSpy.calls, liveSpy.callOrder)
	}
}

// 4. Disabled-platform blocking test
func TestPipeline_DisabledPlatformBlocking(t *testing.T) {
	liveSpy := &spyLiveDispatcher{}
	coord := NewPipelineCoordinator(PipelineConfig{
		SandboxMode:       false,
		DisabledPlatforms: map[string]bool{"linkedin": true},
	}, liveSpy, nil)

	policy := DefaultWorkspacePolicy("ws-1")
	approval := NewPublicationApproval("ws-1", "pub-dis", policy)
	_ = approval.Approve("user-mandeep", "approved")

	res := coord.ExecutePublication(context.Background(), policy, approval, []DestinationPlan{{
		Delivery: DestinationDelivery{
			ID:             "del-li",
			Platform:       "linkedin",
			IdempotencyKey: BuildDestinationIdempotencyKey("pub-dis", "acc-li", "linkedin", "slot-1"),
			MaxAttempts:    3,
		},
		Caption: "Should never send to disabled LinkedIn",
	}}, time.Now().UTC())

	if liveSpy.calls != 0 {
		t.Fatalf("expected 0 live calls for disabled platform, got %d", liveSpy.calls)
	}
	if res.Deliveries[0].State != DeliverySkipped || res.Deliveries[0].LastErrorCode != "PLATFORM_DISABLED" {
		t.Fatalf("expected PLATFORM_DISABLED skip, got %+v", res.Deliveries[0])
	}
}

// 5. Cadence evaluator & skipped-slot discipline test
func TestCadenceEvaluator_PreferredWindowsAndSkippedSlots(t *testing.T) {
	rule := PlatformCadenceRule{
		Platform:             "instagram",
		Enabled:              true,
		MaxPostsPerWeek:      2,
		MinHoursBetweenPosts: 24,
		AllowedWeekdays:      []time.Weekday{time.Tuesday, time.Thursday, time.Sunday},
		PreferredStartHour:   18,
		PreferredEndHour:     21,
		Timezone:             "UTC",
	}

	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC) // Sunday 10:00 UTC

	// No qualifying content -> valid skipped slot
	noContent := EvaluateCadenceSlot(rule, now, nil, false)
	if noContent.Decision != SlotSkipped {
		t.Fatalf("expected SlotSkipped when no qualifying content, got %+v", noContent)
	}

	// Qualifying content -> aligned to Sunday 18:00 UTC window
	scheduled := EvaluateCadenceSlot(rule, now, nil, true)
	if scheduled.Decision != SlotScheduled || scheduled.RecommendedTime == nil || scheduled.RecommendedTime.Hour() != 18 {
		t.Fatalf("expected Sunday 18:00 slot, got %+v", scheduled)
	}

	// Weekly cap reached (2 posts in last 7 days) -> valid skipped slot
	capped := EvaluateCadenceSlot(rule, now, []time.Time{now.Add(-48 * time.Hour), now.Add(-24 * time.Hour)}, true)
	if capped.Decision != SlotSkipped {
		t.Fatalf("expected SlotSkipped when weekly cap reached, got %+v", capped)
	}
}

// 6. Provider health check & secret redaction test
func TestProviderHealth_FivePlatformsAndRedaction(t *testing.T) {
	now := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)
	soon := now.Add(12 * time.Hour)
	reports := EvaluateProviderHealth([]AccountConnectionSnapshot{
		{Platform: "instagram", Enabled: true, Connected: true},
		{Platform: "x", Enabled: true, Connected: true, TokenExpiresAt: &soon},
		{Platform: "linkedin", Enabled: true, Paused: true, Connected: true},
		{Platform: "facebook", Enabled: false, Connected: true},
		{Platform: "threads", Enabled: true, Connected: true, LastErrorReason: "401 Bearer secret_tok_999"},
	}, now)

	if reports[0].Status != HealthOK || reports[1].Status != HealthTokenExpiring ||
		reports[2].Status != HealthPaused || reports[3].Status != HealthDisabled ||
		reports[4].Status != HealthDegraded {
		t.Fatalf("unexpected health statuses: %+v", reports)
	}
	if strings.Contains(reports[4].Detail, "secret_tok_999") {
		t.Fatalf("token leaked in provider health report: %q", reports[4].Detail)
	}
}
