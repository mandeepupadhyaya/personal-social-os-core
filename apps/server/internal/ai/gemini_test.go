package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGeminiClient_LiveAPIAndCostTracking(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("x-goog-api-key"); got != "test-key" {
			t.Errorf("expected x-goog-api-key header, got %q", got)
		}
		if r.URL.Query().Get("key") != "" {
			t.Errorf("API key must not be passed in URL query string")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"parts": []map[string]string{{
						"text": `{"x":"Short authentic X update.","threads":"Threads variant."}`,
					}},
				},
			}},
			"usageMetadata": map[string]int{
				"promptTokenCount":     1000,
				"candidatesTokenCount": 500,
			},
		})
	}))
	defer srv.Close()

	client := &GeminiClient{
		APIKey:                "test-key",
		Model:                 DefaultGeminiModel,
		BaseURL:               srv.URL,
		DeterministicFallback: true,
		HTTPClient:            srv.Client(),
	}

	resp, err := client.DraftPlatformVariants(context.Background(), TextVariantRequest{
		WorkspaceID: "ws-1",
		SourceTitle: "Stage 2 Build",
		SourceNotes: "Wired Gemini provider and approval gate.",
		Platforms:   []string{"x", "threads"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Usage.ExecutionMode != ExecutionModeLive {
		t.Fatalf("expected live mode, got %s", resp.Usage.ExecutionMode)
	}
	if resp.Usage.PromptTokens != 1000 || resp.Usage.OutputTokens != 500 {
		t.Fatalf("unexpected token counts: %+v", resp.Usage)
	}
	if resp.Usage.EstimatedCostUSD <= 0 {
		t.Fatalf("expected positive estimated cost, got %f", resp.Usage.EstimatedCostUSD)
	}
	if resp.Variants["x"] != "Short authentic X update." {
		t.Fatalf("unexpected X variant: %q", resp.Variants["x"])
	}
}

func TestGeminiClient_DeterministicFallbackWhenNoAPIKey(t *testing.T) {
	client := &GeminiClient{
		APIKey:                "",
		Model:                 DefaultGeminiModel,
		DeterministicFallback: true,
	}

	resp, err := client.DraftPlatformVariants(context.Background(), TextVariantRequest{
		WorkspaceID: "ws-1",
		SourceTitle: "Offline Fallback Test",
		SourceNotes: "Verifying deterministic fallback without API key.",
		Platforms:   []string{"x", "instagram"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Usage.ExecutionMode != ExecutionModeFallback {
		t.Fatalf("expected deterministic_fallback, got %s", resp.Usage.ExecutionMode)
	}
	if resp.Usage.FallbackReason != "missing_api_key" {
		t.Fatalf("unexpected fallback reason: %q", resp.Usage.FallbackReason)
	}
	if resp.Usage.EstimatedCostUSD != 0 {
		t.Fatalf("expected zero cost in fallback mode, got %f", resp.Usage.EstimatedCostUSD)
	}
	if resp.Variants["x"] == "" || resp.Variants["instagram"] == "" {
		t.Fatalf("expected populated fallback variants, got %+v", resp.Variants)
	}
}

func TestGeminiClient_RejectsEmptySourceMaterial(t *testing.T) {
	client := &GeminiClient{DeterministicFallback: true}
	_, err := client.DraftPlatformVariants(context.Background(), TextVariantRequest{
		WorkspaceID: "ws-1",
		Platforms:   []string{"x"},
	})
	if err == nil {
		t.Fatalf("expected error for empty source material")
	}
}

func TestNewGeminiClientFromEnv_ModelPrecedence(t *testing.T) {
	t.Setenv("PERSONAL_OS_GEMINI_MODEL", "gemini-2.5-flash-lite")
	t.Setenv("GEMINI_MODEL", "gemini-2.5-pro")
	if c := NewGeminiClientFromEnv(DefaultGeminiModel, true); c.Model != "gemini-2.5-flash-lite" {
		t.Fatalf("expected PERSONAL_OS_GEMINI_MODEL to win, got %q", c.Model)
	}

	t.Setenv("PERSONAL_OS_GEMINI_MODEL", "")
	t.Setenv("GEMINI_MODEL", "gemini-2.5-pro")
	if c := NewGeminiClientFromEnv(DefaultGeminiModel, true); c.Model != "gemini-2.5-pro" {
		t.Fatalf("expected GEMINI_MODEL to override passed default, got %q", c.Model)
	}

	t.Setenv("GEMINI_MODEL", "")
	if c := NewGeminiClientFromEnv("gemini-custom", true); c.Model != "gemini-custom" {
		t.Fatalf("expected passed model fallback, got %q", c.Model)
	}

	if c := NewGeminiClientFromEnv("", true); c.Model != DefaultGeminiModel {
		t.Fatalf("expected DefaultGeminiModel fallback, got %q", c.Model)
	}
}

func TestGeminiClient_HeliumRequestConfig(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&captured)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"parts": []map[string]string{{
						"text": `{"x":"Helium X update."}`,
					}},
				},
			}},
			"usageMetadata": map[string]int{
				"promptTokenCount":     1000,
				"candidatesTokenCount": 500,
			},
		})
	}))
	defer srv.Close()

	client := &GeminiClient{
		APIKey:                "test-key",
		Model:                 "gemini-helium",
		BaseURL:               srv.URL,
		DeterministicFallback: false,
		HTTPClient:            srv.Client(),
	}

	resp, err := client.DraftPlatformVariants(context.Background(), TextVariantRequest{
		WorkspaceID: "ws-1",
		SourceTitle: "Helium Test",
		SourceNotes: "Checking Helium payload compliance.",
		Platforms:   []string{"x"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	genCfg, ok := captured["generationConfig"].(map[string]any)
	if !ok {
		t.Fatalf("expected generationConfig in payload, got %+v", captured)
	}
	if _, hasTemp := genCfg["temperature"]; hasTemp {
		t.Fatalf("expected gemini-helium request to omit temperature, got %+v", genCfg)
	}
	tc, ok := genCfg["thinkingConfig"].(map[string]any)
	if !ok || tc["thinkingLevel"] != DefaultGeminiThinkingLevel {
		t.Fatalf("expected thinkingConfig.thinkingLevel=%q, got %+v", DefaultGeminiThinkingLevel, genCfg["thinkingConfig"])
	}
	if resp.Usage.Model != "gemini-helium" {
		t.Fatalf("expected model gemini-helium, got %q", resp.Usage.Model)
	}
}
