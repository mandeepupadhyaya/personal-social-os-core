package personalos

import (
	"fmt"
	"strings"
	"time"

	"github.com/openpost/backend/internal/ai"
)

// EditorCallMetadata bridges ai.UsageRecord (migration 0074) to OpenPost's native
// internal/services/aiusage EditorCall telemetry fields (micro-USD cost, model, tokens, fallback).
type EditorCallMetadata struct {
	WorkspaceID      string    `json:"workspace_id"`
	PublicationID    string    `json:"publication_id,omitempty"`
	Provider         string    `json:"provider"`
	Model            string    `json:"model"`
	ExecutionMode    string    `json:"execution_mode"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	TotalTokens      int       `json:"total_tokens"`
	CostMicrousd     int64     `json:"cost_microusd"`
	EstimatedCostUSD float64   `json:"estimated_cost_usd"`
	UsedFallback     bool      `json:"used_fallback"`
	FallbackReason   string    `json:"fallback_reason,omitempty"`
	RecordedAt       time.Time `json:"recorded_at"`
}

// BridgeAIUsageToEditorCall converts a Personal Social OS Gemini UsageRecord into
// normalized EditorCallMetadata ready for OpenPost's aiusage persistence layer.
func BridgeAIUsageToEditorCall(rec ai.UsageRecord) EditorCallMetadata {
	provider := strings.TrimSpace(rec.Provider)
	if provider == "" {
		provider = ai.ProviderGemini
	}
	model := strings.TrimSpace(rec.Model)
	if model == "" {
		model = ai.DefaultGeminiModel
	}
	mode := strings.TrimSpace(rec.ExecutionMode)
	if mode == "" {
		if strings.TrimSpace(rec.FallbackReason) != "" {
			mode = ai.ExecutionModeFallback
		} else {
			mode = ai.ExecutionModeLive
		}
	}
	promptTok := rec.PromptTokens
	if promptTok < 0 {
		promptTok = 0
	}
	outTok := rec.OutputTokens
	if outTok < 0 {
		outTok = 0
	}
	costUSD := rec.EstimatedCostUSD
	if costUSD < 0 {
		costUSD = 0
	}
	usedFallback := mode == ai.ExecutionModeFallback || strings.TrimSpace(rec.FallbackReason) != ""
	recordedAt := rec.RecordedAt
	if recordedAt.IsZero() {
		recordedAt = time.Now().UTC()
	}

	return EditorCallMetadata{
		WorkspaceID:      strings.TrimSpace(rec.WorkspaceID),
		PublicationID:    strings.TrimSpace(rec.PublicationID),
		Provider:         provider,
		Model:            model,
		ExecutionMode:    mode,
		PromptTokens:     promptTok,
		CompletionTokens: outTok,
		TotalTokens:      promptTok + outTok,
		CostMicrousd:     CostMicroUSD(costUSD),
		EstimatedCostUSD: costUSD,
		UsedFallback:     usedFallback,
		FallbackReason:   strings.TrimSpace(rec.FallbackReason),
		RecordedAt:       recordedAt.UTC(),
	}
}

// ToEditorCallMap returns a snake_case telemetry map compatible with structured audit logs
// and OpenPost's editor_ai_calls metadata columns.
func (m EditorCallMetadata) ToEditorCallMap() map[string]any {
	return map[string]any{
		"workspace_id":       m.WorkspaceID,
		"publication_id":     m.PublicationID,
		"provider":           m.Provider,
		"model":              m.Model,
		"execution_mode":     m.ExecutionMode,
		"prompt_tokens":      m.PromptTokens,
		"completion_tokens":  m.CompletionTokens,
		"total_tokens":       m.TotalTokens,
		"cost_microusd":      m.CostMicrousd,
		"estimated_cost_usd": m.EstimatedCostUSD,
		"used_fallback":      m.UsedFallback,
		"fallback_reason":    m.FallbackReason,
		"recorded_at":        m.RecordedAt.UTC().Format(time.RFC3339),
	}
}

// FormatUsageBadge formats a concise Calm UX status line for model, token count, USD cost, and fallback state.
func FormatUsageBadge(rec ai.UsageRecord) string {
	meta := BridgeAIUsageToEditorCall(rec)
	if meta.UsedFallback {
		reason := meta.FallbackReason
		if reason == "" {
			reason = "deterministic_fallback"
		}
		return fmt.Sprintf("%s · fallback (%s) · 0 tok · $0.0000", meta.Model, reason)
	}
	return fmt.Sprintf("%s · %d tok · $%.4f (%d µUSD)", meta.Model, meta.TotalTokens, meta.EstimatedCostUSD, meta.CostMicrousd)
}
