package publisher

import (
	"context"
	"strings"
	"testing"

	"github.com/openpost/backend/internal/services/personalos"
)

func TestPersonalOSPublisherHook_CoordinatorWiringAndSandbox(t *testing.T) {
	svc := &Service{}
	if svc.personalOS != nil {
		t.Fatal("expected personalOS coordinator to be nil by default")
	}

	coord := personalos.NewPipelineCoordinator(
		personalos.PipelineConfig{
			SandboxMode: true,
			DisabledPlatforms: map[string]bool{
				"instagram": true,
			},
		},
		nil,
		nil,
	)
	svc.SetPersonalOSCoordinator(coord)
	if svc.personalOS != coord {
		t.Fatal("expected SetPersonalOSCoordinator to attach coordinator to publisher.Service")
	}
	if !svc.personalOS.Config.DisabledPlatforms["instagram"] {
		t.Fatal("expected instagram to be marked disabled in coordinator config")
	}
	if svc.personalOS.Config.DisabledPlatforms["linkedin"] {
		t.Fatal("expected linkedin to remain enabled in coordinator config")
	}

	delivery := personalos.DestinationDelivery{
		WorkspaceID:          "ws-pub-hook",
		SourcePublicationID:  "pub-hook-1",
		DestinationAccountID: "acct-li-1",
		Platform:             "linkedin",
		IdempotencyKey:       personalos.BuildDestinationIdempotencyKey("pub-hook-1", "acct-li-1", "linkedin", "live"),
	}
	outcome := svc.personalOS.Sandbox.Dispatch(context.Background(), delivery)
	if !outcome.ConfirmedPublished || !strings.HasPrefix(outcome.ExternalPostID, "sandbox_") {
		t.Fatalf("expected sandbox coordinator hook to dispatch with sandbox_ prefix, got %+v", outcome)
	}
	if len(svc.personalOS.Sandbox.RecordedDeliveries) != 1 {
		t.Fatalf("expected 1 recorded sandbox dispatch, got %d", len(svc.personalOS.Sandbox.RecordedDeliveries))
	}

	svc.SetPersonalOSCoordinator(nil)
	if svc.personalOS != nil {
		t.Fatal("expected SetPersonalOSCoordinator(nil) to detach coordinator")
	}
}

func TestPersonalOSPublisherHook_LivePreflightAndApproval(t *testing.T) {
	ctx := context.Background()
	svc := &Service{}
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: false}, nil, nil)
	svc.SetPersonalOSCoordinator(coord)

	// 1. Live mode blocks Instagram without authentic media.
	allowed, pre, err := svc.EvaluatePersonalOSLiveRendition(ctx, "ws-live", "pub-1", "instagram", "No photo", nil, nil)
	if err != nil || allowed || !pre.RecommendSkip {
		t.Fatalf("expected Instagram without media to be blocked with RecommendSkip, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}

	// 2. Live mode blocks synthetic AI media.
	synthetic := []personalos.OriginalMediaAsset{{
		MediaID:          "m-ai",
		WorkspaceID:      "ws-live",
		Provenance:       personalos.ProvenanceAIGenerated,
		IsImmutable:      true,
		OriginalFilename: "fake.png",
		MimeType:         "image/png",
	}}
	allowed, pre, err = svc.EvaluatePersonalOSLiveRendition(ctx, "ws-live", "pub-1", "instagram", "Synthetic", synthetic, nil)
	if err != nil || allowed || pre.Passed {
		t.Fatalf("expected synthetic media to be blocked in live preflight, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}

	// 3. Live mode blocks pending_approval publications.
	pending := personalos.NewPublicationApproval("ws-live", "pub-1", personalos.DefaultWorkspacePolicy("ws-live"))
	allowed, _, err = svc.EvaluatePersonalOSLiveRendition(ctx, "ws-live", "pub-1", "linkedin", "Authentic update", nil, &pending)
	if allowed || err == nil {
		t.Fatalf("expected pending_approval to block live dispatch, got allowed=%v err=%v", allowed, err)
	}

	// 4. Live mode passes Instagram with authentic user_original media + approved publication.
	authentic := []personalos.OriginalMediaAsset{{
		MediaID:          "m-real",
		WorkspaceID:      "ws-live",
		ContentSHA256:    strings.Repeat("a", 64),
		Provenance:       personalos.ProvenanceUserOriginal,
		IsImmutable:      true,
		OriginalFilename: "sunrise.jpg",
		MimeType:         "image/jpeg",
	}}
	approved := pending
	approved.State = personalos.ApprovalApproved
	allowed, pre, err = svc.EvaluatePersonalOSLiveRendition(ctx, "ws-live", "pub-1", "instagram", "Sunrise in Assam", authentic, &approved)
	if err != nil || !allowed || !pre.Passed {
		t.Fatalf("expected authentic Instagram + approved post to pass live hook, got allowed=%v pre=%+v err=%v", allowed, pre, err)
	}

	// 5. Skipped and rejected approval states are always blocked from live dispatch.
	skipped := pending
	skipped.State = personalos.ApprovalSkipped
	allowed, _, err = svc.EvaluatePersonalOSLiveRendition(ctx, "ws-live", "pub-2", "linkedin", "Note", nil, &skipped)
	if allowed || err == nil {
		t.Fatalf("expected skipped approval state to block live dispatch, got allowed=%v err=%v", allowed, err)
	}

	rejected := pending
	rejected.State = personalos.ApprovalRejected
	allowed, _, err = svc.EvaluatePersonalOSLiveRendition(ctx, "ws-live", "pub-3", "linkedin", "Note", nil, &rejected)
	if allowed || err == nil {
		t.Fatalf("expected rejected approval state to block live dispatch, got allowed=%v err=%v", allowed, err)
	}
}
