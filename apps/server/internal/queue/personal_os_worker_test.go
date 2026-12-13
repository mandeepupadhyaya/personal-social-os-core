package queue

import (
	"context"
	"testing"
	"time"

	"github.com/openpost/backend/internal/services/personalos"
)

func TestPersonalOSWorker_CoordinatorAndStaleRecovery(t *testing.T) {
	ctx := context.Background()
	cutoff := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	w := &BackgroundWorker{}
	if w.PersonalOSCoordinator() != nil {
		t.Fatal("expected nil PersonalOSCoordinator by default on BackgroundWorker")
	}

	stale := &personalos.DestinationDelivery{
		ID:                  "del-worker-stale-1",
		WorkspaceID:         "ws-worker",
		SourcePublicationID: "pub-worker-1",
		Platform:            "threads",
		State:               personalos.DeliveryDispatching,
	}

	// Without coordinator attached, reconciliation is a safe no-op.
	if err := w.ReconcileStaleJobsWithPersonalOS(ctx, []*personalos.DestinationDelivery{stale}, cutoff); err != nil {
		t.Fatalf("expected nil error when coordinator is unset, got %v", err)
	}
	if stale.State != personalos.DeliveryDispatching {
		t.Fatalf("expected delivery state unchanged when coordinator unset, got %s", stale.State)
	}

	dryCh := &personalos.DryRunNotificationChannel{ChannelName: "in_app"}
	notifier := &personalos.SecretRedactingNotifier{
		Channels: []personalos.NotificationChannel{dryCh},
	}
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, notifier)
	w.SetPersonalOSCoordinator(coord)
	if w.PersonalOSCoordinator() != coord {
		t.Fatal("expected SetPersonalOSCoordinator to attach coordinator to BackgroundWorker")
	}

	if err := w.ReconcileStaleJobsWithPersonalOS(ctx, []*personalos.DestinationDelivery{stale}, cutoff); err != nil {
		t.Fatalf("ReconcileStaleJobsWithPersonalOS failed: %v", err)
	}
	if stale.State != personalos.DeliveryUncertainTimeout || !stale.ReconciliationRequired || stale.LastErrorCode != "LEASE_EXPIRED_STALE_JOB" {
		t.Fatalf("expected stale delivery to transition conservatively to uncertain_timeout, got %+v", stale)
	}
	if len(dryCh.Captured) != 1 || dryCh.Captured[0].EventType != personalos.NotifyReconciliationNeed || !dryCh.Captured[0].Urgent {
		t.Fatalf("expected 1 urgent reconciliation notification, got %+v", dryCh.Captured)
	}

	w.SetPersonalOSCoordinator(nil)
	if w.PersonalOSCoordinator() != nil {
		t.Fatal("expected SetPersonalOSCoordinator(nil) to detach coordinator")
	}
}

func TestPersonalOSWorker_ReconcileStaleJobIDsWithPersonalOS(t *testing.T) {
	ctx := context.Background()
	cutoff := time.Date(2026, 12, 13, 5, 5, 0, 0, time.UTC)

	w := &BackgroundWorker{}
	// Safe no-op when coordinator is nil or jobIDs is empty.
	if err := w.ReconcileStaleJobIDsWithPersonalOS(ctx, []string{"job-1"}, cutoff); err != nil {
		t.Fatalf("expected nil error when coordinator unset, got %v", err)
	}

	dryCh := &personalos.DryRunNotificationChannel{ChannelName: "in_app"}
	notifier := &personalos.SecretRedactingNotifier{
		Channels: []personalos.NotificationChannel{dryCh},
	}
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, notifier)
	w.SetPersonalOSCoordinator(coord)

	if err := w.ReconcileStaleJobIDsWithPersonalOS(ctx, nil, cutoff); err != nil {
		t.Fatalf("expected nil error on empty jobIDs, got %v", err)
	}
	if len(dryCh.Captured) != 0 {
		t.Fatalf("expected 0 notifications for empty jobIDs, got %d", len(dryCh.Captured))
	}

	if err := w.ReconcileStaleJobIDsWithPersonalOS(ctx, []string{"job-stale-1", "job-stale-2"}, cutoff); err != nil {
		t.Fatalf("ReconcileStaleJobIDsWithPersonalOS failed: %v", err)
	}
	if len(dryCh.Captured) != 2 {
		t.Fatalf("expected 2 urgent reconciliation notifications for 2 stale job IDs, got %d", len(dryCh.Captured))
	}
	for _, msg := range dryCh.Captured {
		if msg.EventType != personalos.NotifyReconciliationNeed || !msg.Urgent {
			t.Fatalf("unexpected notification payload: %+v", msg)
		}
	}
}
