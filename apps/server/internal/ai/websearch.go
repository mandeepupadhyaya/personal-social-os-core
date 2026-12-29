package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	defaultWebSearchModel    = "gemini-2.5-flash"
	defaultWebSearchTimeout  = 1800 * time.Millisecond
	defaultWebSearchCacheTTL = 30 * time.Minute
	maxWebSearchCacheEntries = 128
)

type webSearchCacheEntry struct {
	value     string
	expiresAt time.Time
}

var (
	webSearchCacheMu sync.RWMutex
	webSearchCache   = make(map[string]webSearchCacheEntry)
)

// high-precision single-word triggers matched strictly on word boundaries
// so normal posts ("updated", "poverty", "today", "template") never trigger a search.
var webSearchWordTriggers = map[string]bool{
	"meme":        true,
	"memes":       true,
	"viral":       true,
	"trending":    true,
	"pov":         true,
	"ipl":         true,
	"oscars":      true,
	"grammys":     true,
	"controversy": true,
	"backlash":    true,
	"boycott":     true,
	"throwback":   true,
	"nostalgia":   true,
	"iykyk":       true,
}

// high-precision multi-word phrases for memes, trends, live events, and explicit web lookups.
var webSearchPhraseTriggers = []string{
	"reel trend",
	"audio trend",
	"meme template",
	"classic meme",
	"trending now",
	"what's trending",
	"whats trending",
	"used to be trending",
	"current trend",
	"pop culture",
	"search google",
	"google it",
	"look up",
	"lookup",
	"search online",
	"search the web",
	"check online",
	"latest news",
	"breaking news",
	"world cup",
	"met gala",
	"box office",
	"new trailer",
	"just dropped",
	"who won",
	"canon event",
	"roman empire",
	"let him cook",
}

// NeedsLiveWebContext returns true ONLY when a post draft or Alex prompt clearly
// references a meme, viral trend, pop-culture event, or explicit web lookup.
// Ordinary personal posts ("Today I launched an update", "Suggest hashtags") return false
// so they pay 0ms search latency.
func NeedsLiveWebContext(text string) bool {
	m := strings.ToLower(strings.TrimSpace(text))
	if len(m) < 4 {
		return false
	}
	for _, phrase := range webSearchPhraseTriggers {
		if strings.Contains(m, phrase) {
			return true
		}
	}
	// Tokenize on non-alphanumeric boundaries for exact word matching.
	words := strings.FieldsFunc(m, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, w := range words {
		if webSearchWordTriggers[w] {
			return true
		}
	}
	return false
}

// BotWebSearchQuery decides whether Alex should run a live web lookup for this turn
// and returns the focused query string (or "" to skip web search completely).
// It never runs on simple greetings/UI commands, and only inspects the active draft
// when the user is actually asking Alex to work on that draft.
func BotWebSearchQuery(msg, draftHeadline, draftBody string) string {
	cleanMsg := strings.TrimSpace(msg)
	if cleanMsg == "" || isSimpleBotQuery(cleanMsg) {
		return ""
	}
	if NeedsLiveWebContext(cleanMsg) {
		return cleanMsg
	}
	lowerMsg := strings.ToLower(cleanMsg)
	draftHints := []string{"draft", "post", "caption", "adapt", "rewrite", "improve", "fix this", "hook"}
	mentionsDraft := false
	for _, h := range draftHints {
		if strings.Contains(lowerMsg, h) {
			mentionsDraft = true
			break
		}
	}
	if !mentionsDraft {
		return ""
	}
	draftText := strings.TrimSpace(draftHeadline + " " + draftBody)
	if NeedsLiveWebContext(draftText) {
		return draftText
	}
	return ""
}

func resolveWebSearchTimeout() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("LIFTX_WEB_SEARCH_TIMEOUT_MS")); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms >= 500 && ms <= 10000 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return defaultWebSearchTimeout
}

func normalizeCacheKey(query string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(query))), " ")
}

func getCachedWebContext(key string) (string, bool) {
	webSearchCacheMu.RLock()
	entry, ok := webSearchCache[key]
	webSearchCacheMu.RUnlock()
	if !ok || time.Now().After(entry.expiresAt) {
		return "", false
	}
	return entry.value, true
}

func setCachedWebContext(key, val string) {
	webSearchCacheMu.Lock()
	defer webSearchCacheMu.Unlock()
	now := time.Now()
	if len(webSearchCache) >= maxWebSearchCacheEntries {
		for k, v := range webSearchCache {
			if now.After(v.expiresAt) {
				delete(webSearchCache, k)
			}
		}
		if len(webSearchCache) >= maxWebSearchCacheEntries {
			// Evict one arbitrary entry to stay strictly bounded in RAM.
			for k := range webSearchCache {
				delete(webSearchCache, k)
				break
			}
		}
	}
	webSearchCache[key] = webSearchCacheEntry{
		value:     val,
		expiresAt: now.Add(defaultWebSearchCacheTTL),
	}
}

// FetchLiveWebContext uses Gemini's native Google Search Grounding tool with the
// existing GEMINI_API_KEY to fetch a concise, factual brief of a meme, trend, or
// current topic (origin, meaning/punchline, current context, and live hashtags).
//
// Speed guarantees:
// - 30-minute in-memory cache (0ms on repeat queries/edits).
// - Thinking disabled (thinkingBudget: 0) + maxOutputTokens: 160 (~1.0-1.8s typical).
// - Hard 2.5s timeout: cancels cleanly and falls back to normal AI without blocking.
func FetchLiveWebContext(ctx context.Context, apiKey, baseURL string, client *http.Client, topic string) string {
	key := strings.TrimSpace(apiKey)
	if key == "" {
		key = strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	}
	query := strings.TrimSpace(topic)
	if key == "" || query == "" {
		return ""
	}
	if len([]rune(query)) > 400 {
		query = string([]rune(query)[:400])
	}

	cacheKey := normalizeCacheKey(query)
	if cached, hit := getCachedWebContext(cacheKey); hit {
		return cached
	}

	model := strings.TrimSpace(os.Getenv("LIFTX_WEB_SEARCH_MODEL"))
	if model == "" {
		model = defaultWebSearchModel
	}

	prompt := strings.Join([]string{
		"You are LIFTX's fast meme and trend lookup helper.",
		"Use Google Search to verify the exact meme, trend, viral reference, or live event below.",
		"Reply in plain text (max 75 words): 1) Origin + punchline/format, 2) Accurate context, 3) 3-5 live hashtags.",
		"If the input is purely personal with no external meme/trend/event, reply with NONE.",
		"",
		"Input: " + query,
	}, "\n")

	payload := map[string]any{
		"contents": []map[string]any{{
			"role":  "user",
			"parts": []map[string]string{{"text": prompt}},
		}},
		"tools": []map[string]any{
			{"google_search": map[string]any{}},
		},
		"generationConfig": map[string]any{
			"temperature":     0.2,
			"maxOutputTokens": 160,
			"thinkingConfig": map[string]any{
				"thinkingBudget": 0,
			},
		},
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return ""
	}

	endpoint := fmt.Sprintf(defaultGeminiEndpointFormat, model)
	if strings.TrimSpace(baseURL) != "" {
		endpoint = strings.TrimRight(baseURL, "/") + fmt.Sprintf("/v1beta/models/%s:generateContent", model)
	}

	timeout := resolveWebSearchTimeout()
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return ""
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", key)

	if client == nil {
		client = SharedHTTPClient(timeout + 500*time.Millisecond)
	}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		return ""
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return ""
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
		return ""
	}
	if len(decoded.Candidates) == 0 || len(decoded.Candidates[0].Content.Parts) == 0 {
		return ""
	}

	var sb strings.Builder
	for _, p := range decoded.Candidates[0].Content.Parts {
		if t := strings.TrimSpace(p.Text); t != "" {
			if sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(t)
		}
	}
	result := strings.TrimSpace(sb.String())
	if result == "" || strings.EqualFold(result, "NONE") || strings.HasPrefix(strings.ToUpper(result), "NONE.") {
		setCachedWebContext(cacheKey, "")
		return ""
	}
	setCachedWebContext(cacheKey, result)
	return result
}
