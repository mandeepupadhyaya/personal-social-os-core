package personalos

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// MediaLibraryAsset stores reusable media organization metadata while keeping
// the original upload immutable and SHA-256 deduplicated per workspace.
type MediaLibraryAsset struct {
	ID                string          `json:"id,omitempty" required:"false"`
	WorkspaceID       string          `json:"workspace_id"`
	MediaID           string          `json:"media_id,omitempty" required:"false"`
	ContentSHA256     string          `json:"content_sha256"`
	Provenance        MediaProvenance `json:"provenance,omitempty" required:"false"`
	IsImmutable       bool            `json:"is_immutable" required:"false"`
	OriginalFilename  string          `json:"original_filename"`
	MimeType          string          `json:"mime_type"`
	ByteSize          int64           `json:"byte_size" required:"false"`
	Tags              []string        `json:"tags,omitempty" required:"false"`
	CollectionName    string          `json:"collection_name,omitempty" required:"false"`
	IsFavorite        bool            `json:"is_favorite" required:"false"`
	SourceAttribution string          `json:"source_attribution,omitempty" required:"false"`
	UpdatedAt         time.Time       `json:"updated_at,omitempty" required:"false"`
}

// NormalizeMediaTags trims, lowercases, deduplicates, and sorts tags.
func NormalizeMediaTags(tags []string) []string {
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		t := strings.ToLower(strings.TrimSpace(raw))
		t = strings.TrimPrefix(t, "#")
		if t == "" {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// ValidateMediaLibraryAsset validates required immutable asset fields and normalizes tags.
func ValidateMediaLibraryAsset(a MediaLibraryAsset) (MediaLibraryAsset, error) {
	a.WorkspaceID = strings.TrimSpace(a.WorkspaceID)
	a.MediaID = strings.TrimSpace(a.MediaID)
	a.ContentSHA256 = strings.ToLower(strings.TrimSpace(a.ContentSHA256))
	a.OriginalFilename = strings.TrimSpace(a.OriginalFilename)
	a.MimeType = strings.TrimSpace(a.MimeType)
	a.CollectionName = strings.TrimSpace(a.CollectionName)
	a.SourceAttribution = strings.TrimSpace(a.SourceAttribution)

	if a.WorkspaceID == "" {
		return MediaLibraryAsset{}, errors.New("workspace_id is required")
	}
	if a.OriginalFilename == "" || a.MimeType == "" {
		return MediaLibraryAsset{}, errors.New("original_filename and mime_type are required")
	}
	if len(a.ContentSHA256) != 64 {
		return MediaLibraryAsset{}, errors.New("content_sha256 must be a 64-character hex digest")
	}
	if a.Provenance == "" {
		a.Provenance = ProvenanceUserOriginal
	}
	switch a.Provenance {
	case ProvenanceUserOriginal, ProvenanceAIGenerated, ProvenanceStockMedia:
	default:
		return MediaLibraryAsset{}, fmt.Errorf("unsupported media provenance: %s", a.Provenance)
	}
	if a.ByteSize < 0 {
		return MediaLibraryAsset{}, errors.New("byte_size must be non-negative")
	}
	a.IsImmutable = true
	a.Tags = NormalizeMediaTags(a.Tags)
	if a.UpdatedAt.IsZero() {
		a.UpdatedAt = time.Now().UTC()
	}
	return a, nil
}

// NotificationConfig stores workspace notification channels, quiet hours, and minimum severity.
type NotificationConfig struct {
	WorkspaceID     string           `json:"workspace_id"`
	SandboxMode     bool             `json:"sandbox_mode" required:"false"`
	QuietHours      QuietHoursConfig `json:"quiet_hours" required:"false"`
	EnabledChannels []string         `json:"enabled_channels,omitempty" required:"false"`
	MinSeverity     string           `json:"min_severity,omitempty" required:"false"` // info | warning | urgent
}

func DefaultNotificationConfig(workspaceID string) NotificationConfig {
	return NotificationConfig{
		WorkspaceID: workspaceID,
		SandboxMode: true,
		QuietHours: QuietHoursConfig{
			Enabled:   true,
			StartHour: 22,
			EndHour:   8,
			Timezone:  "Asia/Kolkata",
		},
		EnabledChannels: []string{"in_app"},
		MinSeverity:     "warning",
	}
}

func ValidateNotificationConfig(cfg NotificationConfig) (NotificationConfig, error) {
	cfg.WorkspaceID = strings.TrimSpace(cfg.WorkspaceID)
	if cfg.WorkspaceID == "" {
		return NotificationConfig{}, errors.New("workspace_id is required")
	}
	if cfg.QuietHours.StartHour < 0 || cfg.QuietHours.StartHour > 23 || cfg.QuietHours.EndHour < 0 || cfg.QuietHours.EndHour > 23 {
		return NotificationConfig{}, errors.New("quiet hours start_hour and end_hour must be between 0 and 23")
	}
	if strings.TrimSpace(cfg.QuietHours.Timezone) == "" {
		cfg.QuietHours.Timezone = "Asia/Kolkata"
	}
	cfg.MinSeverity = strings.ToLower(strings.TrimSpace(cfg.MinSeverity))
	if cfg.MinSeverity == "" {
		cfg.MinSeverity = "warning"
	}
	switch cfg.MinSeverity {
	case "info", "warning", "urgent":
	default:
		return NotificationConfig{}, fmt.Errorf("unsupported min_severity: %s (expected info, warning, or urgent)", cfg.MinSeverity)
	}
	channels := NormalizeMediaTags(cfg.EnabledChannels)
	if len(channels) == 0 {
		channels = []string{"in_app"}
	}
	cfg.EnabledChannels = channels
	return cfg, nil
}

// DryRunNotificationChannel captures sanitized messages in memory without making external network calls.
type DryRunNotificationChannel struct {
	ChannelName string
	Captured    []NotificationMessage
}

func (d *DryRunNotificationChannel) Name() string {
	if d.ChannelName == "" {
		return "in_app"
	}
	return d.ChannelName
}

func (d *DryRunNotificationChannel) Send(_ context.Context, msg NotificationMessage) error {
	d.Captured = append(d.Captured, msg)
	return nil
}
