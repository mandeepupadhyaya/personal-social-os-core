package handlers

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/services/personalos"
	"github.com/uptrace/bun"
)

const (
	feedbackStatusNew      = "new"
	feedbackStatusResolved = "resolved"
)

type userFeedbackRow struct {
	bun.BaseModel `bun:"table:user_feedback,alias:uf"`

	ID         string     `bun:"id,pk" json:"id"`
	UserID     *string    `bun:"user_id" json:"user_id,omitempty"`
	UserEmail  string     `bun:"user_email,notnull" json:"user_email"`
	UserName   string     `bun:"user_name,notnull" json:"user_name"`
	Category   string     `bun:"category,notnull" json:"category"`
	Page       string     `bun:"page,notnull" json:"page"`
	Message    string     `bun:"message,notnull" json:"message"`
	UserAgent  string     `bun:"user_agent,notnull" json:"user_agent,omitempty"`
	Status     string     `bun:"status,notnull" json:"status"`
	ResolvedBy *string    `bun:"resolved_by" json:"resolved_by,omitempty"`
	ResolvedAt *time.Time `bun:"resolved_at" json:"resolved_at,omitempty"`
	CreatedAt  time.Time  `bun:"created_at,notnull" json:"created_at"`
	UpdatedAt  time.Time  `bun:"updated_at,notnull" json:"updated_at"`
}

func (h *PersonalOSHandler) requireVerifiedAdmin(ctx context.Context, callerHeader string) (string, error) {
	if resolveCallerKind(callerHeader, "") != personalos.CallerHumanWeb {
		return "", huma.Error403Forbidden("forbidden")
	}
	userID := strings.TrimSpace(middleware.GetUserID(ctx))
	if userID == "" {
		return "", huma.Error403Forbidden("forbidden")
	}
	allowlist := parseAdminEmailAllowlist(os.Getenv("LIFTX_ADMIN_EMAILS"))
	if len(allowlist) == 0 {
		return "", huma.Error403Forbidden("forbidden")
	}
	if h.coordinator == nil || h.coordinator.Repo == nil {
		return "", huma.Error503ServiceUnavailable("database repository unavailable")
	}
	identity, found, err := h.coordinator.Repo.GetAdminUserByID(ctx, userID)
	if err != nil {
		return "", huma.Error500InternalServerError("failed to verify admin access", err)
	}
	if !found || !identity.IsAdmin || !isEmailInAdminAllowlist(identity.Email, allowlist) {
		return "", huma.Error403Forbidden("forbidden")
	}
	return identity.Email, nil
}

type AdminFeedbackListInput struct {
	CallerHeader string `header:"X-OpenPost-Caller"`
	Status       string `query:"status"`
}

type AdminFeedbackListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Pragma       string `header:"Pragma"`
	Body         struct {
		TotalCount    int               `json:"total_count"`
		NewCount      int               `json:"new_count"`
		ResolvedCount int               `json:"resolved_count"`
		Items         []userFeedbackRow `json:"items"`
	}
}

func (h *PersonalOSHandler) handleAdminListFeedback(ctx context.Context, input *AdminFeedbackListInput) (*AdminFeedbackListOutput, error) {
	if _, err := h.requireVerifiedAdmin(ctx, input.CallerHeader); err != nil {
		return nil, err
	}
	if h.db == nil {
		return nil, huma.Error503ServiceUnavailable("database unavailable")
	}

	statusFilter := strings.ToLower(strings.TrimSpace(input.Status))
	if statusFilter != feedbackStatusNew && statusFilter != feedbackStatusResolved {
		statusFilter = ""
	}

	var rows []userFeedbackRow
	q := h.db.NewSelect().Model(&rows).Order("created_at DESC").Limit(200)
	if err := q.Scan(ctx); err != nil {
		return nil, huma.Error500InternalServerError("failed to load feedback", err)
	}

	out := &AdminFeedbackListOutput{
		CacheControl: "no-store, no-cache, must-revalidate",
		Pragma:       "no-cache",
	}
	items := make([]userFeedbackRow, 0, len(rows))
	for _, r := range rows {
		if r.Status == feedbackStatusResolved {
			out.Body.ResolvedCount++
		} else {
			out.Body.NewCount++
		}
		if statusFilter == "" || r.Status == statusFilter {
			items = append(items, r)
		}
	}
	out.Body.TotalCount = len(rows)
	out.Body.Items = items
	return out, nil
}

type AdminFeedbackResolveInput struct {
	CallerHeader string `header:"X-OpenPost-Caller"`
	ID           string `path:"id"`
	Body         struct {
		Status string `json:"status,omitempty" required:"false"`
	}
}

type AdminFeedbackResolveOutput struct {
	Body struct {
		OK   bool            `json:"ok"`
		Item userFeedbackRow `json:"item"`
	}
}

func (h *PersonalOSHandler) handleAdminResolveFeedback(ctx context.Context, input *AdminFeedbackResolveInput) (*AdminFeedbackResolveOutput, error) {
	adminEmail, err := h.requireVerifiedAdmin(ctx, input.CallerHeader)
	if err != nil {
		return nil, err
	}
	if h.db == nil {
		return nil, huma.Error503ServiceUnavailable("database unavailable")
	}
	id := strings.TrimSpace(input.ID)
	if id == "" {
		return nil, huma.Error400BadRequest("feedback id is required")
	}

	targetStatus := strings.ToLower(strings.TrimSpace(input.Body.Status))
	if targetStatus == "" {
		targetStatus = feedbackStatusResolved
	}
	if targetStatus != feedbackStatusNew && targetStatus != feedbackStatusResolved {
		return nil, huma.Error400BadRequest("status must be 'new' or 'resolved'")
	}

	now := time.Now().UTC()
	var resolvedBy *string
	var resolvedAt *time.Time
	if targetStatus == feedbackStatusResolved {
		resolvedBy = &adminEmail
		resolvedAt = &now
	}

	res, err := h.db.NewUpdate().
		Model((*userFeedbackRow)(nil)).
		Set("status = ?", targetStatus).
		Set("resolved_by = ?", resolvedBy).
		Set("resolved_at = ?", resolvedAt).
		Set("updated_at = ?", now).
		Where("id = ?", id).
		Exec(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to update feedback status", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return nil, huma.Error404NotFound("feedback item not found")
	}

	var updated userFeedbackRow
	if err := h.db.NewSelect().Model(&updated).Where("id = ?", id).Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, huma.Error404NotFound("feedback item not found")
		}
		return nil, huma.Error500InternalServerError("failed to reload feedback item", err)
	}
	out := &AdminFeedbackResolveOutput{}
	out.Body.OK = true
	out.Body.Item = updated
	return out, nil
}
