package personalos

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const AnalyticsSourceOfficialAPI = "official_api"

// OfficialMetricSnapshot mirrors personal_os_official_analytics (migration 0078).
type OfficialMetricSnapshot struct {
	WorkspaceID    string    `json:"workspace_id,omitempty" required:"false"`
	PublicationID  string    `json:"publication_id,omitempty" required:"false"`
	Platform       string    `json:"platform"`
	ExternalPostID string    `json:"external_post_id,omitempty" required:"false"`
	Source         string    `json:"source,omitempty" required:"false"`
	Impressions    int64     `json:"impressions" required:"false"`
	Likes          int64     `json:"likes" required:"false"`
	Comments       int64     `json:"comments" required:"false"`
	Shares         int64     `json:"shares" required:"false"`
	CollectedAt    time.Time `json:"collected_at,omitempty" required:"false"`
}

// PlatformAnalyticsSummary aggregates verified official-API metrics per platform.
type PlatformAnalyticsSummary struct {
	Platform        string
	PostCount       int
	TotalImpressions int64
	TotalLikes      int64
	TotalComments   int64
	TotalShares     int64
}

// OfficialAnalyticsCollector accepts ONLY official-API metrics (rejects scraped/unverified sources).
type OfficialAnalyticsCollector struct {
	Snapshots []OfficialMetricSnapshot
}

func (c *OfficialAnalyticsCollector) Record(snap OfficialMetricSnapshot) error {
	if snap.Source != AnalyticsSourceOfficialAPI {
		return fmt.Errorf("analytics source %q rejected: only %q metrics are permitted", snap.Source, AnalyticsSourceOfficialAPI)
	}
	if _, ok := TargetPlatformCapabilities[snap.Platform]; !ok {
		return fmt.Errorf("unsupported platform: %s", snap.Platform)
	}
	if strings.TrimSpace(snap.ExternalPostID) == "" {
		return errors.New("external_post_id is required for official analytics")
	}
	if snap.Impressions < 0 || snap.Likes < 0 || snap.Comments < 0 || snap.Shares < 0 {
		return errors.New("metric counts cannot be negative")
	}
	if snap.CollectedAt.IsZero() {
		snap.CollectedAt = time.Now().UTC()
	}
	c.Snapshots = append(c.Snapshots, snap)
	return nil
}

func (c *OfficialAnalyticsCollector) SummarizeByPlatform() map[string]PlatformAnalyticsSummary {
	out := make(map[string]PlatformAnalyticsSummary)
	for _, s := range c.Snapshots {
		cur := out[s.Platform]
		cur.Platform = s.Platform
		cur.PostCount++
		cur.TotalImpressions += s.Impressions
		cur.TotalLikes += s.Likes
		cur.TotalComments += s.Comments
		cur.TotalShares += s.Shares
		out[s.Platform] = cur
	}
	return out
}

// AutopilotPolicy mirrors personal_os_autopilot_policies (migration 0078).
// Strictly OFF by default (Enabled == false).
type AutopilotPolicy struct {
	WorkspaceID       string     `json:"workspace_id"`
	Platform          string     `json:"platform"`
	Enabled           bool       `json:"enabled" required:"false"`
	AllowedCategories []string   `json:"allowed_categories,omitempty" required:"false"`
	MaxAutoPerDay     int        `json:"max_auto_per_day" required:"false"`
	MaxAutoPerWeek    int        `json:"max_auto_per_week" required:"false"`
	RevokedAt         *time.Time `json:"revoked_at,omitempty" required:"false"`
}

// DefaultAutopilotPolicy guarantees opt-in bounded autopilot starts strictly disabled.
func DefaultAutopilotPolicy(workspaceID, platform string) AutopilotPolicy {
	return AutopilotPolicy{
		WorkspaceID:       workspaceID,
		Platform:          platform,
		Enabled:           false,
		AllowedCategories: nil,
		MaxAutoPerDay:     1,
		MaxAutoPerWeek:    3,
	}
}

// AutopilotAuditEntry mirrors personal_os_autopilot_audit_log (migration 0078).
type AutopilotAuditEntry struct {
	WorkspaceID    string
	PublicationID  string
	Platform       string
	Category       string
	Allowed        bool
	DecisionReason string
	DecidedAt      time.Time
}

// AutopilotGuard enforces bounded opt-in autonomy with audit trail and instant revocation.
type AutopilotGuard struct {
	Policies map[string]*AutopilotPolicy // keyed by platform
	AuditLog []AutopilotAuditEntry
}

func NewAutopilotGuard() *AutopilotGuard {
	return &AutopilotGuard{
		Policies: make(map[string]*AutopilotPolicy),
	}
}

func (g *AutopilotGuard) SetPolicy(p AutopilotPolicy) {
	copyP := p
	g.Policies[p.Platform] = &copyP
}

// RevokePlatform instantly disables autopilot for a single platform.
func (g *AutopilotGuard) RevokePlatform(platform string, now time.Time) {
	if p, ok := g.Policies[platform]; ok {
		ts := now.UTC()
		p.Enabled = false
		p.RevokedAt = &ts
	}
}

// RevokeAll instantly disables autopilot across the entire workspace.
func (g *AutopilotGuard) RevokeAll(now time.Time) {
	ts := now.UTC()
	for _, p := range g.Policies {
		p.Enabled = false
		p.RevokedAt = &ts
	}
}

// Evaluate checks whether a publication qualifies for bounded autopilot and ALWAYS logs an audit entry.
func (g *AutopilotGuard) Evaluate(
	wsPolicy WorkspacePolicy,
	publicationID, platform, category string,
	media []OriginalMediaAsset,
	caption string,
	autoPublishedLast24h int,
	autoPublishedLast7d int,
	now time.Time,
) (bool, string) {
	record := func(allowed bool, reason string) (bool, string) {
		g.AuditLog = append(g.AuditLog, AutopilotAuditEntry{
			WorkspaceID:    wsPolicy.WorkspaceID,
			PublicationID:  publicationID,
			Platform:       platform,
			Category:       category,
			Allowed:        allowed,
			DecisionReason: reason,
			DecidedAt:      now.UTC(),
		})
		return allowed, reason
	}

	if wsPolicy.WorkspacePaused {
		return record(false, "blocked: workspace publishing is paused")
	}
	if wsPolicy.PausedPlatforms != nil && wsPolicy.PausedPlatforms[platform] {
		return record(false, "blocked: platform publishing is paused")
	}

	pol, ok := g.Policies[platform]
	if !ok || !pol.Enabled || pol.RevokedAt != nil {
		return record(false, "blocked: autopilot is disabled or revoked (strictly opt-in)")
	}

	catAllowed := false
	for _, c := range pol.AllowedCategories {
		if strings.EqualFold(strings.TrimSpace(c), strings.TrimSpace(category)) {
			catAllowed = true
			break
		}
	}
	if !catAllowed {
		return record(false, fmt.Sprintf("blocked: category %q is not in platform allowlist", category))
	}

	if autoPublishedLast24h >= pol.MaxAutoPerDay {
		return record(false, fmt.Sprintf("blocked: daily autopilot cap reached (%d/%d)", autoPublishedLast24h, pol.MaxAutoPerDay))
	}
	if autoPublishedLast7d >= pol.MaxAutoPerWeek {
		return record(false, fmt.Sprintf("blocked: weekly autopilot cap reached (%d/%d)", autoPublishedLast7d, pol.MaxAutoPerWeek))
	}

	// Still enforce Stage 3 authentic-media & Instagram preflight guardrails
	pre := RunMediaPreflight(PreflightRequest{
		Platform: platform,
		Caption:  caption,
		Media:    media,
		Policy:   wsPolicy,
	})
	if !pre.Passed {
		return record(false, fmt.Sprintf("blocked by preflight: %s", strings.Join(pre.BlockingReasons, "; ")))
	}

	return record(true, "allowed by opt-in bounded autopilot policy")
}
