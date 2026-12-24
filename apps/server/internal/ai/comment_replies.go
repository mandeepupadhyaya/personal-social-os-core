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

// CommentReplyRequest holds the post + comment context for 1-click AI reply drafting.
type CommentReplyRequest struct {
	WorkspaceID   string `json:"workspace_id,omitempty" required:"false"`
	Platform      string `json:"platform,omitempty" required:"false"`
	PostText      string `json:"post_text,omitempty" required:"false"`
	CommentAuthor string `json:"comment_author,omitempty" required:"false"`
	CommentText   string `json:"comment_text"`
}

// CommentReplyResponse returns 3 short, human-sounding reply options.
type CommentReplyResponse struct {
	Replies  []string `json:"replies"`
	Provider string   `json:"provider"`
	Model    string   `json:"model"`
}

// DraftCommentReplies generates 3 concise, natural reply drafts for a live social comment
// using LIFTX's fast failover chain (Gemini Flash-Lite -> Groq 20B/120B -> OpenRouter -> local fallback).
func DraftCommentReplies(ctx context.Context, req CommentReplyRequest) (*CommentReplyResponse, error) {
	comment := strings.TrimSpace(req.CommentText)
	if comment == "" {
		return nil, errors.New("comment_text is required")
	}

	platform := strings.ToLower(strings.TrimSpace(req.Platform))
	if platform == "" {
		platform = "social"
	}
	postSnippet := truncateRunes(strings.TrimSpace(req.PostText), 320)
	author := strings.TrimSpace(req.CommentAuthor)

	systemPrompt := strings.Join([]string{
		"You are LIFTX's 1-click social comment reply assistant.",
		"Draft exactly 3 short, natural, human-sounding reply options to the user's comment below.",
		"Rules:",
		"1. Match the platform culture (" + platform + "): warm, conversational, zero corporate buzzwords, zero robotic filler.",
		"2. Make the 3 options distinct: (1) warm/appreciative, (2) conversational follow-up question to keep the thread going, (3) crisp/playful 1-liner.",
		"3. Keep each reply under 180 characters. Do NOT wrap replies in quotes. Never invent facts not in the post.",
		"4. Return ONLY valid JSON: {\"replies\":[\"...\",\"...\",\"...\"]}",
	}, "\n")

	userPayload, _ := json.Marshal(map[string]string{
		"platform":       platform,
		"post_excerpt":   postSnippet,
		"comment_author": author,
		"comment_text":   truncateRunes(comment, 400),
	})

	client := SharedHTTPClient(7 * time.Second)

	// 1. Gemini fast lane (flash-lite -> helium, minimal thinking)
	if geminiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")); geminiKey != "" {
		for _, model := range []string{DefaultAutoGemini3, DefaultAutoGemini1} {
			cdKey := modelCooldownKey(ProviderGemini, "", model)
			if isModelCoolingDown(cdKey) {
				continue
			}
			replies, err := callGeminiCommentReplies(ctx, client, geminiKey, model, systemPrompt, string(userPayload))
			if err == nil && len(replies) > 0 {
				recordModelSuccess(cdKey)
				return &CommentReplyResponse{
					Replies:  replies,
					Provider: ProviderGemini,
					Model:    model,
				}, nil
			}
			recordModelFailure(cdKey, statusCodeFromError(err))
		}
	}

	// 2. Groq fast lane (20B first for sub-second speed, then 120B)
	groqKey := strings.TrimSpace(os.Getenv("GROQ_API_KEY"))
	if groqKey == "" {
		groqKey = strings.TrimSpace(os.Getenv("PERSONAL_OS_OPENAI_API_KEY"))
	}
	if groqKey != "" {
		groqBase := strings.TrimSpace(os.Getenv("GROQ_BASE_URL"))
		if groqBase == "" {
			groqBase = DefaultGroqBaseURL
		}
		for _, model := range []string{FallbackGroqModel, DefaultGroqModel} {
			cdKey := modelCooldownKey(ProviderGroq, groqBase, model)
			if isModelCoolingDown(cdKey) {
				continue
			}
			replies, err := callOpenAICompatCommentReplies(ctx, client, groqBase, groqKey, model, systemPrompt, string(userPayload))
			if err == nil && len(replies) > 0 {
				recordModelSuccess(cdKey)
				return &CommentReplyResponse{
					Replies:  replies,
					Provider: ProviderGroq,
					Model:    model,
				}, nil
			}
			recordModelFailure(cdKey, statusCodeFromError(err))
		}
	}

	// 3. OpenRouter backup
	if orKey := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")); orKey != "" {
		orModel := strings.TrimSpace(os.Getenv("OPENROUTER_MODEL"))
		if orModel == "" {
			orModel = DefaultOpenRouterModel
		}
		if replies, err := callOpenAICompatCommentReplies(ctx, client, DefaultOpenRouterURL, orKey, orModel, systemPrompt, string(userPayload)); err == nil && len(replies) > 0 {
			return &CommentReplyResponse{
				Replies:  replies,
				Provider: ProviderOpenRouter,
				Model:    orModel,
			}, nil
		}
	}

	// 4. Deterministic zero-failure fallback
	return &CommentReplyResponse{
		Replies:  deterministicCommentReplies(author, comment),
		Provider: "deterministic",
		Model:    "fallback",
	}, nil
}

func callGeminiCommentReplies(ctx context.Context, client *http.Client, apiKey, model, systemPrompt, userJSON string) ([]string, error) {
	genCfg := map[string]any{
		"responseMimeType": "application/json",
		"maxOutputTokens":  240,
	}
	if supportsThinkingLevel(model) {
		genCfg["thinkingConfig"] = map[string]any{
			"thinkingLevel": resolveThinkingLevel(model, "minimal"),
		}
	}
	payload := map[string]any{
		"system_instruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": []map[string]any{{
			"role":  "user",
			"parts": []map[string]string{{"text": userJSON}},
		}},
		"generationConfig": genCfg,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	endpoint := fmt.Sprintf(defaultGeminiEndpointFormat, model, apiKey)
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &upstreamStatusError{provider: ProviderGemini, statusCode: resp.StatusCode}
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
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		return nil, err
	}
	if len(decoded.Candidates) == 0 || len(decoded.Candidates[0].Content.Parts) == 0 {
		return nil, errors.New("empty gemini reply candidate")
	}
	return parseCommentRepliesJSON(decoded.Candidates[0].Content.Parts[0].Text)
}

func callOpenAICompatCommentReplies(ctx context.Context, client *http.Client, baseURL, apiKey, model, systemPrompt, userJSON string) ([]string, error) {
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
	callCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &upstreamStatusError{provider: "openai-compat", statusCode: resp.StatusCode}
	}
	var decoded struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		return nil, err
	}
	if len(decoded.Choices) == 0 {
		return nil, errors.New("empty reply choices")
	}
	return parseCommentRepliesJSON(decoded.Choices[0].Message.Content)
}

func parseCommentRepliesJSON(rawText string) ([]string, error) {
	clean := strings.TrimSpace(rawText)
	clean = strings.TrimPrefix(clean, "```json")
	clean = strings.TrimPrefix(clean, "```")
	clean = strings.TrimSuffix(clean, "```")
	clean = strings.TrimSpace(clean)

	var decoded struct {
		Replies []string `json:"replies"`
	}
	if err := json.Unmarshal([]byte(clean), &decoded); err != nil {
		return nil, err
	}
	out := make([]string, 0, 3)
	for _, r := range decoded.Replies {
		t := strings.TrimSpace(r)
		if t != "" {
			out = append(out, truncateRunes(t, 220))
		}
		if len(out) == 3 {
			break
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no valid replies parsed")
	}
	return out, nil
}

func deterministicCommentReplies(author, comment string) []string {
	prefix := ""
	if clean := strings.TrimSpace(strings.TrimPrefix(author, "@")); clean != "" && !strings.EqualFold(clean, "user") {
		first := strings.Fields(clean)[0]
		if len(first) <= 20 {
			prefix = first + ", "
		}
	}
	if strings.Contains(comment, "?") {
		return []string{
			"Great question! Happy to share more details on how this works.",
			"Thanks for asking — let me break down the exact steps for you!",
			"Appreciate you bringing this up! Which part are you most curious about?",
		}
	}
	return []string{
		"Appreciate this " + strings.TrimSuffix(prefix, ", ") + "— glad it resonated!",
		"Thanks so much for chiming in! What has your experience been with this?",
		"Means a lot — more updates on this coming soon!",
	}
}
