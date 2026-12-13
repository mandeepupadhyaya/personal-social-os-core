package publisher

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/openpost/backend/internal/services/personalos"
)

// resolvePersonalOSCaption picks the first non-empty trimmed caption across rendition/publication fields.
func resolvePersonalOSCaption(candidates ...any) string {
	for _, c := range candidates {
		switch v := c.(type) {
		case string:
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				return trimmed
			}
		case *string:
			if v != nil {
				if trimmed := strings.TrimSpace(*v); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

// recordPersonalOSSandboxDispatch runs Sandbox.Dispatch and persists the resulting delivery row
// into personal_os_destination_deliveries when a PostgreSQL Repository is wired.
func (s *Service) recordPersonalOSSandboxDispatch(ctx context.Context, delivery personalos.DestinationDelivery) personalos.DispatchOutcome {
	outcome := s.personalOS.Sandbox.Dispatch(ctx, delivery)
	if s.personalOS.Repo != nil {
		if strings.TrimSpace(delivery.ID) == "" {
			delivery.ID = delivery.DestinationAccountID
		}
		delivery.Platform = strings.ToLower(strings.TrimSpace(delivery.Platform))
		if delivery.MaxAttempts < 1 {
			delivery.MaxAttempts = 3
		}
		delivery.AttemptCount++
		if outcome.ConfirmedPublished {
			delivery.State = personalos.DeliveryPublished
			delivery.ExternalPostID = outcome.ExternalPostID
		} else {
			delivery.State = personalos.DeliveryFailedConfirmed
			delivery.LastErrorCode = outcome.ErrorCode
			delivery.LastErrorMessage = outcome.ErrorMessage
		}
		_ = s.personalOS.Repo.UpsertDestinationDelivery(ctx, delivery)
	}
	return outcome
}

// EvaluatePersonalOSLiveRendition runs authentic-media preflight (blocking Instagram without
// authentic media or any synthetic media), honors persisted workspace/platform pause and 429
// rate-limit cooldown rules, and enforces fail-closed human approval before live dispatch.
func (s *Service) EvaluatePersonalOSLiveRendition(
	ctx context.Context,
	workspaceID, publicationID, platform, caption string,
	media []personalos.OriginalMediaAsset,
	approval *personalos.PublicationApproval,
) (bool, personalos.PreflightResult, error) {
	plat := strings.ToLower(strings.TrimSpace(platform))
	if s == nil || s.personalOS == nil {
		return true, personalos.PreflightResult{Passed: true, Platform: plat}, nil
	}

	policy := personalos.DefaultWorkspacePolicy(workspaceID)
	if s.personalOS.Repo != nil && strings.TrimSpace(workspaceID) != "" {
		loaded, found, err := s.personalOS.Repo.GetWorkspacePolicy(ctx, workspaceID)
		if err != nil {
			return false, personalos.PreflightResult{Passed: false, Platform: plat}, err
		}
		if found {
			policy = loaded
		}
	}
	if policy.PausedPlatforms == nil {
		policy.PausedPlatforms = make(map[string]bool)
	}
	for disabledPlat, disabled := range s.personalOS.Config.DisabledPlatforms {
		if disabled {
			policy.PausedPlatforms[strings.ToLower(strings.TrimSpace(disabledPlat))] = true
		}
	}

	pre := personalos.RunMediaPreflight(personalos.PreflightRequest{
		Platform: plat,
		Caption:  caption,
		Media:    media,
		Policy:   policy,
	})
	if !pre.Passed {
		return false, pre, nil
	}

	if s.personalOS.Repo != nil && strings.TrimSpace(workspaceID) != "" {
		cadences, err := s.personalOS.Repo.ListPlatformCadences(ctx, workspaceID)
		if err != nil {
			return false, pre, err
		}
		now := time.Now().UTC()
		for _, rule := range cadences {
			if strings.ToLower(strings.TrimSpace(rule.Platform)) != plat {
				continue
			}
			if !rule.Enabled {
				return false, pre, fmt.Errorf("platform %q is disabled in cadence rules", plat)
			}
			if rule.RateLimitedUntil != nil && personalos.IsRateLimitCooldownActive(personalos.DestinationDelivery{
				State:       personalos.DeliveryFailedConfirmed,
				NextRetryAt: rule.RateLimitedUntil,
			}, now) {
				return false, pre, fmt.Errorf("platform %q is in rate-limit cooldown until %s", plat, rule.RateLimitedUntil.UTC().Format(time.RFC3339))
			}
		}
	}

	if approval != nil {
		if err := personalos.EnsureDispatchAllowed(policy, plat, *approval); err != nil {
			return false, pre, err
		}
		return true, pre, nil
	}

	if s.personalOS.Repo != nil {
		pubID := strings.TrimSpace(publicationID)
		if pubID == "" {
			if policy.HumanApprovalRequired {
				return false, pre, errors.New("human approval required: publication_id is empty")
			}
			return true, pre, nil
		}
		approvals, err := s.personalOS.Repo.ListPublicationApprovals(ctx, workspaceID, "")
		if err != nil {
			return false, pre, err
		}
		for _, rec := range approvals {
			if rec.PublicationID == pubID {
				if err := personalos.EnsureDispatchAllowed(policy, plat, rec); err != nil {
					return false, pre, err
				}
				return true, pre, nil
			}
		}
		if policy.HumanApprovalRequired {
			return false, pre, fmt.Errorf("human approval required: no approval record found for publication %q", pubID)
		}
		return true, pre, nil
	}

	return true, pre, nil
}
