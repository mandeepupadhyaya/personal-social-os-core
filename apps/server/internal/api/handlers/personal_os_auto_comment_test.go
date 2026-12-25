package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/require"
)

func TestNormalizeAutoCommentSettings(t *testing.T) {
	t.Run("enforces tier niche cap and deduplicates case-insensitively", func(t *testing.T) {
		got := normalizeAutoCommentSettings(AutoCommentSettingsPayload{
			OtherTier:   "D",
			OtherNiches: []string{"SaaS", "saas", "  AI Tools ", "Founders", "Marketing", "Overflow"},
			OwnExamples: []string{"  Thanks! ", "Great question — here's how", strings.Repeat("a", 310), "extra ignored"},
			Platform:    "twitter",
			Tone:        "HINGLISH",
			DailyCap:    999,
		})
		require.Equal(t, "D", got.OtherTier)
		require.Equal(t, []string{"SaaS", "AI Tools", "Founders"}, got.OtherNiches)
		require.Len(t, got.OwnExamples, 3)
		require.Equal(t, "Thanks!", got.OwnExamples[0])
		require.Equal(t, 280, len([]rune(got.OwnExamples[2])))
		require.Equal(t, "x", got.Platform)
		require.Equal(t, "hinglish", got.Tone)
		require.Equal(t, 50, got.DailyCap)
	})

	t.Run("defaults invalid tier, platform, tone, and zero daily cap", func(t *testing.T) {
		got := normalizeAutoCommentSettings(AutoCommentSettingsPayload{
			OtherTier:   "unknown",
			Platform:    "myspace",
			Tone:        "loud",
			DailyCap:    0,
			OtherNiches: []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K"},
		})
		require.Equal(t, "beta", got.OtherTier)
		require.Len(t, got.OtherNiches, 10)
		require.Equal(t, "li", got.Platform)
		require.Equal(t, "auto", got.Tone)
		require.Equal(t, 10, got.DailyCap)
		require.Equal(t, []string{"", "", ""}, got.OwnExamples)
	})

	t.Run("tier B allows 7 and tier C allows 5", func(t *testing.T) {
		niches := []string{"n1", "n2", "n3", "n4", "n5", "n6", "n7", "n8"}
		b := normalizeAutoCommentSettings(AutoCommentSettingsPayload{OtherTier: "B", OtherNiches: niches})
		c := normalizeAutoCommentSettings(AutoCommentSettingsPayload{OtherTier: "C", OtherNiches: niches})
		require.Len(t, b.OtherNiches, 7)
		require.Len(t, c.OtherNiches, 5)
	})
}

func TestAutoCommentSettingsValidation(t *testing.T) {
	h := NewPersonalOSHandler(nil, nil)

	_, err := h.handleGetAutoCommentSettings(context.Background(), &AutoCommentSettingsGetInput{WorkspaceID: "  "})
	var statusErr huma.StatusError
	require.ErrorAs(t, err, &statusErr)
	require.Equal(t, http.StatusBadRequest, statusErr.GetStatus())

	_, err = h.handlePutAutoCommentSettings(context.Background(), &AutoCommentSettingsPutInput{})
	require.ErrorAs(t, err, &statusErr)
	require.Equal(t, http.StatusBadRequest, statusErr.GetStatus())
}
