package personalos

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// PipelineConfig controls live vs sandbox execution and notification fan-out.
type PipelineConfig struct {
	SandboxMode      bool
	DisabledPlatforms map[string]bool
}

// DestinationPlan describes one destination variant inside a multi-platform publication job.
type DestinationPlan struct {
	Delivery DestinationDelivery
	Caption  string
	Media    []OriginalMediaAsset
}

// PipelineResult captures per-destination outcomes and the aggregate source-post status.
type PipelineResult struct {
	Deliveries       []DestinationDelivery
	Aggregate        AggregateOutcome
	BlockedByPreflight map[string][]string
}

// PipelineCoordinator wires personalos guardrails into OpenPost's:
// - internal/services/publisher.Service.HandlePublishPublicationJob
// - internal/services/publishrecovery.Recover
// - internal/queue/worker.go
type PipelineCoordinator struct {
	Config        PipelineConfig
	LiveDispatch  ProviderDispatcher
	Sandbox       *SandboxDispatcher
	Notifier      *SecretRedactingNotifier
	DeliveredKeys map[string]string // idempotency_key -> external_post_id
	Repo          *Repository
	AI            any
}

func NewPipelineCoordinator(cfg PipelineConfig, live ProviderDispatcher, notifier *SecretRedactingNotifier) *PipelineCoordinator {
	return &PipelineCoordinator{
		Config:        cfg,
		LiveDispatch:  live,
		Sandbox:       &SandboxDispatcher{},
		Notifier:      notifier,
		DeliveredKeys: make(map[string]string),
	}
}

// ExecutePublication enforces disabled-platform blocking, workspace/platform pause (0072/0073),
// mandatory human approval (0074), authentic-media preflight (0075), sandbox zero-external-call,
// idempotency deduplication, and independent destination partial-success tracking (0076).
func (p *PipelineCoordinator) ExecutePublication(
	ctx context.Context,
	policy WorkspacePolicy,
	approval PublicationApproval,
	plans []DestinationPlan,
	now time.Time,
) PipelineResult {
	out := PipelineResult{
		Deliveries:         make([]DestinationDelivery, 0, len(plans)),
		BlockedByPreflight: make(map[string][]string),
	}

	for _, plan := range plans {
		d := plan.Delivery

		// 1. Disabled-platform blocking
		if p.Config.DisabledPlatforms != nil && p.Config.DisabledPlatforms[d.Platform] {
			d.State = DeliverySkipped
			d.LastErrorCode = "PLATFORM_DISABLED"
			d.LastErrorMessage = fmt.Sprintf("platform %s is disabled in personal workspace rules", d.Platform)
			out.BlockedByPreflight[d.Platform] = []string{d.LastErrorMessage}
			out.Deliveries = append(out.Deliveries, d)
			continue
		}

		// 2. Skip already-published or already-delivered idempotency keys (no duplicates on partial retry)
		if d.State == DeliveryPublished {
			out.Deliveries = append(out.Deliveries, d)
			continue
		}
		if existingExtID, exists := p.DeliveredKeys[d.IdempotencyKey]; exists && d.IdempotencyKey != "" {
			d.State = DeliveryPublished
			d.ExternalPostID = existingExtID
			out.Deliveries = append(out.Deliveries, d)
			continue
		}

		// 3. Approval & 0072/0073 pause gate
		if err := EnsureDispatchAllowed(policy, d.Platform, approval); err != nil {
			d.State = DeliveryFailedConfirmed
			d.LastErrorCode = "APPROVAL_OR_PAUSE_BLOCKED"
			d.LastErrorMessage = err.Error()
			out.BlockedByPreflight[d.Platform] = []string{err.Error()}
			out.Deliveries = append(out.Deliveries, d)
			continue
		}

		// 4. Authentic-media & capability preflight (Instagram no-media block, no synthetic images)
		pre := RunMediaPreflight(PreflightRequest{
			Platform: d.Platform,
			Caption:  plan.Caption,
			Media:    plan.Media,
			Policy:   policy,
		})
		if !pre.Passed {
			if pre.RecommendSkip {
				d.State = DeliverySkipped
			} else {
				d.State = DeliveryFailedConfirmed
			}
			d.LastErrorCode = "PREFLIGHT_BLOCKED"
			d.LastErrorMessage = fmt.Sprintf("%v", pre.BlockingReasons)
			out.BlockedByPreflight[d.Platform] = pre.BlockingReasons
			out.Deliveries = append(out.Deliveries, d)
			continue
		}

		// 5. Dispatch (Sandbox guarantees zero external provider calls)
		d.State = DeliveryDispatching
		var outcome DispatchOutcome
		if p.Config.SandboxMode {
			outcome = p.Sandbox.Dispatch(ctx, d)
		} else if p.LiveDispatch == nil {
			outcome = DispatchOutcome{ConfirmedFailure: true, ErrorCode: "NO_DISPATCHER", ErrorMessage: "live dispatcher not configured"}
		} else {
			outcome = p.LiveDispatch.Dispatch(ctx, d)
		}

		RecordDispatchOutcome(&d, outcome, now)
		if d.State == DeliveryPublished && d.IdempotencyKey != "" {
			p.DeliveredKeys[d.IdempotencyKey] = d.ExternalPostID
		}

		if p.Notifier != nil {
			if d.State == DeliveryUncertainTimeout {
				_, _, _ = p.Notifier.Dispatch(ctx, NotificationMessage{
					WorkspaceID: d.WorkspaceID,
					EventType:   NotifyReconciliationNeed,
					Title:       fmt.Sprintf("Reconciliation needed for %s", d.Platform),
					Body:        d.LastErrorMessage,
					Urgent:      true,
					OccurredAt:  now,
				})
			} else if d.State == DeliveryFailedConfirmed {
				_, _, _ = p.Notifier.Dispatch(ctx, NotificationMessage{
					WorkspaceID: d.WorkspaceID,
					EventType:   NotifyDeliveryFailed,
					Title:       fmt.Sprintf("Confirmed delivery failure on %s", d.Platform),
					Body:        d.LastErrorMessage,
					Urgent:      false,
					OccurredAt:  now,
				})
			}
		}

		out.Deliveries = append(out.Deliveries, d)
	}

	out.Aggregate = SummarizeSourcePublication(out.Deliveries)
	return out
}

// ReconcileStaleLeaseJob integrates with internal/services/publishrecovery.Recover:
// stale/timed-out publishing leases transition conservatively to uncertain_timeout
// instead of blindly re-enqueuing potential duplicates.
func (p *PipelineCoordinator) ReconcileStaleLeaseJob(ctx context.Context, d *DestinationDelivery, cutoff time.Time) error {
	if d == nil {
		return errors.New("destination delivery is nil")
	}
	priorErr := strings.TrimSpace(RedactSecrets(d.LastErrorMessage))
	errMsg := fmt.Sprintf("worker lease expired past cutoff %s; manual verification required", cutoff.UTC().Format(time.RFC3339))
	if priorErr != "" {
		errMsg = errMsg + " (prior: " + priorErr + ")"
	}
	errMsg = RedactSecrets(errMsg)
	RecordDispatchOutcome(d, DispatchOutcome{
		UncertainTimeout: true,
		ErrorCode:        "LEASE_EXPIRED_STALE_JOB",
		ErrorMessage:     errMsg,
	}, cutoff)
	d.LastErrorMessage = RedactSecrets(d.LastErrorMessage)

	if p.Notifier != nil {
		_, _, _ = p.Notifier.Dispatch(ctx, NotificationMessage{
			WorkspaceID: d.WorkspaceID,
			EventType:   NotifyReconciliationNeed,
			Title:       RedactSecrets(fmt.Sprintf("Stale publish lease held on %s", d.Platform)),
			Body:        RedactSecrets(d.LastErrorMessage),
			Urgent:      true,
			OccurredAt:  cutoff,
		})
	}
	return nil
}

// CostMicroUSD converts USD float cost to OpenPost's aiusage.EditorCall.CostMicrousd int64 unit.
func CostMicroUSD(costUSD float64) int64 {
	return int64(costUSD * 1_000_000)
}
