package personalos

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

type MediaProvenance string

const (
	ProvenanceUserOriginal MediaProvenance = "user_original"
	ProvenanceAIGenerated  MediaProvenance = "ai_generated"
	ProvenanceStockMedia   MediaProvenance = "stock_media"
)

// OriginalMediaAsset mirrors personal_os_original_media (migration 0075).
type OriginalMediaAsset struct {
	MediaID          string          `json:"media_id,omitempty" required:"false"`
	WorkspaceID      string          `json:"workspace_id,omitempty" required:"false"`
	ContentSHA256    string          `json:"content_sha256,omitempty" required:"false"`
	Provenance       MediaProvenance `json:"provenance,omitempty" required:"false"`
	IsImmutable      bool            `json:"is_immutable" required:"false"`
	OriginalFilename string          `json:"original_filename,omitempty" required:"false"`
	MimeType         string          `json:"mime_type,omitempty" required:"false"`
	ByteSize         int64           `json:"byte_size,omitempty" required:"false"`
}

// PlatformCapability defines target-platform text and authentic-media requirements.
type PlatformCapability struct {
	Platform               string
	MaxChars               int
	RequiresAuthenticMedia bool
	AllowTextOnly          bool
}

var TargetPlatformCapabilities = map[string]PlatformCapability{
	"instagram": {Platform: "instagram", MaxChars: 2200, RequiresAuthenticMedia: true, AllowTextOnly: false},
	"facebook":  {Platform: "facebook", MaxChars: 63206, RequiresAuthenticMedia: false, AllowTextOnly: true},
	"threads":   {Platform: "threads", MaxChars: 500, RequiresAuthenticMedia: false, AllowTextOnly: true},
	"x":         {Platform: "x", MaxChars: 280, RequiresAuthenticMedia: false, AllowTextOnly: true},
	"linkedin":  {Platform: "linkedin", MaxChars: 3000, RequiresAuthenticMedia: false, AllowTextOnly: true},
}

// ComputeMediaSHA256 hashes raw bytes for immutable deduplication.
func ComputeMediaSHA256(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// RegisterOriginalMedia validates provenance and immutability before storing an asset.
func RegisterOriginalMedia(workspaceID, mediaID, filename, mimeType string, raw []byte, provenance MediaProvenance) (*OriginalMediaAsset, error) {
	if strings.TrimSpace(filename) == "" {
		return nil, errors.New("original filename is required")
	}
	if len(raw) == 0 {
		return nil, errors.New("media content cannot be empty")
	}
	if provenance == ProvenanceAIGenerated {
		return nil, errors.New("synthetic AI-generated images are blocked from the original personal media library")
	}
	if provenance == "" {
		provenance = ProvenanceUserOriginal
	}
	return &OriginalMediaAsset{
		MediaID:          mediaID,
		WorkspaceID:      workspaceID,
		ContentSHA256:    ComputeMediaSHA256(raw),
		Provenance:       provenance,
		IsImmutable:      true,
		OriginalFilename: strings.TrimSpace(filename),
		MimeType:         mimeType,
		ByteSize:         int64(len(raw)),
	}, nil
}

// PreflightRequest is evaluated before scheduling or dispatching a destination variant.
type PreflightRequest struct {
	Platform string
	Caption  string
	Media    []OriginalMediaAsset
	Policy   WorkspacePolicy
}

// PreflightResult mirrors personal_os_preflight_checks (migration 0075).
type PreflightResult struct {
	Platform        string
	Passed          bool
	RecommendSkip   bool
	BlockingReasons []string
}

// RunMediaPreflight enforces strict Instagram authentic-media blocking, blocks synthetic
// images for ordinary personal posts, and allows text-only X/Threads posts when valid.
func RunMediaPreflight(req PreflightRequest) PreflightResult {
	capSpec, ok := TargetPlatformCapabilities[req.Platform]
	if !ok {
		return PreflightResult{
			Platform:        req.Platform,
			Passed:          false,
			RecommendSkip:   true,
			BlockingReasons: []string{fmt.Sprintf("unsupported target platform: %s", req.Platform)},
		}
	}

	var reasons []string
	recommendSkip := false
	caption := strings.TrimSpace(req.Caption)

	if req.Policy.WorkspacePaused {
		reasons = append(reasons, "workspace publishing is paused")
	}
	if req.Policy.PausedPlatforms != nil && req.Policy.PausedPlatforms[req.Platform] {
		reasons = append(reasons, fmt.Sprintf("%s publishing is paused", req.Platform))
	}
	if caption == "" {
		reasons = append(reasons, fmt.Sprintf("caption is empty for %s", req.Platform))
		recommendSkip = true
	}
	if len([]rune(caption)) > capSpec.MaxChars {
		reasons = append(reasons, fmt.Sprintf("caption exceeds %s limit of %d characters", req.Platform, capSpec.MaxChars))
	}

	authenticCount := 0
	for _, asset := range req.Media {
		if asset.Provenance == ProvenanceAIGenerated && !req.Policy.AllowSyntheticMedia {
			reasons = append(reasons, fmt.Sprintf("synthetic image %q is blocked for ordinary personal posts", asset.OriginalFilename))
			continue
		}
		if !asset.IsImmutable {
			reasons = append(reasons, fmt.Sprintf("media asset %q must remain immutable", asset.OriginalFilename))
			continue
		}
		if asset.Provenance == ProvenanceUserOriginal {
			authenticCount++
		}
	}

	if capSpec.RequiresAuthenticMedia && authenticCount == 0 {
		recommendSkip = true
		reasons = append(reasons, fmt.Sprintf("%s requires authentic user media; attach an original upload or skip this slot", req.Platform))
	}

	return PreflightResult{
		Platform:        req.Platform,
		Passed:          len(reasons) == 0,
		RecommendSkip:   recommendSkip,
		BlockingReasons: reasons,
	}
}
