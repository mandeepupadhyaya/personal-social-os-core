package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	analyticsservice "github.com/openpost/backend/internal/services/analytics"
	"github.com/uptrace/bun"
)

type AnalyticsFeatureGate interface {
	IsEffectiveEnabled(ctx context.Context, accountID, feature string) (bool, error)
}

type AnalyticsHandler struct {
	db          *bun.DB
	auth        middleware.Authenticator
	service     *analyticsservice.Service
	featureGate AnalyticsFeatureGate
}

func NewAnalyticsHandler(db *bun.DB, auth middleware.Authenticator, service *analyticsservice.Service) *AnalyticsHandler {
	return &AnalyticsHandler{db: db, auth: auth, service: service}
}

func (h *AnalyticsHandler) SetFeatureGate(g AnalyticsFeatureGate) {
	h.featureGate = g
}

type GetAnalyticsOverviewInput struct {
	WorkspaceID string `query:"workspace_id" required:"true" doc:"Workspace ID"`
	Days        int    `query:"days" default:"30" doc:"Reporting window: 7, 30, 90, 365 days, or 0 for all time. Custom dates override days."`
	From        string `query:"from" doc:"Inclusive start date (YYYY-MM-DD) in the Workspace timezone, supplied together with to"`
	To          string `query:"to" doc:"Inclusive end date (YYYY-MM-DD) in the Workspace timezone, supplied together with from"`
	AccountID   string `query:"account_id" doc:"Optional social account ID used to filter results and content totals"`
	AccountIDs  string `query:"account_ids" doc:"Optional comma-separated social account IDs, combined with account_id"`
	Sort        string `query:"sort" default:"engagement" enum:"engagement,views,visibility,newest" doc:"Stored result ordering"`
	Cursor      string `query:"cursor" doc:"Opaque source-bound content cursor"`
	Limit       int    `query:"limit" default:"50" minimum:"1" maximum:"100" doc:"Content results per page"`
}

type GetAnalyticsOverviewOutput struct {
	Body analyticsservice.Overview
}

type RefreshAnalyticsInput struct {
	Body struct {
		WorkspaceID string `json:"workspace_id" required:"true" doc:"Workspace ID"`
	}
}

type RefreshAnalyticsOutput struct {
	Body struct {
		Queued  int    `json:"queued"`
		Message string `json:"message"`
	}
}

type RepurposeAnalyticsInput struct {
	Body struct {
		WorkspaceID string                            `json:"workspace_id" required:"true" doc:"Workspace ID"`
		Reference   analyticsservice.ContentReference `json:"reference" doc:"Opaque discriminated analytics content reference"`
		Range       analyticsservice.RepurposeRange   `json:"range" doc:"Reporting range used to recompute private evidence"`
	}
}

type RepurposeAnalyticsOutput struct {
	Body analyticsservice.RepurposeSource
}

type ExportAnalyticsLedgerInput struct {
	WorkspaceID string `query:"workspace_id" required:"true" doc:"Workspace ID"`
	Days        int    `query:"days" default:"365" minimum:"1" maximum:"366" doc:"Ledger history window in days (1-366)"`
}

type ExportAnalyticsLedgerOutput struct {
	ContentType        string `header:"Content-Type"`
	ContentDisposition string `header:"Content-Disposition"`
	Body               []byte
}

func (h *AnalyticsHandler) RegisterRoutes(api huma.API) {
	h.registerExportRoute(api)

	huma.Register(api, huma.Operation{
		OperationID: "get-analytics-overview",
		Method:      http.MethodGet,
		Path:        "/analytics",
		Summary:     "Get stored whole-account content analytics",
		Tags:        []string{tagAnalytics},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{400, 403, 500},
	}, func(ctx context.Context, input *GetAnalyticsOverviewInput) (*GetAnalyticsOverviewOutput, error) {
		if err := h.requireWorkspaceAccess(ctx, input.WorkspaceID, false); err != nil {
			return nil, err
		}
		if err := analyticsservice.ValidateRange(input.Days, input.From, input.To); err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		overview, err := h.service.OverviewWithOptions(ctx, input.WorkspaceID, input.Days, analyticsservice.OverviewOptions{
			From: input.From, To: input.To, AccountID: input.AccountID, AccountIDs: strings.Split(input.AccountIDs, ","),
			Sort:   input.Sort,
			Cursor: input.Cursor,
			Limit:  input.Limit,
		})
		if errors.Is(err, analyticsservice.ErrInvalidRange) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if errors.Is(err, analyticsservice.ErrInvalidOverviewCursor) {
			return nil, huma.Error400BadRequest("invalid analytics cursor")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load analytics")
		}
		return &GetAnalyticsOverviewOutput{Body: overview}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "prepare-analytics-repurpose",
		Method:      http.MethodPost,
		Path:        "/analytics/repurpose",
		Summary:     "Prepare a fresh local repurpose handoff",
		Description: "Resolves bounded stored source fields and private evidence without creating or changing a Publication, Rendition, provider item, or AI build.",
		Tags:        []string{tagAnalytics},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{400, 403, 404, 410, 422, 500},
	}, func(ctx context.Context, input *RepurposeAnalyticsInput) (*RepurposeAnalyticsOutput, error) {
		if err := h.requireWorkspaceAccess(ctx, input.Body.WorkspaceID, true); err != nil {
			return nil, err
		}
		handoff, err := h.service.ResolveRepurposeSource(ctx, input.Body.WorkspaceID, input.Body.Reference, input.Body.Range)
		switch {
		case errors.Is(err, analyticsservice.ErrInvalidRepurposeReference):
			return nil, huma.Error400BadRequest("invalid repurpose source")
		case errors.Is(err, analyticsservice.ErrRepurposeSourceNotFound):
			return nil, huma.Error404NotFound("repurpose source not found")
		case errors.Is(err, analyticsservice.ErrRepurposeSourceUnavailable):
			return nil, huma.NewError(http.StatusGone, "This source is no longer available to repurpose.")
		case errors.Is(err, analyticsservice.ErrRepurposeSourceUnsupported):
			return nil, huma.NewError(http.StatusUnprocessableEntity, "This content format cannot be repurposed.")
		case err != nil:
			return nil, huma.Error500InternalServerError("failed to prepare repurpose source")
		}
		return &RepurposeAnalyticsOutput{Body: handoff}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "refresh-analytics",
		Method:      http.MethodPost,
		Path:        "/analytics/refresh",
		Summary:     "Queue analytics collection for a workspace",
		Tags:        []string{tagAnalytics},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{400, 403, 500},
	}, func(ctx context.Context, input *RefreshAnalyticsInput) (*RefreshAnalyticsOutput, error) {
		if err := h.requireWorkspaceAccess(ctx, input.Body.WorkspaceID, true); err != nil {
			return nil, err
		}
		queued, err := h.service.RefreshWorkspace(ctx, input.Body.WorkspaceID)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to queue analytics refresh")
		}
		output := &RefreshAnalyticsOutput{}
		output.Body.Queued = queued
		output.Body.Message = "Analytics refresh queued."
		return output, nil
	})

	ledgerBinary := &huma.MediaType{Schema: &huma.Schema{Type: "string", Format: "binary"}}
	huma.Register(api, huma.Operation{
		OperationID: "export-analytics-ledger",
		Method:      http.MethodGet,
		Path:        "/analytics/ledger/export",
		Summary:     "Export up to 1 year of retained daily/weekly/monthly analytics history as JSON",
		Tags:        []string{tagAnalytics},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{400, 403, 500},
		Responses: map[string]*huma.Response{
			"200": {Description: "Analytics history ledger JSON", Content: map[string]*huma.MediaType{
				"application/json": ledgerBinary,
			}},
		},
	}, func(ctx context.Context, input *ExportAnalyticsLedgerInput) (*ExportAnalyticsLedgerOutput, error) {
		if err := h.requireWorkspaceAccess(ctx, input.WorkspaceID, false); err != nil {
			return nil, err
		}
		ledger, err := h.service.ExportLedger(ctx, input.WorkspaceID, input.Days)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to export analytics history ledger")
		}
		encoded, err := json.MarshalIndent(ledger, "", "  ")
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to encode analytics history ledger")
		}
		return &ExportAnalyticsLedgerOutput{
			ContentType:        "application/json",
			ContentDisposition: fmt.Sprintf("attachment; filename=%q", "liftx-history-ledger-"+time.Now().UTC().Format("2006-01-02")+".json"),
			Body:               encoded,
		}, nil
	})
}

func (h *AnalyticsHandler) requireWorkspaceAccess(ctx context.Context, workspaceID string, edit bool) error {
	if h.db == nil || h.service == nil {
		return huma.Error500InternalServerError("analytics service is unavailable")
	}
	return requireWorkspaceLevel(ctx, h.db, workspaceID, middleware.GetUserID(ctx), workspaceEditOrRead(edit))
}
