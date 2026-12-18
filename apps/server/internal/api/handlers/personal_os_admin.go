package handlers

import (
	"context"
	"crypto/subtle"
	"os"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/services/personalos"
)

type AdminOverviewInput struct {
	CallerHeader string `header:"X-OpenPost-Caller"`
}

type AdminOverviewOutput struct {
	CacheControl string `header:"Cache-Control"`
	Pragma       string `header:"Pragma"`
	Body         personalos.AdminOverview
}

func parseAdminEmailAllowlist(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		norm := strings.ToLower(strings.TrimSpace(p))
		if norm != "" && strings.Contains(norm, "@") {
			out = append(out, norm)
		}
	}
	return out
}

func isEmailInAdminAllowlist(email string, allowlist []string) bool {
	target := strings.ToLower(strings.TrimSpace(email))
	if target == "" || len(allowlist) == 0 {
		return false
	}
	matched := 0
	for _, allowed := range allowlist {
		if subtle.ConstantTimeCompare([]byte(target), []byte(allowed)) == 1 {
			matched = 1
		}
	}
	return matched == 1
}

// handleGetAdminOverview enforces three independent server-side gates before returning
// PII-minimized LIFTX user metrics:
//  1. Human web caller only (blocks MCP, CLI, and automation callers).
//  2. Authenticated session whose PostgreSQL user row has is_admin = true.
//  3. Explicit LIFTX_ADMIN_EMAILS environment allowlist (fail-closed if unset).
func (h *PersonalOSHandler) handleGetAdminOverview(ctx context.Context, input *AdminOverviewInput) (*AdminOverviewOutput, error) {
	if resolveCallerKind(input.CallerHeader, "") != personalos.CallerHumanWeb {
		return nil, huma.Error403Forbidden("forbidden")
	}

	userID := strings.TrimSpace(middleware.GetUserID(ctx))
	if userID == "" {
		return nil, huma.Error403Forbidden("forbidden")
	}

	allowlist := parseAdminEmailAllowlist(os.Getenv("LIFTX_ADMIN_EMAILS"))
	if len(allowlist) == 0 {
		return nil, huma.Error403Forbidden("forbidden")
	}

	if h.coordinator == nil || h.coordinator.Repo == nil {
		return nil, huma.Error503ServiceUnavailable("database repository unavailable")
	}

	identity, found, err := h.coordinator.Repo.GetAdminUserByID(ctx, userID)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to verify admin access", err)
	}
	if !found || !identity.IsAdmin || !isEmailInAdminAllowlist(identity.Email, allowlist) {
		return nil, huma.Error403Forbidden("forbidden")
	}

	overview, err := h.coordinator.Repo.GetAdminOverview(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load admin overview", err)
	}

	return &AdminOverviewOutput{
		CacheControl: "no-store, no-cache, must-revalidate",
		Pragma:       "no-cache",
		Body:         overview,
	}, nil
}
