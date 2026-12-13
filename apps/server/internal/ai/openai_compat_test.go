package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAICompatibleProvider_Success200(t *testing.T) {
	var seenAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "llama3.2",
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": `{"linkedin":"Shipped pluggable AI provider.","x":"Pluggable AI provider live."}`,
					},
				},
			},
			"usage": map[string]any{
				"prompt_tokens":     110,
				"completion_tokens": 35,
			},
		})
	}))
	defer srv.Close()

	provider := &OpenAICompatibleProvider{
		BaseURL:               srv.URL,
		APIKey:                "sk-test-secret-do-not-leak",
		Model:                 "llama3.2",
		ProviderName:          "ollama",
		DeterministicFallback: true,
		HTTPClient:            srv.Client(),
	}

	resp, err := provider.DraftPlatformVariants(context.Background(), TextVariantRequest{
		WorkspaceID: "ws-1",
		SourceTitle: "Pluggable AI Provider",
		SourceNotes: "Supports local Ollama and hosted OpenAI-compatible models.",
		Platforms:   []string{"linkedin", "x"},
	})
	if err != nil {
		t.Fatalf("expected 200 live response, got err=%v", err)
	}
	if seenAuth != "Bearer sk-test-secret-do-not-leak" {
		t.Fatalf("expected Bearer auth header, got %q", seenAuth)
	}
	if resp.Usage.ExecutionMode != ExecutionModeLive || resp.Usage.Provider != "ollama" {
		t.Fatalf("unexpected usage metadata: %+v", resp.Usage)
	}
	if resp.Usage.PromptTokens != 110 || resp.Usage.OutputTokens != 35 {
		t.Fatalf("expected tokens 110/35, got %d/%d", resp.Usage.PromptTokens, resp.Usage.OutputTokens)
	}
	if resp.Variants["linkedin"] != "Shipped pluggable AI provider." || resp.Variants["x"] != "Pluggable AI provider live." {
		t.Fatalf("unexpected variants: %+v", resp.Variants)
	}
}

func TestOpenAICompatibleProvider_MalformedJSONFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"llama3.2","choices":[{"message":{"content":"not-json-at-all"}}]}`))
	}))
	defer srv.Close()

	provider := &OpenAICompatibleProvider{
		BaseURL:               srv.URL,
		Model:                 "llama3.2",
		DeterministicFallback: true,
		HTTPClient:            srv.Client(),
	}

	resp, err := provider.DraftPlatformVariants(context.Background(), TextVariantRequest{
		WorkspaceID: "ws-1",
		SourceTitle: "Fallback test",
		SourceNotes: "Should deterministically fall back on malformed JSON.",
		Platforms:   []string{"linkedin"},
	})
	if err != nil {
		t.Fatalf("expected deterministic fallback, got err=%v", err)
	}
	if resp.Usage.ExecutionMode != ExecutionModeFallback || resp.Usage.FallbackReason != "malformed_variant_json" {
		t.Fatalf("unexpected fallback usage: %+v", resp.Usage)
	}
	if resp.Variants["linkedin"] == "" {
		t.Fatal("expected non-empty deterministic fallback variant")
	}
}

func TestOpenAICompatibleProvider_5xxFallbackAndKeyRedaction(t *testing.T) {
	secretKey := "sk-super-secret-999999999"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("upstream failure echoing " + secretKey))
	}))
	defer srv.Close()

	provider := &OpenAICompatibleProvider{
		BaseURL:               srv.URL,
		APIKey:                secretKey,
		Model:                 "llama3.2",
		DeterministicFallback: true,
		HTTPClient:            srv.Client(),
	}

	resp, err := provider.DraftPlatformVariants(context.Background(), TextVariantRequest{
		WorkspaceID: "ws-1",
		SourceTitle: "5xx Fallback",
		SourceNotes: "Never leak API keys on 5xx errors.",
		Platforms:   []string{"x"},
	})
	if err != nil {
		t.Fatalf("expected deterministic fallback on 5xx, got err=%v", err)
	}
	if resp.Usage.ExecutionMode != ExecutionModeFallback {
		t.Fatalf("expected fallback execution mode, got %s", resp.Usage.ExecutionMode)
	}
	if strings.Contains(resp.Usage.FallbackReason, secretKey) {
		t.Fatalf("API key leaked in fallback reason: %q", resp.Usage.FallbackReason)
	}
	if resp.Usage.FallbackReason != "upstream_http_500" {
		t.Fatalf("expected upstream_http_500, got %q", resp.Usage.FallbackReason)
	}
}

func TestNewProviderFromEnv_SelectorDefaultsToGemini(t *testing.T) {
	t.Setenv("PERSONAL_OS_AI_PROVIDER", "")
	t.Setenv("AI_PROVIDER", "")
	t.Setenv("PERSONAL_OS_GEMINI_MODEL", "")
	t.Setenv("GEMINI_MODEL", "gemini-2.5-pro")
	if gc, ok := NewProviderFromEnv(DefaultGeminiModel, true).(*GeminiClient); !ok || gc.Model != "gemini-2.5-pro" {
		t.Fatalf("expected *GeminiClient honoring GEMINI_MODEL=gemini-2.5-pro, got %T (%+v)", gc, gc)
	}
	t.Setenv("PERSONAL_OS_GEMINI_MODEL", "gemini-2.5-flash-lite")
	if gc, ok := NewProviderFromEnv(DefaultGeminiModel, true).(*GeminiClient); !ok || gc.Model != "gemini-2.5-flash-lite" {
		t.Fatalf("expected PERSONAL_OS_GEMINI_MODEL precedence, got %T (%+v)", gc, gc)
	}

	t.Setenv("AI_PROVIDER", "ollama")
	if p, ok := NewProviderFromEnv("", true).(*OpenAICompatibleProvider); !ok || p.ProviderName != "ollama" {
		t.Fatalf("expected *OpenAICompatibleProvider(ollama), got %T", p)
	}

	t.Setenv("PERSONAL_OS_AI_PROVIDER", "disabled")
	if _, ok := NewProviderFromEnv("", true).(DisabledProvider); !ok {
		t.Fatal("expected DisabledProvider when PERSONAL_OS_AI_PROVIDER=disabled")
	}
}
