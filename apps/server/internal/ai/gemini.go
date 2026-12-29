package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	ProviderGemini              = "gemini"
	DefaultGeminiModel          = "gemini-helium"
	DefaultGeminiThinkingLevel  = "minimal"
	ExecutionModeLive           = "live"
	ExecutionModeFallback       = "deterministic_fallback"
	defaultGeminiEndpointFormat = "https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent"
)

// TextVariantRequest captures authentic source material for text-only platform adaptation.
type TextVariantRequest struct {
	WorkspaceID        string            `json:"workspace_id"`
	PublicationID      string            `json:"publication_id,omitempty" required:"false"`
	SourceTitle        string            `json:"source_title"`
	SourceNotes        string            `json:"source_notes,omitempty" required:"false"`
	Category           string            `json:"category,omitempty" required:"false"`
	Platforms          []string          `json:"platforms"`
	HasAuthenticMedia  bool              `json:"has_authentic_media" required:"false"`
	PublishedPostCount int               `json:"published_post_count,omitempty" required:"false"`
	PortfolioSignals   map[string]string `json:"portfolio_signals,omitempty" required:"false"`
	LiveWebContext     string            `json:"live_web_context,omitempty" required:"false"`
}

// UsageRecord maps directly to personal_os_ai_usage_events (migration 0074).
type UsageRecord struct {
	WorkspaceID      string    `json:"workspace_id"`
	PublicationID    string    `json:"publication_id,omitempty"`
	Provider         string    `json:"provider"`
	Model            string    `json:"model"`
	ExecutionMode    string    `json:"execution_mode"`
	PromptTokens     int       `json:"prompt_tokens"`
	OutputTokens     int       `json:"output_tokens"`
	EstimatedCostUSD float64   `json:"estimated_cost_usd"`
	FallbackReason   string    `json:"fallback_reason,omitempty"`
	RecordedAt       time.Time `json:"recorded_at"`
}

// TextVariantResponse holds per-platform text captions plus full provenance/cost metadata.
type TextVariantResponse struct {
	Variants map[string]string `json:"variants"`
	Usage    UsageRecord       `json:"usage"`
}

// TextVariantProvider keeps the AI provider replaceable while starting with Gemini.
type TextVariantProvider interface {
	DraftPlatformVariants(ctx context.Context, req TextVariantRequest) (*TextVariantResponse, error)
}

type modelPricing struct {
	InputPer1M  float64
	OutputPer1M float64
}

var geminiPricing = map[string]modelPricing{
	"gemini-2.5-flash":      {InputPer1M: 0.30, OutputPer1M: 2.50},
	"gemini-2.5-flash-lite": {InputPer1M: 0.10, OutputPer1M: 0.40},
	"gemini-2.5-pro":        {InputPer1M: 1.25, OutputPer1M: 10.00},
	"gemini-3.1-flash-lite": {InputPer1M: 0.25, OutputPer1M: 1.50},
	"gemini-3.5-flash-lite": {InputPer1M: 0.25, OutputPer1M: 1.50},
	"gemini-3.8-flash":      {InputPer1M: 0.50, OutputPer1M: 3.00},
	"gemini-4-hydrogen":     {InputPer1M: 1.50, OutputPer1M: 7.50},
	"gemini-helium":         {InputPer1M: 1.50, OutputPer1M: 7.50},
}

func isGeminiHeliumOrV4(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return m == "gemini-helium" || strings.HasPrefix(m, "gemini-4-")
}

func supportsThinkingLevel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return isGeminiHeliumOrV4(m) || strings.HasPrefix(m, "gemini-3.")
}

func resolveThinkingLevel(model, configured string) string {
	level := strings.ToLower(strings.TrimSpace(configured))
	if level == "" {
		level = DefaultGeminiThinkingLevel
	}
	// gemini-4-* (Hydrogen/Neon/Carbon/Argon) do not support "minimal"; fall back to "low".
	if level == "minimal" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "gemini-4-") {
		return "low"
	}
	return level
}

// EstimateGeminiCostUSD computes estimated USD cost for a Gemini call.
func EstimateGeminiCostUSD(model string, promptTokens, outputTokens int) float64 {
	p, ok := geminiPricing[model]
	if !ok {
		p = geminiPricing[DefaultGeminiModel]
	}
	return (float64(promptTokens)/1_000_000.0)*p.InputPer1M + (float64(outputTokens)/1_000_000.0)*p.OutputPer1M
}

// GeminiClient implements TextVariantProvider using Google AI Studio with optional deterministic fallback.
type GeminiClient struct {
	APIKey                string
	Model                 string
	ThinkingLevel         string
	BaseURL               string
	DeterministicFallback bool
	HTTPClient            *http.Client
}

// NewGeminiClientFromEnv constructs a GeminiClient reading GEMINI_API_KEY and optional
// PERSONAL_OS_GEMINI_MODEL / GEMINI_MODEL strictly from env.
func NewGeminiClientFromEnv(model string, enableFallback bool) *GeminiClient {
	resolvedModel := strings.TrimSpace(os.Getenv("PERSONAL_OS_GEMINI_MODEL"))
	if resolvedModel == "" {
		resolvedModel = strings.TrimSpace(os.Getenv("GEMINI_MODEL"))
	}
	if resolvedModel == "" {
		resolvedModel = strings.TrimSpace(model)
	}
	if resolvedModel == "" {
		resolvedModel = DefaultGeminiModel
	}
	thinkingLevel := strings.TrimSpace(os.Getenv("PERSONAL_OS_GEMINI_THINKING_LEVEL"))
	if thinkingLevel == "" {
		thinkingLevel = strings.TrimSpace(os.Getenv("GEMINI_THINKING_LEVEL"))
	}
	return &GeminiClient{
		APIKey:                strings.TrimSpace(os.Getenv("GEMINI_API_KEY")),
		Model:                 resolvedModel,
		ThinkingLevel:         thinkingLevel,
		DeterministicFallback: enableFallback,
		HTTPClient:            SharedHTTPClient(15 * time.Second),
	}
}

func (c *GeminiClient) DraftPlatformVariants(ctx context.Context, req TextVariantRequest) (*TextVariantResponse, error) {
	title := strings.TrimSpace(req.SourceTitle)
	notes := strings.TrimSpace(req.SourceNotes)
	if title == "" && notes == "" {
		return nil, errors.New("source material is empty; prefer skipping the slot over manufacturing filler")
	}

	model := strings.TrimSpace(c.Model)
	if model == "" {
		model = DefaultGeminiModel
	}

	if strings.TrimSpace(c.APIKey) == "" {
		if !c.DeterministicFallback {
			return nil, errors.New("GEMINI_API_KEY is not configured and deterministic fallback is disabled")
		}
		return c.buildDeterministicFallback(req, model, "missing_api_key"), nil
	}

	resp, err := c.callLiveAPI(ctx, req, model)
	if err != nil {
		if c.DeterministicFallback {
			return c.buildDeterministicFallback(req, model, fmt.Sprintf("live_api_error: %v", err)), nil
		}
		return nil, err
	}
	return resp, nil
}

func (c *GeminiClient) callLiveAPI(ctx context.Context, req TextVariantRequest, model string) (*TextVariantResponse, error) {
	systemPrompt := BuildAdaptationSystemPrompt(req)
	userInput, err := BuildAdaptationUserPrompt(req)
	if err != nil {
		return nil, err
	}

	generationConfig := map[string]any{
		"responseMimeType": "application/json",
		"maxOutputTokens":  1200,
	}
	if !isGeminiHeliumOrV4(model) {
		generationConfig["temperature"] = 0.35
	}
	if supportsThinkingLevel(model) {
		generationConfig["thinkingConfig"] = map[string]any{
			"thinkingLevel": resolveThinkingLevel(model, c.ThinkingLevel),
		}
	}

	payload := map[string]any{
		"system_instruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": []map[string]any{{
			"role":  "user",
			"parts": []map[string]string{{"text": string(userInput)}},
		}},
		"generationConfig": generationConfig,
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf(defaultGeminiEndpointFormat, model)
	if strings.TrimSpace(c.BaseURL) != "" {
		endpoint = strings.TrimRight(c.BaseURL, "/") + fmt.Sprintf("/v1beta/models/%s:generateContent", model)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", c.APIKey)

	client := c.HTTPClient
	if client == nil {
		client = SharedHTTPClient(15 * time.Second)
	}

	cdKey := modelCooldownKey(ProviderGemini, c.BaseURL, model)
	httpResp, err := client.Do(httpReq)
	if err != nil {
		recordModelFailure(cdKey, 0)
		return nil, err
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		recordModelFailure(cdKey, httpResp.StatusCode)
		return nil, &upstreamStatusError{provider: ProviderGemini, statusCode: httpResp.StatusCode}
	}
	recordModelSuccess(cdKey)

	var decoded struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.NewDecoder(httpResp.Body).Decode(&decoded); err != nil {
		return nil, err
	}
	if len(decoded.Candidates) == 0 || len(decoded.Candidates[0].Content.Parts) == 0 {
		return nil, errors.New("gemini returned empty candidate text")
	}

	variants := make(map[string]string)
	if err := json.Unmarshal([]byte(decoded.Candidates[0].Content.Parts[0].Text), &variants); err != nil {
		return nil, fmt.Errorf("invalid variant json from gemini: %w", err)
	}

	promptTokens := decoded.UsageMetadata.PromptTokenCount
	outputTokens := decoded.UsageMetadata.CandidatesTokenCount
	return &TextVariantResponse{
		Variants: variants,
		Usage: UsageRecord{
			WorkspaceID:      req.WorkspaceID,
			PublicationID:    req.PublicationID,
			Provider:         ProviderGemini,
			Model:            model,
			ExecutionMode:    ExecutionModeLive,
			PromptTokens:     promptTokens,
			OutputTokens:     outputTokens,
			EstimatedCostUSD: EstimateGeminiCostUSD(model, promptTokens, outputTokens),
			RecordedAt:       time.Now().UTC(),
		},
	}, nil
}

func (c *GeminiClient) buildDeterministicFallback(req TextVariantRequest, model, reason string) *TextVariantResponse {
	return buildDeterministicFallback(req, model, reason)
}

func buildDeterministicFallback(req TextVariantRequest, model, reason string) *TextVariantResponse {
	title := strings.TrimSpace(req.SourceTitle)
	notes := strings.TrimSpace(req.SourceNotes)
	base := notes
	if base == "" {
		base = title
	}

	platforms := req.Platforms
	if len(platforms) == 0 {
		platforms = []string{"instagram", "facebook", "threads", "x", "linkedin"}
	}

	variants := make(map[string]string, len(platforms))
	for _, p := range platforms {
		switch p {
		case "x":
			variants[p] = truncateRunes(base, 260)
		case "threads":
			combined := joinNonEmpty(title, base)
			variants[p] = truncateRunes(combined, 480)
		case "instagram":
			combined := joinNonEmpty(title, base)
			variants[p] = truncateRunes(combined, 2100)
		case "linkedin":
			variants[p] = truncateRunes(joinNonEmpty(title, base), 2900)
		case "facebook":
			variants[p] = joinNonEmpty(title, base)
		}
	}

	return &TextVariantResponse{
		Variants: variants,
		Usage: UsageRecord{
			WorkspaceID:      req.WorkspaceID,
			PublicationID:    req.PublicationID,
			Provider:         ProviderGemini,
			Model:            model,
			ExecutionMode:    ExecutionModeFallback,
			PromptTokens:     0,
			OutputTokens:     0,
			EstimatedCostUSD: 0,
			FallbackReason:   reason,
			RecordedAt:       time.Now().UTC(),
		},
	}
}

func joinNonEmpty(a, b string) string {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	la, lb := strings.ToLower(a), strings.ToLower(b)
	if strings.HasPrefix(lb, la) {
		return b
	}
	return a + "\n\n" + b
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 3 {
		return string(r[:max])
	}
	return string(r[:max-3]) + "..."
}
