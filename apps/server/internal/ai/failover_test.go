package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdaptationMode_ColdStartVsHybrid75_25(t *testing.T) {
	coldReq := TextVariantRequest{
		WorkspaceID:        "ws-1",
		SourceTitle:        "Shipped LIFTX",
		Category:           "Achievement",
		PublishedPostCount: 4,
		PortfolioSignals:   map[string]string{"linkedin": "Top post: 120 likes"},
	}
	if mode := AdaptationMode(coldReq); mode != ModeColdStartNiche {
		t.Fatalf("expected cold-start mode for <5 posts, got %q", mode)
	}
	coldPrompt := BuildAdaptationSystemPrompt(coldReq)
	if !strings.Contains(coldPrompt, "100% generalized niche") {
		t.Fatalf("expected 100%% niche guidance in cold-start prompt, got: %s", coldPrompt)
	}

	hybridReq := coldReq
	hybridReq.PublishedPostCount = 5
	if mode := AdaptationMode(hybridReq); mode != ModeHybridNiche75_25 {
		t.Fatalf("expected 75/25 hybrid mode for >=5 posts with signals, got %q", mode)
	}
	hybridPrompt := BuildAdaptationSystemPrompt(hybridReq)
	if !strings.Contains(hybridPrompt, "75% generalized niche") || !strings.Contains(hybridPrompt, "25% adaptation") {
		t.Fatalf("expected 75/25 weighting in hybrid prompt, got: %s", hybridPrompt)
	}
}

func TestFailoverTextVariantProvider_Gemini429FailsOverToGroq(t *testing.T) {
	gemini429 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer gemini429.Close()

	groqOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": DefaultGroqModel,
			"choices": []map[string]any{{
				"message": map[string]any{
					"content": `{"linkedin":"LinkedIn post #BuildInPublic","x":"Short X update"}`,
				},
			}},
			"usage": map[string]int{"prompt_tokens": 120, "completion_tokens": 40},
		})
	}))
	defer groqOK.Close()

	chain := &FailoverTextVariantProvider{
		Providers: []TextVariantProvider{
			&GeminiClient{
				APIKey:                "test-gemini",
				Model:                 DefaultAutoGemini1,
				BaseURL:               gemini429.URL,
				DeterministicFallback: false,
				HTTPClient:            gemini429.Client(),
			},
			&OpenAICompatibleProvider{
				BaseURL:               groqOK.URL,
				APIKey:                "test-groq",
				Model:                 DefaultGroqModel,
				ProviderName:          ProviderGroq,
				DeterministicFallback: false,
				HTTPClient:            groqOK.Client(),
			},
		},
		DeterministicFallback: true,
	}

	resp, err := chain.DraftPlatformVariants(context.Background(), TextVariantRequest{
		WorkspaceID:        "ws-1",
		SourceTitle:        "LIFTX AI Launch",
		SourceNotes:        "Automatic failover test.",
		Platforms:          []string{"linkedin", "x"},
		PublishedPostCount: 7,
		PortfolioSignals:   map[string]string{"linkedin": "Short storytelling hooks perform best"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Usage.ExecutionMode != ExecutionModeLive || resp.Usage.Provider != ProviderGroq {
		t.Fatalf("expected live groq failover, got %+v", resp.Usage)
	}
	if resp.Variants["linkedin"] != "LinkedIn post #BuildInPublic" {
		t.Fatalf("unexpected variant: %+v", resp.Variants)
	}
}

func TestAdaptationToneOverride(t *testing.T) {
	req := TextVariantRequest{
		SourceTitle: "Shipped faster AI",
		SourceNotes: "Cut response time in half.",
		Tone:        "hinglish",
		Platforms:   []string{"x"},
	}
	sys := BuildAdaptationSystemPrompt(req)
	if !strings.Contains(sys, "Natural Hinglish") {
		t.Fatalf("expected hinglish tone guidance, got: %s", sys)
	}
	usr, err := BuildAdaptationUserPrompt(req)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}
	if !strings.Contains(usr, `"tone":"hinglish"`) {
		t.Fatalf("expected tone field in user prompt, got: %s", usr)
	}

	autoReq := req
	autoReq.Tone = "auto"
	autoSys := BuildAdaptationSystemPrompt(autoReq)
	if strings.Contains(autoSys, "Requested tone override:") {
		t.Fatalf("did not expect tone override for auto, got: %s", autoSys)
	}
	autoUsr, err := BuildAdaptationUserPrompt(autoReq)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}
	if strings.Contains(autoUsr, `"tone"`) {
		t.Fatalf("did not expect tone key for auto, got: %s", autoUsr)
	}
}
