package handlers

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

const (
	adminNoteStatusOpen = "open"
	adminNoteStatusDone = "done"
)

type adminNoteRow struct {
	bun.BaseModel `bun:"table:admin_notes,alias:an"`

	ID               string    `bun:"id,pk" json:"id"`
	Title            string    `bun:"title,notnull" json:"title"`
	Body             string    `bun:"body,notnull" json:"body"`
	Tag              string    `bun:"tag,notnull" json:"tag"`
	Status           string    `bun:"status,notnull" json:"status"`
	SourceFeedbackID *string   `bun:"source_feedback_id" json:"source_feedback_id,omitempty"`
	SourceMeta       string    `bun:"source_meta,notnull" json:"source_meta,omitempty"`
	CreatedBy        string    `bun:"created_by,notnull" json:"created_by,omitempty"`
	CreatedAt        time.Time `bun:"created_at,notnull" json:"created_at"`
	UpdatedAt        time.Time `bun:"updated_at,notnull" json:"updated_at"`
}

func normalizeAdminNoteTag(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "bug":
		return "bug"
	case "feature", "idea":
		return "feature"
	case "later":
		return "later"
	default:
		return "next_up"
	}
}

type AdminNotesListInput struct {
	CallerHeader string `header:"X-OpenPost-Caller"`
	Status       string `query:"status"`
}

type AdminNotesListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Pragma       string `header:"Pragma"`
	Body         struct {
		TotalCount int            `json:"total_count"`
		OpenCount  int            `json:"open_count"`
		DoneCount  int            `json:"done_count"`
		Items      []adminNoteRow `json:"items"`
	}
}

func (h *PersonalOSHandler) handleAdminListNotes(ctx context.Context, input *AdminNotesListInput) (*AdminNotesListOutput, error) {
	if _, err := h.requireVerifiedAdmin(ctx, input.CallerHeader); err != nil {
		return nil, err
	}
	if h.db == nil {
		return nil, huma.Error503ServiceUnavailable("database unavailable")
	}

	statusFilter := strings.ToLower(strings.TrimSpace(input.Status))
	if statusFilter != adminNoteStatusOpen && statusFilter != adminNoteStatusDone {
		statusFilter = ""
	}

	var rows []adminNoteRow
	if err := h.db.NewSelect().Model(&rows).Order("created_at DESC").Limit(300).Scan(ctx); err != nil {
		return nil, huma.Error500InternalServerError("failed to load admin notes", err)
	}

	out := &AdminNotesListOutput{
		CacheControl: "no-store, no-cache, must-revalidate",
		Pragma:       "no-cache",
	}
	items := make([]adminNoteRow, 0, len(rows))
	for _, r := range rows {
		if r.Status == adminNoteStatusDone {
			out.Body.DoneCount++
		} else {
			out.Body.OpenCount++
		}
		if statusFilter == "" || r.Status == statusFilter {
			items = append(items, r)
		}
	}
	out.Body.TotalCount = len(rows)
	out.Body.Items = items
	return out, nil
}

type AdminNoteCreateInput struct {
	CallerHeader string `header:"X-OpenPost-Caller"`
	Body         struct {
		Title            string `json:"title,omitempty" required:"false"`
		Body             string `json:"body"`
		Tag              string `json:"tag,omitempty" required:"false"`
		SourceFeedbackID string `json:"source_feedback_id,omitempty" required:"false"`
		SourceMeta       string `json:"source_meta,omitempty" required:"false"`
	}
}

type AdminNoteItemOutput struct {
	Body struct {
		OK   bool         `json:"ok"`
		Item adminNoteRow `json:"item"`
	}
}

func (h *PersonalOSHandler) handleAdminCreateNote(ctx context.Context, input *AdminNoteCreateInput) (*AdminNoteItemOutput, error) {
	adminEmail, err := h.requireVerifiedAdmin(ctx, input.CallerHeader)
	if err != nil {
		return nil, err
	}
	if h.db == nil {
		return nil, huma.Error503ServiceUnavailable("database unavailable")
	}

	body := strings.TrimSpace(input.Body.Body)
	if body == "" {
		return nil, huma.Error400BadRequest("note body is required")
	}
	if len(body) > 4000 {
		body = body[:4000]
	}
	title := strings.TrimSpace(input.Body.Title)
	if len(title) > 160 {
		title = title[:160]
	}
	sourceMeta := strings.TrimSpace(input.Body.SourceMeta)
	if len(sourceMeta) > 200 {
		sourceMeta = sourceMeta[:200]
	}
	var srcFbID *string
	if rawFb := strings.TrimSpace(input.Body.SourceFeedbackID); rawFb != "" {
		srcFbID = &rawFb
	}

	now := time.Now().UTC()
	row := &adminNoteRow{
		ID:               "note_" + uuid.NewString(),
		Title:            title,
		Body:             body,
		Tag:              normalizeAdminNoteTag(input.Body.Tag),
		Status:           adminNoteStatusOpen,
		SourceFeedbackID: srcFbID,
		SourceMeta:       sourceMeta,
		CreatedBy:        adminEmail,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	if _, err := h.db.NewInsert().Model(row).Exec(ctx); err != nil {
		return nil, huma.Error500InternalServerError("failed to save admin note", err)
	}
	out := &AdminNoteItemOutput{}
	out.Body.OK = true
	out.Body.Item = *row
	return out, nil
}

type AdminNoteUpdateInput struct {
	CallerHeader string `header:"X-OpenPost-Caller"`
	ID           string `path:"id"`
	Body         struct {
		Title  *string `json:"title,omitempty" required:"false"`
		Body   *string `json:"body,omitempty" required:"false"`
		Tag    *string `json:"tag,omitempty" required:"false"`
		Status *string `json:"status,omitempty" required:"false"`
	}
}

func (h *PersonalOSHandler) handleAdminUpdateNote(ctx context.Context, input *AdminNoteUpdateInput) (*AdminNoteItemOutput, error) {
	if _, err := h.requireVerifiedAdmin(ctx, input.CallerHeader); err != nil {
		return nil, err
	}
	if h.db == nil {
		return nil, huma.Error503ServiceUnavailable("database unavailable")
	}
	id := strings.TrimSpace(input.ID)
	if id == "" {
		return nil, huma.Error400BadRequest("note id is required")
	}

	now := time.Now().UTC()
	q := h.db.NewUpdate().Model((*adminNoteRow)(nil)).Set("updated_at = ?", now).Where("id = ?", id)
	if input.Body.Title != nil {
		t := strings.TrimSpace(*input.Body.Title)
		if len(t) > 160 {
			t = t[:160]
		}
		q = q.Set("title = ?", t)
	}
	if input.Body.Body != nil {
		b := strings.TrimSpace(*input.Body.Body)
		if b == "" {
			return nil, huma.Error400BadRequest("note body cannot be empty")
		}
		if len(b) > 4000 {
			b = b[:4000]
		}
		q = q.Set("body = ?", b)
	}
	if input.Body.Tag != nil {
		q = q.Set("tag = ?", normalizeAdminNoteTag(*input.Body.Tag))
	}
	if input.Body.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*input.Body.Status))
		if st != adminNoteStatusOpen && st != adminNoteStatusDone {
			return nil, huma.Error400BadRequest("status must be 'open' or 'done'")
		}
		q = q.Set("status = ?", st)
	}

	res, err := q.Exec(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to update admin note", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return nil, huma.Error404NotFound("note not found")
	}

	var updated adminNoteRow
	if err := h.db.NewSelect().Model(&updated).Where("id = ?", id).Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, huma.Error404NotFound("note not found")
		}
		return nil, huma.Error500InternalServerError("failed to reload admin note", err)
	}
	out := &AdminNoteItemOutput{}
	out.Body.OK = true
	out.Body.Item = updated
	return out, nil
}

type AdminNoteDeleteInput struct {
	CallerHeader string `header:"X-OpenPost-Caller"`
	ID           string `path:"id"`
}

type AdminNoteDeleteOutput struct {
	Body struct {
		OK bool   `json:"ok"`
		ID string `json:"id"`
	}
}

func (h *PersonalOSHandler) handleAdminDeleteNote(ctx context.Context, input *AdminNoteDeleteInput) (*AdminNoteDeleteOutput, error) {
	if _, err := h.requireVerifiedAdmin(ctx, input.CallerHeader); err != nil {
		return nil, err
	}
	if h.db == nil {
		return nil, huma.Error503ServiceUnavailable("database unavailable")
	}
	id := strings.TrimSpace(input.ID)
	if id == "" {
		return nil, huma.Error400BadRequest("note id is required")
	}
	res, err := h.db.NewDelete().Model((*adminNoteRow)(nil)).Where("id = ?", id).Exec(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to delete admin note", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return nil, huma.Error404NotFound("note not found")
	}
	out := &AdminNoteDeleteOutput{}
	out.Body.OK = true
	out.Body.ID = id
	return out, nil
}
