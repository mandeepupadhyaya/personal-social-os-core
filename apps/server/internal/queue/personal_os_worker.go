package queue

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/openpost/backend/internal/services/personalos"
	"github.com/openpost/backend/internal/services/publishrecovery"
)

var workerPersonalOSCoordinators sync.Map // *BackgroundWorker -> *personalos.PipelineCoordinator

// SetPersonalOSCoordinator attaches (or detaches when nil) a Personal Social OS
// PipelineCoordinator to this BackgroundWorker for conservative stale-lease recovery.
func (w *BackgroundWorker) SetPersonalOSCoordinator(coordinator *personalos.PipelineCoordinator) {
	if w == nil {
		return
	}
	if coordinator == nil {
		workerPersonalOSCoordinators.Delete(w)
		return
	}
	workerPersonalOSCoordinators.Store(w, coordinator)
}

// PersonalOSCoordinator returns the PipelineCoordinator attached to this BackgroundWorker, if any.
func (w *BackgroundWorker) PersonalOSCoordinator() *personalos.PipelineCoordinator {
	if w == nil {
		return nil
	}
	val, ok := workerPersonalOSCoordinators.Load(w)
	if !ok {
		return nil
	}
	coord, _ := val.(*personalos.PipelineCoordinator)
	return coord
}

// ReconcileStaleJobsWithPersonalOS delegates stale-lease destination deliveries to
// publishrecovery.RecoverWithPersonalOS so timed-out jobs transition conservatively
// to uncertain_timeout instead of blindly retrying potential duplicates.
func (w *BackgroundWorker) ReconcileStaleJobsWithPersonalOS(
	ctx context.Context,
	deliveries []*personalos.DestinationDelivery,
	cutoff time.Time,
) error {
	coord := w.PersonalOSCoordinator()
	if coord == nil || len(deliveries) == 0 {
		return nil
	}
	return publishrecovery.RecoverWithPersonalOS(ctx, coord, deliveries, cutoff)
}

// ReconcileStaleJobIDsWithPersonalOS maps stale delivery or publication job IDs recovered by
// BackgroundWorker.recoverStaleJobs into conservative uncertain_timeout destination records.
// When coord.Repo is configured, it loads authoritative persisted rows by delivery ID or
// source_publication_id, skips already-published deliveries, preserves real workspace/platform
// metadata, and avoids upserting synthetic blank-UUID stubs into PostgreSQL.
func (w *BackgroundWorker) ReconcileStaleJobIDsWithPersonalOS(
	ctx context.Context,
	jobIDs []string,
	cutoff time.Time,
) error {
	coord := w.PersonalOSCoordinator()
	if coord == nil || len(jobIDs) == 0 {
		return nil
	}

	var errs error
	seen := make(map[string]bool)
	deliveries := make([]*personalos.DestinationDelivery, 0, len(jobIDs))

	for _, rawID := range jobIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}

		if coord.Repo != nil {
			existing, found, err := coord.Repo.GetDestinationDeliveryByID(ctx, id)
			if err != nil {
				errs = errors.Join(errs, err)
				continue
			}
			if found {
				if existing.State == personalos.DeliveryPublished || seen[existing.ID] {
					continue
				}
				seen[existing.ID] = true
				cp := existing
				deliveries = append(deliveries, &cp)
				continue
			}

			byPub, err := coord.Repo.ListDestinationDeliveriesByPublicationID(ctx, id)
			if err != nil {
				errs = errors.Join(errs, err)
				continue
			}
			for _, row := range byPub {
				if row.State == personalos.DeliveryPublished || seen[row.ID] {
					continue
				}
				seen[row.ID] = true
				cp := row
				deliveries = append(deliveries, &cp)
			}
			continue
		}

		// Stateless fallback when coord.Repo == nil (in-memory unit tests).
		if seen[id] {
			continue
		}
		seen[id] = true
		deliveries = append(deliveries, &personalos.DestinationDelivery{
			ID:                  id,
			SourcePublicationID: id,
			Platform:            "unknown",
			IdempotencyKey:      personalos.BuildDestinationIdempotencyKey(id, id, "unknown", "stale_recovery"),
			State:               personalos.DeliveryDispatching,
			MaxAttempts:         3,
		})
	}
	if len(deliveries) == 0 {
		return errs
	}

	errs = errors.Join(errs, publishrecovery.RecoverWithPersonalOS(ctx, coord, deliveries, cutoff))
	if coord.Repo != nil {
		for _, d := range deliveries {
			if strings.TrimSpace(d.WorkspaceID) == "" || strings.TrimSpace(d.DestinationAccountID) == "" {
				continue
			}
			if err := coord.Repo.UpsertDestinationDelivery(ctx, *d); err != nil {
				errs = errors.Join(errs, err)
			}
		}
	}
	return errs
}
