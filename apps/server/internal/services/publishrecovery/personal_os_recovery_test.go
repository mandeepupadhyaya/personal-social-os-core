package publishrecovery

import (
	"context"
	"testing"
	"time"

	"github.com/openpost/backend/internal/services/personalos"
)

func TestPersonalOSRecovery_StaleLeaseToUncertainTimeout(t *testing.T) {
	ctx := context.Background()
	cutoff := time.Date(2026, 12, 13, 4, 30, 0, 0, time.UTC)

	// Nil coordinator is a safe no-op.
	if err := RecoverWithPersonalOS(ctx, nil, nil, cutoff); err != nil {
		t.Fatalf("expected nil coordinator recovery to return nil, got %v", err)
	}

	dryCh := &personalos.DryRunNotificationChannel{ChannelName: "in_app"}
	notifier := &personalos.SecretRedactingNotifier{
		Channels: []personalos.NotificationChannel{dryCh},
	}
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, notifier)

	d1 := &personalos.DestinationDelivery{
		ID:                  "del-stale-threads",
		WorkspaceID:         "ws-rec",
		SourcePublicationID: "pub-rec-1",
		Platform:            "threads",
		State:               personalos.DeliveryDispatching,
	}
	d2 := &personalos.DestinationDelivery{
		ID:                  "del-stale-linkedin",
		WorkspaceID:         "ws-rec",
		SourcePublicationID: "pub-rec-1",
		Platform:            "linkedin",
		State:               personalos.DeliveryDispatching,
	}

	if err := RecoverWithPersonalOS(ctx, coord, []*personalos.DestinationDelivery{d1, d2}, cutoff); err != nil {
		t.Fatalf("RecoverWithPersonalOS failed: %v", err)
	}

	for _, d := range []*personalos.DestinationDelivery{d1, d2} {
		if d.State != personalos.DeliveryUncertainTimeout {
			t.Fatalf("expected %s to transition conservatively to uncertain_timeout, got %s", d.ID, d.State)
		}
		if !d.ReconciliationRequired {
			t.Fatalf("expected %s to require human reconciliation", d.ID)
		}
		if d.LastErrorCode != "LEASE_EXPIRED_STALE_JOB" {
			t.Fatalf("expected LEASE_EXPIRED_STALE_JOB on %s, got %q", d.ID, d.LastErrorCode)
		}
	}

	if len(dryCh.Captured) != 2 {
		t.Fatalf("expected 2 urgent reconciliation notifications, got %d", len(dryCh.Captured))
	}
	for _, msg := range dryCh.Captured {
		if msg.EventType != personalos.NotifyReconciliationNeed || !msg.Urgent {
			t.Fatalf("unexpected recovery notification: %+v", msg)
		}
	}

	// Nil delivery entry returns an error via errors.Join without panicking.
	if err := RecoverWithPersonalOS(ctx, coord, []*personalos.DestinationDelivery{nil}, cutoff); err == nil {
		t.Fatal("expected error when recovering a nil delivery entry")
	}
}
