package personalos

import (
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/ai"
)

func TestBridgeAIUsageToEditorCall_LiveAndFallback(t *testing.T) {
	now := time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)

	live := ai.UsageRecord{
		WorkspaceID:      "ws-bridge",
		PublicationID:    "pub-42",
		Provider:         ai.ProviderGemini,
		Model:            ai.DefaultGeminiModel,
		ExecutionMode:    ai.ExecutionModeLive,
		PromptTokens:     1000,
		OutputTokens:     500,
		EstimatedCostUSD: 0.00045,
		RecordedAt:       now,
	}
	meta := BridgeAIUsageToEditorCall(live)
	if meta.Provider != ai.ProviderGemini || meta.Model != ai.DefaultGeminiModel {
		t.Fatalf("unexpected provider/model: %+v", meta)
	}
	if meta.TotalTokens != 1500 || meta.CompletionTokens != 500 || meta.CostMicrousd != 450 || meta.UsedFallback {
		t.Fatalf("unexpected live EditorCall metadata: %+v", meta)
	}
	badge := FormatUsageBadge(live)
	if !strings.Contains(badge, "1500 tok") || !strings.Contains(badge, "450 µUSD") {
		t.Fatalf("unexpected live usage badge: %s", badge)
	}

	fallback := ai.UsageRecord{
		WorkspaceID:    "ws-bridge",
		FallbackReason: "missing_api_key",
		RecordedAt:     now,
	}
	fbMeta := BridgeAIUsageToEditorCall(fallback)
	if !fbMeta.UsedFallback || fbMeta.ExecutionMode != ai.ExecutionModeFallback || fbMeta.CostMicrousd != 0 || fbMeta.Model != ai.DefaultGeminiModel {
		t.Fatalf("unexpected fallback EditorCall metadata: %+v", fbMeta)
	}
	m := fbMeta.ToEditorCallMap()
	if m["used_fallback"] != true || m["fallback_reason"] != "missing_api_key" || m["cost_microusd"] != int64(0) {
		t.Fatalf("unexpected EditorCall map: %+v", m)
	}
	fbBadge := FormatUsageBadge(fallback)
	if !strings.Contains(fbBadge, "fallback (missing_api_key)") {
		t.Fatalf("unexpected fallback usage badge: %s", fbBadge)
	}
}
