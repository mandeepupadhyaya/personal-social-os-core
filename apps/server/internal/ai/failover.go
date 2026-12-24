package ai

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	ProviderGroq           = "groq"
	ProviderOpenRouter     = "openrouter"
	ProviderMistral        = "mistral"
	DefaultGroqBaseURL     = "https://api.groq.com/openai/v1"
	DefaultGroqModel       = "openai/gpt-oss-120b"
	FallbackGroqModel      = "openai/gpt-oss-20b"
	DefaultOpenRouterURL   = "https://openrouter.ai/api/v1"
	DefaultOpenRouterModel = "openrouter/free"
	DefaultMistralBaseURL  = "https://api.mistral.ai/v1"
	DefaultMistralModel    = "mistral-small-latest"
	DefaultAutoGemini1     = "gemini-helium"
	DefaultAutoGemini2     = "gemini-4-hydrogen"
	DefaultAutoGemini3     = "gemini-3.5-flash-lite"
	PortfolioThreshold     = 5
	ModeColdStartNiche     = "niche_100_cold_start"
	ModeHybridNiche75_25   = "niche_75_portfolio_25"
)

// AdaptationMode returns whether this request should run 100% niche-based (first 5 posts)
// or 75% niche-based + 25% past-post & Portfolio Dashboard personalized (5+ posts).
func AdaptationMode(req TextVariantRequest) string {
	if req.PublishedPostCount >= PortfolioThreshold && len(req.PortfolioSignals) > 0 {
		return ModeHybridNiche75_25
	}
	return ModeColdStartNiche
}

// BuildAdaptationSystemPrompt constructs the platform-aware caption & hashtag prompt
// enforcing LIFTX's tone-matching, platform-algorithm tuning, and 100% niche (posts 1-5)
// -> 75% niche + 25% portfolio (post 6+) weighting.
func BuildAdaptationSystemPrompt(req TextVariantRequest) string {
	lines := []string{
		"You are LIFTX's text-only cross-platform social adaptation engine.",
		"Core rules:",
		"1. Use ONLY facts, metrics, and links provided by the user (plus verified trend/meme context in `live_web_context` when present). Never invent personal experiences, numbers, or claims not in the input.",
		"2. Match the user's natural voice, energy, and level of casualness or formality from their source notes (never sound robotic, corporate, or overly hyped). If `live_web_context` is supplied for a meme or trending reference, weave the authentic punchline, cultural context, and timely hashtags naturally into each platform's style.",
		"3. Never generate or suggest synthetic images for ordinary personal posts.",
		"4. Return ONLY a valid JSON object mapping each requested platform key (e.g., linkedin, x, instagram, threads, facebook) to its ready-to-publish caption string.",
		"Platform algorithm & culture tuning:",
		"- linkedin: Optimize for dwell time and authentic discussion — strong insight-first opening hook, airy 1-2 line paragraphs, genuine builder/creator voice, subtle question or takeaway at the end, 3-5 targeted niche hashtags (max 3000 chars).",
		"- x: Optimize for replies and velocity — crisp, punchy opener, conversational rhythm, zero corporate fluff, 0-2 sharp hashtags only if natural (strictly <= 280 chars).",
		"- instagram: Optimize for saves and shares — scroll-stopping first line before the fold, clean spacing, relatable human voice, light save/comment CTA, 5-8 targeted niche hashtags (max 2200 chars).",
		"- threads: Optimize for authentic replies — casual, human, community-first voice like talking to a peer, 0-1 natural topic tag (strictly <= 500 chars).",
		"- facebook: Optimize for warm community engagement — relatable personal narrative framing with a friendly conversation prompt and 1-3 relevant hashtags.",
	}

	switch strings.ToLower(strings.TrimSpace(req.Tone)) {
	case "founder":
		lines = append(lines, "Requested tone override: Founder voice — calm, candid, builder-level reflection with concrete takeaways and zero hype.")
	case "casual":
		lines = append(lines, "Requested tone override: Casual & conversational — relaxed peer-to-peer phrasing, short natural sentences, light warmth.")
	case "punchy":
		lines = append(lines, "Requested tone override: Punchy & sharp — tight high-impact hooks, crisp rhythm, cut every filler word.")
	case "educational":
		lines = append(lines, "Requested tone override: Educational breakdown — clear structured insight, scannable bullets or steps, practical value.")
	case "hinglish":
		lines = append(lines, "Requested tone override: Natural Hinglish — blend simple everyday English with relatable Roman-script Hindi phrases authentically (never forced or caricatured).")
	}

	if AdaptationMode(req) == ModeHybridNiche75_25 {
		lines = append(lines,
			"Personalization weighting (5+ published posts detected):",
			"- Apply 75% generalized niche + platform-algorithm best practices, and 25% adaptation to the user's evolving personal tone, casualness, phrasing style, and Portfolio Dashboard performance signals provided per platform.",
			"- Favor hook styles, caption lengths, and hashtag angles that performed best on each platform without copying past posts verbatim.",
		)
	} else {
		lines = append(lines,
			"Personalization weighting (first 5 posts — cold-start mode):",
			"- Apply 100% generalized niche + platform-algorithm adaptation while faithfully mirroring the user's natural casualness and writing voice from their draft.",
		)
	}

	return strings.Join(lines, "\n")
}

// BuildAdaptationUserPrompt builds the structured JSON input sent to the model.
func BuildAdaptationUserPrompt(req TextVariantRequest) (string, error) {
	platforms := req.Platforms
	if len(platforms) == 0 {
		platforms = []string{"instagram", "facebook", "threads", "x", "linkedin"}
	}
	payload := map[string]any{
		"source_title":         strings.TrimSpace(req.SourceTitle),
		"source_notes":         strings.TrimSpace(req.SourceNotes),
		"category":             strings.TrimSpace(req.Category),
		"platforms":            platforms,
		"has_authentic_media":  req.HasAuthenticMedia,
		"published_post_count": req.PublishedPostCount,
		"adaptation_mode":      AdaptationMode(req),
	}
	if t := strings.ToLower(strings.TrimSpace(req.Tone)); t != "" && t != "auto" {
		payload["tone"] = t
	}
	if AdaptationMode(req) == ModeHybridNiche75_25 {
		payload["portfolio_signals"] = req.PortfolioSignals
	}
	if strings.TrimSpace(req.LiveWebContext) != "" {
		payload["live_web_context"] = strings.TrimSpace(req.LiveWebContext)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// FailoverTextVariantProvider tries an ordered chain of single-account models/providers
// (e.g., Gemini Flash -> Gemini Flash-Lite -> Groq 120B -> Groq 20B) and falls back
// deterministically only if every live model in the chain fails or is rate-limited.
type FailoverTextVariantProvider struct {
	Providers             []TextVariantProvider
	DeterministicFallback bool
}

func resolveAIHedgeDelay() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("AI_HEDGE_DELAY_MS")); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms >= 0 && ms <= 5000 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return 400 * time.Millisecond
}

func providerKind(p TextVariantProvider) string {
	switch v := p.(type) {
	case *GeminiClient:
		return ProviderGemini
	case *OpenAICompatibleProvider:
		return strings.ToLower(strings.TrimSpace(v.ProviderName))
	default:
		return ""
	}
}

// hedgeFirstPair runs the first healthy provider immediately and, if it hasn't
// answered within delay, launches the fastest healthy cross-provider backup
// (preferring Groq LPU) in parallel. First valid live response wins and cancels
// the slower call.
func (f *FailoverTextVariantProvider) hedgeFirstPair(ctx context.Context, req TextVariantRequest, healthy []TextVariantProvider, delay time.Duration) (*TextVariantResponse, []TextVariantProvider, bool) {
	if len(healthy) < 2 {
		return nil, healthy, false
	}
	primaryIdx := 0
	primaryKind := providerKind(healthy[0])
	secondaryIdx := -1
	for i := 1; i < len(healthy); i++ {
		if providerKind(healthy[i]) == ProviderGroq && primaryKind != ProviderGroq {
			secondaryIdx = i
			break
		}
	}
	if secondaryIdx == -1 {
		for i := 1; i < len(healthy); i++ {
			if providerKind(healthy[i]) != primaryKind {
				secondaryIdx = i
				break
			}
		}
	}
	if secondaryIdx == -1 {
		return nil, healthy, false
	}

	remaining := make([]TextVariantProvider, 0, len(healthy)-2)
	for i, p := range healthy {
		if i != primaryIdx && i != secondaryIdx {
			remaining = append(remaining, p)
		}
	}

	type hedgeResult struct {
		resp *TextVariantResponse
		err  error
	}
	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	ch := make(chan hedgeResult, 2)
	run := func(p TextVariantProvider) {
		r, err := p.DraftPlatformVariants(raceCtx, req)
		ch <- hedgeResult{resp: r, err: err}
	}

	go run(healthy[primaryIdx])
	launched := 1
	timer := time.NewTimer(delay)
	defer timer.Stop()

	for finished := 0; finished < launched; {
		select {
		case res := <-ch:
			finished++
			if res.err == nil && res.resp != nil && res.resp.Usage.ExecutionMode == ExecutionModeLive && len(res.resp.Variants) > 0 {
				cancel()
				return res.resp, remaining, true
			}
			// Primary failed before the hedge timer fired: launch backup immediately.
			if launched == 1 {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				launched = 2
				go run(healthy[secondaryIdx])
			}
		case <-timer.C:
			if launched == 1 {
				launched = 2
				go run(healthy[secondaryIdx])
			}
		case <-ctx.Done():
			cancel()
			return nil, remaining, false
		}
	}
	return nil, remaining, false
}

func (f *FailoverTextVariantProvider) DraftPlatformVariants(ctx context.Context, req TextVariantRequest) (*TextVariantResponse, error) {
	title := strings.TrimSpace(req.SourceTitle)
	notes := strings.TrimSpace(req.SourceNotes)
	if title == "" && notes == "" {
		return nil, errors.New("source material is empty; prefer skipping the slot over manufacturing filler")
	}

	// Automatically ground memes, trends, and timely references with live Google Search
	// so every model in the failover chain adapts posts with accurate current context.
	combinedSource := strings.TrimSpace(title + " " + notes)
	if strings.TrimSpace(req.LiveWebContext) == "" && NeedsLiveWebContext(combinedSource) {
		if webCtx := FetchLiveWebContext(ctx, "", "", nil, combinedSource); webCtx != "" {
			req.LiveWebContext = webCtx
		}
	}

	var healthy []TextVariantProvider
	var deferred []TextVariantProvider
	for _, provider := range f.Providers {
		if provider == nil {
			continue
		}
		if key := providerCooldownKey(provider); key != "" && isModelCoolingDown(key) {
			deferred = append(deferred, provider)
			continue
		}
		healthy = append(healthy, provider)
	}

	if resp, remaining, ok := f.hedgeFirstPair(ctx, req, healthy, resolveAIHedgeDelay()); ok {
		return resp, nil
	} else {
		healthy = remaining
	}

	var reasons []string
	for _, provider := range healthy {
		resp, err := provider.DraftPlatformVariants(ctx, req)
		if err == nil && resp != nil && resp.Usage.ExecutionMode == ExecutionModeLive && len(resp.Variants) > 0 {
			return resp, nil
		}
		if err != nil {
			reasons = append(reasons, err.Error())
		} else if resp != nil && resp.Usage.FallbackReason != "" {
			reasons = append(reasons, resp.Usage.FallbackReason)
		}
	}
	// If every healthy provider failed and some were skipped due to cooldown, probe them once before falling back.
	for _, provider := range deferred {
		resp, err := provider.DraftPlatformVariants(ctx, req)
		if err == nil && resp != nil && resp.Usage.ExecutionMode == ExecutionModeLive && len(resp.Variants) > 0 {
			return resp, nil
		}
		if err != nil {
			reasons = append(reasons, err.Error())
		} else if resp != nil && resp.Usage.FallbackReason != "" {
			reasons = append(reasons, resp.Usage.FallbackReason)
		}
	}

	reason := "all_providers_failed"
	if len(reasons) > 0 {
		reason = strings.Join(reasons, " | ")
	}
	if !f.DeterministicFallback {
		return nil, errors.New(reason)
	}
	return buildDeterministicFallback(req, "deterministic", reason), nil
}

func providerCooldownKey(p TextVariantProvider) string {
	switch v := p.(type) {
	case *GeminiClient:
		return modelCooldownKey(ProviderGemini, v.BaseURL, v.Model)
	case *OpenAICompatibleProvider:
		return modelCooldownKey(v.ProviderName, v.BaseURL, v.Model)
	default:
		return ""
	}
}

// NewGroqProvidersFromEnv constructs Groq primary + lightweight fallback providers
// from a single GROQ_API_KEY (or PERSONAL_OS_OPENAI_API_KEY).
func NewGroqProvidersFromEnv(enableFallback bool) []TextVariantProvider {
	apiKey := strings.TrimSpace(os.Getenv("GROQ_API_KEY"))
	if apiKey == "" {
		apiKey = strings.TrimSpace(os.Getenv("PERSONAL_OS_OPENAI_API_KEY"))
	}
	if apiKey == "" {
		return nil
	}
	baseURL := strings.TrimSpace(os.Getenv("GROQ_BASE_URL"))
	if baseURL == "" {
		baseURL = DefaultGroqBaseURL
	}
	primaryModel := strings.TrimSpace(os.Getenv("GROQ_MODEL"))
	if primaryModel == "" {
		primaryModel = DefaultGroqModel
	}
	models := []string{primaryModel}
	if primaryModel != FallbackGroqModel {
		models = append(models, FallbackGroqModel)
	}

	out := make([]TextVariantProvider, 0, len(models))
	for _, m := range models {
		out = append(out, &OpenAICompatibleProvider{
			BaseURL:               strings.TrimRight(baseURL, "/"),
			APIKey:                apiKey,
			Model:                 m,
			ProviderName:          ProviderGroq,
			DeterministicFallback: enableFallback,
			HTTPClient:            SharedHTTPClient(15 * time.Second),
		})
	}
	return out
}

// NewAutoFailoverProviderFromEnv builds a single-account multi-model + multi-provider
// failover chain: Gemini (Helium -> Hydrogen -> 3.5 Flash-Lite) -> Groq (120B -> 20B)
// -> OpenRouter (openrouter/free) -> Mistral (mistral-small-latest).
func NewAutoFailoverProviderFromEnv(defaultGeminiModel string, enableFallback bool) TextVariantProvider {
	var chain []TextVariantProvider

	geminiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	if geminiKey != "" {
		primaryGemini := strings.TrimSpace(os.Getenv("PERSONAL_OS_GEMINI_MODEL"))
		if primaryGemini == "" {
			primaryGemini = strings.TrimSpace(os.Getenv("GEMINI_MODEL"))
		}
		if primaryGemini == "" {
			if strings.TrimSpace(defaultGeminiModel) != "" && defaultGeminiModel != DefaultGeminiModel {
				primaryGemini = strings.TrimSpace(defaultGeminiModel)
			} else {
				primaryGemini = DefaultAutoGemini1
			}
		}
		thinkingLevel := strings.TrimSpace(os.Getenv("PERSONAL_OS_GEMINI_THINKING_LEVEL"))
		if thinkingLevel == "" {
			thinkingLevel = strings.TrimSpace(os.Getenv("GEMINI_THINKING_LEVEL"))
		}
		seen := map[string]bool{}
		for _, m := range []string{primaryGemini, DefaultAutoGemini2, DefaultAutoGemini3} {
			if m == "" || seen[m] {
				continue
			}
			seen[m] = true
			chain = append(chain, &GeminiClient{
				APIKey:                geminiKey,
				Model:                 m,
				ThinkingLevel:         thinkingLevel,
				DeterministicFallback: false,
				HTTPClient:            SharedHTTPClient(12 * time.Second),
			})
		}
	}

	if strings.TrimSpace(os.Getenv("GROQ_API_KEY")) != "" {
		chain = append(chain, NewGroqProvidersFromEnv(false)...)
	}

	if orKey := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")); orKey != "" {
		orModel := strings.TrimSpace(os.Getenv("OPENROUTER_MODEL"))
		if orModel == "" {
			orModel = DefaultOpenRouterModel
		}
		chain = append(chain, &OpenAICompatibleProvider{
			BaseURL:               DefaultOpenRouterURL,
			APIKey:                orKey,
			Model:                 orModel,
			ProviderName:          ProviderOpenRouter,
			DeterministicFallback: false,
			HTTPClient:            SharedHTTPClient(15 * time.Second),
		})
	}

	if mistralKey := strings.TrimSpace(os.Getenv("MISTRAL_API_KEY")); mistralKey != "" {
		mistralModel := strings.TrimSpace(os.Getenv("MISTRAL_MODEL"))
		if mistralModel == "" {
			mistralModel = DefaultMistralModel
		}
		chain = append(chain, &OpenAICompatibleProvider{
			BaseURL:               DefaultMistralBaseURL,
			APIKey:                mistralKey,
			Model:                 mistralModel,
			ProviderName:          ProviderMistral,
			DeterministicFallback: false,
			HTTPClient:            SharedHTTPClient(15 * time.Second),
		})
	}

	if len(chain) == 0 {
		return NewGeminiClientFromEnv(defaultGeminiModel, enableFallback)
	}
	return &FailoverTextVariantProvider{
		Providers:             chain,
		DeterministicFallback: enableFallback,
	}
}
