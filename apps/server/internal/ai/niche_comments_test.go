package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuildNicheCommentSystemPrompt_AntiSpamAndTone(t *testing.T) {
	prompt := BuildNicheCommentSystemPrompt("li", "Solo founders, SaaS", "hinglish")
	if !strings.Contains(prompt, "linkedin") {
		t.Fatalf("expected normalized linkedin platform, got: %s", prompt)
	}
	if !strings.Contains(prompt, "never write generic spam") {
		t.Fatalf("expected anti-spam rules in prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "Hinglish") {
		t.Fatalf("expected Hinglish tone instruction, got: %s", prompt)
	}
	if !strings.Contains(prompt, "Solo founders, SaaS") {
		t.Fatalf("expected niche context, got: %s", prompt)
	}
}

func TestDraftNicheComments_DeterministicFallback(t *testing.T) {
	t.Setenv("GROQ_API_KEY", "")
	t.Setenv("PERSONAL_OS_OPENAI_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")

	resp, err := DraftNicheComments(context.Background(), NicheCommentRequest{
		Platform:   "x",
		Niche:      "Indie SaaS",
		Tone:       "hinglish",
		PostAuthor: "@rahul",
		PostText:   "We cut our onboarding steps from 7 to 2 and trial activation jumped 40%.",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Provider != "deterministic" || len(resp.Comments) != 3 {
		t.Fatalf("expected 3 deterministic comments, got: %+v", resp)
	}
	if !strings.Contains(resp.Comments[0], "Sahi point") {
		t.Fatalf("expected Hinglish fallback comment, got: %q", resp.Comments[0])
	}
}

func TestDiscoverNichePosts_ExtractsVerifiedURLsOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"parts": []map[string]string{{"text": "Founders discussing onboarding drop-off."}},
				},
				"groundingMetadata": map[string]any{
					"groundingChunks": []map[string]any{
						{"web": map[string]string{"uri": "https://www.linkedin.com/posts/demo-founder-onboarding", "title": "Founder onboarding thread"}},
						{"web": map[string]string{"uri": "javascript:alert(1)", "title": "Bad link"}},
						{"web": map[string]string{"uri": "https://unrelated.example.org/blog", "title": "Off-platform link"}},
					},
				},
			}},
		})
	}))
	defer srv.Close()

	resp, err := DiscoverNichePosts(context.Background(), "test-key", srv.URL, srv.Client(), NicheDiscoverRequest{
		Platform: "li",
		Niche:    "SaaS founders",
		Keywords: "onboarding",
		Limit:    5,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Posts) != 1 {
		t.Fatalf("expected exactly 1 verified linkedin URL, got %+v", resp.Posts)
	}
	if resp.Posts[0].Platform != "li" || !strings.Contains(resp.Posts[0].URL, "linkedin.com/posts/") {
		t.Fatalf("unexpected post: %+v", resp.Posts[0])
	}
}

func TestDiscoverNichePosts_NoKeyHonestNotice(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	resp, err := DiscoverNichePosts(context.Background(), "", "", nil, NicheDiscoverRequest{
		Platform: "x",
		Niche:    "AI builders",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Posts) != 0 || resp.Provider != "none" || resp.Notice == "" {
		t.Fatalf("expected honest empty response with notice, got %+v", resp)
	}
}
