package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestFailoverCircuitBreaker_SkipsRateLimitedModel(t *testing.T) {
	resetModelCooldownsForTest()
	defer resetModelCooldownsForTest()

	var geminiCalls atomic.Int32
	gemini429 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		geminiCalls.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer gemini429.Close()

	groqOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": DefaultGroqModel,
			"choices": []map[string]any{{
				"message": map[string]any{
					"content": `{"linkedin":"fast failover"}`,
				},
			}},
		})
	}))
	defer groqOK.Close()

	chain := &FailoverTextVariantProvider{
		Providers: []TextVariantProvider{
			&GeminiClient{
				APIKey:     "test-gemini",
				Model:      DefaultAutoGemini1,
				BaseURL:    gemini429.URL,
				HTTPClient: gemini429.Client(),
			},
			&OpenAICompatibleProvider{
				BaseURL:      groqOK.URL,
				APIKey:       "test-groq",
				Model:        DefaultGroqModel,
				ProviderName: ProviderGroq,
				HTTPClient:   groqOK.Client(),
			},
		},
		DeterministicFallback: true,
	}

	req := TextVariantRequest{
		WorkspaceID: "ws-cb",
		SourceTitle: "Launch test",
		Platforms:   []string{"linkedin"},
	}

	resp1, err := chain.DraftPlatformVariants(context.Background(), req)
	if err != nil || resp1.Usage.Provider != ProviderGroq {
		t.Fatalf("first call expected groq failover, got resp=%+v err=%v", resp1, err)
	}
	if geminiCalls.Load() != 1 {
		t.Fatalf("expected 1 gemini call on first request, got %d", geminiCalls.Load())
	}

	// Second call should skip the cooling-down Gemini model immediately.
	resp2, err := chain.DraftPlatformVariants(context.Background(), req)
	if err != nil || resp2.Usage.Provider != ProviderGroq {
		t.Fatalf("second call expected groq failover, got resp=%+v err=%v", resp2, err)
	}
	if geminiCalls.Load() != 1 {
		t.Fatalf("expected circuit breaker to skip gemini on second request, got %d calls", geminiCalls.Load())
	}
}
