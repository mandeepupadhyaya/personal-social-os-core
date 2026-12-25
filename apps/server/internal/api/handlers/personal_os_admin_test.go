package handlers

import (
	"context"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/stretchr/testify/require"
)

func TestAdminEmailAllowlistMatching(t *testing.T) {
	allow := parseAdminEmailAllowlist("  Owner@LiftX.me , backup@example.com, invalid ")
	require.Equal(t, []string{"owner@liftx.me", "backup@example.com"}, allow)
	require.True(t, isEmailInAdminAllowlist("OWNER@liftx.me", allow))
	require.True(t, isEmailInAdminAllowlist("  backup@example.com ", allow))
	require.False(t, isEmailInAdminAllowlist("other@liftx.me", allow))
	require.False(t, isEmailInAdminAllowlist("", allow))
	require.False(t, isEmailInAdminAllowlist("owner@liftx.me", nil))
}

func TestHandleGetAdminOverviewSecurityGates(t *testing.T) {
	h := NewPersonalOSHandler(nil, nil)

	t.Run("blocks MCP automation callers", func(t *testing.T) {
		t.Setenv("LIFTX_ADMIN_EMAILS", "owner@liftx.me")
		ctx := context.WithValue(context.Background(), middleware.UserIDKey, "u-1")
		_, err := h.handleGetAdminOverview(ctx, &AdminOverviewInput{CallerHeader: "mcp"})
		require.Error(t, err)
		var statusErr huma.StatusError
		require.ErrorAs(t, err, &statusErr)
		require.Equal(t, http.StatusForbidden, statusErr.GetStatus())
	})

	t.Run("blocks unauthenticated caller", func(t *testing.T) {
		t.Setenv("LIFTX_ADMIN_EMAILS", "owner@liftx.me")
		_, err := h.handleGetAdminOverview(context.Background(), &AdminOverviewInput{})
		require.Error(t, err)
		var statusErr huma.StatusError
		require.ErrorAs(t, err, &statusErr)
		require.Equal(t, http.StatusForbidden, statusErr.GetStatus())
	})

	t.Run("fails closed when LIFTX_ADMIN_EMAILS is unset", func(t *testing.T) {
		t.Setenv("LIFTX_ADMIN_EMAILS", "")
		ctx := context.WithValue(context.Background(), middleware.UserIDKey, "u-1")
		_, err := h.handleGetAdminOverview(ctx, &AdminOverviewInput{})
		require.Error(t, err)
		var statusErr huma.StatusError
		require.ErrorAs(t, err, &statusErr)
		require.Equal(t, http.StatusForbidden, statusErr.GetStatus())
	})
}

func TestHandleAdminFeedbackSecurityGates(t *testing.T) {
	h := NewPersonalOSHandler(nil, nil)

	t.Run("list blocks MCP caller", func(t *testing.T) {
		t.Setenv("LIFTX_ADMIN_EMAILS", "owner@liftx.me")
		ctx := context.WithValue(context.Background(), middleware.UserIDKey, "u-1")
		_, err := h.handleAdminListFeedback(ctx, &AdminFeedbackListInput{CallerHeader: "mcp"})
		var statusErr huma.StatusError
		require.ErrorAs(t, err, &statusErr)
		require.Equal(t, http.StatusForbidden, statusErr.GetStatus())
	})

	t.Run("list blocks unauthenticated caller", func(t *testing.T) {
		t.Setenv("LIFTX_ADMIN_EMAILS", "owner@liftx.me")
		_, err := h.handleAdminListFeedback(context.Background(), &AdminFeedbackListInput{})
		var statusErr huma.StatusError
		require.ErrorAs(t, err, &statusErr)
		require.Equal(t, http.StatusForbidden, statusErr.GetStatus())
	})

	t.Run("resolve fails closed when LIFTX_ADMIN_EMAILS unset", func(t *testing.T) {
		t.Setenv("LIFTX_ADMIN_EMAILS", "")
		ctx := context.WithValue(context.Background(), middleware.UserIDKey, "u-1")
		_, err := h.handleAdminResolveFeedback(ctx, &AdminFeedbackResolveInput{ID: "fb-1"})
		var statusErr huma.StatusError
		require.ErrorAs(t, err, &statusErr)
		require.Equal(t, http.StatusForbidden, statusErr.GetStatus())
	})
}

func TestHandleAdminNotesSecurityGates(t *testing.T) {
	h := NewPersonalOSHandler(nil, nil)

	t.Run("list blocks MCP caller", func(t *testing.T) {
		t.Setenv("LIFTX_ADMIN_EMAILS", "owner@liftx.me")
		ctx := context.WithValue(context.Background(), middleware.UserIDKey, "u-1")
		_, err := h.handleAdminListNotes(ctx, &AdminNotesListInput{CallerHeader: "mcp"})
		var statusErr huma.StatusError
		require.ErrorAs(t, err, &statusErr)
		require.Equal(t, http.StatusForbidden, statusErr.GetStatus())
	})

	t.Run("create blocks unauthenticated caller", func(t *testing.T) {
		t.Setenv("LIFTX_ADMIN_EMAILS", "owner@liftx.me")
		_, err := h.handleAdminCreateNote(context.Background(), &AdminNoteCreateInput{})
		var statusErr huma.StatusError
		require.ErrorAs(t, err, &statusErr)
		require.Equal(t, http.StatusForbidden, statusErr.GetStatus())
	})

	t.Run("update fails closed when LIFTX_ADMIN_EMAILS unset", func(t *testing.T) {
		t.Setenv("LIFTX_ADMIN_EMAILS", "")
		ctx := context.WithValue(context.Background(), middleware.UserIDKey, "u-1")
		_, err := h.handleAdminUpdateNote(ctx, &AdminNoteUpdateInput{ID: "n-1"})
		var statusErr huma.StatusError
		require.ErrorAs(t, err, &statusErr)
		require.Equal(t, http.StatusForbidden, statusErr.GetStatus())
	})

	t.Run("delete blocks MCP caller", func(t *testing.T) {
		t.Setenv("LIFTX_ADMIN_EMAILS", "owner@liftx.me")
		ctx := context.WithValue(context.Background(), middleware.UserIDKey, "u-1")
		_, err := h.handleAdminDeleteNote(ctx, &AdminNoteDeleteInput{CallerHeader: "mcp", ID: "n-1"})
		var statusErr huma.StatusError
		require.ErrorAs(t, err, &statusErr)
		require.Equal(t, http.StatusForbidden, statusErr.GetStatus())
	})
}
