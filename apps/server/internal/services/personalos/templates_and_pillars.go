package personalos

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

var templateVarPattern = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_]+)\s*\}\}`)

// TextTemplate defines a reusable post template with strict variable validation (zero fabricated facts).
type TextTemplate struct {
	ID                string   `json:"id,omitempty" required:"false"`
	WorkspaceID       string   `json:"workspace_id,omitempty" required:"false"`
	Name              string   `json:"name"`
	Body              string   `json:"body"`
	RequiredVariables []string `json:"required_variables,omitempty" required:"false"`
	PillarLabel       string   `json:"pillar_label,omitempty" required:"false"`
}

// ExtractTemplateVariables returns all unique {{variable}} names referenced in a template body.
func ExtractTemplateVariables(body string) []string {
	matches := templateVarPattern.FindAllStringSubmatch(body, -1)
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		name := m[1]
		if _, ok := seen[name]; !ok {
			seen[name] = struct{}{}
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// RenderTemplateStrict substitutes explicit user-supplied values and fails if ANY placeholder
// is missing or blank—preventing silent empty gaps or fabricated facts.
func RenderTemplateStrict(tmpl TextTemplate, values map[string]string) (string, error) {
	required := make(map[string]struct{})
	for _, v := range tmpl.RequiredVariables {
		required[strings.TrimSpace(v)] = struct{}{}
	}
	for _, v := range ExtractTemplateVariables(tmpl.Body) {
		required[v] = struct{}{}
	}

	var missing []string
	for name := range required {
		if strings.TrimSpace(values[name]) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return "", fmt.Errorf("missing required template variable(s): %s (never fabricate facts)", strings.Join(missing, ", "))
	}

	rendered := templateVarPattern.ReplaceAllStringFunc(tmpl.Body, func(token string) string {
		sub := templateVarPattern.FindStringSubmatch(token)
		if len(sub) < 2 {
			return token
		}
		return strings.TrimSpace(values[sub[1]])
	})
	return strings.TrimSpace(rendered), nil
}

// HashtagGroup stores reusable per-platform tags.
type HashtagGroup struct {
	Platform string   `json:"platform"`
	Name     string   `json:"name"`
	Tags     []string `json:"tags,omitempty" required:"false"`
}

var maxHashtagsByPlatform = map[string]int{
	"instagram": 10,
	"facebook":  5,
	"threads":   3,
	"x":         2,
	"linkedin":  5,
}

// ApplyHashtagGroup normalizes, deduplicates, enforces platform hashtag caps,
// and validates the combined character limit.
func ApplyHashtagGroup(platform, caption string, group HashtagGroup) (string, error) {
	capSpec, ok := TargetPlatformCapabilities[platform]
	if !ok {
		return "", fmt.Errorf("unsupported platform: %s", platform)
	}
	if group.Platform != "" && group.Platform != platform {
		return "", fmt.Errorf("hashtag group %q belongs to %s, not %s", group.Name, group.Platform, platform)
	}

	maxTags := maxHashtagsByPlatform[platform]
	seen := make(map[string]struct{})
	cleanTags := make([]string, 0, len(group.Tags))
	for _, raw := range group.Tags {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if !strings.HasPrefix(t, "#") {
			t = "#" + t
		}
		lower := strings.ToLower(t)
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		cleanTags = append(cleanTags, t)
	}

	if maxTags > 0 && len(cleanTags) > maxTags {
		return "", fmt.Errorf("%s allows at most %d hashtags per group (got %d)", platform, maxTags, len(cleanTags))
	}

	combined := strings.TrimSpace(caption)
	if len(cleanTags) > 0 {
		if combined != "" {
			combined += "\n\n"
		}
		combined += strings.Join(cleanTags, " ")
	}

	if len([]rune(combined)) > capSpec.MaxChars {
		return "", fmt.Errorf("caption + hashtags exceed %s limit of %d characters", platform, capSpec.MaxChars)
	}
	return combined, nil
}

// DraftTopicQueueItem represents a strictly draft-only content-pillar queue entry (never auto-publishes).
type DraftTopicQueueItem struct {
	ID              string     `json:"id,omitempty" required:"false"`
	WorkspaceID     string     `json:"workspace_id"`
	PillarLabel     string     `json:"pillar_label"`
	TopicPrompt     string     `json:"topic_prompt"`
	TargetPlatforms []string   `json:"target_platforms,omitempty" required:"false"`
	DraftOnly       bool       `json:"draft_only" required:"false"`
	Status          string     `json:"status,omitempty" required:"false"` // draft_queued | draft_created | skipped
	TargetSlotAt    *time.Time `json:"target_slot_at,omitempty" required:"false"`
}

// EnqueueDraftTopicSlot creates a draft-only topic cadence entry.
func EnqueueDraftTopicSlot(workspaceID, id, pillarLabel, topicPrompt string, platforms []string, targetSlot *time.Time) (*DraftTopicQueueItem, error) {
	if strings.TrimSpace(pillarLabel) == "" {
		return nil, errors.New("content pillar label is required")
	}
	if strings.TrimSpace(topicPrompt) == "" {
		return nil, errors.New("topic prompt is required")
	}
	if len(platforms) == 0 {
		return nil, errors.New("at least one target platform is required")
	}
	for _, p := range platforms {
		if _, ok := TargetPlatformCapabilities[p]; !ok {
			return nil, fmt.Errorf("unsupported target platform: %s", p)
		}
	}
	return &DraftTopicQueueItem{
		ID:              id,
		WorkspaceID:     workspaceID,
		PillarLabel:     strings.TrimSpace(pillarLabel),
		TopicPrompt:     strings.TrimSpace(topicPrompt),
		TargetPlatforms: platforms,
		DraftOnly:       true, // Strictly draft-only; requires human review to promote
		Status:          "draft_queued",
		TargetSlotAt:    targetSlot,
	}, nil
}
