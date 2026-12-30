package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	nicheCommentCacheTTL     = 5 * time.Minute
	nicheCommentCacheMaxSize = 128
	nicheDiscoverCacheTTL    = 15 * time.Minute
	nicheDiscoverCacheMax    = 64
)

type nicheCommentCacheEntry struct {
	expiresAt time.Time
	resp      NicheCommentResponse
}

type nicheDiscoverCacheEntry struct {
	expiresAt time.Time
	resp      NicheDiscoverResponse
}

var (
	nicheCommentCacheMu  sync.RWMutex
	nicheCommentCache    = make(map[string]nicheCommentCacheEntry)
	nicheDiscoverCacheMu sync.RWMutex
	nicheDiscoverCache   = make(map[string]nicheDiscoverCacheEntry)
)

// NicheCommentRequest holds context for drafting contextual comments on another creator's post.
type NicheCommentRequest struct {
	WorkspaceID string `json:"workspace_id,omitempty" required:"false"`
	Platform    string `json:"platform,omitempty" required:"false"`
	Niche       string `json:"niche,omitempty" required:"false"`
	Tone        string `json:"tone,omitempty" required:"false"`
	PostURL     string `json:"post_url,omitempty" required:"false"`
	PostAuthor  string `json:"post_author,omitempty" required:"false"`
	PostText    string `json:"post_text"`
}

// NicheCommentResponse returns 3 distinct, non-spammy comment drafts for human review.
type NicheCommentResponse struct {
	Comments []string `json:"comments"`
	Provider string   `json:"provider"`
	Model    string   `json:"model"`
	Cached   bool     `json:"cached,omitempty"`
}

// NicheDiscoverRequest searches for recent public posts in the user's niche.
type NicheDiscoverRequest struct {
	WorkspaceID string `json:"workspace_id,omitempty" required:"false"`
	Platform    string `json:"platform,omitempty" required:"false"`
	Niche       string `json:"niche"`
	Keywords    string `json:"keywords,omitempty" required:"false"`
	Limit       int    `json:"limit,omitempty" required:"false"`
}

// DiscoveredNichePost represents a verified public post link returned from search grounding.
type DiscoveredNichePost struct {
	Platform string `json:"platform"`
	Title    string `json:"title"`
	Snippet  string `json:"snippet"`
	URL      string `json:"url"`
	Source   string `json:"source"`
}

// NicheDiscoverResponse wraps discovered public posts plus an honest notice when unavailable.
type NicheDiscoverResponse struct {
	Posts    []DiscoveredNichePost `json:"posts"`
	Provider string                `json:"provider"`
	Notice   string                `json:"notice,omitempty"`
	Cached   bool                  `json:"cached,omitempty"`
}

func nicheCommentKey(platform, tone, niche, postText string) string {
	h := sha256.Sum256([]byte(platform + "\x00" + tone + "\x00" + niche + "\x00" + postText))
	return hex.EncodeToString(h[:])
}

func getCachedNicheComments(key string) (*NicheCommentResponse, bool) {
	nicheCommentCacheMu.RLock()
	entry, ok := nicheCommentCache[key]
	nicheCommentCacheMu.RUnlock()
	if !ok || !time.Now().Before(entry.expiresAt) {
		return nil, false
	}
	cp := entry.resp
	cp.Cached = true
	return &cp, true
}

func setCachedNicheComments(key string, resp *NicheCommentResponse) {
	if resp == nil || len(resp.Comments) == 0 || resp.Provider == "deterministic" {
		return
	}
	now := time.Now()
	nicheCommentCacheMu.Lock()
	defer nicheCommentCacheMu.Unlock()
	if len(nicheCommentCache) >= nicheCommentCacheMaxSize {
		for k, v := range nicheCommentCache {
			if !now.Before(v.expiresAt) {
				delete(nicheCommentCache, k)
			}
		}
		if len(nicheCommentCache) >= nicheCommentCacheMaxSize {
			for k := range nicheCommentCache {
				delete(nicheCommentCache, k)
				break
			}
		}
	}
	nicheCommentCache[key] = nicheCommentCacheEntry{expiresAt: now.Add(nicheCommentCacheTTL), resp: *resp}
}

func normalizeNichePlatform(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "li", "linkedin":
		return "linkedin"
	case "x", "twitter":
		return "x"
	case "ig", "instagram":
		return "instagram"
	case "th", "threads":
		return "threads"
	case "fb", "facebook":
		return "facebook"
	default:
		return "all"
	}
}

func nicheToneInstruction(tone string) string {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "founder":
		return "Tone: calm founder/builder peer — share a grounded observation or lesson without hype."
	case "casual":
		return "Tone: relaxed, friendly, conversational peer-to-peer."
	case "punchy":
		return "Tone: crisp, short, high-signal 1-2 line take."
	case "educational":
		return "Tone: thoughtful, add one practical takeaway or nuanced counterpoint."
	case "hinglish":
		return "Tone: natural everyday Hinglish (Roman-script Hindi + English blend, never forced)."
	default:
		return "Tone: match the natural voice of the post — human, warm, and genuinely curious."
	}
}

// BuildNicheCommentSystemPrompt builds the prompt enforcing anti-spam, human-sounding comments.
func BuildNicheCommentSystemPrompt(platform, niche, tone string) string {
	plat := normalizeNichePlatform(platform)
	if plat == "all" {
		plat = "social"
	}
	lines := []string{
		"You are LIFTX's niche engagement assistant drafting comments for a human to review before posting.",
		"Draft exactly 3 distinct, genuinely thoughtful comments on another creator's post below.",
		"Rules:",
		"1. Reference specific ideas from the post itself — never write generic spam like 'Great post!', 'Love this!', 'Check out my profile', or 'DM me'.",
		"2. Make the 3 options distinct: (1) insightful add-on extending the post's point, (2) authentic question inviting discussion, (3) crisp relatable reaction/take.",
		"3. Match " + plat + " culture and stay under 240 characters per comment. Do not wrap in quotes or add hashtags unless natural.",
		"4. " + nicheToneInstruction(tone),
	}
	if n := strings.TrimSpace(niche); n != "" {
		lines = append(lines, "Creator niche context: "+truncateRunes(n, 160))
	}
	lines = append(lines, `5. Return ONLY valid JSON: {"replies":["...","...","..."]}`)
	return strings.Join(lines, "\n")
}

// DraftNicheComments drafts 3 contextual comments for another creator's post using LIFTX's fast failover chain.
func DraftNicheComments(ctx context.Context, req NicheCommentRequest) (*NicheCommentResponse, error) {
	postText := strings.TrimSpace(req.PostText)
	if postText == "" {
		return nil, errors.New("post_text is required")
	}

	platform := normalizeNichePlatform(req.Platform)
	tone := strings.ToLower(strings.TrimSpace(req.Tone))
	if tone == "" {
		tone = "auto"
	}
	niche := strings.TrimSpace(req.Niche)
	author := strings.TrimSpace(req.PostAuthor)
	snippet := truncateRunes(postText, 700)

	cKey := nicheCommentKey(platform, tone, niche, snippet)
	if cached, hit := getCachedNicheComments(cKey); hit {
		return cached, nil
	}

	systemPrompt := BuildNicheCommentSystemPrompt(platform, niche, tone)
	userPayload, _ := json.Marshal(map[string]string{
		"platform":    platform,
		"niche":       niche,
		"post_author": author,
		"post_text":   snippet,
	})

	client := SharedHTTPClient(6 * time.Second)

	// 1. Groq fast lane (20B -> 120B)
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
			comments, err := callOpenAICompatCommentReplies(ctx, client, groqBase, groqKey, model, systemPrompt, string(userPayload))
			if err == nil && len(comments) > 0 {
				recordModelSuccess(cdKey)
				out := &NicheCommentResponse{Comments: sanitizeNicheComments(comments), Provider: ProviderGroq, Model: model}
				setCachedNicheComments(cKey, out)
				return out, nil
			}
			recordModelFailure(cdKey, statusCodeFromError(err))
		}
	}

	// 2. Gemini fast lane (flash-lite -> helium)
	if geminiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")); geminiKey != "" {
		for _, model := range []string{DefaultAutoGemini3, DefaultAutoGemini1} {
			cdKey := modelCooldownKey(ProviderGemini, "", model)
			if isModelCoolingDown(cdKey) {
				continue
			}
			comments, err := callGeminiCommentReplies(ctx, client, geminiKey, model, systemPrompt, string(userPayload))
			if err == nil && len(comments) > 0 {
				recordModelSuccess(cdKey)
				out := &NicheCommentResponse{Comments: sanitizeNicheComments(comments), Provider: ProviderGemini, Model: model}
				setCachedNicheComments(cKey, out)
				return out, nil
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
		if comments, err := callOpenAICompatCommentReplies(ctx, client, DefaultOpenRouterURL, orKey, orModel, systemPrompt, string(userPayload)); err == nil && len(comments) > 0 {
			return &NicheCommentResponse{Comments: sanitizeNicheComments(comments), Provider: ProviderOpenRouter, Model: orModel}, nil
		}
	}

	// 4. Deterministic fallback (never returns empty/error)
	return &NicheCommentResponse{
		Comments: deterministicNicheComments(author, postText, tone),
		Provider: "deterministic",
		Model:    "fallback",
	}, nil
}

func sanitizeNicheComments(in []string) []string {
	out := make([]string, 0, len(in))
	for _, c := range in {
		clean := strings.Trim(strings.TrimSpace(c), `"'`)
		if clean != "" {
			out = append(out, truncateRunes(clean, 240))
		}
	}
	return out
}

func extractFocusTopic(postText string) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(postText)), " ")
	if clean == "" {
		return "this"
	}
	words := strings.Fields(clean)
	if len(words) > 7 {
		words = words[:7]
	}
	topic := strings.Trim(strings.Join(words, " "), ".,!?;:\"'()[]{}")
	return truncateRunes(topic, 52)
}

func deterministicNicheComments(author, postText, tone string) []string {
	topic := extractFocusTopic(postText)
	name := ""
	if clean := strings.TrimSpace(strings.TrimPrefix(author, "@")); clean != "" {
		first := strings.Fields(clean)[0]
		if len(first) <= 20 {
			name = first + ", "
		}
	}
	if strings.EqualFold(strings.TrimSpace(tone), "hinglish") {
		return []string{
			fmt.Sprintf("Sahi point hai %s— \"%s\" pe real execution hi sabse bada difference banata hai.", name, topic),
			fmt.Sprintf("Interesting take on \"%s\"! Isme tumhare liye sabse toughest part kya tha?", topic),
			fmt.Sprintf("Totally relatable point around \"%s\" — bookmarking this to revisit.", topic),
		}
	}
	return []string{
		fmt.Sprintf("Sharp point on \"%s\" — %sthe gap between theory and shipping is usually where the real lessons show up.", topic, name),
		fmt.Sprintf("Curious how you'd approach \"%s\" when starting from scratch today — what's the first thing you'd cut?", topic),
		fmt.Sprintf("This take on \"%s\" hits home. More teams need to hear the unglamorous part too.", topic),
	}
}

func platformSearchSite(platform string) (site, hostMatch string) {
	switch normalizeNichePlatform(platform) {
	case "linkedin":
		return "site:linkedin.com/posts", "linkedin.com"
	case "x":
		return "(site:x.com OR site:twitter.com)", "x.com"
	case "instagram":
		return "site:instagram.com/p", "instagram.com"
	case "threads":
		return "site:threads.net", "threads.net"
	case "facebook":
		return "site:facebook.com", "facebook.com"
	default:
		return "(site:linkedin.com/posts OR site:x.com OR site:threads.net)", ""
	}
}

func inferPlatformFromURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "linkedin"
	}
	h := strings.ToLower(u.Hostname())
	switch {
	case strings.Contains(h, "linkedin.com"):
		return "li"
	case strings.Contains(h, "x.com") || strings.Contains(h, "twitter.com"):
		return "x"
	case strings.Contains(h, "instagram.com"):
		return "ig"
	case strings.Contains(h, "threads.net") || strings.Contains(h, "threads.com"):
		return "th"
	case strings.Contains(h, "facebook.com"):
		return "fb"
	default:
		return "li"
	}
}

// DiscoverNichePosts uses Gemini Google Search Grounding to find verified public posts in the
// user's niche. It ONLY returns real http/https URLs from groundingMetadata.groundingChunks
// and never fabricates posts or links.
func DiscoverNichePosts(ctx context.Context, apiKey, baseURL string, client *http.Client, req NicheDiscoverRequest) (*NicheDiscoverResponse, error) {
	niche := strings.TrimSpace(req.Niche)
	if niche == "" {
		return nil, errors.New("niche is required")
	}
	platform := normalizeNichePlatform(req.Platform)
	keywords := strings.TrimSpace(req.Keywords)
	limit := req.Limit
	if limit <= 0 || limit > 8 {
		limit = 5
	}

	key := strings.TrimSpace(apiKey)
	if key == "" {
		key = strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	}
	if key == "" {
		return &NicheDiscoverResponse{
			Posts:    []DiscoveredNichePost{},
			Provider: "none",
			Notice:   "Live niche discovery requires Gemini Search Grounding (GEMINI_API_KEY). Paste any post URL and text below to draft 3 contextual comments immediately.",
		}, nil
	}

	cacheKey := normalizeCacheKey(platform + "|" + niche + "|" + keywords)
	nicheDiscoverCacheMu.RLock()
	if entry, ok := nicheDiscoverCache[cacheKey]; ok && time.Now().Before(entry.expiresAt) {
		nicheDiscoverCacheMu.RUnlock()
		cp := entry.resp
		cp.Cached = true
		return &cp, nil
	}
	nicheDiscoverCacheMu.RUnlock()

	siteExpr, hostMatch := platformSearchSite(platform)
	query := strings.TrimSpace(fmt.Sprintf("%s %s %s", siteExpr, niche, keywords))
	prompt := fmt.Sprintf("Find recent public social posts matching: %s. Briefly summarize the topic of each post in one sentence.", query)

	model := strings.TrimSpace(os.Getenv("LIFTX_WEB_SEARCH_MODEL"))
	if model == "" {
		model = defaultWebSearchModel
	}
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
			"maxOutputTokens": 280,
			"thinkingConfig": map[string]any{
				"thinkingBudget": 0,
			},
		},
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf(defaultGeminiEndpointFormat, model)
	if strings.TrimSpace(baseURL) != "" {
		endpoint = strings.TrimRight(baseURL, "/") + fmt.Sprintf("/v1beta/models/%s:generateContent", model)
	}

	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", key)
	if client == nil {
		client = SharedHTTPClient(6 * time.Second)
	}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		return &NicheDiscoverResponse{
			Posts:    []DiscoveredNichePost{},
			Provider: ProviderGemini,
			Notice:   "Live search timed out — paste any post URL and text below to draft comments right away.",
		}, nil
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return &NicheDiscoverResponse{
			Posts:    []DiscoveredNichePost{},
			Provider: ProviderGemini,
			Notice:   fmt.Sprintf("Live search returned HTTP %d — paste any post URL and text below to draft comments.", httpResp.StatusCode),
		}, nil
	}

	var decoded struct {
		Candidates []struct {
			GroundingMetadata struct {
				GroundingChunks []struct {
					Web struct {
						URI   string `json:"uri"`
						Title string `json:"title"`
					} `json:"web"`
				} `json:"groundingChunks"`
			} `json:"groundingMetadata"`
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.NewDecoder(httpResp.Body).Decode(&decoded); err != nil {
		return &NicheDiscoverResponse{
			Posts:    []DiscoveredNichePost{},
			Provider: ProviderGemini,
			Notice:   "Could not read live search response — paste a post URL and text below instead.",
		}, nil
	}

	posts := extractGroundedNichePosts(decoded.Candidates, hostMatch, niche, limit)
	out := NicheDiscoverResponse{
		Posts:    posts,
		Provider: ProviderGemini,
	}
	if len(posts) == 0 {
		out.Notice = "No verified public post links found for that query. Try broader niche keywords or paste a post directly below."
	}

	nicheDiscoverCacheMu.Lock()
	if len(nicheDiscoverCache) >= nicheDiscoverCacheMax {
		now := time.Now()
		for k, v := range nicheDiscoverCache {
			if !now.Before(v.expiresAt) {
				delete(nicheDiscoverCache, k)
			}
		}
		if len(nicheDiscoverCache) >= nicheDiscoverCacheMax {
			for k := range nicheDiscoverCache {
				delete(nicheDiscoverCache, k)
				break
			}
		}
	}
	nicheDiscoverCache[cacheKey] = nicheDiscoverCacheEntry{expiresAt: time.Now().Add(nicheDiscoverCacheTTL), resp: out}
	nicheDiscoverCacheMu.Unlock()

	return &out, nil
}

func extractGroundedNichePosts(candidates []struct {
	GroundingMetadata struct {
		GroundingChunks []struct {
			Web struct {
				URI   string `json:"uri"`
				Title string `json:"title"`
			} `json:"web"`
		} `json:"groundingChunks"`
	} `json:"groundingMetadata"`
	Content struct {
		Parts []struct {
			Text string `json:"text"`
		} `json:"parts"`
	} `json:"content"`
}, hostMatch, niche string, limit int) []DiscoveredNichePost {
	out := make([]DiscoveredNichePost, 0, limit)
	seen := make(map[string]bool)
	for _, cand := range candidates {
		summary := ""
		if len(cand.Content.Parts) > 0 {
			summary = truncateRunes(strings.TrimSpace(cand.Content.Parts[0].Text), 200)
		}
		for _, chunk := range cand.GroundingMetadata.GroundingChunks {
			rawURI := strings.TrimSpace(chunk.Web.URI)
			if rawURI == "" || seen[rawURI] {
				continue
			}
			parsed, err := url.Parse(rawURI)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				continue
			}
			host := strings.ToLower(parsed.Hostname())
			// Accept Google grounding redirects or matching platform hosts.
			isRedirect := strings.Contains(host, "vertexaisearch.cloud.google.com")
			if hostMatch != "" && !isRedirect && !strings.Contains(host, hostMatch) && !(hostMatch == "x.com" && strings.Contains(host, "twitter.com")) {
				continue
			}
			seen[rawURI] = true
			title := strings.TrimSpace(chunk.Web.Title)
			if title == "" {
				title = niche + " post"
			}
			plat := inferPlatformFromURL(rawURI)
			if isRedirect && hostMatch != "" {
				plat = inferPlatformFromURL("https://" + hostMatch)
			}
			out = append(out, DiscoveredNichePost{
				Platform: plat,
				Title:    truncateRunes(title, 120),
				Snippet:  summary,
				URL:      rawURI,
				Source:   "web_search",
			})
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}
