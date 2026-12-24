package handlers

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/personalos"
	"github.com/uptrace/bun"
)

const (
	deletionReqStatusPending  = "pending"
	deletionReqStatusCopySent = "copy_sent"
	deletionReqStatusDeleted  = "approved_deleted"
	deletionReqStatusRejected = "rejected"
)

type dataDeletionRequestRow struct {
	bun.BaseModel `bun:"table:data_deletion_requests,alias:ddr"`

	ID             string     `bun:"id,pk" json:"id"`
	UserID         *string    `bun:"user_id" json:"user_id,omitempty"`
	Email          string     `bun:"email,notnull" json:"email"`
	WantCopy       bool       `bun:"want_copy,notnull" json:"want_copy"`
	Note           string     `bun:"note,notnull" json:"note"`
	Status         string     `bun:"status,notnull" json:"status"`
	CopySentAt     *time.Time `bun:"copy_sent_at" json:"copy_sent_at,omitempty"`
	ResolvedBy     *string    `bun:"resolved_by" json:"resolved_by,omitempty"`
	ResolutionNote string     `bun:"resolution_note,notnull" json:"resolution_note"`
	ResolvedAt     *time.Time `bun:"resolved_at" json:"resolved_at,omitempty"`
	CreatedAt      time.Time  `bun:"created_at,notnull" json:"created_at"`
	UpdatedAt      time.Time  `bun:"updated_at,notnull" json:"updated_at"`
}

type DataDeletionRequestHandler struct {
	db        *bun.DB
	authn     middleware.Authenticator
	lifecycle *AccountLifecycleHandler
}

func NewDataDeletionRequestHandler(db *bun.DB, authenticator middleware.Authenticator, lifecycle *AccountLifecycleHandler) *DataDeletionRequestHandler {
	return &DataDeletionRequestHandler{
		db:        db,
		authn:     authenticator,
		lifecycle: lifecycle,
	}
}

type SubmitDataDeletionRequestInput struct {
	Body struct {
		Email    string `json:"email" maxLength:"254"`
		WantCopy bool   `json:"want_copy"`
		Note     string `json:"note,omitempty" maxLength:"1000"`
	}
}

type SubmitDataDeletionRequestOutput struct {
	Body struct {
		ID             string    `json:"id"`
		Email          string    `json:"email"`
		WantCopy       bool      `json:"want_copy"`
		Status         string    `json:"status"`
		AlreadyPending bool      `json:"already_pending"`
		Message        string    `json:"message"`
		CreatedAt      time.Time `json:"created_at"`
	}
}

type MyDataDeletionRequestsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Requests []dataDeletionRequestRow `json:"requests"`
	}
}

type AdminDataDeletionListInput struct {
	CallerHeader string `header:"X-OpenPost-Caller"`
	Status       string `query:"status"`
}

type AdminDataDeletionListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Pragma       string `header:"Pragma"`
	Body         struct {
		PendingCount int                      `json:"pending_count"`
		Requests     []dataDeletionRequestRow `json:"requests"`
	}
}

type AdminDataDeletionExportInput struct {
	CallerHeader string `header:"X-OpenPost-Caller"`
	ID           string `path:"id"`
}

type ledgerAccountExportRow struct {
	WorkspaceID       string    `bun:"workspace_id" json:"workspace_id"`
	Platform          string    `bun:"platform" json:"platform"`
	ExternalAccountID string    `bun:"external_account_id" json:"external_account_id"`
	Day               time.Time `bun:"day" json:"day"`
	Followers         *int64    `bun:"followers" json:"followers,omitempty"`
	Visibility        *int64    `bun:"visibility" json:"visibility,omitempty"`
	Reach             *int64    `bun:"reach" json:"reach,omitempty"`
	Views             *int64    `bun:"views" json:"views,omitempty"`
	Engagement        *int64    `bun:"engagement" json:"engagement,omitempty"`
	UpdatedAt         time.Time `bun:"updated_at" json:"updated_at"`
}

type ledgerPostExportRow struct {
	WorkspaceID       string     `bun:"workspace_id" json:"workspace_id"`
	Platform          string     `bun:"platform" json:"platform"`
	ExternalAccountID string     `bun:"external_account_id" json:"external_account_id"`
	ExternalPostID    string     `bun:"external_post_id" json:"external_post_id"`
	Day               time.Time  `bun:"day" json:"day"`
	PublishedAt       *time.Time `bun:"published_at" json:"published_at,omitempty"`
	Label             string     `bun:"label" json:"label"`
	ExternalURL       string     `bun:"external_url" json:"external_url"`
	Likes             *int64     `bun:"likes" json:"likes,omitempty"`
	Comments          *int64     `bun:"comments" json:"comments,omitempty"`
	Shares            *int64     `bun:"shares" json:"shares,omitempty"`
	Saves             *int64     `bun:"saves" json:"saves,omitempty"`
	Clicks            *int64     `bun:"clicks" json:"clicks,omitempty"`
	Views             *int64     `bun:"views" json:"views,omitempty"`
	Reach             *int64     `bun:"reach" json:"reach,omitempty"`
	Engagement        *int64     `bun:"engagement" json:"engagement,omitempty"`
	UpdatedAt         time.Time  `bun:"updated_at" json:"updated_at"`
}

type AdminDataDeletionExportOutput struct {
	CacheControl string `header:"Cache-Control"`
	Pragma       string `header:"Pragma"`
	Body         struct {
		Filename    string    `json:"filename"`
		Email       string    `json:"email"`
		GeneratedAt time.Time `json:"generated_at"`
		Data        struct {
			AccountExport AccountExport `json:"account_export"`
			MetricLedger  struct {
				Accounts []ledgerAccountExportRow `json:"accounts"`
				Posts    []ledgerPostExportRow    `json:"posts"`
			} `json:"metric_ledger"`
		} `json:"data"`
	}
}

type AdminDataDeletionResolveInput struct {
	CallerHeader string `header:"X-OpenPost-Caller"`
	ID           string `path:"id"`
	Body         struct {
		Action         string `json:"action" enum:"mark_copy_sent,approve_delete,reject"`
		ResolutionNote string `json:"resolution_note,omitempty" maxLength:"1000"`
	}
}

type AdminDataDeletionResolveOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		ID             string     `json:"id"`
		Status         string     `json:"status"`
		AccountDeleted bool       `json:"account_deleted"`
		ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
	}
}

func (h *DataDeletionRequestHandler) RegisterRoutes(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "submit-data-deletion-request",
		Method:      http.MethodPost,
		Path:        "/data-deletion-requests",
		Summary:     "Submit a data deletion request for admin review",
		Description: "Queues a user data deletion request (with optional request to receive an exported copy by email before deletion). Works signed in or signed out.",
		Tags:        []string{"Account Lifecycle"},
		Middlewares: huma.Middlewares{middleware.OptionalAuthMiddleware(api, h.authn)},
		Errors:      []int{400, 403, 500, 503},
	}, h.submitRequest)

	huma.Register(api, huma.Operation{
		OperationID: "list-my-data-deletion-requests",
		Method:      http.MethodGet,
		Path:        "/data-deletion-requests/mine",
		Summary:     "List the signed-in user's data deletion requests",
		Tags:        []string{"Account Lifecycle"},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.authn)},
		Errors:      []int{401, 500, 503},
	}, h.listMine)

	huma.Register(api, huma.Operation{
		OperationID: "admin-list-data-deletion-requests",
		Method:      http.MethodGet,
		Path:        "/admin/data-deletion-requests",
		Summary:     "List data deletion requests for admin review",
		Description: "Restricted to verified human administrators (is_admin=true and LIFTX_ADMIN_EMAILS).",
		Tags:        []string{"Admin"},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.authn)},
		Errors:      []int{401, 403, 500, 503},
	}, h.adminList)

	huma.Register(api, huma.Operation{
		OperationID: "admin-export-data-deletion-copy",
		Method:      http.MethodPost,
		Path:        "/admin/data-deletion-requests/{id}/export-copy",
		Summary:     "Generate a user data copy JSON snapshot for a deletion request",
		Tags:        []string{"Admin"},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.authn)},
		Errors:      []int{401, 403, 404, 409, 500, 503},
	}, h.adminExportCopy)

	huma.Register(api, huma.Operation{
		OperationID: "admin-resolve-data-deletion-request",
		Method:      http.MethodPost,
		Path:        "/admin/data-deletion-requests/{id}/resolve",
		Summary:     "Mark copy sent, reject, or approve and permanently delete data for a deletion request",
		Tags:        []string{"Admin"},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.authn)},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, h.adminResolve)
}

func newDeletionRequestID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "ddr_" + hex.EncodeToString(b[:])
}

func redactEmailForReceipt(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return "redacted:" + hex.EncodeToString(sum[:])[:12]
}

func (h *DataDeletionRequestHandler) requireAdmin(ctx context.Context, callerHeader string) (*models.User, error) {
	if resolveCallerKind(callerHeader, "") != personalos.CallerHumanWeb {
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
	if h.db == nil {
		return nil, huma.Error503ServiceUnavailable("database unavailable")
	}
	var user models.User
	if err := h.db.NewSelect().Model(&user).Column("id", "email", "is_admin").Where("id = ?", userID).Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, huma.Error403Forbidden("forbidden")
		}
		return nil, huma.Error500InternalServerError("failed to verify admin access")
	}
	if !user.IsAdmin || !isEmailInAdminAllowlist(user.Email, allowlist) {
		return nil, huma.Error403Forbidden("forbidden")
	}
	return &user, nil
}

func (h *DataDeletionRequestHandler) findUserForRequest(ctx context.Context, row *dataDeletionRequestRow) (*models.User, bool, error) {
	var user models.User
	if row.UserID != nil && strings.TrimSpace(*row.UserID) != "" {
		err := h.db.NewSelect().Model(&user).Where("id = ?", strings.TrimSpace(*row.UserID)).Scan(ctx)
		if err == nil {
			return &user, true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, false, err
		}
	}
	norm := strings.ToLower(strings.TrimSpace(row.Email))
	if norm == "" || strings.HasPrefix(norm, "redacted:") {
		return nil, false, nil
	}
	err := h.db.NewSelect().Model(&user).Where("LOWER(email) = ?", norm).Scan(ctx)
	if err == nil {
		return &user, true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return nil, false, err
}

func (h *DataDeletionRequestHandler) submitRequest(ctx context.Context, input *SubmitDataDeletionRequestInput) (*SubmitDataDeletionRequestOutput, error) {
	if h.db == nil {
		return nil, huma.Error503ServiceUnavailable("database unavailable")
	}
	email := strings.ToLower(strings.TrimSpace(input.Body.Email))
	note := strings.TrimSpace(input.Body.Note)
	var userIDPtr *string

	if authUID := strings.TrimSpace(middleware.GetUserID(ctx)); authUID != "" {
		var u models.User
		if err := h.db.NewSelect().Model(&u).Column("id", "email").Where("id = ?", authUID).Scan(ctx); err == nil {
			userEmail := strings.ToLower(strings.TrimSpace(u.Email))
			if email != "" && email != userEmail {
				return nil, huma.Error403Forbidden("email must match your signed-in account")
			}
			email = userEmail
			uid := u.ID
			userIDPtr = &uid
		}
	}

	if email == "" || !strings.Contains(email, "@") || !strings.Contains(email, ".") || strings.ContainsAny(email, " \t\r\n") {
		return nil, huma.Error400BadRequest("please enter a valid email address")
	}

	// Deduplicate if an open request already exists for this email.
	var existing dataDeletionRequestRow
	err := h.db.NewSelect().
		Model(&existing).
		Where("LOWER(email) = ? AND status IN (?)", email, bun.List([]string{deletionReqStatusPending, deletionReqStatusCopySent})).
		Order("created_at DESC").
		Limit(1).
		Scan(ctx)
	if err == nil {
		nextCopy := existing.WantCopy || input.Body.WantCopy
		nextNote := existing.Note
		if note != "" && note != existing.Note {
			nextNote = note
		}
		now := time.Now().UTC()
		_, _ = h.db.NewUpdate().
			Model(&existing).
			Set("want_copy = ?", nextCopy).
			Set("note = ?", nextNote).
			Set("updated_at = ?", now).
			Where("id = ?", existing.ID).
			Exec(ctx)
		out := &SubmitDataDeletionRequestOutput{}
		out.Body.ID = existing.ID
		out.Body.Email = existing.Email
		out.Body.WantCopy = nextCopy
		out.Body.Status = existing.Status
		out.Body.AlreadyPending = true
		out.Body.CreatedAt = existing.CreatedAt
		out.Body.Message = "You already have an open data deletion request. We updated your preferences and an admin will review it shortly."
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, huma.Error500InternalServerError("failed to check existing requests")
	}

	now := time.Now().UTC()
	row := dataDeletionRequestRow{
		ID:        newDeletionRequestID(),
		UserID:    userIDPtr,
		Email:     email,
		WantCopy:  input.Body.WantCopy,
		Note:      note,
		Status:    deletionReqStatusPending,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := h.db.NewInsert().Model(&row).Exec(ctx); err != nil {
		return nil, huma.Error500InternalServerError("failed to submit data deletion request")
	}

	if hook := strings.TrimSpace(os.Getenv("LIFTX_FEEDBACK_WEBHOOK_URL")); strings.HasPrefix(hook, "https://") {
		go func(id, reqEmail string, wantCopy bool) {
			payload, _ := json.Marshal(map[string]any{
				"text":      fmt.Sprintf("LIFTX Data Deletion Request (%s): %s | copy_requested=%t", id, reqEmail, wantCopy),
				"event":     "data_deletion_request",
				"id":        id,
				"want_copy": wantCopy,
			})
			reqCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			req, rErr := http.NewRequestWithContext(reqCtx, http.MethodPost, hook, bytes.NewReader(payload))
			if rErr != nil {
				return
			}
			req.Header.Set("Content-Type", "application/json")
			resp, dErr := http.DefaultClient.Do(req)
			if dErr == nil && resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
		}(row.ID, row.Email, row.WantCopy)
	}

	msg := "Your data deletion request has been submitted for admin review."
	if row.WantCopy {
		msg = "Your data deletion request has been submitted. A copy of your data will be emailed to " + row.Email + " before deletion is completed."
	}
	out := &SubmitDataDeletionRequestOutput{}
	out.Body.ID = row.ID
	out.Body.Email = row.Email
	out.Body.WantCopy = row.WantCopy
	out.Body.Status = row.Status
	out.Body.AlreadyPending = false
	out.Body.Message = msg
	out.Body.CreatedAt = row.CreatedAt
	return out, nil
}

func (h *DataDeletionRequestHandler) listMine(ctx context.Context, _ *struct{}) (*MyDataDeletionRequestsOutput, error) {
	if h.db == nil {
		return nil, huma.Error503ServiceUnavailable("database unavailable")
	}
	userID := strings.TrimSpace(middleware.GetUserID(ctx))
	var user models.User
	if err := h.db.NewSelect().Model(&user).Column("id", "email").Where("id = ?", userID).Scan(ctx); err != nil {
		return nil, huma.Error401Unauthorized("account not found")
	}
	var rows []dataDeletionRequestRow
	err := h.db.NewSelect().
		Model(&rows).
		Where("user_id = ? OR LOWER(email) = ?", user.ID, strings.ToLower(strings.TrimSpace(user.Email))).
		Order("created_at DESC").
		Limit(10).
		Scan(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, huma.Error500InternalServerError("failed to load deletion requests")
	}
	if rows == nil {
		rows = []dataDeletionRequestRow{}
	}
	out := &MyDataDeletionRequestsOutput{CacheControl: "no-store"}
	out.Body.Requests = rows
	return out, nil
}

func (h *DataDeletionRequestHandler) adminList(ctx context.Context, input *AdminDataDeletionListInput) (*AdminDataDeletionListOutput, error) {
	if _, err := h.requireAdmin(ctx, input.CallerHeader); err != nil {
		return nil, err
	}
	statusFilter := strings.TrimSpace(strings.ToLower(input.Status))
	q := h.db.NewSelect().Model((*dataDeletionRequestRow)(nil))
	if statusFilter != "" {
		q = q.Where("status = ?", statusFilter)
	}
	var rows []dataDeletionRequestRow
	if err := q.OrderExpr("CASE WHEN status IN ('pending','copy_sent') THEN 0 ELSE 1 END, created_at DESC").Limit(100).Scan(ctx, &rows); err != nil {
		return nil, huma.Error500InternalServerError("failed to load data deletion requests")
	}
	if rows == nil {
		rows = []dataDeletionRequestRow{}
	}
	pendingCount, _ := h.db.NewSelect().
		Model((*dataDeletionRequestRow)(nil)).
		Where("status IN (?)", bun.List([]string{deletionReqStatusPending, deletionReqStatusCopySent})).
		Count(ctx)

	out := &AdminDataDeletionListOutput{
		CacheControl: "no-store, no-cache, must-revalidate",
		Pragma:       "no-cache",
	}
	out.Body.PendingCount = int(pendingCount)
	out.Body.Requests = rows
	return out, nil
}

func (h *DataDeletionRequestHandler) adminExportCopy(ctx context.Context, input *AdminDataDeletionExportInput) (*AdminDataDeletionExportOutput, error) {
	if _, err := h.requireAdmin(ctx, input.CallerHeader); err != nil {
		return nil, err
	}
	if h.lifecycle == nil {
		return nil, huma.Error503ServiceUnavailable("account export service unavailable")
	}
	var row dataDeletionRequestRow
	if err := h.db.NewSelect().Model(&row).Where("id = ?", strings.TrimSpace(input.ID)).Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, huma.Error404NotFound("data deletion request not found")
		}
		return nil, huma.Error500InternalServerError("failed to load data deletion request")
	}
	if row.Status == deletionReqStatusDeleted {
		return nil, huma.Error409Conflict("account data has already been deleted for this request")
	}
	user, found, err := h.findUserForRequest(ctx, &row)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to look up account")
	}
	if !found {
		return nil, huma.Error404NotFound("no active LIFTX account found for this email")
	}
	exported, err := h.lifecycle.BuildExport(ctx, user)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to export account data")
	}
	wsIDs := make([]string, 0, len(exported.Workspaces))
	for _, ws := range exported.Workspaces {
		if strings.TrimSpace(ws.ID) != "" {
			wsIDs = append(wsIDs, ws.ID)
		}
	}
	var accLedger []ledgerAccountExportRow
	var postLedger []ledgerPostExportRow
	if len(wsIDs) > 0 {
		_ = h.db.NewSelect().Table("account_metric_ledger").
			Column("workspace_id", "platform", "external_account_id", "day", "followers", "visibility", "reach", "views", "engagement", "updated_at").
			Where("workspace_id IN (?)", bun.List(wsIDs)).
			Order("day DESC").
			Limit(5000).
			Scan(ctx, &accLedger)
		_ = h.db.NewSelect().Table("post_metric_ledger").
			Column("workspace_id", "platform", "external_account_id", "external_post_id", "day", "published_at", "label", "external_url", "likes", "comments", "shares", "saves", "clicks", "views", "reach", "engagement", "updated_at").
			Where("workspace_id IN (?)", bun.List(wsIDs)).
			Order("day DESC").
			Limit(5000).
			Scan(ctx, &postLedger)
	}
	if accLedger == nil {
		accLedger = []ledgerAccountExportRow{}
	}
	if postLedger == nil {
		postLedger = []ledgerPostExportRow{}
	}

	now := time.Now().UTC()
	out := &AdminDataDeletionExportOutput{
		CacheControl: "no-store, no-cache, must-revalidate",
		Pragma:       "no-cache",
	}
	out.Body.Filename = fmt.Sprintf("liftx-data-copy-%s-%s.json", row.ID, now.Format("2006-01-02"))
	out.Body.Email = user.Email
	out.Body.GeneratedAt = now
	out.Body.Data.AccountExport = exported
	out.Body.Data.MetricLedger.Accounts = accLedger
	out.Body.Data.MetricLedger.Posts = postLedger
	return out, nil
}

func (h *DataDeletionRequestHandler) adminResolve(ctx context.Context, input *AdminDataDeletionResolveInput) (*AdminDataDeletionResolveOutput, error) {
	adminUser, err := h.requireAdmin(ctx, input.CallerHeader)
	if err != nil {
		return nil, err
	}
	var row dataDeletionRequestRow
	if err := h.db.NewSelect().Model(&row).Where("id = ?", strings.TrimSpace(input.ID)).Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, huma.Error404NotFound("data deletion request not found")
		}
		return nil, huma.Error500InternalServerError("failed to load data deletion request")
	}
	if row.Status == deletionReqStatusDeleted {
		return nil, huma.Error409Conflict("this deletion request has already been completed")
	}
	now := time.Now().UTC()
	resNote := strings.TrimSpace(input.Body.ResolutionNote)
	adminEmail := strings.ToLower(strings.TrimSpace(adminUser.Email))

	switch input.Body.Action {
	case "mark_copy_sent":
		_, err = h.db.NewUpdate().Model(&row).
			Set("status = ?", deletionReqStatusCopySent).
			Set("copy_sent_at = ?", now).
			Set("updated_at = ?", now).
			Where("id = ?", row.ID).
			Exec(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to update request status")
		}
		out := &AdminDataDeletionResolveOutput{CacheControl: "no-store"}
		out.Body.ID = row.ID
		out.Body.Status = deletionReqStatusCopySent
		out.Body.AccountDeleted = false
		return out, nil

	case "reject":
		_, err = h.db.NewUpdate().Model(&row).
			Set("status = ?", deletionReqStatusRejected).
			Set("resolved_by = ?", adminEmail).
			Set("resolution_note = ?", resNote).
			Set("resolved_at = ?", now).
			Set("updated_at = ?", now).
			Where("id = ?", row.ID).
			Exec(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to reject request")
		}
		out := &AdminDataDeletionResolveOutput{CacheControl: "no-store"}
		out.Body.ID = row.ID
		out.Body.Status = deletionReqStatusRejected
		out.Body.AccountDeleted = false
		out.Body.ResolvedAt = &now
		return out, nil

	case "approve_delete":
		if h.lifecycle == nil {
			return nil, huma.Error503ServiceUnavailable("account deletion service unavailable")
		}
		targetUser, found, err := h.findUserForRequest(ctx, &row)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to look up account")
		}
		if found {
			if targetUser.ID == adminUser.ID {
				return nil, huma.Error409Conflict("admins cannot self-delete via the review queue; use Profile Settings instead")
			}
			if err := h.lifecycle.ExecutePermanentDeletion(ctx, targetUser); err != nil {
				return nil, err
			}
		}
		redacted := redactEmailForReceipt(row.Email)
		_, err = h.db.NewUpdate().Model(&row).
			Set("status = ?", deletionReqStatusDeleted).
			Set("user_id = NULL").
			Set("email = ?", redacted).
			Set("note = ''").
			Set("resolved_by = ?", adminEmail).
			Set("resolution_note = ?", resNote).
			Set("resolved_at = ?", now).
			Set("updated_at = ?", now).
			Where("id = ?", row.ID).
			Exec(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("account deleted but failed to finalize receipt")
		}
		out := &AdminDataDeletionResolveOutput{CacheControl: "no-store"}
		out.Body.ID = row.ID
		out.Body.Status = deletionReqStatusDeleted
		out.Body.AccountDeleted = found
		out.Body.ResolvedAt = &now
		return out, nil

	default:
		return nil, huma.Error400BadRequest("unsupported action")
	}
}
