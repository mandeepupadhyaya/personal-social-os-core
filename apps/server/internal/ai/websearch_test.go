package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestNeedsLiveWebContextPrecision(t *testing.T) {
	shouldTrigger := []string{
		"Make a chill guy meme post about shipping LIFTX at 2am",
		"POV: you just fixed a production bug on Sunday",
		"What's trending on Reels right now for tech creators?",
		"Use that throwback meme that used to be trending in 2023",
		"IPL final tonight, write a hype post",
		"Search Google for the latest Meta Graph API changes",
	}
	for _, s := range shouldTrigger {
		if !NeedsLiveWebContext(s) {
			t.Errorf("expected NeedsLiveWebContext(%q) = true, got false", s)
		}
	}

	shouldNotTrigger := []string{
		"Today I launched a new update for LIFTX!",
		"Suggest 5 hashtags for my LinkedIn post",
		"Working on a new design template this week",
		"Switch to dark mode",
		"Analyze my Instagram engagement stats",
		"Poverty alleviation requires long-term policy",
		"Just shipped our 2026 roadmap milestone",
	}
	for _, s := range shouldNotTrigger {
		if NeedsLiveWebContext(s) {
			t.Errorf("expected NeedsLiveWebContext(%q) = false, got true", s)
		}
	}
}

func TestBotWebSearchQueryScoping(t *testing.T) {
	memeDraft := "Chill guy meme about debugging"
	// Simple UI command must NOT search even if a meme draft is open in the composer.
	if q := BotWebSearchQuery("switch to dark mode", memeDraft, ""); q != "" {
		t.Errorf("expected empty query for UI command, got %q", q)
	}
	// Analytics question must NOT search even if a meme draft is open.
	if q := BotWebSearchQuery("analyze my stats", memeDraft, ""); q != "" {
		t.Errorf("expected empty query for stats check, got %q", q)
	}
	// Asking Alex to adapt the meme draft SHOULD search the draft.
	if q := BotWebSearchQuery("adapt this draft for Instagram", memeDraft, ""); q == "" {
		t.Errorf("expected non-empty query when adapting a meme draft")
	}
}

func TestFetchLiveWebContextCachesRepeatQueries(t *testing.T) {
	webSearchCacheMu.Lock()
	webSearchCache = make(map[string]webSearchCacheEntry)
	webSearchCacheMu.Unlock()

	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"Chill Guy is a laid-back dog meme. #ChillGuy #Meme"}]}}]}`))
	}))
	defer srv.Close()

	first := FetchLiveWebContext(context.Background(), "test-key", srv.URL, srv.Client(), "Chill Guy meme post")
	second := FetchLiveWebContext(context.Background(), "test-key", srv.URL, srv.Client(), "  chill guy   meme post ")

	if first == "" || first != second {
		t.Fatalf("expected identical cached result, got first=%q second=%q", first, second)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("expected 1 upstream call due to 30m cache, got %d", got)
	}
}

func TestFetchLiveWebContextRespectsTimeout(t *testing.T) {
	webSearchCacheMu.Lock()
	webSearchCache = make(map[string]webSearchCacheEntry)
	webSearchCacheMu.Unlock()

	t.Setenv("LIFTX_WEB_SEARCH_TIMEOUT_MS", "500")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond)
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"Too late"}]}}]}`))
	}))
	defer srv.Close()

	start := time.Now()
	got := FetchLiveWebContext(context.Background(), "test-key", srv.URL, srv.Client(), "slow meme lookup")
	elapsed := time.Since(start)

	if got != "" {
		t.Fatalf("expected empty fallback on timeout, got %q", got)
	}
	if elapsed > 1200*time.Millisecond {
		t.Fatalf("expected fast timeout cutoff near 500ms, took %v", elapsed)
	}
}
