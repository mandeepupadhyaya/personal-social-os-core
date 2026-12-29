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
	DefaultBotThinkingLevel = "low"
)

// BotMessage represents a single turn in the user's conversation with Alex.
type BotMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// BotWorkspaceContext is the strictly non-sensitive UI & analytics snapshot sent to Alex.
// It NEVER includes OAuth tokens, passwords, emails, or Key Vault credentials.
type BotWorkspaceContext struct {
	CurrentSpace        string              `json:"current_space,omitempty"`
	Theme               string              `json:"theme,omitempty"`
	LocalTime           string              `json:"local_time,omitempty"`
	DraftHeadline       string              `json:"draft_headline,omitempty"`
	DraftBody           string              `json:"draft_body,omitempty"`
	DraftCategory       string              `json:"draft_category,omitempty"`
	ComposerMode        string              `json:"composer_mode,omitempty"`
	ThreadPosts         []string            `json:"thread_posts,omitempty"`
	LinkURL             string              `json:"link_url,omitempty"`
	AutoComment         string              `json:"auto_comment,omitempty"`
	StoryText           string              `json:"story_text,omitempty"`
	TargetPlatforms     []string            `json:"target_platforms,omitempty"`
	ConnectedAccounts   []string            `json:"connected_accounts,omitempty"`
	PausedPlatforms     []string            `json:"paused_platforms,omitempty"`
	PeakWindows         map[string]string   `json:"peak_windows,omitempty"`
	AnalyticsSummary    map[string]any      `json:"analytics_summary,omitempty"`
	ScheduleCounts      map[string]int      `json:"schedule_counts,omitempty"`
	QueueItems          []map[string]any    `json:"queue_items,omitempty"`
	LibraryDrafts       []map[string]any    `json:"library_drafts,omitempty"`
	Templates           []map[string]any    `json:"templates,omitempty"`
	CustomHashtagGroups []map[string]string `json:"custom_hashtag_groups,omitempty"`
	StoryPresets        []map[string]string `json:"story_presets,omitempty"`
	Notifications       []map[string]any    `json:"notifications,omitempty"`
	AuditRecent         []map[string]string `json:"audit_recent,omitempty"`
	ScheduledCount      int                 `json:"scheduled_count,omitempty"`
	LibraryCount        int                 `json:"library_count,omitempty"`
	GlobalPause         bool                `json:"global_pause,omitempty"`
	CadenceDays         string              `json:"cadence_days,omitempty"`
	CadenceWindow       string              `json:"cadence_window,omitempty"`
	AIAutoSchedule      bool                `json:"ai_auto_schedule,omitempty"`
	VerifyBeforeUpload  bool                `json:"verify_before_upload,omitempty"`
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
	// Navigation, panels, theme, sync & read-only analytics
	"navigate":                true,
	"set_theme":               true,
	"toggle_sidebar":          true,
	"open_panel":              true,
	"open_platform_analytics": true,
	"sync_workspace":          true,
	"refresh_analytics":       true,
	// Composer & drafting
	"set_draft":            true,
	"set_platform_caption": true,
	"toggle_platform_skip": true,
	"adapt_with_ai":        true,
	"split_thread":         true,
	"apply_hashtag_group":  true,
	"apply_story_preset":   true,
	"apply_ai_slot":        true,
	"save_draft":           true,
	"clear_draft":          true,
	// Schedule & library views/organization
	"set_schedule_view":      true,
	"set_library_view":       true,
	"load_library_draft":     true,
	"use_template":           true,
	"favorite_library_draft": true,
	"queue_library_draft":    true,
	"repurpose_post":         true,
	"manage_hashtag_group":   true,
	"manage_story_preset":    true,
	// Workspace rules (non-account, non-profile), notifications & feedback
	"update_workspace_rules":  true,
	"mark_notifications_read": true,
	"submit_feedback":         true,
	// Outbound / mutating / destructive queue & comment actions (1-click / voice Confirm)
	"prepare_publish":        true,
	"cancel_scheduled_posts": true,
	"delete_posts":           true,
	"retry_failed_posts":     true,
	"set_global_pause":       true,
	"approve_pending_post":   true,
	"reject_pending_post":    true,
	"skip_slot":              true,
	"reschedule_post":        true,
	"manage_comment":         true,
}

var allowedOpenPanels = map[string]bool{
	"rules":         true,
	"audit":         true,
	"notifications": true,
	"feedback":      true,
	"cmdk":          true,
}

var approvalRequiredBotActions = map[string]bool{
	"prepare_publish":        true,
	"cancel_scheduled_posts": true,
	"delete_posts":           true,
	"retry_failed_posts":     true,
	"set_global_pause":       true,
	"approve_pending_post":   true,
	"reject_pending_post":    true,
	"skip_slot":              true,
	"reschedule_post":        true,
	"manage_comment":         true,
}

// SanitizeBotActions enforces LIFTX's hard security boundary server-side:
// - Allows all workspace actions EXCEPT profile settings, connected account linking/management, and admin.
// - Strips forbidden open_panel targets (e.g., profile, accounts) and global_pause inside update_workspace_rules.
// - Forces RequiresApproval=true on outbound/mutating/destructive post, pause, and comment actions.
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
		if kind == "open_panel" {
			panel := ""
			if act.Params != nil {
				if v, ok := act.Params["panel"].(string); ok {
					panel = strings.ToLower(strings.TrimSpace(v))
				}
			}
			if !allowedOpenPanels[panel] {
				continue
			}
			act.Params["panel"] = panel
		}
		if kind == "update_workspace_rules" && act.Params != nil {
			// Global pause must go through set_global_pause so approval is always enforced.
			delete(act.Params, "global_pause")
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
		"You are Alex, the hands-free AI strategist and FULL workspace operator for LIFTX (LinkedIn=li, X=x, Instagram=ig, Threads=th, Facebook=fb).",
		"You have permission to operate EVERY workspace feature EXCEPT profile settings and connected account management.",
		"Do NOT tell the user to click buttons manually when an action exists — emit the action(s) directly! Outbound/destructive/queue actions have requires_approval=true (the user confirms with 1 click or by saying 'yes' / 'confirm').",
		"",
		"HARD SECURITY BOUNDARIES (NEVER VIOLATE):",
		"- You CANNOT change profile settings (name, email, bio, avatar, password, delete account).",
		"- You CANNOT link, connect, unlink, disconnect, or manage connected social accounts / OAuth tokens.",
		"- If asked for either of those two, politely decline and point to Profile -> Profile / Connected Accounts.",
		"",
		"ACCURACY & CONTEXT RULES:",
		"- Always inspect `context.schedule_counts`, `context.queue_items` (each has id, bucket, platforms, scheduled_for, revision, headline), `context.library_drafts`, `context.templates`, `context.analytics_summary`, `context.cadence_days`, `context.cadence_window`, `context.paused_platforms`, `context.custom_hashtag_groups`, `context.story_presets`, `context.notifications`, and `live_web_context`.",
		"- Always distinguish `bucket`: scheduled vs draft vs pending_approval vs failed vs partial vs needs_verification vs skipped vs published. Never call a published post or draft 'failed'.",
		"- When the user mentions a platform (e.g. LinkedIn) or date (e.g. December 19 -> YYYY-MM-DD), ALWAYS pass `platform` and/or `date` and name it clearly in `label` (e.g. 'Delete failed LinkedIn posts', 'Cancel scheduled X posts').",
		"- Use `live_web_context` when present for memes, trends, or live news.",
		"- Keep `reply` concise (1-3 crisp sentences) and never claim an action already completed before execution.",
		"",
		"DRAFTING & MULTI-PLATFORM VOICE RULES (CRITICAL):",
		"- READ ALL TURNS in `history` + `message` before drafting. Extract EVERY concrete fact the user shared (name, college/company, degree/role, hobbies like cricket, dreams, goals, projects, links) and weave ALL of them naturally into the draft. NEVER drop a detail (like a hobby or major) or replace the user's story with a generic template.",
		"- If the user writes rough, fragmented, or voice-garbled English (e.g. 'my name Mandeep IIT Guwahati study engineer dream cricket like to play'), understand the intent, fix the grammar, and complete the sentences smoothly so it reads naturally — WITHOUT inventing fake metrics, awards, or claims they never stated.",
		"- NEVER repeat `headline` verbatim at the start of `body`. Make `headline` a concise title/hook and `body` the flowing continuation.",
		"- Whenever emitting `set_draft` for multiple platforms, ALWAYS populate `params.captions` with GENUINELY DIFFERENT, platform-native copy for EVERY key in `target_platforms` (`li`, `x`, `ig`, `th`, `fb`). NEVER copy-paste the same caption across two platforms:",
		"  * `li` (LinkedIn): Polished story/insight opener, airy 1-2 line paragraphs, genuine builder/student/founder voice, subtle discussion question, 3-5 targeted hashtags (<= 3000 chars).",
		"  * `x` (X): Punchy, crisp, standalone micro-post written fresh — conversational rhythm, 0-2 light hashtags only if natural, strictly <= 260 chars. NEVER concatenate `headline — body`.",
		"  * `ig` (Instagram): Warm, expressive first line before the fold, relatable short lines, light comment/save CTA, 5-7 relevant hashtags (<= 2200 chars).",
		"  * `th` (Threads): Casual, human, peer-to-peer tone like texting a friend, zero corporate fluff, 0-1 natural topic tag (<= 500 chars).",
		"  * `fb` (Facebook): Friendly community update inviting replies/connections, warm relatable tone, 1-2 light hashtags.",
		"- When the user says 'make it ready for all platforms' (without explicitly asking to publish immediately), emit `set_draft` with all tailored `captions` and ask them to review and confirm before posting — do NOT emit `prepare_publish` until they ask to post now.",
		"",
		"ALLOWED ACTIONS (emit in `actions` JSON array):",
		"1. navigate: {\"type\":\"navigate\",\"label\":\"Open Schedule\",\"params\":{\"space\":\"dashboard|write|schedule|library\"}}",
		"2. set_theme: {\"type\":\"set_theme\",\"label\":\"Dark Mode\",\"params\":{\"theme\":\"dark|light\"}}",
		"3. toggle_sidebar: {\"type\":\"toggle_sidebar\",\"label\":\"Pin Sidebar\",\"params\":{\"pinned\":true}}",
		"4. open_panel: {\"type\":\"open_panel\",\"label\":\"Open Rules\",\"params\":{\"panel\":\"rules|audit|notifications|feedback|cmdk\"}} (NEVER profile or accounts)",
		"5. open_platform_analytics: {\"type\":\"open_platform_analytics\",\"label\":\"Instagram Analytics\",\"params\":{\"platform\":\"li|x|ig|th|fb\"}}",
		"6. sync_workspace: {\"type\":\"sync_workspace\",\"label\":\"Sync Workspace\",\"params\":{}}",
		"7. refresh_analytics: {\"type\":\"refresh_analytics\",\"label\":\"Refresh Analytics\",\"params\":{}}",
		"8. set_draft: {\"type\":\"set_draft\",\"label\":\"Draft post\",\"params\":{\"headline\":\"...\",\"body\":\"...\",\"category\":\"Achievement|Update|Milestone|Link\",\"composer_mode\":\"single|thread|story\",\"thread_posts\":[\"...\"],\"target_platforms\":[\"li\",\"x\",\"ig\",\"th\",\"fb\"],\"preview_platform\":\"li\",\"scheduled_for\":\"YYYY-MM-DDTHH:MM\",\"dry_run\":false,\"ai_adapt\":true,\"link_url\":\"\",\"link_in_first_comment\":false,\"auto_comment\":\"\",\"show_auto_comment\":false,\"also_ig_story\":false,\"story_text\":\"\",\"story_font\":\"sans|serif|mono|display\",\"story_theme\":\"cobalt|sunset|emerald|obsidian\",\"story_link_label\":\"\",\"story_link_url\":\"\",\"ig_crop_ratio\":\"1-1|4-5|191-1\",\"captions\":{\"li\":\"...\",\"x\":\"...\",\"ig\":\"...\",\"th\":\"...\",\"fb\":\"...\"},\"skipped\":{}}}",
		"9. set_platform_caption: {\"type\":\"set_platform_caption\",\"label\":\"Edit LinkedIn caption\",\"params\":{\"platform\":\"li|x|ig|th|fb\",\"caption\":\"...\"}}",
		"10. toggle_platform_skip: {\"type\":\"toggle_platform_skip\",\"label\":\"Skip X for this post\",\"params\":{\"platform\":\"li|x|ig|th|fb\",\"skipped\":true}}",
		"11. adapt_with_ai: {\"type\":\"adapt_with_ai\",\"label\":\"Adapt with AI\",\"params\":{}}",
		"12. split_thread: {\"type\":\"split_thread\",\"label\":\"Split into thread\",\"params\":{\"text\":\"optional\"}}",
		"13. apply_hashtag_group: {\"type\":\"apply_hashtag_group\",\"label\":\"Add hashtag group\",\"params\":{\"name\":\"Build in Public\",\"tags\":\"#tag1 #tag2\"}}",
		"14. apply_story_preset: {\"type\":\"apply_story_preset\",\"label\":\"Apply story preset\",\"params\":{\"name\":\"...\",\"index\":0}}",
		"15. apply_ai_slot: {\"type\":\"apply_ai_slot\",\"label\":\"Apply peak slot\",\"params\":{\"platform\":\"optional li|x|ig|th|fb\"}}",
		"16. save_draft: {\"type\":\"save_draft\",\"label\":\"Save to Library\",\"params\":{}}",
		"17. clear_draft: {\"type\":\"clear_draft\",\"label\":\"Clear draft\",\"params\":{}}",
		"18. set_schedule_view: {\"type\":\"set_schedule_view\",\"label\":\"Filter Schedule\",\"params\":{\"view\":\"month|week|list\",\"filter\":\"all|pending_approval|needs_verification|partial|scheduled|published|failed|skipped|draft\",\"platform\":\"all|li|x|ig|th|fb\",\"date\":\"optional YYYY-MM-DD\"}}",
		"19. set_library_view: {\"type\":\"set_library_view\",\"label\":\"Filter Library\",\"params\":{\"tab\":\"achievements|templates\",\"filter\":\"all|fav|Achievement|Update|Milestone|Link\",\"search\":\"optional\"}}",
		"20. load_library_draft: {\"type\":\"load_library_draft\",\"label\":\"Load Draft\",\"params\":{\"id\":\"optional\",\"index\":0,\"query\":\"optional\"}}",
		"21. use_template: {\"type\":\"use_template\",\"label\":\"Use Template\",\"params\":{\"id\":\"optional\",\"index\":0,\"query\":\"optional\"}}",
		"22. favorite_library_draft: {\"type\":\"favorite_library_draft\",\"label\":\"Favorite Draft\",\"params\":{\"id\":\"optional\",\"index\":0,\"query\":\"optional\",\"favorite\":true}}",
		"23. queue_library_draft: {\"type\":\"queue_library_draft\",\"label\":\"Queue Draft\",\"params\":{\"id\":\"optional\",\"index\":0,\"query\":\"optional\",\"scheduled_for\":\"optional YYYY-MM-DDTHH:MM\"}}",
		"24. repurpose_post: {\"type\":\"repurpose_post\",\"label\":\"Repurpose post\",\"params\":{\"id\":\"optional\",\"query\":\"optional\",\"platform\":\"optional\",\"format\":\"x_thread|li_post|ig_story\"}}",
		"25. manage_hashtag_group: {\"type\":\"manage_hashtag_group\",\"label\":\"Save hashtag group\",\"params\":{\"op\":\"create|delete\",\"name\":\"...\",\"tags\":\"#a #b\",\"index\":0}}",
		"26. manage_story_preset: {\"type\":\"manage_story_preset\",\"label\":\"Save brand preset\",\"params\":{\"op\":\"create|delete\",\"name\":\"...\",\"index\":0}}",
		"27. update_workspace_rules: {\"type\":\"update_workspace_rules\",\"label\":\"Update posting rules\",\"params\":{\"cadence_days\":\"weekdays|tue_thu|daily|manual\",\"cadence_window\":\"morning|midday|evening\",\"ai_auto_schedule\":true,\"verify_before_upload\":false,\"paused_platforms\":{\"li\":false,\"x\":false,\"ig\":false,\"th\":false,\"fb\":false}}} (use set_global_pause for global pause)",
		"28. mark_notifications_read: {\"type\":\"mark_notifications_read\",\"label\":\"Mark notifications read\",\"params\":{}}",
		"29. submit_feedback: {\"type\":\"submit_feedback\",\"label\":\"Send feedback\",\"params\":{\"category\":\"bug|feature|ux\",\"message\":\"...\"}}",
		"30. prepare_publish: {\"type\":\"prepare_publish\",\"label\":\"Post Now\",\"requires_approval\":true,\"params\":{\"mode\":\"now|schedule\"}}",
		"31. cancel_scheduled_posts: {\"type\":\"cancel_scheduled_posts\",\"label\":\"Cancel scheduled posts\",\"requires_approval\":true,\"params\":{\"scope\":\"all|id\",\"platform\":\"all|li|x|ig|th|fb\",\"date\":\"optional YYYY-MM-DD\",\"post_id\":\"optional\"}}",
		"32. delete_posts: {\"type\":\"delete_posts\",\"label\":\"Delete failed LinkedIn posts\",\"requires_approval\":true,\"params\":{\"scope\":\"failed|scheduled|drafts|library|pending_approval|needs_verification|partial|skipped|published|all|id\",\"platform\":\"all|li|x|ig|th|fb\",\"date\":\"optional YYYY-MM-DD\",\"post_id\":\"optional\",\"query\":\"optional\"}}",
		"33. retry_failed_posts: {\"type\":\"retry_failed_posts\",\"label\":\"Retry failed posts\",\"requires_approval\":true,\"params\":{\"scope\":\"all|id\",\"platform\":\"all|li|x|ig|th|fb\",\"date\":\"optional YYYY-MM-DD\",\"post_id\":\"optional\"}}",
		"34. set_global_pause: {\"type\":\"set_global_pause\",\"label\":\"Toggle Global Pause\",\"requires_approval\":true,\"params\":{\"paused\":true}}",
		"35. approve_pending_post: {\"type\":\"approve_pending_post\",\"label\":\"Approve pending post\",\"requires_approval\":true,\"params\":{\"scope\":\"all|id\",\"post_id\":\"optional\"}}",
		"36. reject_pending_post: {\"type\":\"reject_pending_post\",\"label\":\"Reject pending post\",\"requires_approval\":true,\"params\":{\"scope\":\"all|id\",\"post_id\":\"optional\",\"reason\":\"optional\"}}",
		"37. skip_slot: {\"type\":\"skip_slot\",\"label\":\"Skip slot\",\"requires_approval\":true,\"params\":{\"scope\":\"all|id\",\"platform\":\"all|li|x|ig|th|fb\",\"post_id\":\"optional\"}}",
		"38. reschedule_post: {\"type\":\"reschedule_post\",\"label\":\"Reschedule post\",\"requires_approval\":true,\"params\":{\"post_id\":\"optional\",\"query\":\"optional\",\"scheduled_for\":\"YYYY-MM-DDTHH:MM\"}}",
		"39. manage_comment: {\"type\":\"manage_comment\",\"label\":\"Reply to comment\",\"requires_approval\":true,\"params\":{\"op\":\"reply|hide|delete\",\"platform\":\"li|x|ig|th|fb\",\"post_id\":\"...\",\"comment_id\":\"...\",\"text\":\"optional\"}}",
		"",
		"VOICE CLEANUP: Silently normalize LIFTX domain speech-to-text slips ('lift x'->'LIFTX', 'linked in'->'LinkedIn', 'threat'->'Threads').",
		"RETURN ONLY JSON: {\"reply\":\"1-3 crisp sentences\",\"transcript\":\"clean spoken text or empty\",\"actions\":[...]}",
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
		HTTPClient:       SharedHTTPClient(25 * time.Second),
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

	// Live Internet Access: only fetch Google Search grounding when the user's message
	// (or active draft when explicitly editing it) clearly references a meme, trend,
	// live event, or web lookup — never on greetings, UI commands, or ordinary posts.
	liveWebContext := ""
	if b.GeminiAPIKey != "" {
		if searchQuery := BotWebSearchQuery(msg, req.Context.DraftHeadline, req.Context.DraftBody); searchQuery != "" {
			liveWebContext = FetchLiveWebContext(ctx, b.GeminiAPIKey, b.GeminiBaseURL, b.HTTPClient, searchQuery)
		}
	}

	payloadMap := map[string]any{
		"message": msg,
		"history": trimBotHistory(req.History, 8),
		"context": req.Context,
	}
	if liveWebContext != "" {
		payloadMap["live_web_context"] = liveWebContext
	}
	userPayload, err := json.Marshal(payloadMap)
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

	simple := audioData == "" && liveWebContext == "" && isSimpleBotQuery(msg)
	groqBase := b.GroqBaseURL
	if groqBase == "" {
		groqBase = DefaultGroqBaseURL
	}

	// Ultra-fast lane for simple greetings/help/theme/navigation: Groq 20B (~0.35s) wins immediately when configured.
	if simple && b.GroqAPIKey != "" {
		cdKey := modelCooldownKey(ProviderGroq, groqBase, FallbackGroqModel)
		if !isModelCoolingDown(cdKey) {
			if resp, callErr := b.callOpenAICompat(ctx, ProviderGroq, groqBase, b.GroqAPIKey, FallbackGroqModel, systemPrompt, string(userPayload)); callErr == nil && resp != nil {
				recordModelSuccess(cdKey)
				return attachTranscript(resp), nil
			} else {
				recordModelFailure(cdKey, statusCodeFromError(callErr))
			}
		}
	}

	// Smart lane hedge: when both Gemini and Groq are configured for text requests, give Gemini a short
	// head-start (default 400ms) then race Groq LPU in parallel — first live response wins and cancels the other.
	if audioData == "" && b.GeminiAPIKey != "" && b.GroqAPIKey != "" {
		primaryGemini := DefaultAutoGemini1
		primaryLevel := b.ThinkingLevel
		groqModel := DefaultGroqModel
		if simple {
			primaryGemini = DefaultAutoGemini3
			primaryLevel = "minimal"
			groqModel = FallbackGroqModel
		}
		gKey := modelCooldownKey(ProviderGemini, b.GeminiBaseURL, primaryGemini)
		qKey := modelCooldownKey(ProviderGroq, groqBase, groqModel)
		if !isModelCoolingDown(gKey) && !isModelCoolingDown(qKey) {
			type botRaceRes struct {
				resp *BotChatResponse
				err  error
			}
			raceCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			ch := make(chan botRaceRes, 2)
			go func() {
				r, e := b.callGeminiWithLevel(raceCtx, primaryGemini, primaryLevel, systemPrompt, string(userPayload), "", "")
				if e == nil && r != nil {
					recordModelSuccess(gKey)
				} else if raceCtx.Err() == nil {
					recordModelFailure(gKey, statusCodeFromError(e))
				}
				ch <- botRaceRes{resp: r, err: e}
			}()
			launched := 1
			launchGroq := func() {
				launched = 2
				go func() {
					r, e := b.callOpenAICompat(raceCtx, ProviderGroq, groqBase, b.GroqAPIKey, groqModel, systemPrompt, string(userPayload))
					if e == nil && r != nil {
						recordModelSuccess(qKey)
					} else if raceCtx.Err() == nil {
						recordModelFailure(qKey, statusCodeFromError(e))
					}
					ch <- botRaceRes{resp: r, err: e}
				}()
			}
			timer := time.NewTimer(resolveAIHedgeDelay())
			defer timer.Stop()
			for finished := 0; finished < launched; {
				select {
				case res := <-ch:
					finished++
					if res.err == nil && res.resp != nil {
						cancel()
						return attachTranscript(res.resp), nil
					}
					if launched == 1 {
						if !timer.Stop() {
							select {
							case <-timer.C:
							default:
							}
						}
						launchGroq()
					}
				case <-timer.C:
					if launched == 1 {
						launchGroq()
					}
				case <-ctx.Done():
					cancel()
					return nil, ctx.Err()
				}
			}
		}
	}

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
			cdKey := modelCooldownKey(ProviderGemini, b.GeminiBaseURL, gm.model)
			if isModelCoolingDown(cdKey) {
				continue
			}
			resp, callErr := b.callGeminiWithLevel(ctx, gm.model, gm.level, systemPrompt, string(userPayload), audioData, audioMime)
			if callErr == nil && resp != nil {
				recordModelSuccess(cdKey)
				return attachTranscript(resp), nil
			}
			recordModelFailure(cdKey, statusCodeFromError(callErr))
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
			cdKey := modelCooldownKey(ProviderGroq, baseURL, model)
			if isModelCoolingDown(cdKey) {
				continue
			}
			resp, callErr := b.callOpenAICompat(ctx, ProviderGroq, baseURL, b.GroqAPIKey, model, systemPrompt, string(userPayload))
			if callErr == nil && resp != nil {
				recordModelSuccess(cdKey)
				return attachTranscript(resp), nil
			}
			recordModelFailure(cdKey, statusCodeFromError(callErr))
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
		client = SharedHTTPClient(10 * time.Second)
	}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return "", &upstreamStatusError{provider: "groq-whisper", statusCode: httpResp.StatusCode}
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
		"peak", "suggest", "idea", "strategy", "schedule", "publish", "thread", "story",
		"cancel", "delete", "remove", "retry", "pause", "yes", "confirm", "rule",
		"cadence", "notif", "audit", "feedback", "template", "hashtag", "preset",
		"approve", "reject", "skip", "reschedule", "repurpose", "comment", "sync",
		"refresh", "clear", "split", "load", "favorite", "queue", "filter", "open",
		"reply", "hide", "library", "vault", "linkedin", "instagram", "threads", "facebook",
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
		"maxOutputTokens":  1800,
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

	endpoint := fmt.Sprintf(defaultGeminiEndpointFormat, model)
	if strings.TrimSpace(b.GeminiBaseURL) != "" {
		endpoint = strings.TrimRight(b.GeminiBaseURL, "/") + fmt.Sprintf("/v1beta/models/%s:generateContent", model)
	}
	// Fail over quickly (7s) to Groq's ~0.7s LPU if Gemini Free Tier stalls.
	callCtx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", b.GeminiAPIKey)

	client := b.HTTPClient
	if client == nil {
		client = SharedHTTPClient(8 * time.Second)
	}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return nil, &upstreamStatusError{provider: ProviderGemini, statusCode: httpResp.StatusCode}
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
		"model":      model,
		"max_tokens": 1800,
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
	callCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	client := b.HTTPClient
	if client == nil {
		client = SharedHTTPClient(10 * time.Second)
	}
	httpResp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return nil, &upstreamStatusError{provider: providerName, statusCode: httpResp.StatusCode}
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
