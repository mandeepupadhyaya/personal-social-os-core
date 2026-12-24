package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	ProviderOpenAICompat       = "openai_compat"
	ProviderDisabled           = "disabled"
	DefaultOpenAICompatBaseURL = "http://127.0.0.1:11434/v1"
	DefaultOpenAICompatModel   = "llama3.2"
)

// OpenAICompatibleProvider implements TextVariantProvider for local Ollama or any
// OpenAI-compatible chat completions endpoint with strict key redaction and deterministic fallback.
type OpenAICompatibleProvider struct {
	BaseURL               string
	APIKey                string
	Model                 string
	ProviderName          string
	DeterministicFallback bool
	HTTPClient            *http.Client
	InputCostPer1M        float64
	OutputCostPer1M       float64
}

// NewOpenAICompatibleProviderFromEnv constructs an OpenAICompatibleProvider from environment variables
// without ever hard-coding credentials.
func NewOpenAICompatibleProviderFromEnv(defaultModel string, enableFallback bool) *OpenAICompatibleProvider {
	baseURL := strings.TrimSpace(os.Getenv("PERSONAL_OS_OPENAI_BASE_URL"))
	if baseURL == "" {
		baseURL = strings.TrimSpace(os.Getenv("OPENAI_BASE_URL"))
	}
	if baseURL == "" {
		baseURL = DefaultOpenAICompatBaseURL
	}
	model := strings.TrimSpace(os.Getenv("PERSONAL_OS_OPENAI_MODEL"))
	if model == "" {
		model = strings.TrimSpace(defaultModel)
	}
	if model == "" || model == DefaultGeminiModel {
		model = DefaultOpenAICompatModel
	}
	apiKey := strings.TrimSpace(os.Getenv("PERSONAL_OS_OPENAI_API_KEY"))
	if apiKey == "" {
		apiKey = strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	}
	return &OpenAICompatibleProvider{
		BaseURL:               strings.TrimRight(baseURL, "/"),
		APIKey:                apiKey,
		Model:                 model,
		ProviderName:          ProviderOpenAICompat,
		DeterministicFallback: enableFallback,
		HTTPClient:            SharedHTTPClient(60 * time.Second),
	}
}

// DisabledProvider always produces deterministic text adaptation with zero external calls.
type DisabledProvider struct{}

func (DisabledProvider) DraftPlatformVariants(_ context.Context, req TextVariantRequest) (*TextVariantResponse, error) {
	title := strings.TrimSpace(req.SourceTitle)
	notes := strings.TrimSpace(req.SourceNotes)
	if title == "" && notes == "" {
		return nil, errors.New("source material is empty; prefer skipping the slot over manufacturing filler")
	}
	resp := buildDeterministicFallback(req, "deterministic", "ai_provider_disabled")
	resp.Usage.Provider = ProviderDisabled
	return resp, nil
}

// NewProviderFromEnv selects a TextVariantProvider via AI_PROVIDER / PERSONAL_OS_AI_PROVIDER
// while keeping Gemini as the default initial provider.
func NewProviderFromEnv(defaultModel string, enableFallback bool) TextVariantProvider {
	selector := strings.ToLower(strings.TrimSpace(os.Getenv("PERSONAL_OS_AI_PROVIDER")))
	if selector == "" {
		selector = strings.ToLower(strings.TrimSpace(os.Getenv("AI_PROVIDER")))
	}
	switch selector {
	case "auto":
		return NewAutoFailoverProviderFromEnv(defaultModel, enableFallback)
	case "":
		if strings.TrimSpace(os.Getenv("GROQ_API_KEY")) != "" {
			return NewAutoFailoverProviderFromEnv(defaultModel, enableFallback)
		}
		return NewGeminiClientFromEnv(defaultModel, enableFallback)
	case ProviderGemini:
		return NewGeminiClientFromEnv(defaultModel, enableFallback)
	case ProviderGroq:
		providers := NewGroqProvidersFromEnv(false)
		if len(providers) == 0 {
			return NewOpenAICompatibleProviderFromEnv(DefaultGroqModel, enableFallback)
		}
		return &FailoverTextVariantProvider{
			Providers:             providers,
			DeterministicFallback: enableFallback,
		}
	case ProviderOpenAICompat, "ollama", "openrouter", "openai":
		p := NewOpenAICompatibleProviderFromEnv(defaultModel, enableFallback)
		if selector == "ollama" || selector == "openrouter" {
			p.ProviderName = selector
		}
		return p
	case ProviderDisabled:
		return DisabledProvider{}
	default:
		return NewGeminiClientFromEnv(defaultModel, enableFallback)
	}
}

func redactSecret(msg, secret string) string {
	s := strings.TrimSpace(secret)
	if s == "" {
		return msg
	}
	return strings.ReplaceAll(msg, s, "[REDACTED]")
}

type openAIChatRequest struct {
	Model          string              `json:"model"`
	Temperature    float64             `json:"temperature"`
	MaxTokens      int                 `json:"max_tokens,omitempty"`
	ResponseFormat map[string]string   `json:"response_format,omitempty"`
	Messages       []openAIChatMessage `json:"messages"`
}

type openAIChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIChatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

func (p *OpenAICompatibleProvider) DraftPlatformVariants(ctx context.Context, req TextVariantRequest) (*TextVariantResponse, error) {
	title := strings.TrimSpace(req.SourceTitle)
	notes := strings.TrimSpace(req.SourceNotes)
	if title == "" && notes == "" {
		return nil, errors.New("source material is empty; prefer skipping the slot over manufacturing filler")
	}

	model := strings.TrimSpace(p.Model)
	if model == "" {
		model = DefaultOpenAICompatModel
	}
	provName := strings.TrimSpace(p.ProviderName)
	if provName == "" {
		provName = ProviderOpenAICompat
	}
	baseURL := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultOpenAICompatBaseURL
	}

	fallback := func(reason string) (*TextVariantResponse, error) {
		safeReason := redactSecret(reason, p.APIKey)
		if !p.DeterministicFallback {
			return nil, errors.New(safeReason)
		}
		out := buildDeterministicFallback(req, model, safeReason)
		out.Usage.Provider = provName
		return out, nil
	}

	platforms := req.Platforms
	if len(platforms) == 0 {
		platforms = []string{"instagram", "facebook", "threads", "x", "linkedin"}
	}

	userPrompt, err := BuildAdaptationUserPrompt(req)
	if err != nil {
		return fallback("marshal_prompt_error")
	}
	payload := openAIChatRequest{
		Model:          model,
		Temperature:    0.3,
		MaxTokens:      1200,
		ResponseFormat: map[string]string{"type": "json_object"},
		Messages: []openAIChatMessage{
			{
				Role:    "system",
				Content: BuildAdaptationSystemPrompt(req),
			},
			{
				Role:    "user",
				Content: userPrompt,
			},
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fallback("marshal_request_error")
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(bodyBytes))
	if err != nil {
		return fallback("build_http_request_error")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(p.APIKey) != "" {
		httpReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(p.APIKey))
	}

	client := p.HTTPClient
	if client == nil {
		client = SharedHTTPClient(60 * time.Second)
	}

	cdKey := modelCooldownKey(provName, baseURL, model)
	resp, err := client.Do(httpReq)
	if err != nil {
		recordModelFailure(cdKey, 0)
		return fallback("upstream_transport_error: " + redactSecret(err.Error(), p.APIKey))
	}
	defer resp.Body.Close()

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return fallback("upstream_read_error")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		recordModelFailure(cdKey, resp.StatusCode)
		return fallback(fmt.Sprintf("upstream_http_%d", resp.StatusCode))
	}
	recordModelSuccess(cdKey)

	var parsed openAIChatResponse
	if err := json.Unmarshal(rawBody, &parsed); err != nil {
		return fallback("malformed_upstream_json")
	}
	if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
		return fallback("empty_upstream_choices")
	}

	var variants map[string]string
	if err := json.Unmarshal([]byte(strings.TrimSpace(parsed.Choices[0].Message.Content)), &variants); err != nil || len(variants) == 0 {
		return fallback("malformed_variant_json")
	}

	usedModel := strings.TrimSpace(parsed.Model)
	if usedModel == "" {
		usedModel = model
	}
	estCost := (float64(parsed.Usage.PromptTokens)/1_000_000.0)*p.InputCostPer1M +
		(float64(parsed.Usage.CompletionTokens)/1_000_000.0)*p.OutputCostPer1M

	return &TextVariantResponse{
		Variants: variants,
		Usage: UsageRecord{
			WorkspaceID:      req.WorkspaceID,
			PublicationID:    req.PublicationID,
			Provider:         provName,
			Model:            usedModel,
			ExecutionMode:    ExecutionModeLive,
			PromptTokens:     parsed.Usage.PromptTokens,
			OutputTokens:     parsed.Usage.CompletionTokens,
			EstimatedCostUSD: estCost,
			RecordedAt:       time.Now().UTC(),
		},
	}, nil
}
