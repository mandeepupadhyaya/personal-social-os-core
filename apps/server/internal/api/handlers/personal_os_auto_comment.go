package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/services/workspaceaccess"
	"github.com/uptrace/bun"
)

const (
	autoCommentMaxExampleRunes = 280
	autoCommentMaxNicheRunes   = 40
	autoCommentMaxTopicRunes   = 120
	autoCommentMaxKeywordRunes = 200
)

var autoCommentTierCaps = map[string]int{
	"beta": 10,
	"A":    10,
	"B":    7,
	"C":    5,
	"D":    3,
}

type autoCommentSettingsRow struct {
	bun.BaseModel `bun:"table:auto_comment_settings,alias:acs"`

	WorkspaceID       string          `bun:"workspace_id,pk"`
	UserID            string          `bun:"user_id,notnull"`
	OwnEnabled        bool            `bun:"own_enabled,notnull"`
	OwnAIAdapt        bool            `bun:"own_ai_adapt,notnull"`
	OwnIgnoreNegative bool            `bun:"own_ignore_negative,notnull"`
	OwnExamples       json.RawMessage `bun:"own_examples,type:jsonb,notnull"`
	OtherAutopilot    bool            `bun:"other_autopilot,notnull"`
	OtherTier         string          `bun:"other_tier,notnull"`
	OtherNiches       json.RawMessage `bun:"other_niches,type:jsonb,notnull"`
	Niche             string          `bun:"niche,notnull"`
	Keywords          string          `bun:"keywords,notnull"`
	Platform          string          `bun:"platform,notnull"`
	Tone              string          `bun:"tone,notnull"`
	DailyCap          int             `bun:"daily_cap,notnull"`
	UpdatedAt         time.Time       `bun:"updated_at,notnull"`
}

// AutoCommentSettingsPayload is the camelCase JSON contract shared with
// pages-demo/workspace.html and future web/mobile clients.
type AutoCommentSettingsPayload struct {
	OwnEnabled        bool     `json:"ownEnabled"`
	OwnAIAdapt        bool     `json:"ownAiAdapt"`
	OwnIgnoreNegative bool     `json:"ownIgnoreNegative"`
	OwnExamples       []string `json:"ownExamples"`
	OtherAutopilot    bool     `json:"otherAutopilot"`
	OtherTier         string   `json:"otherTier"`
	OtherNiches       []string `json:"otherNiches"`
	Niche             string   `json:"niche"`
	Keywords          string   `json:"keywords"`
	Platform          string   `json:"platform"`
	Tone              string   `json:"tone"`
	DailyCap          int      `json:"dailyCap"`
}

func defaultAutoCommentSettings() AutoCommentSettingsPayload {
	return AutoCommentSettingsPayload{
		OwnEnabled:        false,
		OwnAIAdapt:        true,
		OwnIgnoreNegative: true,
		OwnExamples:       []string{"", "", ""},
		OtherAutopilot:    false,
		OtherTier:         "beta",
		OtherNiches:       []string{},
		Niche:             "",
		Keywords:          "",
		Platform:          "li",
		Tone:              "auto",
		DailyCap:          10,
	}
}

func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max]))
}

func normalizeAutoCommentTier(raw string) string {
	switch strings.TrimSpace(raw) {
	case "A", "a":
		return "A"
	case "B", "b":
		return "B"
	case "C", "c":
		return "C"
	case "D", "d":
		return "D"
	default:
		return "beta"
	}
}

func autoCommentMaxNichesForTier(tier string) int {
	if capVal, ok := autoCommentTierCaps[tier]; ok {
		return capVal
	}
	return 10
}

func normalizeAutoCommentPlatform(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ig", "instagram":
		return "ig"
	case "fb", "facebook":
		return "fb"
	case "th", "threads":
		return "th"
	case "x", "twitter":
		return "x"
	default:
		return "li"
	}
}

func normalizeAutoCommentTone(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "founder", "casual", "punchy", "educational", "hinglish":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "auto"
	}
}

func normalizeAutoCommentSettings(in AutoCommentSettingsPayload) AutoCommentSettingsPayload {
	tier := normalizeAutoCommentTier(in.OtherTier)
	maxNiches := autoCommentMaxNichesForTier(tier)

	examples := []string{"", "", ""}
	for i := 0; i < 3 && i < len(in.OwnExamples); i++ {
		examples[i] = truncateRunes(in.OwnExamples[i], autoCommentMaxExampleRunes)
	}

	niches := make([]string, 0, maxNiches)
	seen := make(map[string]struct{}, maxNiches)
	for _, raw := range in.OtherNiches {
		clean := truncateRunes(raw, autoCommentMaxNicheRunes)
		if clean == "" {
			continue
		}
		key := strings.ToLower(clean)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		niches = append(niches, clean)
		if len(niches) >= maxNiches {
			break
		}
	}

	dailyCap := in.DailyCap
	if dailyCap <= 0 {
		dailyCap = 10
	}
	if dailyCap > 50 {
		dailyCap = 50
	}

	return AutoCommentSettingsPayload{
		OwnEnabled:        in.OwnEnabled,
		OwnAIAdapt:        in.OwnAIAdapt,
		OwnIgnoreNegative: in.OwnIgnoreNegative,
		OwnExamples:       examples,
		OtherAutopilot:    in.OtherAutopilot,
		OtherTier:         tier,
		OtherNiches:       niches,
		Niche:             truncateRunes(in.Niche, autoCommentMaxTopicRunes),
		Keywords:          truncateRunes(in.Keywords, autoCommentMaxKeywordRunes),
		Platform:          normalizeAutoCommentPlatform(in.Platform),
		Tone:              normalizeAutoCommentTone(in.Tone),
		DailyCap:          dailyCap,
	}
}

func autoCommentPayloadFromRow(row autoCommentSettingsRow) AutoCommentSettingsPayload {
	var examples []string
	if len(row.OwnExamples) > 0 {
		_ = json.Unmarshal(row.OwnExamples, &examples)
	}
	var niches []string
	if len(row.OtherNiches) > 0 {
		_ = json.Unmarshal(row.OtherNiches, &niches)
	}
	return normalizeAutoCommentSettings(AutoCommentSettingsPayload{
		OwnEnabled:        row.OwnEnabled,
		OwnAIAdapt:        row.OwnAIAdapt,
		OwnIgnoreNegative: row.OwnIgnoreNegative,
		OwnExamples:       examples,
		OtherAutopilot:    row.OtherAutopilot,
		OtherTier:         row.OtherTier,
		OtherNiches:       niches,
		Niche:             row.Niche,
		Keywords:          row.Keywords,
		Platform:          row.Platform,
		Tone:              row.Tone,
		DailyCap:          row.DailyCap,
	})
}

type AutoCommentSettingsGetInput struct {
	WorkspaceID string `query:"workspace_id" required:"true"`
}

type AutoCommentSettingsPutInput struct {
	Body struct {
		WorkspaceID string                     `json:"workspace_id" required:"true"`
		Settings    AutoCommentSettingsPayload `json:"settings" required:"true"`
	}
}

type AutoCommentSettingsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Pragma       string `header:"Pragma"`
	Body         struct {
		WorkspaceID string                     `json:"workspace_id"`
		Exists      bool                       `json:"exists"`
		MaxNiches   int                        `json:"max_niches"`
		Settings    AutoCommentSettingsPayload `json:"settings"`
		UpdatedAt   string                     `json:"updated_at,omitempty"`
	}
}

func (h *PersonalOSHandler) loadAutoCommentSettingsRow(ctx context.Context, workspaceID string) (*autoCommentSettingsRow, error) {
	if h.db == nil {
		return nil, huma.Error503ServiceUnavailable("database unavailable")
	}
	var row autoCommentSettingsRow
	err := h.db.NewSelect().Model(&row).Where("workspace_id = ?", workspaceID).Scan(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, huma.Error500InternalServerError("failed to load auto-comment settings", err)
	}
	return &row, nil
}

func (h *PersonalOSHandler) loadLatestUserAutoCommentSettings(ctx context.Context, userID string) *AutoCommentSettingsPayload {
	if h.db == nil || strings.TrimSpace(userID) == "" {
		return nil
	}
	var row autoCommentSettingsRow
	if err := h.db.NewSelect().Model(&row).Where("user_id = ?", userID).Order("updated_at DESC").Limit(1).Scan(ctx); err != nil {
		return nil
	}
	p := autoCommentPayloadFromRow(row)
	return &p
}

func (h *PersonalOSHandler) handleGetAutoCommentSettings(ctx context.Context, input *AutoCommentSettingsGetInput) (*AutoCommentSettingsOutput, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	if ws == "" {
		return nil, huma.Error400BadRequest("workspace_id is required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	row, err := h.loadAutoCommentSettingsRow(ctx, ws)
	if err != nil {
		return nil, err
	}
	out := &AutoCommentSettingsOutput{
		CacheControl: "no-store, no-cache, must-revalidate",
		Pragma:       "no-cache",
	}
	out.Body.WorkspaceID = ws
	if row == nil {
		def := defaultAutoCommentSettings()
		out.Body.Exists = false
		out.Body.Settings = def
		out.Body.MaxNiches = autoCommentMaxNichesForTier(def.OtherTier)
		return out, nil
	}
	payload := autoCommentPayloadFromRow(*row)
	out.Body.Exists = true
	out.Body.Settings = payload
	out.Body.MaxNiches = autoCommentMaxNichesForTier(payload.OtherTier)
	if !row.UpdatedAt.IsZero() {
		out.Body.UpdatedAt = row.UpdatedAt.UTC().Format(time.RFC3339)
	}
	return out, nil
}

func (h *PersonalOSHandler) handlePutAutoCommentSettings(ctx context.Context, input *AutoCommentSettingsPutInput) (*AutoCommentSettingsOutput, error) {
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	if ws == "" {
		return nil, huma.Error400BadRequest("workspace_id is required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	userID := strings.TrimSpace(middleware.GetUserID(ctx))
	if userID == "" {
		return nil, huma.Error401Unauthorized("sign in to save auto-comment settings")
	}
	if h.db == nil {
		return nil, huma.Error503ServiceUnavailable("database unavailable")
	}

	// Note: During Beta preview all tiers unlock up to 10 niches. When Razorpay
	// billing launches (Week 4+), replace input.Body.Settings.OtherTier with the
	// user's verified subscription tier from the billing table.
	normalized := normalizeAutoCommentSettings(input.Body.Settings)
	examplesJSON, err := json.Marshal(normalized.OwnExamples)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to encode style examples", err)
	}
	nichesJSON, err := json.Marshal(normalized.OtherNiches)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to encode niches", err)
	}

	now := time.Now().UTC()
	row := &autoCommentSettingsRow{
		WorkspaceID:       ws,
		UserID:            userID,
		OwnEnabled:        normalized.OwnEnabled,
		OwnAIAdapt:        normalized.OwnAIAdapt,
		OwnIgnoreNegative: normalized.OwnIgnoreNegative,
		OwnExamples:       examplesJSON,
		OtherAutopilot:    normalized.OtherAutopilot,
		OtherTier:         normalized.OtherTier,
		OtherNiches:       nichesJSON,
		Niche:             normalized.Niche,
		Keywords:          normalized.Keywords,
		Platform:          normalized.Platform,
		Tone:              normalized.Tone,
		DailyCap:          normalized.DailyCap,
		UpdatedAt:         now,
	}

	_, err = h.db.NewInsert().
		Model(row).
		On("CONFLICT (workspace_id) DO UPDATE").
		Set("user_id = EXCLUDED.user_id").
		Set("own_enabled = EXCLUDED.own_enabled").
		Set("own_ai_adapt = EXCLUDED.own_ai_adapt").
		Set("own_ignore_negative = EXCLUDED.own_ignore_negative").
		Set("own_examples = EXCLUDED.own_examples").
		Set("other_autopilot = EXCLUDED.other_autopilot").
		Set("other_tier = EXCLUDED.other_tier").
		Set("other_niches = EXCLUDED.other_niches").
		Set("niche = EXCLUDED.niche").
		Set("keywords = EXCLUDED.keywords").
		Set("platform = EXCLUDED.platform").
		Set("tone = EXCLUDED.tone").
		Set("daily_cap = EXCLUDED.daily_cap").
		Set("updated_at = EXCLUDED.updated_at").
		Exec(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to save auto-comment settings", err)
	}

	out := &AutoCommentSettingsOutput{
		CacheControl: "no-store, no-cache, must-revalidate",
		Pragma:       "no-cache",
	}
	out.Body.WorkspaceID = ws
	out.Body.Exists = true
	out.Body.MaxNiches = autoCommentMaxNichesForTier(normalized.OtherTier)
	out.Body.Settings = normalized
	out.Body.UpdatedAt = now.Format(time.RFC3339)
	return out, nil
}
