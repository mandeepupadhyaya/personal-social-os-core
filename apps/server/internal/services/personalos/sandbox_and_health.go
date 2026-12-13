package personalos

import (
	"context"
	"fmt"
	"time"
)

// ProviderDispatcher abstracts the external OpenPost connector call so Sandbox mode
// can guarantee zero external API calls.
type ProviderDispatcher interface {
	Dispatch(ctx context.Context, d DestinationDelivery) DispatchOutcome
}

// SandboxDispatcher executes the full publishing pipeline locally with zero external network calls.
type SandboxDispatcher struct {
	RecordedDeliveries []DestinationDelivery
}

func (s *SandboxDispatcher) Dispatch(_ context.Context, d DestinationDelivery) DispatchOutcome {
	s.RecordedDeliveries = append(s.RecordedDeliveries, d)
	return DispatchOutcome{
		ConfirmedPublished: true,
		ExternalPostID:     fmt.Sprintf("sandbox_%s_%s", d.Platform, d.IdempotencyKey),
	}
}

type ProviderHealthStatus string

const (
	HealthOK            ProviderHealthStatus = "healthy"
	HealthPaused        ProviderHealthStatus = "paused"
	HealthDisabled      ProviderHealthStatus = "disabled"
	HealthTokenExpiring ProviderHealthStatus = "token_expiring"
	HealthDegraded      ProviderHealthStatus = "degraded"
)

type AccountConnectionSnapshot struct {
	Platform        string     `json:"platform"`
	Enabled         bool       `json:"enabled" required:"false"`
	Paused          bool       `json:"paused" required:"false"`
	Connected       bool       `json:"connected" required:"false"`
	TokenExpiresAt  *time.Time `json:"token_expires_at,omitempty" required:"false"`
	LastErrorReason string     `json:"last_error_reason,omitempty" required:"false"`
}

type ProviderHealthReport struct {
	Platform string               `json:"platform"`
	Status   ProviderHealthStatus `json:"status"`
	Detail   string               `json:"detail"`
}

// EvaluateProviderHealth audits connected social accounts without exposing secrets or tokens.
func EvaluateProviderHealth(snapshots []AccountConnectionSnapshot, now time.Time) []ProviderHealthReport {
	reports := make([]ProviderHealthReport, 0, len(snapshots))
	for _, s := range snapshots {
		if !s.Enabled {
			reports = append(reports, ProviderHealthReport{
				Platform: s.Platform,
				Status:   HealthDisabled,
				Detail:   "platform disabled in personal-first workspace rules",
			})
			continue
		}
		if s.Paused {
			reports = append(reports, ProviderHealthReport{
				Platform: s.Platform,
				Status:   HealthPaused,
				Detail:   "publishing paused (account remains connected)",
			})
			continue
		}
		if !s.Connected {
			reports = append(reports, ProviderHealthReport{
				Platform: s.Platform,
				Status:   HealthDegraded,
				Detail:   "account disconnected; reconnect via OAuth",
			})
			continue
		}
		if s.LastErrorReason != "" {
			reports = append(reports, ProviderHealthReport{
				Platform: s.Platform,
				Status:   HealthDegraded,
				Detail:   RedactSecrets(s.LastErrorReason),
			})
			continue
		}
		if s.TokenExpiresAt != nil && s.TokenExpiresAt.Sub(now) < 48*time.Hour {
			reports = append(reports, ProviderHealthReport{
				Platform: s.Platform,
				Status:   HealthTokenExpiring,
				Detail:   "OAuth token expires within 48 hours; refresh recommended",
			})
			continue
		}
		reports = append(reports, ProviderHealthReport{
			Platform: s.Platform,
			Status:   HealthOK,
			Detail:   "ready for approved publishing",
		})
	}
	return reports
}
