package personalos

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type DeliveryState string

const (
	DeliveryPendingApproval  DeliveryState = "pending_approval"
	DeliveryScheduled        DeliveryState = "scheduled"
	DeliveryDispatching      DeliveryState = "dispatching"
	DeliveryPublished        DeliveryState = "published"
	DeliveryFailedConfirmed  DeliveryState = "failed_confirmed"
	DeliveryUncertainTimeout DeliveryState = "uncertain_timeout"
	DeliverySkipped          DeliveryState = "skipped"
)

// DefaultRateLimitCooldown is applied when a platform returns HTTP 429 without a valid Retry-After header.
const DefaultRateLimitCooldown = 15 * time.Minute

type AggregateOutcome string

const (
	AggregateAllPublished           AggregateOutcome = "all_published"
	AggregatePartialSuccess         AggregateOutcome = "partial_success"
	AggregateReconciliationRequired AggregateOutcome = "reconciliation_required"
	AggregateAllFailed              AggregateOutcome = "all_failed"
	AggregateAllSkipped             AggregateOutcome = "all_skipped"
	AggregateInProgress             AggregateOutcome = "in_progress"
)

// DestinationDelivery mirrors personal_os_destination_deliveries (migration 0076).
type DestinationDelivery struct {
	ID                     string        `json:"id,omitempty" required:"false"`
	WorkspaceID            string        `json:"workspace_id"`
	SourcePublicationID    string        `json:"source_publication_id"`
	DestinationAccountID   string        `json:"destination_account_id"`
	Platform               string        `json:"platform"`
	IdempotencyKey         string        `json:"idempotency_key"`
	State                  DeliveryState `json:"state"`
	AttemptCount           int           `json:"attempt_count" required:"false"`
	MaxAttempts            int           `json:"max_attempts" required:"false"`
	ExternalPostID         string        `json:"external_post_id,omitempty" required:"false"`
	LastErrorCode          string        `json:"last_error_code,omitempty" required:"false"`
	LastErrorMessage       string        `json:"last_error_message,omitempty" required:"false"`
	ReconciliationRequired bool          `json:"reconciliation_required" required:"false"`
	NextRetryAt            *time.Time    `json:"next_retry_at,omitempty" required:"false"`
}

// BuildDestinationIdempotencyKey produces a deterministic key preventing duplicate sends.
func BuildDestinationIdempotencyKey(sourcePubID, destinationAccountID, platform, slotKey string) string {
	raw := fmt.Sprintf("%s::%s::%s::%s", sourcePubID, destinationAccountID, platform, slotKey)
	sum := sha256.Sum256([]byte(raw))
	prefix := platform
	if len(prefix) > 2 {
		prefix = prefix[:2]
	}
	return fmt.Sprintf("idem_%s_%s", prefix, hex.EncodeToString(sum[:])[:16])
}

// DispatchOutcome classifies an official provider adapter result conservatively.
type DispatchOutcome struct {
	ConfirmedPublished bool
	ConfirmedFailure   bool
	UncertainTimeout   bool
	RateLimited        bool
	RetryAfter         time.Duration
	ExternalPostID     string
	ErrorCode          string
	ErrorMessage       string
}

// ParseRetryAfterHeader parses an HTTP Retry-After header (delta-seconds or HTTP-date).
// Only strictly positive future durations are accepted.
func ParseRetryAfterHeader(raw string, now time.Time) (time.Duration, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(trimmed); err == nil {
		if secs <= 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	for _, layout := range []string{http.TimeFormat, time.RFC1123, time.RFC1123Z, time.RFC850, time.ANSIC} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			if parsed.After(now) {
				return parsed.Sub(now), true
			}
			return 0, false
		}
	}
	return 0, false
}

// RecordDispatchOutcome updates a single destination without affecting sibling destinations.
// Conservative rule: uncertain timeouts NEVER auto-retry; only confirmed pre-publish failures retry.
// Explicit HTTP 429 rate limits defer only this destination until its cooldown expires.
func RecordDispatchOutcome(d *DestinationDelivery, outcome DispatchOutcome, now time.Time) {
	d.AttemptCount++
	if outcome.ConfirmedPublished {
		d.State = DeliveryPublished
		d.ExternalPostID = outcome.ExternalPostID
		d.LastErrorCode = ""
		d.LastErrorMessage = ""
		d.ReconciliationRequired = false
		d.NextRetryAt = nil
		return
	}

	if outcome.RateLimited || outcome.RetryAfter > 0 {
		d.State = DeliveryFailedConfirmed
		code := strings.TrimSpace(outcome.ErrorCode)
		if code == "" {
			code = "RATE_LIMIT_429"
		}
		d.LastErrorCode = code
		d.LastErrorMessage = outcome.ErrorMessage
		d.ReconciliationRequired = false
		if d.AttemptCount < d.MaxAttempts {
			cooldown := outcome.RetryAfter
			if cooldown <= 0 {
				cooldown = DefaultRateLimitCooldown
			}
			next := now.UTC().Add(cooldown)
			d.NextRetryAt = &next
		} else {
			d.NextRetryAt = nil
		}
		return
	}

	if outcome.UncertainTimeout || !outcome.ConfirmedFailure {
		d.State = DeliveryUncertainTimeout
		d.LastErrorCode = outcome.ErrorCode
		d.LastErrorMessage = outcome.ErrorMessage
		d.ReconciliationRequired = true
		d.NextRetryAt = nil // Never schedule automatic retry for uncertain outcomes
		return
	}

	// Confirmed failure: safe to retry with exponential backoff if attempts remain.
	d.State = DeliveryFailedConfirmed
	d.LastErrorCode = outcome.ErrorCode
	d.LastErrorMessage = outcome.ErrorMessage
	d.ReconciliationRequired = false
	if d.AttemptCount < d.MaxAttempts {
		backoffMinutes := math.Pow(2, float64(d.AttemptCount)) // 2m, 4m, 8m...
		next := now.UTC().Add(time.Duration(backoffMinutes) * time.Minute)
		d.NextRetryAt = &next
	} else {
		d.NextRetryAt = nil
	}
}

// IsRateLimitCooldownActive reports whether a failed destination is still inside its cooldown window.
func IsRateLimitCooldownActive(d DestinationDelivery, now time.Time) bool {
	return d.State == DeliveryFailedConfirmed && d.NextRetryAt != nil && now.Before(*d.NextRetryAt)
}

// PrepareSafeRetry permits retrying ONLY confirmed failures within max attempts.
func PrepareSafeRetry(d *DestinationDelivery) error {
	if d.State == DeliveryUncertainTimeout || d.ReconciliationRequired {
		return errors.New("conservative retry policy: uncertain timeout requires manual reconciliation before any action")
	}
	if d.State != DeliveryFailedConfirmed {
		return fmt.Errorf("only confirmed failures can be retried (current state: %s)", d.State)
	}
	if d.AttemptCount >= d.MaxAttempts {
		return fmt.Errorf("retry limit reached (%d/%d attempts)", d.AttemptCount, d.MaxAttempts)
	}
	d.State = DeliveryScheduled
	d.NextRetryAt = nil
	return nil
}

// PrepareSafeRetryAt enforces active rate-limit cooldowns before delegating to PrepareSafeRetry.
func PrepareSafeRetryAt(d *DestinationDelivery, now time.Time) error {
	if IsRateLimitCooldownActive(*d, now) {
		return fmt.Errorf("rate-limit cooldown active until %s", d.NextRetryAt.UTC().Format(time.RFC3339))
	}
	return PrepareSafeRetry(d)
}

// ReconcileUncertainDelivery resolves an uncertain_timeout after checking the remote platform.
func ReconcileUncertainDelivery(d *DestinationDelivery, confirmedRemotePostID string, markSkipped bool) error {
	if d.State != DeliveryUncertainTimeout {
		return fmt.Errorf("delivery is not awaiting reconciliation (current state: %s)", d.State)
	}
	if confirmedRemotePostID != "" {
		d.State = DeliveryPublished
		d.ExternalPostID = confirmedRemotePostID
		d.ReconciliationRequired = false
		d.LastErrorCode = ""
		d.LastErrorMessage = ""
		return nil
	}
	if markSkipped {
		d.State = DeliverySkipped
		d.ReconciliationRequired = false
		d.LastErrorMessage = "reconciled conservatively as skipped to avoid duplicate post"
		return nil
	}
	return errors.New("reconciliation must either confirm an external_post_id or mark the slot skipped")
}

// SummarizeSourcePublication aggregates independent destination states into explicit partial-success outcomes.
func SummarizeSourcePublication(deliveries []DestinationDelivery) AggregateOutcome {
	if len(deliveries) == 0 {
		return AggregateAllSkipped
	}
	var published, failed, uncertain, skipped, active int
	for _, d := range deliveries {
		switch d.State {
		case DeliveryPublished:
			published++
		case DeliveryFailedConfirmed:
			failed++
		case DeliveryUncertainTimeout:
			uncertain++
		case DeliverySkipped:
			skipped++
		default:
			active++
		}
	}

	if active > 0 {
		return AggregateInProgress
	}
	if published > 0 && (failed > 0 || uncertain > 0) {
		return AggregatePartialSuccess
	}
	if uncertain > 0 {
		return AggregateReconciliationRequired
	}
	if published > 0 && failed == 0 && uncertain == 0 {
		return AggregateAllPublished
	}
	if skipped == len(deliveries) {
		return AggregateAllSkipped
	}
	return AggregateAllFailed
}
