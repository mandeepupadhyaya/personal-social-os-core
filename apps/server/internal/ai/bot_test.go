package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSanitizeBotActions_BlocksProfileAndAccountLinking(t *testing.T) {
	raw := []BotAction{
		{Type: "set_theme", Label: "Dark mode", Params: map[string]any{"theme": "dark"}},
		{Type: "update_profile", Label: "Change name", Params: map[string]any{"name": "Hacker"}},
		{Type: "unlink_account", Label: "Unlink LinkedIn", Params: map[string]any{"platform": "li"}},
		{Type: "connect_account", Label: "Link X", Params: map[string]any{"platform": "x"}},
		{Type: "prepare_publish", Label: "Post Now", RequiresApproval: false, Params: map[string]any{"mode": "now"}},
	}

	got := SanitizeBotActions(raw)
	if len(got) != 2 {
		t.Fatalf("expected exactly 2 allowed actions, got %d (%+v)", len(got), got)
	}
	if got[0].Type != "set_theme" || got[0].RequiresApproval {
		t.Fatalf("unexpected first action: %+v", got[0])
	}
	if got[1].Type != "prepare_publish" || !got[1].RequiresApproval {
		t.Fatalf("expected prepare_publish with forced RequiresApproval=true, got %+v", got[1])
	}
}

func TestBotAgent_UsesHeliumMediumThinking(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&captured)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"parts": []map[string]string{{
						"text": `{"reply":"Switched to dark mode for you.","actions":[{"type":"set_theme","label":"Dark Mode","params":{"theme":"dark"}}]}`,
					}},
				},
			}},
		})
	}))
	defer srv.Close()

	bot := &BotAgent{
		GeminiAPIKey:  "test-key",
		GeminiBaseURL: srv.URL,
		ThinkingLevel: DefaultBotThinkingLevel,
		HTTPClient:    srv.Client(),
	}

	resp, err := bot.Chat(context.Background(), BotChatRequest{
		Message: "Analyze my stats and draft a LinkedIn post for peak time",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	genCfg, ok := captured["generationConfig"].(map[string]any)
	if !ok {
		t.Fatalf("expected generationConfig, got %+v", captured)
	}
	if _, hasTemp := genCfg["temperature"]; hasTemp {
		t.Fatalf("expected gemini-helium bot request to omit temperature")
	}
	tc, ok := genCfg["thinkingConfig"].(map[string]any)
	if !ok || tc["thinkingLevel"] != DefaultBotThinkingLevel {
		t.Fatalf("expected %s thinkingLevel, got %+v", DefaultBotThinkingLevel, genCfg["thinkingConfig"])
	}
	if len(resp.Actions) != 1 || resp.Actions[0].Type != "set_theme" {
		t.Fatalf("unexpected actions: %+v", resp.Actions)
	}

	// Simple queries should route to the fast lane with minimal thinking.
	_, err = bot.Chat(context.Background(), BotChatRequest{
		Message: "What can you do?",
	})
	if err != nil {
		t.Fatalf("unexpected error on simple query: %v", err)
	}
	fastCfg := captured["generationConfig"].(map[string]any)
	fastTC := fastCfg["thinkingConfig"].(map[string]any)
	if fastTC["thinkingLevel"] != "minimal" {
		t.Fatalf("expected minimal thinkingLevel on fast lane, got %+v", fastTC)
	}
}

func TestBotAgent_DraftPromptPreservesDetailsAndPlatformVoices(t *testing.T) {
	prompt := BuildAlexSystemPrompt()
	for _, want := range []string{
		"Extract EVERY concrete fact",
		"NEVER repeat `headline` verbatim",
		"GENUINELY DIFFERENT, platform-native copy",
		"\"li\":\"...\",\"x\":\"...\",\"ig\":\"...\",\"th\":\"...\",\"fb\":\"...\"",
		"strictly <= 260 chars",
	} {
		if !containsSubstring(prompt, want) {
			t.Fatalf("expected Alex prompt to include %q", want)
		}
	}

	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&captured)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"parts": []map[string]string{{
						"text": `{"reply":"Ready across all 5 platforms with your engineering and cricket story.","actions":[{"type":"set_draft","label":"Draft post","params":{"headline":"Engineering & cricket at IIT Guwahati","body":"Studying engineering while chasing my love for cricket.","captions":{"li":"LI","x":"X","ig":"IG","th":"TH","fb":"FB"}}}]}`,
					}},
				},
			}},
		})
	}))
	defer srv.Close()

	bot := &BotAgent{
		GeminiAPIKey:  "test-key",
		GeminiBaseURL: srv.URL,
		ThinkingLevel: DefaultBotThinkingLevel,
		HTTPClient:    srv.Client(),
	}
	resp, err := bot.Chat(context.Background(), BotChatRequest{
		Message: "make it ready for all platforms",
		History: []BotMessage{{Role: "user", Content: "Hi my name Mandeep IIT Guwahati study engineer dream cricket like to play"}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	genCfg := captured["generationConfig"].(map[string]any)
	if int(genCfg["maxOutputTokens"].(float64)) < 1500 {
		t.Fatalf("expected maxOutputTokens >= 1500 for 5 tailored captions, got %v", genCfg["maxOutputTokens"])
	}
	if len(resp.Actions) != 1 || resp.Actions[0].Type != "set_draft" {
		t.Fatalf("unexpected actions: %+v", resp.Actions)
	}
}

func containsSubstring(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}


func TestSanitizeBotActions_FullPermissionsExceptProfileAndAccounts(t *testing.T) {
	raw := []BotAction{
		// Must stay blocked
		{Type: "update_profile", Label: "Edit bio"},
		{Type: "change_email", Label: "Change email"},
		{Type: "delete_account", Label: "Wipe account"},
		{Type: "connect_account", Label: "Connect IG"},
		{Type: "disconnect_account", Label: "Disconnect LI"},
		{Type: "open_panel", Label: "Open Profile", Params: map[string]any{"panel": "profile"}},
		{Type: "open_panel", Label: "Open Accounts", Params: map[string]any{"panel": "accounts"}},
		// Must be allowed hands-free
		{Type: "open_panel", Label: "Open Rules", Params: map[string]any{"panel": "rules"}},
		{Type: "set_library_view", Label: "Show Templates", Params: map[string]any{"tab": "templates"}},
		{Type: "update_workspace_rules", Label: "Update cadence", Params: map[string]any{"cadence_days": "daily", "global_pause": true}},
		{Type: "mark_notifications_read", Label: "Mark read"},
		// Must force RequiresApproval=true
		{Type: "cancel_scheduled_posts", Label: "Cancel scheduled LI", RequiresApproval: false, Params: map[string]any{"scope": "all", "platform": "li"}},
		{Type: "delete_posts", Label: "Delete Dec 19 drafts", RequiresApproval: false, Params: map[string]any{"scope": "drafts", "date": "2026-12-19"}},
		{Type: "approve_pending_post", Label: "Approve post", RequiresApproval: false, Params: map[string]any{"scope": "all"}},
		{Type: "reschedule_post", Label: "Move post", RequiresApproval: false, Params: map[string]any{"scheduled_for": "2026-12-24T10:00"}},
		{Type: "manage_comment", Label: "Delete comment", RequiresApproval: false, Params: map[string]any{"op": "delete"}},
	}
	got := SanitizeBotActions(raw)
	if len(got) != 9 {
		t.Fatalf("expected 9 allowed actions, got %d (%+v)", len(got), got)
	}
	if _, leaked := got[2].Params["global_pause"]; leaked {
		t.Fatalf("expected update_workspace_rules to strip global_pause, got %+v", got[2].Params)
	}
	for _, act := range got[4:] {
		if !act.RequiresApproval {
			t.Fatalf("expected RequiresApproval=true on %s, got false", act.Type)
		}
	}
}

func TestIsSimpleBotQuery_RoutesActionCommandsToSmartLane(t *testing.T) {
	smart := []string{
		"cancel all scheduled posts",
		"delete failed LinkedIn posts",
		"reschedule tomorrow's post",
		"approve pending post",
		"update cadence to daily",
		"mark notifications read",
		"reply to comment",
	}
	for _, q := range smart {
		if isSimpleBotQuery(q) {
			t.Fatalf("expected smart lane for %q", q)
		}
	}
	if !isSimpleBotQuery("hello Alex") {
		t.Fatalf("expected fast lane for greeting")
	}
}
