package ai

import (
	"context"
	"testing"
)

func TestDraftCommentRepliesFallback(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GROQ_API_KEY", "")
	t.Setenv("PERSONAL_OS_OPENAI_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")

	resp, err := DraftCommentReplies(context.Background(), CommentReplyRequest{
		Platform:      "instagram",
		PostText:      "Just launched LIFTX for creators!",
		CommentAuthor: "Rahul",
		CommentText:   "How does scheduling work?",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Replies) != 3 {
		t.Fatalf("expected 3 reply drafts, got %d", len(resp.Replies))
	}
	if resp.Provider != "deterministic" {
		t.Fatalf("expected deterministic fallback provider, got %q", resp.Provider)
	}
}

func TestParseCommentRepliesJSON(t *testing.T) {
	raw := "```json\n{\"replies\":[\"Thanks a ton!\",\"What did you like most?\",\"Let's go!\"]}\n```"
	replies, err := parseCommentRepliesJSON(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(replies) != 3 || replies[0] != "Thanks a ton!" {
		t.Fatalf("unexpected parsed replies: %#v", replies)
	}
}

func TestDraftCommentReplies_IgnoreNegativePolicy(t *testing.T) {
	t.Setenv("GROQ_API_KEY", "")
	t.Setenv("PERSONAL_OS_OPENAI_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")

	ignore := true
	resp, err := DraftCommentReplies(context.Background(), CommentReplyRequest{
		Platform:       "instagram",
		CommentText:    "This looks like a total scam and garbage",
		IgnoreNegative: &ignore,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.SuggestedAction != "skip" || len(resp.Replies) != 0 {
		t.Fatalf("expected skip with 0 replies, got %+v", resp)
	}

	dontIgnore := false
	resp2, err := DraftCommentReplies(context.Background(), CommentReplyRequest{
		Platform:       "instagram",
		CommentText:    "This looks like a total scam and garbage",
		IgnoreNegative: &dontIgnore,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp2.Replies) != 3 {
		t.Fatalf("expected 3 fallback replies when ignore_negative=false, got %+v", resp2)
	}
}

func TestCleanStyleExamples_CapsAtThree(t *testing.T) {
	got := cleanStyleExamples([]string{"  Thanks! ", "", "Appreciate it!", "Glad it helped!", "Extra one"})
	if len(got) != 3 || got[0] != "Thanks!" || got[2] != "Glad it helped!" {
		t.Fatalf("unexpected cleaned examples: %+v", got)
	}
}
