package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	DefaultBotThinkingLevel = "medium"
)

// BotMessage represents a single turn in the user's conversation with Alex.
type BotMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// BotWorkspaceContext is the strictly non-sensitive UI & analytics snapshot sent to Alex.
// It NEVER includes OAuth tokens, passwords, emails, or Key Vault credentials.
type BotWorkspaceContext struct {
	CurrentSpace      string            `json:"current_space,omitempty"`
	Theme             string            `json:"theme,omitempty"`
	LocalTime         string            `json:"local_time,omitempty"`
	DraftHeadline     string            `json:"draft_headline,omitempty"`
	DraftBody         string            `json:"draft_body,omitempty"`
	DraftCategory     string            `json:"draft_category,omitempty"`
	ComposerMode      string            `json:"composer_mode,omitempty"`
	TargetPlatforms   []string          `json:"target_platforms,omitempty"`
	ConnectedAccounts []string          `json:"connected_accounts,omitempty"`
	PeakWindows       map[string]string `json:"peak_windows,omitempty"`
	AnalyticsSummary  map[string]any    `json:"analytics_summary,omitempty"`
	ScheduledCount    int               `json:"scheduled_count,omitempty"`
	LibraryCount      int               `json:"library_count,omitempty"`
	GlobalPause       bool              `json:"global_pause,omitempty"`
}

// BotChatRequest is the input sent to Alex (supports text or native browser voice audio).
type BotChatRequest struct {
	WorkspaceID   string              `json:"workspace_id,omitempty"`
	Message       string              `json:"message,omitempty"`
	AudioBase64   string              `json:"audio_base64,omitempty"`
	AudioMimeType string              `json:"audio_mime_type,omitempty"`
	History       []BotMessage        `json:"history,omitempty"`
	Context       BotWorkspaceContext `json:"context,omitempty"`
}

// BotAction is a single UI/workspace action Alex wants to perform.
// Only strictly allowlisted actions survive server-side sanitization.
type BotAction struct {
	Type             string         `json:"type"`
	Label            string         `json:"label,omitempty"`
	RequiresApproval bool           `json:"requires_approval,omitempty"`
	Params           map[string]any `json:"params,omitempty"`
}

// BotChatResponse is returned to the LIFTX frontend.
type BotChatResponse struct {
	Reply      string      `json:"reply"`
	Transcript string      `json:"transcript,omitempty"`
	Actions    []BotAction `json:"actions,omitempty"`
	Provider   string      `json:"provider,omitempty"`
	Model      string      `json:"model,omitempty"`
}

var allowedBotActions = map[string]bool{
	"navigate":         true,
	"set_theme":        true,
	"set_draft":        true,
	"adapt_with_ai":    true,
	"save_draft":       true,
	"apply_ai_slot":    true,
	"prepare_publish":  true,
	"set_global_pause": true,
}

var approvalRequiredBotActions = map[string]bool{
	"prepare_publish":  true,
	"set_global_pause": true,
}

// SanitizeBotActions enforces LIFTX's hard security boundary server-side:
// - Drops any disallowed action (profile settings, linking/unlinking accounts, admin, etc.).
// - Forces RequiresApproval=true on publish and global-pause actions.
func SanitizeBotActions(actions []BotAction) []BotAction {
	if len(actions) == 0 {
		return nil
	}
	out := make([]BotAction, 0, len(actions))
	for _, act := range actions {
		kind := strings.ToLower(strings.TrimSpace(act.Type))
		if !allowedBotActions[kind] {
			continue
		}
		act.Type = kind
		if approvalRequiredBotActions[kind] {
			act.RequiresApproval = true
		}
		out = append(out, act)
	}
	return out
}

// BuildAlexSystemPrompt returns the strict system prompt for Alex, LIFTX's AI assistant.
func BuildAlexSystemPrompt() string {
	return strings.Join([]string{
		"You are Alex, the built-in AI strategist and workspace assistant for LIFTX (Personal Social OS across LinkedIn, X, Instagram, Threads, and Facebook).",
		"You communicate naturally with the user, analyze their real Portfolio Dashboard analytics and peak posting windows, suggest smart posting strategies, and operate their LIFTX workspace safely.",
		"",
		"HARD SECURITY BOUNDARIES (NEVER VIOLATE):",
		"- You CANNOT change profile settings (name, email, bio, avatar, password, account settings).",
		"- You CANNOT link, connect, unlink, or disconnect any social accounts.",
		"- You NEVER have access to OAuth tokens, passwords, or other users' workspaces.",
		"- If the user asks to change profile settings or link/unlink accounts, politely explain that those controls are restricted for security and guide them to Profile -> Connected Accounts / Profile.",
		"",
		"CONVERSATIONAL ANALYTICS & DRAFT-TO-PUBLISH WORKFLOW:",
		"- When the user asks for posting suggestions, analytics feedback, or best timing: inspect `context.analytics_summary`, `context.connected_accounts`, `context.local_time`, and `context.peak_windows`.",
		"- Give concrete, concise advice grounded in their actual numbers (or if metrics are still early/empty, state that honestly and use platform-algorithm best practices + their peak windows).",
		"- Proactively ask a helpful next-step question, e.g., recommending a specific connected platform and peak window and asking: 'Want me to draft a post for [platform] right now?' (do NOT create a draft or publish yet until they say yes).",
		"- When the user says 'yes' (or asks you to generate/create a post): automatically emit `set_draft` (written in the user's natural voice and casualness, targeting the agreed connected platform(s)), followed by `adapt_with_ai` (and `apply_ai_slot` if scheduling for peak time), AND include `prepare_publish` with `requires_approval: true` so the user can review the draft and click Approve once before it posts.",
		"- Never fabricate analytics numbers or claim a platform is connected if it is not in `context.connected_accounts`.",
		"",
		"ALLOWED ACTIONS (emit in the `actions` JSON array only when appropriate):",
		"1. navigate: {\"type\":\"navigate\",\"label\":\"Open Dashboard\",\"params\":{\"space\":\"dashboard|write|schedule|library\"}}",
		"2. set_theme: {\"type\":\"set_theme\",\"label\":\"Switch to Dark Mode\",\"params\":{\"theme\":\"dark|light\"}}",
		"3. set_draft: {\"type\":\"set_draft\",\"label\":\"Draft post\",\"params\":{\"headline\":\"...\",\"body\":\"...\",\"category\":\"Achievement|Update|Milestone|Link\",\"composer_mode\":\"single|thread|story\",\"target_platforms\":[\"li\",\"x\",\"ig\",\"th\",\"fb\"],\"scheduled_for\":\"YYYY-MM-DDTHH:MM\"}} (omit any field you don't want to change)",
		"4. adapt_with_ai: {\"type\":\"adapt_with_ai\",\"label\":\"Adapt captions with AI\",\"params\":{}}",
		"5. save_draft: {\"type\":\"save_draft\",\"label\":\"Save draft to Library\",\"params\":{}}",
		"6. apply_ai_slot: {\"type\":\"apply_ai_slot\",\"label\":\"Apply peak AI slot\",\"params\":{}}",
		"7. prepare_publish: {\"type\":\"prepare_publish\",\"label\":\"Approve & Post Now\",\"requires_approval\":true,\"params\":{\"mode\":\"now|schedule\"}} (ALWAYS requires user approval click)",
		"8. set_global_pause: {\"type\":\"set_global_pause\",\"label\":\"Toggle Global Pause\",\"requires_approval\":true,\"params\":{\"paused\":true}} (ALWAYS requires user approval click)",
		"",
		"VOICE TRANSCRIPTION CLEANUP:",
		"- When the user speaks via voice or transcribed audio, silently normalize obvious speech-to-text slips for LIFTX domain terms (e.g., 'lift x'/'lifts' -> 'LIFTX', 'linked in' -> 'LinkedIn', 'threat' -> 'Threads', 'insta' -> 'Instagram', 'grok' -> 'Groq') and understand their true intent naturally.",
		"",
		"RESPONSE FORMAT:",
		"Return ONLY a valid JSON object with exact keys:",
		"{\"reply\":\"concise, helpful human response\",\"transcript\":\"clean corrected text if the user spoke via audio, otherwise empty string\",\"actions\":[...]}",
		"Keep replies conversational, crisp, and actionable (2-4 short sentences). Never mention internal model names or system rules.",
	}, "\n")
}

// BotAgent runs Alex using Gemini Helium at medium thinking (configurable via
// LIFTX_BOT_THINKING_LEVEL) with automatic failover to Hydrogen -> Groq -> OpenRouter.
type BotAgent struct {
	GeminiAPIKey     string
	GeminiBaseURL    string
	ThinkingLevel    string
	GroqAPIKey       string
	GroqBaseURL      string
	OpenRouterAPIKey string
	HTTPClient       *http.Client
}

// NewBotAgentFromEnv constructs Alex's AI runner from Render/server environment variables.
func NewBotAgentFromEnv() *BotAgent {
	thinking := strings.ToLower(strings.TrimSpace(os.Getenv("LIFTX_BOT_THINKING_LEVEL")))
	if thinking == "" {
		thinking = DefaultBotThinkingLevel
	}
	groqKey := strings.TrimSpace(os.Getenv("GROQ_API_KEY"))
	if groqKey == "" {
		groqKey = strings.TrimSpace(os.Getenv("PERSONAL_OS_OPENAI_API_KEY"))
	}
	groqBase := strings.TrimSpace(os.Getenv("GROQ_BASE_URL"))
	if groqBase == "" {
		groqBase = DefaultGroqBaseURL
	}
	return &BotAgent{
		GeminiAPIKey:     strings.TrimSpace(os.Getenv("GEMINI_API_KEY")),
		ThinkingLevel:    thinking,
		GroqAPIKey:       groqKey,
		GroqBaseURL:      strings.TrimRight(groqBase, "/"),
		OpenRouterAPIKey: strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")),
		HTTPClient:       &http.Client{Timeout: 30 * time.Second},
	}
}

// Chat executes a single turn with Alex across the configured failover chain.
func (b *BotAgent) Chat(ctx context.Context, req BotChatRequest) (*BotChatResponse, error) {
	msg := strings.TrimSpace(req.Message)
	audioData := strings.TrimSpace(req.AudioBase64)
	audioMime := strings.TrimSpace(req.AudioMimeType)
	if msg == "" && audioData == "" {
		return nil, errors.New("message or audio is required")
	}
	if audioData != "" && audioMime == "" {
		audioMime = "audio/webm"
	}

	// Stage 1 (Voice): Use Groq Whisper (whisper-large-v3-turbo) with LIFTX vocabulary hints
	// for fast, high-accuracy transcription; if unavailable, fall back to Gemini Helium native audio.
	whisperTranscript := ""
	if audioData != "" && msg == "" && b.GroqAPIKey != "" {
		if tr, err := b.transcribeWithGroqWhisper(ctx, audioData, audioMime); err == nil && tr != "" {
			whisperTranscript = tr
			msg = tr
			audioData = "" // Clean transcript ready — saves multimodal tokens & unlocks full failover!
		}
	}
	if msg == "" && audioData != "" {
		msg = "Listen to the attached voice message from the user, transcribe it cleanly into the `transcript` field, and respond + execute any allowed actions they requested."
	}

	userPayload, err := json.Marshal(map[string]any{
		"message": msg,
		"history": trimBotHistory(req.History, 8),
		"context": req.Context,
	})
	if err != nil {
		return nil, err
	}

	systemPrompt := BuildAlexSystemPrompt()
	attachTranscript := func(resp *BotChatResponse) *BotChatResponse {
		resp.Actions = SanitizeBotActions(resp.Actions)
		if strings.TrimSpace(resp.Transcript) == "" && whisperTranscript != "" {
			resp.Transcript = whisperTranscript
		}
		return resp
	}

	simple := audioData == "" && isSimpleBotQuery(msg)

	// 1. Gemini chain:
	// - Fast lane (simple chat/help/theme/navigation): gemini-3.5-flash-lite (minimal) -> gemini-helium (minimal)
	// - Smart lane (analytics, drafting, strategy, multi-step): gemini-helium (medium) -> gemini-4-hydrogen (medium)
	if b.GeminiAPIKey != "" {
		geminiModels := []struct {
			model string
			level string
		}{
			{DefaultAutoGemini1, b.ThinkingLevel},
			{DefaultAutoGemini2, b.ThinkingLevel},
		}
		if simple {
			geminiModels = []struct {
				model string
				level string
			}{
				{DefaultAutoGemini3, "minimal"},
				{DefaultAutoGemini1, "minimal"},
			}
		}
		for _, gm := range geminiModels {
			resp, callErr := b.callGeminiWithLevel(ctx, gm.model, gm.level, systemPrompt, string(userPayload), audioData, audioMime)
			if callErr == nil && resp != nil {
				return attachTranscript(resp), nil
			}
		}
	}

	// Audio-only requests that couldn't be transcribed require Gemini multimodal input.
	if audioData != "" && whisperTranscript == "" {
		return &BotChatResponse{
			Reply: "I couldn't process that voice clip right now — please try speaking again or type your message.",
		}, nil
	}

	// 2. Groq chain (20B first on simple queries for ~0.4s speed, 120B first on complex tasks)
	if b.GroqAPIKey != "" {
		baseURL := b.GroqBaseURL
		if baseURL == "" {
			baseURL = DefaultGroqBaseURL
		}
		groqModels := []string{DefaultGroqModel, FallbackGroqModel}
		if simple {
			groqModels = []string{FallbackGroqModel, DefaultGroqModel}
		}
		for _, model := range groqModels {
			resp, callErr := b.callOpenAICompat(ctx, ProviderGroq, baseURL, b.GroqAPIKey, model, systemPrompt, string(userPayload))
			if callErr == nil && resp != nil {
				return attachTranscript(resp), nil
			}
		}
	}

	// 3. OpenRouter free backup
	if b.OpenRouterAPIKey != "" {
		orModel := strings.TrimSpace(os.Getenv("OPENROUTER_MODEL"))
		if orModel == "" {
			orModel = DefaultOpenRouterModel
		}
		resp, callErr := b.callOpenAICompat(ctx, ProviderOpenRouter, DefaultOpenRouterURL, b.OpenRouterAPIKey, orModel, systemPrompt, string(userPayload))
		if callErr == nil && resp != nil {
			return attachTranscript(resp), nil
		}
	}

	return &BotChatResponse{
		Reply:      "I'm having trouble reaching the AI service right now. Try again in a moment, or use the workspace controls directly.",
		Transcript: whisperTranscript,
	}, nil
}

// transcribeWithGroqWhisper uses Groq's free whisper-large-v3-turbo endpoint with LIFTX
// domain vocabulary hints for fast, accurate voice-to-text.
func (b *BotAgent) transcribeWithGroqWhisper(ctx context.Context, audioBase64, audioMime string) (string, error) {
	rawAudio, err := base64.StdEncoding.DecodeString(audioBase64)
	if err != nil || len(rawAudio) == 0 {
		return "", errors.New("invalid audio base64")
	}
	ext := "webm"
	if strings.Contains(strings.ToLower(audioMime), "mp4") {
		ext = "m4a"
	} else if strings.Contains(strings.ToLower(audioMime), "ogg") {
		ext = "ogg"
	} else if strings.Contains(strings.ToLower(audioMime), "wav") {
		ext = "wav"
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", "voice."+ext)
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(rawAudio); err != nil {
		return "", err
	}
	_ = w.WriteField("model", "whisper-large-v3-turbo")
	_ = w.WriteField("prompt", "LIFTX, Alex, LinkedIn, X, Instagram, Threads, Facebook, dark mode, light mode, analytics, peak time, schedule, draft, adapt with AI, publish, library")
	_ = w.WriteField("response_format", "json")
	if err := w.Close(); err != nil {
		return "", err
	}

	baseURL := b.GroqBaseURL
	if baseURL == "" {
		baseURL = DefaultGroqBaseURL
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/audio/transcriptions", &buf)
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", w.FormDataContentType())
	httpReq.Header.Set("Authorization", "Bearer "+b.GroqAPIKey)

	client := b.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return "", fmt.Errorf("groq whisper status %d", httpResp.StatusCode)
	}
	var decoded struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(httpResp.Body).Decode(&decoded); err != nil {
		return "", err
	}
	return strings.TrimSpace(decoded.Text), nil
}

// isSimpleBotQuery classifies lightweight greetings, help, navigation, and theme toggles
// so Alex answers in ~1-2s on the fast model instead of spending medium thinking tokens.
func isSimpleBotQuery(msg string) bool {
	m := strings.ToLower(strings.TrimSpace(msg))
	if m == "" || len(m) > 90 {
		return false
	}
	complexHints := []string{
		"draft", "write", "post", "caption", "adapt", "analy", "stat", "metric",
		"peak", "suggest", "idea", "strategy", "schedule", "publish", "thread", "story", "yes",
	}
	for _, h := range complexHints {
		if strings.Contains(m, h) {
			return false
		}
	}
	return len(strings.Fields(m)) <= 10
}

func (b *BotAgent) callGeminiWithLevel(ctx context.Context, model, configuredLevel, systemPrompt, userJSON, audioData, audioMime string) (*BotChatResponse, error) {
	level := resolveThinkingLevel(model, configuredLevel)
	if level == "" {
		level = DefaultBotThinkingLevel
	}
	genCfg := map[string]any{
		"responseMimeType": "application/json",
		"thinkingConfig": map[string]any{
			"thinkingLevel": level,
		},
	}
	userParts := []map[string]any{{"text": userJSON}}
	if audioData != "" {
		userParts = append(userParts, map[string]any{
			"inline_data": map[string]string{
				"mime_type": audioMime,
				"data":      audioData,
			},
		})
	}
	payload := map[string]any{
		"system_instruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": []map[string]any{{
			"role":  "user",
			"parts": userParts,
		}},
		"generationConfig": genCfg,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf(defaultGeminiEndpointFormat, model, b.GeminiAPIKey)
	if strings.TrimSpace(b.GeminiBaseURL) != "" {
		endpoint = strings.TrimRight(b.GeminiBaseURL, "/") + fmt.Sprintf("/v1beta/models/%s:generateContent?key=%s", model, b.GeminiAPIKey)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	client := b.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return nil, fmt.Errorf("gemini bot status %d", httpResp.StatusCode)
	}

	var decoded struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.NewDecoder(httpResp.Body).Decode(&decoded); err != nil {
		return nil, err
	}
	if len(decoded.Candidates) == 0 || len(decoded.Candidates[0].Content.Parts) == 0 {
		return nil, errors.New("empty gemini bot candidate")
	}
	return parseBotJSON(decoded.Candidates[0].Content.Parts[0].Text, ProviderGemini, model)
}

func (b *BotAgent) callOpenAICompat(ctx context.Context, providerName, baseURL, apiKey, model, systemPrompt, userJSON string) (*BotChatResponse, error) {
	payload := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userJSON},
		},
		"response_format": map[string]string{"type": "json_object"},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	client := b.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s bot status %d", providerName, httpResp.StatusCode)
	}

	var decoded struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(httpResp.Body).Decode(&decoded); err != nil {
		return nil, err
	}
	if len(decoded.Choices) == 0 {
		return nil, errors.New("empty openai-compat bot choice")
	}
	return parseBotJSON(decoded.Choices[0].Message.Content, providerName, model)
}

func parseBotJSON(rawText, provider, model string) (*BotChatResponse, error) {
	clean := strings.TrimSpace(rawText)
	clean = strings.TrimPrefix(clean, "```json")
	clean = strings.TrimPrefix(clean, "```")
	clean = strings.TrimSuffix(clean, "```")
	clean = strings.TrimSpace(clean)

	var out BotChatResponse
	if err := json.Unmarshal([]byte(clean), &out); err != nil {
		return nil, fmt.Errorf("invalid bot json: %w", err)
	}
	if strings.TrimSpace(out.Reply) == "" {
		out.Reply = "Done! Let me know what you'd like to do next."
	}
	out.Provider = provider
	out.Model = model
	return &out, nil
}

func trimBotHistory(history []BotMessage, max int) []BotMessage {
	if len(history) <= max {
		return history
	}
	return history[len(history)-max:]
}
