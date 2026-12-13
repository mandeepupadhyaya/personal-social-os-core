package personalos

import (
	"fmt"
	"time"
)

// PlatformCadenceRule mirrors personal_os_platform_cadence (migration 0077).
type PlatformCadenceRule struct {
	Platform             string         `json:"platform"`
	Enabled              bool           `json:"enabled" required:"false"`
	MaxPostsPerWeek      int            `json:"max_posts_per_week" required:"false"`
	MinHoursBetweenPosts int            `json:"min_hours_between_posts" required:"false"`
	AllowedWeekdays      []time.Weekday `json:"allowed_weekdays,omitempty" required:"false"`
	PreferredStartHour   int            `json:"preferred_start_hour" required:"false"`
	PreferredEndHour     int            `json:"preferred_end_hour" required:"false"`
	Timezone             string         `json:"timezone,omitempty" required:"false"`
	RateLimitedUntil     *time.Time     `json:"rate_limited_until,omitempty" required:"false"`
}

type SlotDecision string

const (
	SlotScheduled SlotDecision = "scheduled"
	SlotSkipped   SlotDecision = "skipped"
)

// CadenceEvaluation returns either a valid preferred window slot or an intentional skipped slot.
type CadenceEvaluation struct {
	Platform        string
	Decision        SlotDecision
	RecommendedTime *time.Time
	Reason          string
}

// EvaluateCadenceSlot checks enabled state, weekly cap, minimum spacing, weekday filter,
// and preferred local time window. Skipped slots are first-class valid outcomes.
func EvaluateCadenceSlot(rule PlatformCadenceRule, now time.Time, recentPublishedTimes []time.Time, hasQualifyingContent bool) CadenceEvaluation {
	if !rule.Enabled {
		return CadenceEvaluation{
			Platform: rule.Platform,
			Decision: SlotSkipped,
			Reason:   fmt.Sprintf("platform %s is disabled; slot skipped", rule.Platform),
		}
	}
	if !hasQualifyingContent {
		return CadenceEvaluation{
			Platform: rule.Platform,
			Decision: SlotSkipped,
			Reason:   "no qualifying authentic content; skipping slot instead of generating filler",
		}
	}

	loc, err := time.LoadLocation(rule.Timezone)
	if err != nil || rule.Timezone == "" {
		loc = time.UTC
	}
	localNow := now.In(loc)

	// Check weekly cadence cap (rolling 7 days)
	weekAgo := localNow.Add(-7 * 24 * time.Hour)
	weekCount := 0
	var latest time.Time
	for _, ts := range recentPublishedTimes {
		if ts.After(weekAgo) {
			weekCount++
		}
		if ts.After(latest) {
			latest = ts
		}
	}
	if rule.MaxPostsPerWeek > 0 && weekCount >= rule.MaxPostsPerWeek {
		return CadenceEvaluation{
			Platform: rule.Platform,
			Decision: SlotSkipped,
			Reason:   fmt.Sprintf("weekly cadence cap reached (%d/%d); slot skipped", weekCount, rule.MaxPostsPerWeek),
		}
	}

	// Enforce minimum spacing between posts
	candidate := localNow
	if !latest.IsZero() && rule.MinHoursBetweenPosts > 0 {
		earliest := latest.In(loc).Add(time.Duration(rule.MinHoursBetweenPosts) * time.Hour)
		if earliest.After(candidate) {
			candidate = earliest
		}
	}

	// Search up to 7 days ahead for an allowed weekday & preferred hour window
	for dayOffset := 0; dayOffset < 7; dayOffset++ {
		day := candidate.AddDate(0, 0, dayOffset)
		if !isAllowedWeekday(day.Weekday(), rule.AllowedWeekdays) {
			continue
		}

		slotStart := time.Date(day.Year(), day.Month(), day.Day(), rule.PreferredStartHour, 0, 0, 0, loc)
		slotEnd := time.Date(day.Year(), day.Month(), day.Day(), rule.PreferredEndHour, 0, 0, 0, loc)

		if dayOffset == 0 {
			if candidate.Before(slotStart) {
				utcSlot := slotStart.UTC()
				return CadenceEvaluation{
					Platform:        rule.Platform,
					Decision:        SlotScheduled,
					RecommendedTime: &utcSlot,
					Reason:          "aligned to start of today's preferred window",
				}
			}
			if !candidate.After(slotEnd) {
				utcSlot := candidate.UTC()
				return CadenceEvaluation{
					Platform:        rule.Platform,
					Decision:        SlotScheduled,
					RecommendedTime: &utcSlot,
					Reason:          "within preferred publishing window",
				}
			}
			continue
		}

		utcSlot := slotStart.UTC()
		return CadenceEvaluation{
			Platform:        rule.Platform,
			Decision:        SlotScheduled,
			RecommendedTime: &utcSlot,
			Reason:          "scheduled for next allowed weekday preferred window",
		}
	}

	return CadenceEvaluation{
		Platform: rule.Platform,
		Decision: SlotSkipped,
		Reason:   "no allowed weekday/window found within 7 days; slot skipped",
	}
}

// EvaluateCadenceSlotWithCooldown defers only a rate-limited platform until its cooldown expires
// without affecting sibling platforms.
func EvaluateCadenceSlotWithCooldown(rule PlatformCadenceRule, now time.Time, recentPublishedTimes []time.Time, hasQualifyingContent bool, rateLimitedUntil *time.Time) CadenceEvaluation {
	cooldown := rateLimitedUntil
	if cooldown == nil {
		cooldown = rule.RateLimitedUntil
	}
	if cooldown != nil && now.Before(*cooldown) {
		return EvaluateCadenceSlot(rule, cooldown.UTC(), recentPublishedTimes, hasQualifyingContent)
	}
	return EvaluateCadenceSlot(rule, now, recentPublishedTimes, hasQualifyingContent)
}

func isAllowedWeekday(target time.Weekday, allowed []time.Weekday) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, w := range allowed {
		if w == target {
			return true
		}
	}
	return false
}
