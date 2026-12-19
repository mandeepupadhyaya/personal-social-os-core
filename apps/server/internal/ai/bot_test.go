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
