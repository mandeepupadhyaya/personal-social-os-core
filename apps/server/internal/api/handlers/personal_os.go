package handlers

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/openpost/backend/internal/ai"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/services/personalos"
	"github.com/openpost/backend/internal/services/workspaceaccess"
	"github.com/uptrace/bun"
)

// PersonalOSHandler follows OpenPost's Huma v2 handler pattern (see internal/api/routes.go).
type PersonalOSHandler struct {
	auth              middleware.Authenticator
	db                *bun.DB
	coordinator       *personalos.PipelineCoordinator
	mu                sync.RWMutex
	approvals         map[string]personalos.PublicationApproval
	deliveries        map[string]personalos.DestinationDelivery
	analyticsMetrics  []personalos.OfficialMetricSnapshot
	autopilotPolicies map[string]personalos.AutopilotPolicy
	autopilotAudit    []personalos.AutopilotAuditEntry
	mediaAssets       map[string]personalos.MediaLibraryAsset
	notifyConfigs     map[string]personalos.NotificationConfig
	templates         map[string]personalos.TextTemplate
	hashtagGroups     map[string]personalos.HashtagGroup
	pillarSlots       map[string]personalos.DraftTopicQueueItem
	cadenceRules      map[string]personalos.PlatformCadenceRule
	idempotencyStore  map[string]personalOSIdempotencyEntry
	aiUsageEvents     []ai.UsageRecord
	workspacePolicies map[string]personalos.WorkspacePolicy
	aiVariantCache    map[string]aiVariantCacheEntry
	aiWorkspaceCalls  map[string][]time.Time
	clientStates      map[string]map[string]any
}

type aiVariantCacheEntry struct {
	ExpiresAt time.Time
	Output    AIVariantsOutput
}

type personalOSIdempotencyEntry struct {
	RequestHash  string
	ResponseJSON []byte
}

func NewPersonalOSHandler(auth middleware.Authenticator, coordinator *personalos.PipelineCoordinator) *PersonalOSHandler {
	return &PersonalOSHandler{
		auth:              auth,
		coordinator:       coordinator,
		approvals:         make(map[string]personalos.PublicationApproval),
		deliveries:        make(map[string]personalos.DestinationDelivery),
		analyticsMetrics:  make([]personalos.OfficialMetricSnapshot, 0),
		autopilotPolicies: make(map[string]personalos.AutopilotPolicy),
		autopilotAudit:    make([]personalos.AutopilotAuditEntry, 0),
		mediaAssets:       make(map[string]personalos.MediaLibraryAsset),
		notifyConfigs:     make(map[string]personalos.NotificationConfig),
		templates:         make(map[string]personalos.TextTemplate),
		hashtagGroups:     make(map[string]personalos.HashtagGroup),
		pillarSlots:       make(map[string]personalos.DraftTopicQueueItem),
		cadenceRules:      make(map[string]personalos.PlatformCadenceRule),
		idempotencyStore:  make(map[string]personalOSIdempotencyEntry),
		aiUsageEvents:     make([]ai.UsageRecord, 0),
		workspacePolicies: make(map[string]personalos.WorkspacePolicy),
	}
}

// SetDB injects the database handle so workspace-scoped Personal OS endpoints
// enforce real workspace membership and role checks in production while
// keeping nil-DB unit tests self-contained.
func (h *PersonalOSHandler) SetDB(db *bun.DB) {
	h.db = db
}

func (h *PersonalOSHandler) requireWorkspaceAccess(ctx context.Context, workspaceID string, level workspaceaccess.Level) error {
	if h.db == nil {
		return nil
	}
	return requireWorkspaceLevel(ctx, h.db, workspaceID, middleware.GetUserID(ctx), level)
}

func (h *PersonalOSHandler) requireOptionalWorkspaceAccess(ctx context.Context, workspaceID string, level workspaceaccess.Level) error {
	if h.db == nil {
		return nil
	}
	ws := strings.TrimSpace(workspaceID)
	if ws == "" {
		return nil
	}
	return requireWorkspaceLevel(ctx, h.db, ws, middleware.GetUserID(ctx), level)
}

func (h *PersonalOSHandler) verifyPublicationWorkspace(ctx context.Context, publicationID, workspaceID string) error {
	if h.db == nil || strings.TrimSpace(publicationID) == "" {
		return nil
	}
	var storedWorkspaceID string
	err := h.db.NewSelect().Table("publications").
		Column("workspace_id").
		Where("id = ?", strings.TrimSpace(publicationID)).
		Limit(1).
		Scan(ctx, &storedWorkspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return newProblem(http.StatusInternalServerError, problemWorkspaceAccessUnverified, errValidateWorkspaceAccess)
	}
	if strings.TrimSpace(storedWorkspaceID) != strings.TrimSpace(workspaceID) {
		return newProblem(http.StatusForbidden, problemWorkspaceAccessDenied, errWorkspaceAccessDenied)
	}
	return nil
}

func hashPersonalOSIdempotencyPayload(payload any) string {
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (h *PersonalOSHandler) checkIdempotency(ctx context.Context, scope, key string, payload any, dest any) (bool, error) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return false, nil
	}
	storeKey := scope + ":" + trimmed
	reqHash := hashPersonalOSIdempotencyPayload(payload)

	h.mu.RLock()
	entry, exists := h.idempotencyStore[storeKey]
	h.mu.RUnlock()
	if exists {
		if entry.RequestHash != reqHash {
			return false, huma.Error409Conflict("Idempotency-Key already used with a different request payload")
		}
		if err := json.Unmarshal(entry.ResponseJSON, dest); err == nil {
			return true, nil
		}
	}

	if h.coordinator != nil && h.coordinator.Repo != nil {
		rec, found, err := h.coordinator.Repo.GetHTTPIdempotency(ctx, scope, trimmed)
		if err != nil {
			return false, huma.Error500InternalServerError("failed to check http idempotency", err)
		}
		if found {
			if rec.RequestHash != reqHash {
				return false, huma.Error409Conflict("Idempotency-Key already used with a different request payload")
			}
			if err := json.Unmarshal(rec.ResponseJSON, dest); err != nil {
				return false, huma.Error500InternalServerError("failed to decode cached idempotency response", err)
			}
			h.mu.Lock()
			if h.idempotencyStore == nil {
				h.idempotencyStore = make(map[string]personalOSIdempotencyEntry)
			}
			h.idempotencyStore[storeKey] = personalOSIdempotencyEntry{
				RequestHash:  rec.RequestHash,
				ResponseJSON: append([]byte(nil), rec.ResponseJSON...),
			}
			h.mu.Unlock()
			return true, nil
		}
	}
	return false, nil
}

func (h *PersonalOSHandler) storeIdempotency(ctx context.Context, scope, key string, payload any, resp any) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return
	}
	respBytes, err := json.Marshal(resp)
	if err != nil {
		return
	}
	storeKey := scope + ":" + trimmed
	reqHash := hashPersonalOSIdempotencyPayload(payload)

	h.mu.Lock()
	if h.idempotencyStore == nil {
		h.idempotencyStore = make(map[string]personalOSIdempotencyEntry)
	}
	if len(h.idempotencyStore) >= 512 {
		for k := range h.idempotencyStore {
			delete(h.idempotencyStore, k)
			if len(h.idempotencyStore) < 384 {
				break
			}
		}
	}
	h.idempotencyStore[storeKey] = personalOSIdempotencyEntry{
		RequestHash:  reqHash,
		ResponseJSON: respBytes,
	}
	h.mu.Unlock()

	if h.coordinator != nil && h.coordinator.Repo != nil {
		_ = h.coordinator.Repo.UpsertHTTPIdempotency(ctx, scope, trimmed, reqHash, respBytes)
	}
}


func (h *PersonalOSHandler) RegisterRoutes(api huma.API) {
	h.registerRoutes(api, middleware.AuthMiddleware(api, h.auth))
}

func humanOnlyAutomationExtensions() map[string]any {
	return map[string]any{
		"x-openpost-automation": map[string]any{
			"access":   "human_only",
			"exposure": "disabled",
		},
	}
}

func (h *PersonalOSHandler) registerRoutes(api huma.API, authMiddleware func(huma.Context, func(huma.Context))) {

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-summary",
		Method:      http.MethodGet,
		Path:        "/personal-os/summary",
		Summary:     "Get Personal Social OS workspace summary",
		Description: "Return Personal Social OS guardrail defaults, Gemini config, persisted counts, sandbox mode, and MCP tool count",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleSummary)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-policy-get",
		Method:      http.MethodGet,
		Path:        "/personal-os/policy",
		Summary:     "Get workspace guardrail and pause policy",
		Description: "Return persisted Personal Social OS workspace policy (human approval, synthetic media, global pause, and paused platforms)",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleGetWorkspacePolicy)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-workspace-state-get",
		Method:      http.MethodGet,
		Path:        "/personal-os/workspace-state",
		Summary:     "Get cloud-persisted workspace client state",
		Description: "Return cloud-persisted drafts, templates, theme, preferences, and audit log for a workspace",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleGetWorkspaceState)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-workspace-state-put",
		Method:      http.MethodPut,
		Path:        "/personal-os/workspace-state",
		Summary:     "Save cloud-persisted workspace client state",
		Description: "Persist drafts, templates, theme, preferences, and audit log in PostgreSQL",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handlePutWorkspaceState)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-admin-overview",
		Method:      http.MethodGet,
		Path:        "/personal-os/admin/overview",
		Summary:     "Get server-verified LIFTX owner admin overview",
		Description: "Return total users, user directory, connected platform counts, and recent sign-ins (human-only, is_admin + LIFTX_ADMIN_EMAILS enforced)",
		Tags:        []string{"PersonalSocialOS"},
		Extensions:  humanOnlyAutomationExtensions(),
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleGetAdminOverview)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-bot-chat",
		Method:      http.MethodPost,
		Path:        "/personal-os/bot/chat",
		Summary:     "Chat with Alex, LIFTX's workspace AI assistant",
		Description: "Uses Gemini Helium (medium thinking) with strict server-side action allowlist (blocks profile settings and account link/unlink).",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleBotChat)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-ai-comment-replies",
		Method:      http.MethodPost,
		Path:        "/personal-os/ai/comment-replies",
		Summary:     "Draft 3 natural 1-click reply suggestions for a live comment",
		Description: "Uses LIFTX's fast AI failover chain with automatic deterministic fallback.",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleAICommentReplies)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-ai-niche-comments",
		Method:      http.MethodPost,
		Path:        "/personal-os/ai/niche-comments",
		Summary:     "Draft 3 contextual comments for another creator's post in your niche",
		Description: "Human-in-the-loop anti-spam comment drafter using LIFTX's fast AI failover chain with deterministic fallback.",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleAINicheComments)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-ai-niche-discover",
		Method:      http.MethodPost,
		Path:        "/personal-os/ai/niche-discover",
		Summary:     "Discover recent public posts in the creator's niche via search grounding",
		Description: "Returns only verified http/https URLs from live search grounding metadata, or an honest empty notice when unavailable.",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleAINicheDiscover)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-auto-comment-settings-get",
		Method:      http.MethodGet,
		Path:        "/personal-os/auto-comment/settings",
		Summary:     "Get persisted Auto-Comment settings for a workspace",
		Description: "Reads typed Own Posts and Other Posts Autopilot preferences from PostgreSQL (or defaults if not yet saved).",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleGetAutoCommentSettings)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-auto-comment-settings-put",
		Method:      http.MethodPut,
		Path:        "/personal-os/auto-comment/settings",
		Summary:     "Save Auto-Comment settings for a workspace",
		Description: "Validates tier niche caps, 3 reply style examples, and daily safety limits before upserting into PostgreSQL.",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handlePutAutoCommentSettings)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-feedback-submit",
		Method:      http.MethodPost,
		Path:        "/personal-os/feedback",
		Summary:     "Submit an in-app bug report or product feedback",
		Description: "Captures user bug reports and feedback, persists them in PostgreSQL for admin review, logs them, and forwards to LIFTX_FEEDBACK_WEBHOOK_URL when configured.",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleSubmitFeedback)

	huma.Register(api, huma.Operation{
		OperationID: "admin-list-feedback",
		Method:      http.MethodGet,
		Path:        "/admin/feedback",
		Summary:     "List user feedback and bug reports for admin review",
		Description: "Restricted to verified human administrators (is_admin=true and LIFTX_ADMIN_EMAILS).",
		Tags:        []string{"Admin"},
		Extensions:  humanOnlyAutomationExtensions(),
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleAdminListFeedback)

	huma.Register(api, huma.Operation{
		OperationID: "admin-resolve-feedback",
		Method:      http.MethodPost,
		Path:        "/admin/feedback/{id}/resolve",
		Summary:     "Mark a feedback item resolved or reopen it",
		Description: "Restricted to verified human administrators (is_admin=true and LIFTX_ADMIN_EMAILS).",
		Tags:        []string{"Admin"},
		Extensions:  humanOnlyAutomationExtensions(),
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleAdminResolveFeedback)

	huma.Register(api, huma.Operation{
		OperationID: "admin-list-notes",
		Method:      http.MethodGet,
		Path:        "/admin/notes",
		Summary:     "List private admin triage notes and diary entries",
		Description: "Restricted to verified human administrators (is_admin=true and LIFTX_ADMIN_EMAILS).",
		Tags:        []string{"Admin"},
		Extensions:  humanOnlyAutomationExtensions(),
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleAdminListNotes)

	huma.Register(api, huma.Operation{
		OperationID: "admin-create-note",
		Method:      http.MethodPost,
		Path:        "/admin/notes",
		Summary:     "Create a private admin triage note or diary entry",
		Description: "Restricted to verified human administrators (is_admin=true and LIFTX_ADMIN_EMAILS).",
		Tags:        []string{"Admin"},
		Extensions:  humanOnlyAutomationExtensions(),
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleAdminCreateNote)

	huma.Register(api, huma.Operation{
		OperationID: "admin-update-note",
		Method:      http.MethodPatch,
		Path:        "/admin/notes/{id}",
		Summary:     "Edit an admin triage note or mark it open/done",
		Description: "Restricted to verified human administrators (is_admin=true and LIFTX_ADMIN_EMAILS).",
		Tags:        []string{"Admin"},
		Extensions:  humanOnlyAutomationExtensions(),
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleAdminUpdateNote)

	huma.Register(api, huma.Operation{
		OperationID: "admin-delete-note",
		Method:      http.MethodDelete,
		Path:        "/admin/notes/{id}",
		Summary:     "Delete an admin triage note",
		Description: "Restricted to verified human administrators (is_admin=true and LIFTX_ADMIN_EMAILS).",
		Tags:        []string{"Admin"},
		Extensions:  humanOnlyAutomationExtensions(),
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleAdminDeleteNote)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-policy-set",
		Method:      http.MethodPost,
		Path:        "/personal-os/policy",
		Summary:     "Update workspace policy and pause controls",
		Description: "Update Personal Social OS workspace policy and pause controls (human-only; blocks MCP and CLI callers)",
		Tags:        []string{"PersonalSocialOS"},
		Extensions:  humanOnlyAutomationExtensions(),
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleUpsertWorkspacePolicy)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-preflight",
		Method:      http.MethodPost,
		Path:        "/personal-os/preflight",
		Summary:     "Evaluate authentic-media and platform capability preflight",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handlePreflight)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-cadence-rules-list",
		Method:      http.MethodGet,
		Path:        "/personal-os/cadence/rules",
		Summary:     "List persisted per-platform weekly caps and preferred posting windows",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleListCadenceRules)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-cadence-rules-upsert",
		Method:      http.MethodPost,
		Path:        "/personal-os/cadence/rules",
		Summary:     "Create or update a per-platform cadence cap and preferred posting window",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleUpsertCadenceRule)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-cadence-evaluate",
		Method:      http.MethodPost,
		Path:        "/personal-os/cadence/evaluate",
		Summary:     "Evaluate per-platform cadence and preferred publishing window",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleEvaluateCadence)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-provider-health",
		Method:      http.MethodPost,
		Path:        "/personal-os/providers/health",
		Summary:     "Check secret-redacted health across target platforms",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleProviderHealth)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-ai-variants",
		Method:      http.MethodPost,
		Path:        "/personal-os/ai/variants",
		Summary:     "Generate optional Gemini text variants with token/cost and deterministic fallback tracking",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleAIVariants)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-approvals-list",
		Method:      http.MethodGet,
		Path:        "/personal-os/approvals",
		Summary:     "List pending, approved, rejected, or skipped publication approvals",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleListApprovals)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-post-approve",
		Method:      http.MethodPost,
		Path:        "/personal-os/posts/{id}/approve",
		Summary:     "Record human-only publication approval (blocks MCP/CLI self-approval)",
		Tags:        []string{"PersonalSocialOS"},
		Extensions:  humanOnlyAutomationExtensions(),
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleApprovePost)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-post-reject",
		Method:      http.MethodPost,
		Path:        "/personal-os/posts/{id}/reject",
		Summary:     "Record human-only publication rejection with reason (blocks MCP/CLI callers)",
		Tags:        []string{"PersonalSocialOS"},
		Extensions:  humanOnlyAutomationExtensions(),
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleRejectPost)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-deliveries-list",
		Method:      http.MethodGet,
		Path:        "/personal-os/deliveries",
		Summary:     "List destination publication deliveries",
		Description: "List per-destination deliveries including partial-success, uncertain_timeout, and failed_confirmed states",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleListDeliveries)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-delivery-reconcile",
		Method:      http.MethodPost,
		Path:        "/personal-os/deliveries/{id}/reconcile",
		Summary:     "Human-only reconciliation for uncertain_timeout destination deliveries",
		Tags:        []string{"PersonalSocialOS"},
		Extensions:  humanOnlyAutomationExtensions(),
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleReconcileDelivery)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-delivery-retry-failed",
		Method:      http.MethodPost,
		Path:        "/personal-os/deliveries/{id}/retry-failed",
		Summary:     "Retry a confirmed failure after inspecting state (blocked on uncertain_timeout)",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleRetryFailedDelivery)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-templates-list",
		Method:      http.MethodGet,
		Path:        "/personal-os/templates",
		Summary:     "List persisted reusable templates for a workspace",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleListTemplates)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-hashtags-list",
		Method:      http.MethodGet,
		Path:        "/personal-os/hashtags",
		Summary:     "List persisted per-platform hashtag groups for a workspace",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleListHashtagGroups)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-pillars-list",
		Method:      http.MethodGet,
		Path:        "/personal-os/pillars",
		Summary:     "List persisted draft-only content pillar topic slots for a workspace",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleListPillarSlots)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-templates-upsert",
		Method:      http.MethodPost,
		Path:        "/personal-os/templates",
		Summary:     "Create or update a reusable template with extracted required variables",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleUpsertTemplate)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-templates-render",
		Method:      http.MethodPost,
		Path:        "/personal-os/templates/render",
		Summary:     "Render a reusable template with strict variable validation and optional platform hashtag group",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleRenderTemplate)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-hashtags-upsert",
		Method:      http.MethodPost,
		Path:        "/personal-os/hashtags",
		Summary:     "Create or update a per-platform hashtag group enforcing platform hashtag limits",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleUpsertHashtagGroup)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-pillars-enqueue",
		Method:      http.MethodPost,
		Path:        "/personal-os/pillars",
		Summary:     "Enqueue a strictly draft-only content pillar topic slot (never auto-publishes)",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleEnqueuePillarSlot)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-pillars-slot-skip",
		Method:      http.MethodPost,
		Path:        "/personal-os/pillars/slots/{id}/skip",
		Summary:     "Explicitly skip a draft-only content pillar topic slot",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleSkipPillarSlot)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-media-assets-list",
		Method:      http.MethodGet,
		Path:        "/personal-os/media/assets",
		Summary:     "List SHA-256 deduplicated immutable media library assets by tag, collection, or favorite",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleListMediaAssets)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-media-assets-register",
		Method:      http.MethodPost,
		Path:        "/personal-os/media/assets",
		Summary:     "Register immutable original media asset",
		Description: "Register an immutable original media asset with SHA-256 deduplication and organization metadata",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleRegisterMediaAsset)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-media-assets-organize",
		Method:      http.MethodPatch,
		Path:        "/personal-os/media/assets/{id}/organize",
		Summary:     "Update tags, collection, favorite flag, and source attribution without mutating original media",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleOrganizeMediaAsset)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-notifications-config-get",
		Method:      http.MethodGet,
		Path:        "/personal-os/notifications/config",
		Summary:     "Get workspace notification channels, quiet hours, and minimum severity settings",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleGetNotificationConfig)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-notifications-config-upsert",
		Method:      http.MethodPost,
		Path:        "/personal-os/notifications/config",
		Summary:     "Update workspace notification channels, quiet hours, and minimum severity settings",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleUpsertNotificationConfig)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-notifications-test-dispatch",
		Method:      http.MethodPost,
		Path:        "/personal-os/notifications/test-dispatch",
		Summary:     "Run a dry-run notification test using SecretRedactingNotifier and quiet-hours enforcement",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleTestNotificationDispatch)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-analytics-ingest",
		Method:      http.MethodPost,
		Path:        "/personal-os/analytics/ingest",
		Summary:     "Ingest an official_api analytics snapshot (strictly rejects scraped or unverified sources)",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleIngestAnalytics)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-analytics-metrics",
		Method:      http.MethodGet,
		Path:        "/personal-os/analytics/metrics",
		Summary:     "List official_api analytics snapshots and per-platform summaries",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleListAnalyticsMetrics)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-recommendations",
		Method:      http.MethodPost,
		Path:        "/personal-os/recommendations",
		Summary:     "Compute cadence and pillar recommendations",
		Description: "Compute deterministic cadence, window, and pillar recommendations from official-API metrics",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleRecommendations)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-autopilot-grants-list",
		Method:      http.MethodGet,
		Path:        "/personal-os/autopilot/grants",
		Summary:     "List opt-in bounded autopilot policy grants (strictly off by default)",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleListAutopilotGrants)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-autopilot-grants-upsert",
		Method:      http.MethodPost,
		Path:        "/personal-os/autopilot/grants",
		Summary:     "Human-only opt-in bounded autopilot grant configuration (blocks MCP/CLI callers)",
		Tags:        []string{"PersonalSocialOS"},
		Extensions:  humanOnlyAutomationExtensions(),
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleUpsertAutopilotGrant)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-autopilot-audit-list",
		Method:      http.MethodGet,
		Path:        "/personal-os/autopilot/audit",
		Summary:     "List immutable bounded autopilot audit log entries",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleListAutopilotAudit)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-autopilot-revoke",
		Method:      http.MethodPost,
		Path:        "/personal-os/autopilot/revoke",
		Summary:     "Instantly revoke opt-in bounded autopilot for a platform or entire workspace",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleRevokeAutopilot)

	huma.Register(api, huma.Operation{
		OperationID: "personal-os-sandbox-publish-dry-run",
		Method:      http.MethodPost,
		Path:        "/personal-os/sandbox/publish-dry-run",
		Summary:     "Run zero-network sandbox publish dry-run",
		Description: "Run full preflight -> approval -> cadence -> SandboxDispatcher -> redacted notification preview with zero external network calls",
		Tags:        []string{"PersonalSocialOS"},
		Middlewares: huma.Middlewares{authMiddleware},
	}, h.handleSandboxPublishDryRun)

	h.registerLinkPreviewRoute(api, authMiddleware)
}

func resolveCallerKind(headerVal, bodyVal string) personalos.CallerKind {
	raw := strings.ToLower(strings.TrimSpace(headerVal))
	if raw == "" {
		raw = strings.ToLower(strings.TrimSpace(bodyVal))
	}
	switch raw {
	case "", string(personalos.CallerHumanWeb):
		return personalos.CallerHumanWeb
	case string(personalos.CallerMCPAgent), "agent_mcp", "mcp", "agent":
		return personalos.CallerMCPAgent
	case string(personalos.CallerCLI):
		return personalos.CallerCLI
	default:
		return personalos.CallerKind(raw)
	}
}

type SummaryInput struct {
	WorkspaceID string `query:"workspace_id"`
}

type SummaryOutput struct {
	Body struct {
		WorkspaceID             string    `json:"workspace_id"`
		HumanApprovalRequired   bool      `json:"human_approval_required"`
		AllowSyntheticMedia     bool      `json:"allow_synthetic_media"`
		WorkspacePaused         bool      `json:"workspace_paused"`
		PausedPlatforms         []string  `json:"paused_platforms"`
		SandboxMode             bool      `json:"sandbox_mode"`
		AIProvider              string    `json:"ai_provider"`
		AIModel                 string    `json:"ai_model"`
		AutopilotDefaultEnabled bool      `json:"autopilot_default_enabled"`
		OfficialAPIOnly         bool      `json:"official_api_only"`
		MCPToolsCount           int       `json:"mcp_tools_count"`
		PendingApprovals        int       `json:"pending_approvals"`
		UncertainTimeouts       int       `json:"uncertain_timeouts"`
		ActiveAutopilotCount    int       `json:"active_autopilot_count"`
		GeminiTotalCalls        int       `json:"gemini_total_calls"`
		GeminiTotalTokens       int64     `json:"gemini_total_tokens"`
		GeminiTotalCostUSD      float64   `json:"gemini_total_cost_usd"`
		EvaluatedAt             time.Time `json:"evaluated_at"`
	}
}

func sortedPausedPlatformsSlice(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for plat, paused := range m {
		if paused {
			if norm := strings.ToLower(strings.TrimSpace(plat)); norm != "" {
				out = append(out, norm)
			}
		}
	}
	sort.Strings(out)
	return out
}

func (h *PersonalOSHandler) loadWorkspacePolicy(ctx context.Context, workspaceID string) (personalos.WorkspacePolicy, error) {
	ws := strings.TrimSpace(workspaceID)
	if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		pol, found, err := h.coordinator.Repo.GetWorkspacePolicy(ctx, ws)
		if err != nil {
			return personalos.WorkspacePolicy{}, err
		}
		if found {
			return pol, nil
		}
	}
	if ws != "" {
		h.mu.RLock()
		if cached, ok := h.workspacePolicies[ws]; ok {
			h.mu.RUnlock()
			return cached, nil
		}
		h.mu.RUnlock()
	}
	return personalos.DefaultWorkspacePolicy(ws), nil
}

func (h *PersonalOSHandler) handleSummary(ctx context.Context, input *SummaryInput) (*SummaryOutput, error) {
	if err := h.requireOptionalWorkspaceAccess(ctx, input.WorkspaceID, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	policy, err := h.loadWorkspacePolicy(ctx, input.WorkspaceID)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load workspace policy", err)
	}
	sandbox := false
	if h.coordinator != nil {
		sandbox = h.coordinator.Config.SandboxMode
	}
	out := &SummaryOutput{}
	out.Body.WorkspaceID = policy.WorkspaceID
	out.Body.HumanApprovalRequired = policy.HumanApprovalRequired
	out.Body.AllowSyntheticMedia = policy.AllowSyntheticMedia
	out.Body.WorkspacePaused = policy.WorkspacePaused
	out.Body.PausedPlatforms = sortedPausedPlatformsSlice(policy.PausedPlatforms)
	out.Body.SandboxMode = sandbox
	activeProvider := ai.ProviderGemini
	activeModel := ai.DefaultGeminiModel
	var resolvedProvider any
	if h.coordinator != nil && h.coordinator.AI != nil {
		resolvedProvider = h.coordinator.AI
	} else {
		resolvedProvider = ai.NewProviderFromEnv(ai.DefaultGeminiModel, true)
	}
	switch resolved := resolvedProvider.(type) {
	case *ai.OpenAICompatibleProvider:
		if strings.TrimSpace(resolved.ProviderName) != "" {
			activeProvider = resolved.ProviderName
		} else {
			activeProvider = ai.ProviderOpenAICompat
		}
		if strings.TrimSpace(resolved.Model) != "" {
			activeModel = resolved.Model
		} else {
			activeModel = ai.DefaultOpenAICompatModel
		}
	case ai.DisabledProvider, *ai.DisabledProvider:
		activeProvider = ai.ProviderDisabled
		activeModel = "deterministic"
	case *ai.GeminiClient:
		activeProvider = ai.ProviderGemini
		if strings.TrimSpace(resolved.Model) != "" {
			activeModel = resolved.Model
		}
	}
	out.Body.AIProvider = activeProvider
	out.Body.AIModel = activeModel
	out.Body.AutopilotDefaultEnabled = false
	out.Body.OfficialAPIOnly = true
	out.Body.MCPToolsCount = len(PersonalOSMCPTools())

	if h.coordinator != nil && h.coordinator.Repo != nil && strings.TrimSpace(input.WorkspaceID) != "" {
		counts, err := h.coordinator.Repo.GetWorkspaceSummary(ctx, input.WorkspaceID)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load personal os summary", err)
		}
		out.Body.PendingApprovals = counts.PendingApprovals
		out.Body.UncertainTimeouts = counts.UncertainTimeouts
		out.Body.ActiveAutopilotCount = counts.ActiveAutopilotCount
		out.Body.GeminiTotalCalls = counts.GeminiTotalCalls
		out.Body.GeminiTotalTokens = counts.GeminiTotalTokens
		out.Body.GeminiTotalCostUSD = counts.GeminiTotalCostUSD
	} else if strings.TrimSpace(input.WorkspaceID) != "" {
		ws := strings.TrimSpace(input.WorkspaceID)
		h.mu.RLock()
		for _, ev := range h.aiUsageEvents {
			if ev.WorkspaceID != ws {
				continue
			}
			out.Body.GeminiTotalCalls++
			out.Body.GeminiTotalTokens += int64(ev.PromptTokens + ev.OutputTokens)
			out.Body.GeminiTotalCostUSD += ev.EstimatedCostUSD
			if strings.TrimSpace(ev.Provider) != "" {
				out.Body.AIProvider = ev.Provider
			}
			if strings.TrimSpace(ev.Model) != "" {
				out.Body.AIModel = ev.Model
			}
		}
		h.mu.RUnlock()
	}

	out.Body.EvaluatedAt = time.Now().UTC()
	return out, nil
}

type PreflightInput struct {
	Body struct {
		WorkspaceID string                          `json:"workspace_id"`
		Platform    string                          `json:"platform"`
		Caption     string                          `json:"caption,omitempty" required:"false"`
		Media       []personalos.OriginalMediaAsset `json:"media,omitempty" required:"false"`
	}
}

type PreflightOutput struct {
	Body personalos.PreflightResult
}

func (h *PersonalOSHandler) handlePreflight(ctx context.Context, input *PreflightInput) (*PreflightOutput, error) {
	if err := h.requireOptionalWorkspaceAccess(ctx, input.Body.WorkspaceID, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	policy := personalos.DefaultWorkspacePolicy(input.Body.WorkspaceID)
	res := personalos.RunMediaPreflight(personalos.PreflightRequest{
		Platform: input.Body.Platform,
		Caption:  input.Body.Caption,
		Media:    input.Body.Media,
		Policy:   policy,
	})
	return &PreflightOutput{Body: res}, nil
}

type CadenceEvaluateInput struct {
	Body struct {
		Rule                 personalos.PlatformCadenceRule `json:"rule"`
		RecentPublishedTimes []time.Time                    `json:"recent_published_times,omitempty" required:"false"`
		HasQualifyingContent bool                           `json:"has_qualifying_content" required:"false"`
	}
}

type CadenceEvaluateOutput struct {
	Body personalos.CadenceEvaluation
}

func (h *PersonalOSHandler) handleEvaluateCadence(_ context.Context, input *CadenceEvaluateInput) (*CadenceEvaluateOutput, error) {
	eval := personalos.EvaluateCadenceSlotWithCooldown(input.Body.Rule, time.Now().UTC(), input.Body.RecentPublishedTimes, input.Body.HasQualifyingContent, input.Body.Rule.RateLimitedUntil)
	return &CadenceEvaluateOutput{Body: eval}, nil
}

type ProviderHealthInput struct {
	Body struct {
		Snapshots []personalos.AccountConnectionSnapshot `json:"snapshots"`
	}
}

type ProviderHealthOutput struct {
	Body struct {
		Reports []personalos.ProviderHealthReport `json:"reports"`
	}
}

func (h *PersonalOSHandler) handleProviderHealth(_ context.Context, input *ProviderHealthInput) (*ProviderHealthOutput, error) {
	out := &ProviderHealthOutput{}
	out.Body.Reports = personalos.EvaluateProviderHealth(input.Body.Snapshots, time.Now().UTC())
	return out, nil
}

type AIVariantsInput struct {
	IdempotencyKey string `header:"Idempotency-Key"`
	Body           ai.TextVariantRequest
}

type AIVariantsOutput struct {
	Body struct {
		Variants    map[string]string `json:"variants"`
		Usage       ai.UsageRecord    `json:"usage"`
		CostMicroUS int64             `json:"cost_microusd"`
	}
}

func aiEnvIntLimit(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

func (h *PersonalOSHandler) aiCacheKey(body ai.TextVariantRequest) string {
	raw, _ := json.Marshal(body)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (h *PersonalOSHandler) checkAIRateLimit(workspaceID string, now time.Time) error {
	rpmLimit := aiEnvIntLimit("AI_USER_RPM_LIMIT", 5)
	rpdLimit := aiEnvIntLimit("AI_USER_RPD_LIMIT", 30)
	if err := h.checkScopedRateLimit("ai_variants", workspaceID, rpmLimit, rpdLimit, now); err != nil {
		return fmt.Errorf("AI cooldown: max %d adaptations per minute per workspace — wait a moment and try again", rpmLimit)
	}
	return nil
}

func (h *PersonalOSHandler) checkScopedRateLimit(scope, actorID string, rpmLimit, rpdLimit int, now time.Time) error {
	actor := strings.TrimSpace(actorID)
	if actor == "" {
		actor = "default"
	}
	key := scope + ":" + actor

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.aiWorkspaceCalls == nil {
		h.aiWorkspaceCalls = make(map[string][]time.Time)
	}
	dayCutoff := now.Add(-24 * time.Hour)
	minCutoff := now.Add(-1 * time.Minute)
	// Periodically prune stale actors so memory stays bounded across hundreds of users.
	if len(h.aiWorkspaceCalls) > 512 {
		for k, times := range h.aiWorkspaceCalls {
			if len(times) == 0 || !times[len(times)-1].After(dayCutoff) {
				delete(h.aiWorkspaceCalls, k)
			}
		}
	}
	kept := make([]time.Time, 0, len(h.aiWorkspaceCalls[key]))
	minCount := 0
	for _, ts := range h.aiWorkspaceCalls[key] {
		if ts.After(dayCutoff) {
			kept = append(kept, ts)
			if ts.After(minCutoff) {
				minCount++
			}
		}
	}
	if rpmLimit > 0 && minCount >= rpmLimit {
		h.aiWorkspaceCalls[key] = kept
		return fmt.Errorf("rate limit reached: max %d requests per minute — wait a moment and try again", rpmLimit)
	}
	if rpdLimit > 0 && len(kept) >= rpdLimit {
		h.aiWorkspaceCalls[key] = kept
		return fmt.Errorf("daily limit (%d/day) reached — please try again tomorrow", rpdLimit)
	}
	h.aiWorkspaceCalls[key] = append(kept, now)
	return nil
}

func (h *PersonalOSHandler) handleAIVariants(ctx context.Context, input *AIVariantsInput) (*AIVariantsOutput, error) {
	if err := h.requireOptionalWorkspaceAccess(ctx, input.Body.WorkspaceID, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	var cached AIVariantsOutput
	if hit, err := h.checkIdempotency(ctx, "ai_variants", input.IdempotencyKey, input.Body, &cached); err != nil {
		return nil, err
	} else if hit {
		return &cached, nil
	}

	now := time.Now().UTC()
	cacheKey := h.aiCacheKey(input.Body)
	h.mu.RLock()
	if h.aiVariantCache != nil {
		if entry, ok := h.aiVariantCache[cacheKey]; ok && now.Before(entry.ExpiresAt) {
			h.mu.RUnlock()
			outCopy := entry.Output
			return &outCopy, nil
		}
	}
	h.mu.RUnlock()

	if err := h.checkAIRateLimit(input.Body.WorkspaceID, now); err != nil {
		return nil, huma.Error429TooManyRequests(err.Error())
	}

	var provider ai.TextVariantProvider
	if h.coordinator != nil && h.coordinator.AI != nil {
		if p, ok := h.coordinator.AI.(ai.TextVariantProvider); ok {
			provider = p
		}
	}
	if provider == nil {
		provider = ai.NewProviderFromEnv(ai.DefaultGeminiModel, true)
	}

	resp, err := provider.DraftPlatformVariants(ctx, input.Body)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}

	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.InsertAIUsageEvent(
			ctx,
			resp.Usage.WorkspaceID,
			resp.Usage.PublicationID,
			resp.Usage.Provider,
			resp.Usage.Model,
			resp.Usage.ExecutionMode,
			resp.Usage.PromptTokens,
			resp.Usage.OutputTokens,
			resp.Usage.EstimatedCostUSD,
			resp.Usage.FallbackReason,
			resp.Usage.RecordedAt,
		); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist ai usage event", err)
		}
	}

	out := &AIVariantsOutput{}
	out.Body.Variants = resp.Variants
	out.Body.Usage = resp.Usage
	out.Body.CostMicroUS = personalos.CostMicroUSD(resp.Usage.EstimatedCostUSD)

	h.mu.Lock()
	h.aiUsageEvents = append(h.aiUsageEvents, resp.Usage)
	if len(h.aiUsageEvents) > 500 {
		h.aiUsageEvents = append([]ai.UsageRecord(nil), h.aiUsageEvents[len(h.aiUsageEvents)-500:]...)
	}
	if resp.Usage.ExecutionMode == ai.ExecutionModeLive {
		if h.aiVariantCache == nil {
			h.aiVariantCache = make(map[string]aiVariantCacheEntry)
		}
		if len(h.aiVariantCache) >= 256 {
			for k, v := range h.aiVariantCache {
				if !now.Before(v.ExpiresAt) {
					delete(h.aiVariantCache, k)
				}
			}
			if len(h.aiVariantCache) >= 256 {
				for k := range h.aiVariantCache {
					delete(h.aiVariantCache, k)
					if len(h.aiVariantCache) < 192 {
						break
					}
				}
			}
		}
		h.aiVariantCache[cacheKey] = aiVariantCacheEntry{
			ExpiresAt: now.Add(10 * time.Minute),
			Output:    *out,
		}
	}
	h.mu.Unlock()

	h.storeIdempotency(ctx, "ai_variants", input.IdempotencyKey, input.Body, out)
	return out, nil
}

type ListApprovalsInput struct {
	WorkspaceID string `query:"workspace_id"`
	State       string `query:"state"`
}

type ListApprovalsOutput struct {
	Body struct {
		Approvals []personalos.PublicationApproval `json:"approvals"`
		Total     int                              `json:"total"`
	}
}

func (h *PersonalOSHandler) handleListApprovals(ctx context.Context, input *ListApprovalsInput) (*ListApprovalsOutput, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	stateFilter := strings.TrimSpace(input.State)

	if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		items, err := h.coordinator.Repo.ListPublicationApprovals(ctx, ws, stateFilter)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list publication approvals", err)
		}
		out := &ListApprovalsOutput{}
		out.Body.Approvals = items
		out.Body.Total = len(items)
		return out, nil
	}

	h.mu.RLock()
	items := make([]personalos.PublicationApproval, 0, len(h.approvals))
	for _, a := range h.approvals {
		if ws != "" && a.WorkspaceID != ws {
			continue
		}
		if stateFilter != "" && string(a.State) != stateFilter {
			continue
		}
		items = append(items, a)
	}
	h.mu.RUnlock()

	sort.Slice(items, func(i, j int) bool {
		return items[i].PublicationID < items[j].PublicationID
	})

	out := &ListApprovalsOutput{}
	out.Body.Approvals = items
	out.Body.Total = len(items)
	return out, nil
}

type ApprovePostInput struct {
	ID           string `path:"id"`
	CallerHeader string `header:"X-OpenPost-Caller"`
	Body         struct {
		WorkspaceID string `json:"workspace_id"`
		UserID      string `json:"user_id,omitempty" required:"false"`
		Reason      string `json:"reason,omitempty" required:"false"`
		Caller      string `json:"caller,omitempty" required:"false"`
	}
}

type ApprovePostOutput struct {
	Body personalos.PublicationApproval
}

func resolveApproverUserID(ctx context.Context, requested string) string {
	trimmed := strings.TrimSpace(requested)
	if _, err := uuid.Parse(trimmed); err == nil {
		return trimmed
	}
	if ctxUID := strings.TrimSpace(middleware.GetUserID(ctx)); ctxUID != "" {
		return ctxUID
	}
	return trimmed
}

func (h *PersonalOSHandler) handleApprovePost(ctx context.Context, input *ApprovePostInput) (*ApprovePostOutput, error) {
	if err := h.requireWorkspaceAccess(ctx, input.Body.WorkspaceID, workspaceaccess.LevelApprove); err != nil {
		return nil, err
	}
	if err := h.verifyPublicationWorkspace(ctx, input.ID, input.Body.WorkspaceID); err != nil {
		return nil, err
	}
	caller := resolveCallerKind(input.CallerHeader, input.Body.Caller)
	policy := personalos.DefaultWorkspacePolicy(input.Body.WorkspaceID)
	approval := personalos.NewPublicationApproval(input.Body.WorkspaceID, input.ID, policy)
	approverUserID := resolveApproverUserID(ctx, input.Body.UserID)

	gw := personalos.NewAgentPublishGateway(nil)
	if err := gw.ApprovePublication(caller, approverUserID, &approval, input.Body.Reason); err != nil {
		return nil, huma.Error403Forbidden(err.Error())
	}

	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.UpsertPublicationApproval(ctx, approval); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist publication approval", err)
		}
	}

	h.mu.Lock()
	if h.approvals == nil {
		h.approvals = make(map[string]personalos.PublicationApproval)
	}
	h.approvals[approval.PublicationID] = approval
	h.mu.Unlock()

	return &ApprovePostOutput{Body: approval}, nil
}

type RejectPostInput struct {
	ID           string `path:"id"`
	CallerHeader string `header:"X-OpenPost-Caller"`
	Body         struct {
		WorkspaceID string `json:"workspace_id"`
		UserID      string `json:"user_id,omitempty" required:"false"`
		Reason      string `json:"reason,omitempty" required:"false"`
		Caller      string `json:"caller,omitempty" required:"false"`
	}
}

type RejectPostOutput struct {
	Body personalos.PublicationApproval
}

func (h *PersonalOSHandler) handleRejectPost(ctx context.Context, input *RejectPostInput) (*RejectPostOutput, error) {
	if err := h.requireWorkspaceAccess(ctx, input.Body.WorkspaceID, workspaceaccess.LevelApprove); err != nil {
		return nil, err
	}
	if err := h.verifyPublicationWorkspace(ctx, input.ID, input.Body.WorkspaceID); err != nil {
		return nil, err
	}
	caller := resolveCallerKind(input.CallerHeader, input.Body.Caller)
	if caller != personalos.CallerHumanWeb {
		return nil, huma.Error403Forbidden("human web caller required to reject publication; MCP and CLI callers cannot approve or reject")
	}
	userID := resolveApproverUserID(ctx, input.Body.UserID)
	reason := strings.TrimSpace(input.Body.Reason)
	if userID == "" || reason == "" {
		return nil, huma.Error422UnprocessableEntity("user_id and reason are required to reject a publication")
	}

	now := time.Now().UTC()
	approval := personalos.PublicationApproval{
		PublicationID:    input.ID,
		WorkspaceID:      strings.TrimSpace(input.Body.WorkspaceID),
		State:            personalos.ApprovalRejected,
		ApprovedByUserID: userID,
		ApprovedAt:       &now,
		Reason:           reason,
	}

	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.UpsertPublicationApproval(ctx, approval); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist publication rejection", err)
		}
	}

	h.mu.Lock()
	if h.approvals == nil {
		h.approvals = make(map[string]personalos.PublicationApproval)
	}
	h.approvals[approval.PublicationID] = approval
	h.mu.Unlock()

	return &RejectPostOutput{Body: approval}, nil
}

type ListDeliveriesInput struct {
	WorkspaceID string `query:"workspace_id"`
	State       string `query:"state"`
}

type ListDeliveriesOutput struct {
	Body struct {
		Deliveries []personalos.DestinationDelivery `json:"deliveries"`
		Total      int                              `json:"total"`
	}
}

func (h *PersonalOSHandler) handleListDeliveries(ctx context.Context, input *ListDeliveriesInput) (*ListDeliveriesOutput, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	stateFilter := strings.TrimSpace(input.State)

	if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		items, err := h.coordinator.Repo.ListDestinationDeliveries(ctx, ws, stateFilter)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list destination deliveries", err)
		}
		out := &ListDeliveriesOutput{}
		out.Body.Deliveries = items
		out.Body.Total = len(items)
		return out, nil
	}

	h.mu.RLock()
	items := make([]personalos.DestinationDelivery, 0, len(h.deliveries))
	for _, d := range h.deliveries {
		if ws != "" && d.WorkspaceID != ws {
			continue
		}
		if stateFilter != "" && string(d.State) != stateFilter {
			continue
		}
		items = append(items, d)
	}
	h.mu.RUnlock()

	sort.Slice(items, func(i, j int) bool {
		return items[i].ID < items[j].ID
	})

	out := &ListDeliveriesOutput{}
	out.Body.Deliveries = items
	out.Body.Total = len(items)
	return out, nil
}

type ReconcileDeliveryInput struct {
	ID           string `path:"id"`
	CallerHeader string `header:"X-OpenPost-Caller"`
	Body         struct {
		Delivery              personalos.DestinationDelivery `json:"delivery,omitempty" required:"false"`
		ConfirmedRemotePostID string                         `json:"confirmed_remote_post_id,omitempty" required:"false"`
		MarkSkipped           bool                           `json:"mark_skipped,omitempty" required:"false"`
		Caller                string                         `json:"caller,omitempty" required:"false"`
	}
}

type ReconcileDeliveryOutput struct {
	Body personalos.DestinationDelivery
}

func (h *PersonalOSHandler) handleReconcileDelivery(ctx context.Context, input *ReconcileDeliveryInput) (*ReconcileDeliveryOutput, error) {
	caller := resolveCallerKind(input.CallerHeader, input.Body.Caller)
	d := input.Body.Delivery
	if strings.TrimSpace(input.ID) != "" {
		d.ID = strings.TrimSpace(input.ID)
	}
	if h.coordinator != nil && h.coordinator.Repo != nil && d.ID != "" {
		stored, found, err := h.coordinator.Repo.GetDestinationDeliveryByID(ctx, d.ID)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load authoritative delivery", err)
		}
		if found {
			d = stored
		}
	}
	if err := h.requireWorkspaceAccess(ctx, d.WorkspaceID, workspaceaccess.LevelAdminister); err != nil {
		return nil, err
	}

	gw := personalos.NewAgentPublishGateway(nil)
	if err := gw.ReconcileByCaller(caller, &d, input.Body.ConfirmedRemotePostID, input.Body.MarkSkipped); err != nil {
		if caller != personalos.CallerHumanWeb {
			return nil, huma.Error403Forbidden(err.Error())
		}
		return nil, huma.Error409Conflict(err.Error())
	}

	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.UpsertDestinationDelivery(ctx, d); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist reconciled delivery", err)
		}
	}

	h.mu.Lock()
	if h.deliveries == nil {
		h.deliveries = make(map[string]personalos.DestinationDelivery)
	}
	h.deliveries[d.ID] = d
	h.mu.Unlock()

	return &ReconcileDeliveryOutput{Body: d}, nil
}

type RetryFailedDeliveryInput struct {
	ID           string `path:"id"`
	CallerHeader string `header:"X-OpenPost-Caller"`
	Body         struct {
		Delivery       personalos.DestinationDelivery `json:"delivery,omitempty" required:"false"`
		InspectedState personalos.DeliveryState       `json:"inspected_state"`
		Caller         string                         `json:"caller,omitempty" required:"false"`
	}
}

type RetryFailedDeliveryOutput struct {
	Body personalos.DestinationDelivery
}

func (h *PersonalOSHandler) handleRetryFailedDelivery(ctx context.Context, input *RetryFailedDeliveryInput) (*RetryFailedDeliveryOutput, error) {
	caller := resolveCallerKind(input.CallerHeader, input.Body.Caller)
	d := input.Body.Delivery
	if strings.TrimSpace(input.ID) != "" {
		d.ID = strings.TrimSpace(input.ID)
	}
	if h.coordinator != nil && h.coordinator.Repo != nil && d.ID != "" {
		stored, found, err := h.coordinator.Repo.GetDestinationDeliveryByID(ctx, d.ID)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load authoritative delivery", err)
		}
		if found {
			d = stored
		}
	}
	if err := h.requireWorkspaceAccess(ctx, d.WorkspaceID, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}

	if personalos.IsRateLimitCooldownActive(d, time.Now().UTC()) {
		return nil, huma.Error409Conflict(fmt.Sprintf("rate-limit cooldown active until %s", d.NextRetryAt.UTC().Format(time.RFC3339)))
	}

	gw := personalos.NewAgentPublishGateway(nil)
	if err := gw.RequestRetryWithInspection(caller, &d, input.Body.InspectedState); err != nil {
		return nil, huma.Error409Conflict(err.Error())
	}

	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.UpsertDestinationDelivery(ctx, d); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist retry delivery", err)
		}
	}

	h.mu.Lock()
	if h.deliveries == nil {
		h.deliveries = make(map[string]personalos.DestinationDelivery)
	}
	h.deliveries[d.ID] = d
	h.mu.Unlock()

	return &RetryFailedDeliveryOutput{Body: d}, nil
}

type UpsertTemplateInput struct {
	IdempotencyKey string `header:"Idempotency-Key"`
	Body           struct {
		WorkspaceID       string   `json:"workspace_id"`
		Name              string   `json:"name"`
		Body              string   `json:"body"`
		RequiredVariables []string `json:"required_variables,omitempty" required:"false"`
		PillarLabel       string   `json:"pillar_label,omitempty" required:"false"`
	}
}

type UpsertTemplateOutput struct {
	Body personalos.TextTemplate
}

func (h *PersonalOSHandler) handleUpsertTemplate(ctx context.Context, input *UpsertTemplateInput) (*UpsertTemplateOutput, error) {
	var cached UpsertTemplateOutput
	if hit, err := h.checkIdempotency(ctx, "templates", input.IdempotencyKey, input.Body, &cached); err != nil {
		return nil, err
	} else if hit {
		return &cached, nil
	}
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	name := strings.TrimSpace(input.Body.Name)
	body := strings.TrimSpace(input.Body.Body)
	if ws == "" || name == "" || body == "" {
		return nil, huma.Error422UnprocessableEntity("workspace_id, name, and body are required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	reqVars := input.Body.RequiredVariables
	if len(reqVars) == 0 {
		reqVars = personalos.ExtractTemplateVariables(body)
	}
	tmpl := personalos.TextTemplate{
		WorkspaceID:       ws,
		Name:              name,
		Body:              body,
		RequiredVariables: reqVars,
		PillarLabel:       strings.TrimSpace(input.Body.PillarLabel),
	}
	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.UpsertTemplate(ctx, tmpl); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist template", err)
		}
	}
	h.mu.Lock()
	if h.templates == nil {
		h.templates = make(map[string]personalos.TextTemplate)
	}
	h.templates[ws+"::"+name] = tmpl
	h.mu.Unlock()
	out := &UpsertTemplateOutput{Body: tmpl}
	h.storeIdempotency(ctx, "templates", input.IdempotencyKey, input.Body, out)
	return out, nil
}

type RenderTemplateInput struct {
	Body struct {
		Template     personalos.TextTemplate  `json:"template"`
		Values       map[string]string        `json:"values,omitempty" required:"false"`
		Platform     string                   `json:"platform,omitempty" required:"false"`
		HashtagGroup *personalos.HashtagGroup `json:"hashtag_group,omitempty" required:"false"`
	}
}

type RenderTemplateOutput struct {
	Body struct {
		Rendered string `json:"rendered"`
	}
}

func (h *PersonalOSHandler) handleRenderTemplate(_ context.Context, input *RenderTemplateInput) (*RenderTemplateOutput, error) {
	rendered, err := personalos.RenderTemplateStrict(input.Body.Template, input.Body.Values)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	if input.Body.HashtagGroup != nil {
		plat := input.Body.Platform
		if plat == "" {
			plat = input.Body.HashtagGroup.Platform
		}
		rendered, err = personalos.ApplyHashtagGroup(plat, rendered, *input.Body.HashtagGroup)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
	}
	out := &RenderTemplateOutput{}
	out.Body.Rendered = rendered
	return out, nil
}

type UpsertHashtagGroupInput struct {
	Body struct {
		WorkspaceID string   `json:"workspace_id"`
		Platform    string   `json:"platform"`
		Name        string   `json:"name"`
		Tags        []string `json:"tags"`
	}
}

type UpsertHashtagGroupOutput struct {
	Body struct {
		WorkspaceID string                  `json:"workspace_id"`
		Group       personalos.HashtagGroup `json:"group"`
		Formatted   string                  `json:"formatted"`
	}
}

func (h *PersonalOSHandler) handleUpsertHashtagGroup(ctx context.Context, input *UpsertHashtagGroupInput) (*UpsertHashtagGroupOutput, error) {
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	name := strings.TrimSpace(input.Body.Name)
	plat := strings.ToLower(strings.TrimSpace(input.Body.Platform))
	if ws == "" || name == "" || plat == "" {
		return nil, huma.Error422UnprocessableEntity("workspace_id, platform, and name are required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	group := personalos.HashtagGroup{
		Platform: plat,
		Name:     name,
		Tags:     input.Body.Tags,
	}
	formatted, err := personalos.ApplyHashtagGroup(plat, "", group)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	if formatted != "" {
		group.Tags = strings.Fields(formatted)
	}
	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.UpsertHashtagGroup(ctx, ws, group); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist hashtag group", err)
		}
	}
	out := &UpsertHashtagGroupOutput{}
	out.Body.WorkspaceID = ws
	h.mu.Lock()
	if h.hashtagGroups == nil {
		h.hashtagGroups = make(map[string]personalos.HashtagGroup)
	}
	h.hashtagGroups[ws+"::"+group.Platform+"::"+group.Name] = group
	h.mu.Unlock()
	out.Body.Group = group
	out.Body.Formatted = formatted
	return out, nil
}

type EnqueuePillarSlotInput struct {
	IdempotencyKey string `header:"Idempotency-Key"`
	Body           struct {
		ID              string     `json:"id,omitempty" required:"false"`
		WorkspaceID     string     `json:"workspace_id"`
		PillarLabel     string     `json:"pillar_label"`
		TopicPrompt     string     `json:"topic_prompt"`
		TargetPlatforms []string   `json:"target_platforms,omitempty" required:"false"`
		TargetSlotAt    *time.Time `json:"target_slot_at,omitempty" required:"false"`
	}
}

type EnqueuePillarSlotOutput struct {
	Body personalos.DraftTopicQueueItem
}

func (h *PersonalOSHandler) handleEnqueuePillarSlot(ctx context.Context, input *EnqueuePillarSlotInput) (*EnqueuePillarSlotOutput, error) {
	var cached EnqueuePillarSlotOutput
	if hit, err := h.checkIdempotency(ctx, "pillars", input.IdempotencyKey, input.Body, &cached); err != nil {
		return nil, err
	} else if hit {
		return &cached, nil
	}
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	if ws == "" {
		return nil, huma.Error422UnprocessableEntity("workspace_id is required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	item, err := personalos.EnqueueDraftTopicSlot(
		ws,
		strings.TrimSpace(input.Body.ID),
		input.Body.PillarLabel,
		input.Body.TopicPrompt,
		input.Body.TargetPlatforms,
		input.Body.TargetSlotAt,
	)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.InsertDraftTopicSlot(ctx, *item); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist draft topic slot", err)
		}
	}
	h.mu.Lock()
	if h.pillarSlots == nil {
		h.pillarSlots = make(map[string]personalos.DraftTopicQueueItem)
	}
	h.pillarSlots[ws+"::"+item.ID] = *item
	h.mu.Unlock()
	out := &EnqueuePillarSlotOutput{Body: *item}
	h.storeIdempotency(ctx, "pillars", input.IdempotencyKey, input.Body, out)
	return out, nil
}

type SkipPillarSlotInput struct {
	ID   string `path:"id"`
	Body struct {
		WorkspaceID string `json:"workspace_id"`
		Reason      string `json:"reason,omitempty" required:"false"`
	}
}

type SkipPillarSlotOutput struct {
	Body struct {
		ID          string `json:"id"`
		WorkspaceID string `json:"workspace_id"`
		Status      string `json:"status"`
		Reason      string `json:"reason"`
	}
}

func (h *PersonalOSHandler) handleSkipPillarSlot(ctx context.Context, input *SkipPillarSlotInput) (*SkipPillarSlotOutput, error) {
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	slotID := strings.TrimSpace(input.ID)
	if ws == "" || slotID == "" {
		return nil, huma.Error422UnprocessableEntity("workspace_id and slot id are required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.SkipDraftTopicSlot(ctx, ws, slotID); err != nil {
			return nil, huma.Error500InternalServerError("failed to skip draft topic slot", err)
		}
	}
	h.mu.Lock()
	if item, ok := h.pillarSlots[ws+"::"+slotID]; ok {
		item.Status = "skipped"
		h.pillarSlots[ws+"::"+slotID] = item
	}
	h.mu.Unlock()
	reason := strings.TrimSpace(input.Body.Reason)
	if reason == "" {
		reason = "skipped by user"
	}
	out := &SkipPillarSlotOutput{}
	out.Body.ID = slotID
	out.Body.WorkspaceID = ws
	out.Body.Status = "skipped"
	out.Body.Reason = reason
	return out, nil
}

type ListMediaAssetsInput struct {
	WorkspaceID  string `query:"workspace_id"`
	Tag          string `query:"tag"`
	Collection   string `query:"collection"`
	FavoriteOnly bool   `query:"favorite_only"`
}

type ListMediaAssetsOutput struct {
	Body struct {
		Assets []personalos.MediaLibraryAsset `json:"assets"`
		Total  int                            `json:"total"`
	}
}

func (h *PersonalOSHandler) handleListMediaAssets(ctx context.Context, input *ListMediaAssetsInput) (*ListMediaAssetsOutput, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	wantTag := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(input.Tag), "#"))
	wantCollection := strings.TrimSpace(input.Collection)

	if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		items, err := h.coordinator.Repo.ListMediaLibraryAssets(ctx, ws, wantTag, wantCollection, input.FavoriteOnly)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list media library assets", err)
		}
		sort.Slice(items, func(i, j int) bool {
			return items[i].ID < items[j].ID
		})
		out := &ListMediaAssetsOutput{}
		out.Body.Assets = items
		out.Body.Total = len(items)
		return out, nil
	}

	h.mu.RLock()
	items := make([]personalos.MediaLibraryAsset, 0, len(h.mediaAssets))
	for _, a := range h.mediaAssets {
		if ws != "" && a.WorkspaceID != ws {
			continue
		}
		if input.FavoriteOnly && !a.IsFavorite {
			continue
		}
		if wantCollection != "" && !strings.EqualFold(a.CollectionName, wantCollection) {
			continue
		}
		if wantTag != "" {
			matched := false
			for _, t := range a.Tags {
				if t == wantTag {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		items = append(items, a)
	}
	h.mu.RUnlock()

	sort.Slice(items, func(i, j int) bool {
		return items[i].ID < items[j].ID
	})

	out := &ListMediaAssetsOutput{}
	out.Body.Assets = items
	out.Body.Total = len(items)
	return out, nil
}

type RegisterMediaAssetInput struct {
	Body personalos.MediaLibraryAsset
}

type RegisterMediaAssetOutput struct {
	Body personalos.MediaLibraryAsset
}

func (h *PersonalOSHandler) handleRegisterMediaAsset(ctx context.Context, input *RegisterMediaAssetInput) (*RegisterMediaAssetOutput, error) {
	if err := h.requireWorkspaceAccess(ctx, input.Body.WorkspaceID, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	asset, err := personalos.ValidateMediaLibraryAsset(input.Body)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	if asset.ID == "" && len(asset.ContentSHA256) >= 32 {
		s := asset.ContentSHA256
		asset.ID = fmt.Sprintf("%s-%s-%s-%s-%s", s[0:8], s[8:12], s[12:16], s[16:20], s[20:32])
	}
	if asset.MediaID == "" {
		asset.MediaID = asset.ID
	}
	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.UpsertMediaLibraryAsset(ctx, asset); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist media library asset", err)
		}
	}

	h.mu.Lock()
	if h.mediaAssets == nil {
		h.mediaAssets = make(map[string]personalos.MediaLibraryAsset)
	}
	for existingID, existing := range h.mediaAssets {
		if existing.WorkspaceID == asset.WorkspaceID && existing.ContentSHA256 == asset.ContentSHA256 {
			asset.ID = existingID
			break
		}
	}
	h.mediaAssets[asset.ID] = asset
	h.mu.Unlock()

	return &RegisterMediaAssetOutput{Body: asset}, nil
}

type OrganizeMediaAssetInput struct {
	ID   string `path:"id"`
	Body struct {
		WorkspaceID       string   `json:"workspace_id"`
		Tags              []string `json:"tags,omitempty" required:"false"`
		CollectionName    string   `json:"collection_name,omitempty" required:"false"`
		IsFavorite        bool     `json:"is_favorite" required:"false"`
		SourceAttribution string   `json:"source_attribution,omitempty" required:"false"`
	}
}

type OrganizeMediaAssetOutput struct {
	Body personalos.MediaLibraryAsset
}

func (h *PersonalOSHandler) handleOrganizeMediaAsset(ctx context.Context, input *OrganizeMediaAssetInput) (*OrganizeMediaAssetOutput, error) {
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	assetID := strings.TrimSpace(input.ID)
	if ws == "" || assetID == "" {
		return nil, huma.Error422UnprocessableEntity("workspace_id and asset id are required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	cleanTags := personalos.NormalizeMediaTags(input.Body.Tags)
	collection := strings.TrimSpace(input.Body.CollectionName)
	attribution := strings.TrimSpace(input.Body.SourceAttribution)

	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.OrganizeMediaLibraryAsset(ctx, ws, assetID, cleanTags, collection, input.Body.IsFavorite, attribution); err != nil {
			return nil, huma.Error500InternalServerError("failed to organize media library asset", err)
		}
	}

	var persistedMatch *personalos.MediaLibraryAsset
	if h.coordinator != nil && h.coordinator.Repo != nil {
		if rows, err := h.coordinator.Repo.ListMediaLibraryAssets(ctx, ws, "", "", false); err == nil {
			for i := range rows {
				if rows[i].ID == assetID {
					cp := rows[i]
					persistedMatch = &cp
					break
				}
			}
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.mediaAssets == nil {
		h.mediaAssets = make(map[string]personalos.MediaLibraryAsset)
	}
	existing, ok := h.mediaAssets[assetID]
	if persistedMatch != nil {
		existing = *persistedMatch
		ok = true
	}
	if !ok {
		existing = personalos.MediaLibraryAsset{
			ID:          assetID,
			WorkspaceID: ws,
			IsImmutable: true,
		}
	}
	existing.Tags = cleanTags
	existing.CollectionName = collection
	existing.IsFavorite = input.Body.IsFavorite
	existing.SourceAttribution = attribution
	existing.UpdatedAt = time.Now().UTC()
	h.mediaAssets[assetID] = existing
	return &OrganizeMediaAssetOutput{Body: existing}, nil
}

type GetNotificationConfigInput struct {
	WorkspaceID string `query:"workspace_id"`
}

type NotificationConfigOutput struct {
	Body personalos.NotificationConfig
}

func (h *PersonalOSHandler) loadNotificationConfig(ctx context.Context, workspaceID string) (personalos.NotificationConfig, error) {
	ws := strings.TrimSpace(workspaceID)
	if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		cfg, found, err := h.coordinator.Repo.GetNotificationConfig(ctx, ws)
		if err != nil {
			return personalos.NotificationConfig{}, err
		}
		if found {
			return cfg, nil
		}
	}
	if ws != "" {
		h.mu.RLock()
		cfg, ok := h.notifyConfigs[ws]
		h.mu.RUnlock()
		if ok {
			return cfg, nil
		}
	}
	return personalos.DefaultNotificationConfig(ws), nil
}

func (h *PersonalOSHandler) handleGetNotificationConfig(ctx context.Context, input *GetNotificationConfigInput) (*NotificationConfigOutput, error) {
	if err := h.requireWorkspaceAccess(ctx, input.WorkspaceID, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	cfg, err := h.loadNotificationConfig(ctx, input.WorkspaceID)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load notification config", err)
	}
	return &NotificationConfigOutput{Body: cfg}, nil
}

type UpsertNotificationConfigInput struct {
	Body personalos.NotificationConfig
}

func (h *PersonalOSHandler) handleUpsertNotificationConfig(ctx context.Context, input *UpsertNotificationConfigInput) (*NotificationConfigOutput, error) {
	if err := h.requireWorkspaceAccess(ctx, input.Body.WorkspaceID, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	cfg, err := personalos.ValidateNotificationConfig(input.Body)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.UpsertNotificationConfig(ctx, cfg); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist notification config", err)
		}
	}
	h.mu.Lock()
	if h.notifyConfigs == nil {
		h.notifyConfigs = make(map[string]personalos.NotificationConfig)
	}
	h.notifyConfigs[cfg.WorkspaceID] = cfg
	h.mu.Unlock()
	return &NotificationConfigOutput{Body: cfg}, nil
}

type TestNotificationDispatchInput struct {
	Body struct {
		WorkspaceID string                           `json:"workspace_id"`
		EventType   personalos.NotificationEventType `json:"event_type,omitempty" required:"false"`
		Title       string                           `json:"title"`
		Body        string                           `json:"body"`
		Urgent      bool                             `json:"urgent,omitempty" required:"false"`
		OccurredAt  *time.Time                       `json:"occurred_at,omitempty" required:"false"`
	}
}

type TestNotificationDispatchOutput struct {
	Body struct {
		DryRun        bool     `json:"dry_run"`
		SentCount     int      `json:"sent_count"`
		Suppressed    bool     `json:"suppressed"`
		RedactedTitle string   `json:"redacted_title"`
		RedactedBody  string   `json:"redacted_body"`
		Channels      []string `json:"channels"`
	}
}

func (h *PersonalOSHandler) handleTestNotificationDispatch(ctx context.Context, input *TestNotificationDispatchInput) (*TestNotificationDispatchOutput, error) {
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	if ws == "" {
		return nil, huma.Error422UnprocessableEntity("workspace_id is required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}

	cfg, err := h.loadNotificationConfig(ctx, ws)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load notification config", err)
	}

	dryChannels := make([]*personalos.DryRunNotificationChannel, 0, len(cfg.EnabledChannels))
	channels := make([]personalos.NotificationChannel, 0, len(cfg.EnabledChannels))
	for _, chName := range cfg.EnabledChannels {
		dc := &personalos.DryRunNotificationChannel{ChannelName: chName}
		dryChannels = append(dryChannels, dc)
		channels = append(channels, dc)
	}
	if len(channels) == 0 {
		dc := &personalos.DryRunNotificationChannel{ChannelName: "in_app"}
		dryChannels = append(dryChannels, dc)
		channels = append(channels, dc)
	}

	notifier := &personalos.SecretRedactingNotifier{
		Channels:   channels,
		QuietHours: cfg.QuietHours,
	}
	ts := time.Now().UTC()
	if input.Body.OccurredAt != nil {
		ts = input.Body.OccurredAt.UTC()
	}
	evType := input.Body.EventType
	if evType == "" {
		evType = personalos.NotifyApprovalRequested
	}

	sent, suppressed, _ := notifier.Dispatch(ctx, personalos.NotificationMessage{
		WorkspaceID: ws,
		EventType:   evType,
		Title:       input.Body.Title,
		Body:        input.Body.Body,
		Urgent:      input.Body.Urgent,
		OccurredAt:  ts,
	})

	redactedTitle := personalos.RedactSecrets(input.Body.Title)
	redactedBody := personalos.RedactSecrets(input.Body.Body)
	if len(dryChannels) > 0 && len(dryChannels[0].Captured) > 0 {
		redactedTitle = dryChannels[0].Captured[0].Title
		redactedBody = dryChannels[0].Captured[0].Body
	}

	out := &TestNotificationDispatchOutput{}
	out.Body.DryRun = true
	out.Body.SentCount = sent
	out.Body.Suppressed = suppressed
	out.Body.RedactedTitle = redactedTitle
	out.Body.RedactedBody = redactedBody
	out.Body.Channels = cfg.EnabledChannels
	return out, nil
}

type IngestAnalyticsInput struct {
	Body struct {
		WorkspaceID    string     `json:"workspace_id"`
		PublicationID  string     `json:"publication_id"`
		Platform       string     `json:"platform"`
		ExternalPostID string     `json:"external_post_id"`
		Source         string     `json:"source"`
		Impressions    int64      `json:"impressions" required:"false"`
		Likes          int64      `json:"likes" required:"false"`
		Comments       int64      `json:"comments" required:"false"`
		Shares         int64      `json:"shares" required:"false"`
		CollectedAt    *time.Time `json:"collected_at,omitempty" required:"false"`
	}
}

type IngestAnalyticsOutput struct {
	Body personalos.OfficialMetricSnapshot
}

func (h *PersonalOSHandler) handleIngestAnalytics(ctx context.Context, input *IngestAnalyticsInput) (*IngestAnalyticsOutput, error) {
	if err := h.requireWorkspaceAccess(ctx, input.Body.WorkspaceID, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	ts := time.Now().UTC()
	if input.Body.CollectedAt != nil && !input.Body.CollectedAt.IsZero() {
		ts = input.Body.CollectedAt.UTC()
	}
	snap := personalos.OfficialMetricSnapshot{
		WorkspaceID:    strings.TrimSpace(input.Body.WorkspaceID),
		PublicationID:  strings.TrimSpace(input.Body.PublicationID),
		Platform:       strings.ToLower(strings.TrimSpace(input.Body.Platform)),
		ExternalPostID: strings.TrimSpace(input.Body.ExternalPostID),
		Source:         strings.TrimSpace(input.Body.Source),
		Impressions:    input.Body.Impressions,
		Likes:          input.Body.Likes,
		Comments:       input.Body.Comments,
		Shares:         input.Body.Shares,
		CollectedAt:    ts,
	}
	collector := &personalos.OfficialAnalyticsCollector{}
	if err := collector.Record(snap); err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}

	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.InsertOfficialAnalytics(ctx, snap); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist official analytics", err)
		}
	}

	h.mu.Lock()
	h.analyticsMetrics = append(h.analyticsMetrics, snap)
	h.mu.Unlock()

	return &IngestAnalyticsOutput{Body: snap}, nil
}

type ListAnalyticsMetricsInput struct {
	WorkspaceID string `query:"workspace_id"`
	Platform    string `query:"platform"`
}

type ListAnalyticsMetricsOutput struct {
	Body struct {
		Metrics   []personalos.OfficialMetricSnapshot          `json:"metrics"`
		Total     int                                          `json:"total"`
		Summaries map[string]personalos.PlatformAnalyticsSummary `json:"summaries"`
	}
}

func (h *PersonalOSHandler) handleListAnalyticsMetrics(ctx context.Context, input *ListAnalyticsMetricsInput) (*ListAnalyticsMetricsOutput, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	plat := strings.ToLower(strings.TrimSpace(input.Platform))

	var items []personalos.OfficialMetricSnapshot
	if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		rows, err := h.coordinator.Repo.ListOfficialAnalytics(ctx, ws, plat)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list official analytics", err)
		}
		items = rows
	} else {
		h.mu.RLock()
		items = make([]personalos.OfficialMetricSnapshot, 0, len(h.analyticsMetrics))
		for _, s := range h.analyticsMetrics {
			if ws != "" && s.WorkspaceID != ws {
				continue
			}
			if plat != "" && s.Platform != plat {
				continue
			}
			items = append(items, s)
		}
		h.mu.RUnlock()
	}

	collector := &personalos.OfficialAnalyticsCollector{}
	for _, s := range items {
		_ = collector.Record(s)
	}

	out := &ListAnalyticsMetricsOutput{}
	out.Body.Metrics = items
	out.Body.Total = len(items)
	out.Body.Summaries = collector.SummarizeByPlatform()
	return out, nil
}

type RecommendationsInput struct {
	Body struct {
		WorkspaceID string                           `json:"workspace_id,omitempty" required:"false"`
		Platform    string                           `json:"platform"`
		Metrics     []personalos.PillarMetric        `json:"metrics,omitempty" required:"false"`
		Deliveries  []personalos.DestinationDelivery `json:"deliveries,omitempty" required:"false"`
		MinSample   int                              `json:"min_sample,omitempty" required:"false"`
	}
}

type RecommendationsOutput struct {
	Body personalos.PlatformRecommendation
}

func (h *PersonalOSHandler) handleRecommendations(ctx context.Context, input *RecommendationsInput) (*RecommendationsOutput, error) {
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	if err := h.requireOptionalWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	plat := strings.ToLower(strings.TrimSpace(input.Body.Platform))
	metrics := input.Body.Metrics
	deliveries := input.Body.Deliveries

	if len(metrics) == 0 {
		if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
			snaps, err := h.coordinator.Repo.ListOfficialAnalytics(ctx, ws, plat)
			if err != nil {
				return nil, huma.Error500InternalServerError("failed to load official analytics for recommendations", err)
			}
			for _, s := range snaps {
				metrics = append(metrics, personalos.PillarMetric{
					PillarLabel: "general",
					Snapshot:    s,
				})
			}
		} else {
			h.mu.RLock()
			for _, s := range h.analyticsMetrics {
				if ws != "" && s.WorkspaceID != ws {
					continue
				}
				if plat != "" && s.Platform != plat {
					continue
				}
				metrics = append(metrics, personalos.PillarMetric{
					PillarLabel: "general",
					Snapshot:    s,
				})
			}
			h.mu.RUnlock()
		}
	}

	if len(deliveries) == 0 {
		if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
			ds, err := h.coordinator.Repo.ListDestinationDeliveries(ctx, ws, "")
			if err != nil {
				return nil, huma.Error500InternalServerError("failed to load deliveries for recommendations", err)
			}
			deliveries = ds
		} else {
			h.mu.RLock()
			for _, d := range h.deliveries {
				if ws != "" && d.WorkspaceID != ws {
					continue
				}
				deliveries = append(deliveries, d)
			}
			h.mu.RUnlock()
		}
	}

	rec := personalos.GenerateDeterministicRecommendations(
		input.Body.Platform,
		metrics,
		deliveries,
		input.Body.MinSample,
	)
	return &RecommendationsOutput{Body: rec}, nil
}

type ListAutopilotGrantsInput struct {
	WorkspaceID string `query:"workspace_id"`
}

type ListAutopilotGrantsOutput struct {
	Body struct {
		Grants []personalos.AutopilotPolicy `json:"grants"`
		Total  int                          `json:"total"`
	}
}

func (h *PersonalOSHandler) handleListAutopilotGrants(ctx context.Context, input *ListAutopilotGrantsInput) (*ListAutopilotGrantsOutput, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}

	if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		items, err := h.coordinator.Repo.ListAutopilotPolicies(ctx, ws)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list autopilot grants", err)
		}
		out := &ListAutopilotGrantsOutput{}
		out.Body.Grants = items
		out.Body.Total = len(items)
		return out, nil
	}

	h.mu.RLock()
	byPlat := make(map[string]personalos.AutopilotPolicy, len(personalos.TargetPlatformCapabilities))
	for plat := range personalos.TargetPlatformCapabilities {
		byPlat[plat] = personalos.DefaultAutopilotPolicy(ws, plat)
	}
	for _, p := range h.autopilotPolicies {
		if ws != "" && p.WorkspaceID != ws {
			continue
		}
		byPlat[p.Platform] = p
	}
	h.mu.RUnlock()

	items := make([]personalos.AutopilotPolicy, 0, len(byPlat))
	for _, p := range byPlat {
		items = append(items, p)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].Platform < items[j].Platform
	})

	out := &ListAutopilotGrantsOutput{}
	out.Body.Grants = items
	out.Body.Total = len(items)
	return out, nil
}

type UpsertAutopilotGrantInput struct {
	CallerHeader string `header:"X-OpenPost-Caller"`
	Body         struct {
		WorkspaceID       string   `json:"workspace_id"`
		Platform          string   `json:"platform"`
		Enabled           bool     `json:"enabled" required:"false"`
		AllowedCategories []string `json:"allowed_categories,omitempty" required:"false"`
		MaxAutoPerDay     int      `json:"max_auto_per_day" required:"false"`
		MaxAutoPerWeek    int      `json:"max_auto_per_week" required:"false"`
		Reason            string   `json:"reason,omitempty" required:"false"`
		Caller            string   `json:"caller,omitempty" required:"false"`
	}
}

type UpsertAutopilotGrantOutput struct {
	Body personalos.AutopilotPolicy
}

func (h *PersonalOSHandler) handleUpsertAutopilotGrant(ctx context.Context, input *UpsertAutopilotGrantInput) (*UpsertAutopilotGrantOutput, error) {
	caller := resolveCallerKind(input.CallerHeader, input.Body.Caller)
	if caller != personalos.CallerHumanWeb {
		return nil, huma.Error403Forbidden("human web caller required to grant or modify bounded autopilot; MCP and CLI callers are blocked")
	}
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	plat := strings.ToLower(strings.TrimSpace(input.Body.Platform))
	if ws == "" || plat == "" {
		return nil, huma.Error422UnprocessableEntity("workspace_id and platform are required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelAdminister); err != nil {
		return nil, err
	}
	if _, ok := personalos.TargetPlatformCapabilities[plat]; !ok {
		return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("unsupported platform: %s", plat))
	}
	if input.Body.MaxAutoPerDay < 0 || input.Body.MaxAutoPerWeek < 0 {
		return nil, huma.Error422UnprocessableEntity("autopilot daily and weekly caps cannot be negative")
	}

	cats := make([]string, 0, len(input.Body.AllowedCategories))
	for _, c := range input.Body.AllowedCategories {
		if trimmed := strings.TrimSpace(c); trimmed != "" {
			cats = append(cats, trimmed)
		}
	}
	if input.Body.Enabled {
		if len(cats) == 0 {
			return nil, huma.Error422UnprocessableEntity("enabling bounded autopilot requires at least one allowed_category")
		}
		if input.Body.MaxAutoPerDay <= 0 || input.Body.MaxAutoPerWeek <= 0 {
			return nil, huma.Error422UnprocessableEntity("enabling bounded autopilot requires positive max_auto_per_day and max_auto_per_week caps")
		}
	}

	pol := personalos.AutopilotPolicy{
		WorkspaceID:       ws,
		Platform:          plat,
		Enabled:           input.Body.Enabled,
		AllowedCategories: cats,
		MaxAutoPerDay:     input.Body.MaxAutoPerDay,
		MaxAutoPerWeek:    input.Body.MaxAutoPerWeek,
		RevokedAt:         nil,
	}

	reason := strings.TrimSpace(input.Body.Reason)
	if reason == "" {
		if pol.Enabled {
			reason = "human_web enabled opt-in bounded autopilot grant"
		} else {
			reason = "human_web disabled bounded autopilot grant"
		}
	}
	auditEntry := personalos.AutopilotAuditEntry{
		WorkspaceID:    ws,
		PublicationID:  "00000000-0000-0000-0000-000000000001",
		Platform:       plat,
		Category:       strings.Join(cats, ","),
		Allowed:        pol.Enabled,
		DecisionReason: reason,
		DecidedAt:      time.Now().UTC(),
	}

	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.UpsertAutopilotPolicy(ctx, pol); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist autopilot grant", err)
		}
		if err := h.coordinator.Repo.InsertAutopilotAuditEntry(ctx, auditEntry); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist autopilot audit entry", err)
		}
	}

	h.mu.Lock()
	if h.autopilotPolicies == nil {
		h.autopilotPolicies = make(map[string]personalos.AutopilotPolicy)
	}
	h.autopilotPolicies[ws+"|"+plat] = pol
	h.autopilotAudit = append(h.autopilotAudit, auditEntry)
	h.mu.Unlock()

	return &UpsertAutopilotGrantOutput{Body: pol}, nil
}

type ListAutopilotAuditInput struct {
	WorkspaceID string `query:"workspace_id"`
	Platform    string `query:"platform"`
}

type ListAutopilotAuditOutput struct {
	Body struct {
		Entries []personalos.AutopilotAuditEntry `json:"entries"`
		Total   int                              `json:"total"`
	}
}

func (h *PersonalOSHandler) handleListAutopilotAudit(ctx context.Context, input *ListAutopilotAuditInput) (*ListAutopilotAuditOutput, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	plat := strings.ToLower(strings.TrimSpace(input.Platform))

	if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		entries, err := h.coordinator.Repo.ListAutopilotAuditLog(ctx, ws, plat)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list autopilot audit log", err)
		}
		out := &ListAutopilotAuditOutput{}
		out.Body.Entries = entries
		out.Body.Total = len(entries)
		return out, nil
	}

	h.mu.RLock()
	entries := make([]personalos.AutopilotAuditEntry, 0, len(h.autopilotAudit))
	for i := len(h.autopilotAudit) - 1; i >= 0; i-- {
		e := h.autopilotAudit[i]
		if ws != "" && e.WorkspaceID != ws {
			continue
		}
		if plat != "" && e.Platform != plat {
			continue
		}
		entries = append(entries, e)
	}
	h.mu.RUnlock()

	out := &ListAutopilotAuditOutput{}
	out.Body.Entries = entries
	out.Body.Total = len(entries)
	return out, nil
}

type RevokeAutopilotInput struct {
	Body struct {
		WorkspaceID string `json:"workspace_id"`
		Platform    string `json:"platform,omitempty" required:"false"`
		Reason      string `json:"reason,omitempty" required:"false"`
	}
}

type RevokeAutopilotOutput struct {
	Body struct {
		Revoked   bool      `json:"revoked"`
		Scope     string    `json:"scope"`
		Platform  string    `json:"platform,omitempty"`
		RevokedAt time.Time `json:"revoked_at"`
		Reason    string    `json:"reason"`
	}
}

func (h *PersonalOSHandler) handleRevokeAutopilot(ctx context.Context, input *RevokeAutopilotInput) (*RevokeAutopilotOutput, error) {
	now := time.Now().UTC()
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelAdminister); err != nil {
		return nil, err
	}
	plat := strings.ToLower(strings.TrimSpace(input.Body.Platform))
	guard := personalos.NewAutopilotGuard()
	scope := "workspace"
	if plat != "" {
		scope = "platform"
		guard.SetPolicy(personalos.DefaultAutopilotPolicy(ws, plat))
		guard.RevokePlatform(plat, now)
	} else {
		for p := range personalos.TargetPlatformCapabilities {
			guard.SetPolicy(personalos.DefaultAutopilotPolicy(ws, p))
		}
		guard.RevokeAll(now)
	}

	reason := strings.TrimSpace(input.Body.Reason)
	if reason == "" {
		reason = "revoked by user"
	}

	auditPlatform := plat
	if auditPlatform == "" {
		auditPlatform = "all"
	}
	auditEntry := personalos.AutopilotAuditEntry{
		WorkspaceID:    ws,
		PublicationID:  "00000000-0000-0000-0000-000000000002",
		Platform:       auditPlatform,
		Category:       scope,
		Allowed:        false,
		DecisionReason: reason,
		DecidedAt:      now,
	}

	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.RevokeAutopilotPolicy(ctx, ws, plat, now); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist autopilot revocation", err)
		}
		if err := h.coordinator.Repo.InsertAutopilotAuditEntry(ctx, auditEntry); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist autopilot revocation audit", err)
		}
	}

	h.mu.Lock()
	if h.autopilotPolicies != nil {
		for k, p := range h.autopilotPolicies {
			if p.WorkspaceID == ws && (plat == "" || p.Platform == plat) {
				p.Enabled = false
				p.RevokedAt = &now
				h.autopilotPolicies[k] = p
			}
		}
	}
	h.autopilotAudit = append(h.autopilotAudit, auditEntry)
	h.mu.Unlock()

	out := &RevokeAutopilotOutput{}
	out.Body.Revoked = true
	out.Body.Scope = scope
	out.Body.Platform = plat
	out.Body.RevokedAt = now
	out.Body.Reason = reason
	return out, nil
}

type SandboxPublishDryRunInput struct {
	IdempotencyKey string `header:"Idempotency-Key"`
	Body           struct {
		WorkspaceID          string                          `json:"workspace_id"`
		PublicationID        string                          `json:"publication_id,omitempty" required:"false"`
		Platform             string                          `json:"platform"`
		Caption              string                          `json:"caption,omitempty" required:"false"`
		Media                []personalos.OriginalMediaAsset `json:"media,omitempty" required:"false"`
		ApprovalState        string                          `json:"approval_state,omitempty" required:"false"`
		HasQualifyingContent *bool                           `json:"has_qualifying_content,omitempty" required:"false"`
		Rule                 *personalos.PlatformCadenceRule `json:"rule,omitempty" required:"false"`
		NotifyTitle          string                          `json:"notify_title,omitempty" required:"false"`
		NotifyBody           string                          `json:"notify_body,omitempty" required:"false"`
	}
}

type SandboxNotificationPreview struct {
	RedactedTitle string `json:"redacted_title"`
	RedactedBody  string `json:"redacted_body"`
	SentCount     int    `json:"sent_count"`
	Suppressed    bool   `json:"suppressed"`
}

type SandboxPublishDryRunOutput struct {
	Body struct {
		SandboxMode          bool                         `json:"sandbox_mode"`
		ExternalNetworkCalls int                          `json:"external_network_calls"`
		Preflight            personalos.PreflightResult   `json:"preflight"`
		ApprovalAllowed      bool                         `json:"approval_allowed"`
		ApprovalError        string                       `json:"approval_error,omitempty"`
		Cadence              personalos.CadenceEvaluation `json:"cadence"`
		Dispatched           bool                         `json:"dispatched"`
		ExternalPostID       string                       `json:"external_post_id,omitempty"`
		NotificationPreview  SandboxNotificationPreview   `json:"notification_preview"`
	}
}

func (h *PersonalOSHandler) handleSandboxPublishDryRun(ctx context.Context, input *SandboxPublishDryRunInput) (*SandboxPublishDryRunOutput, error) {
	var cached SandboxPublishDryRunOutput
	if hit, err := h.checkIdempotency(ctx, "sandbox_publish_dry_run", input.IdempotencyKey, input.Body, &cached); err != nil {
		return nil, err
	} else if hit {
		return &cached, nil
	}
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	if ws == "" {
		ws = "ws-sandbox"
	}
	pubID := strings.TrimSpace(input.Body.PublicationID)
	if pubID == "" {
		pubID = "pub-sandbox-dry-run"
	}
	plat := strings.ToLower(strings.TrimSpace(input.Body.Platform))
	if _, ok := personalos.TargetPlatformCapabilities[plat]; !ok {
		return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("unsupported platform: %s", plat))
	}

	policy, err := h.loadWorkspacePolicy(ctx, ws)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load workspace policy", err)
	}
	now := time.Now().UTC()

	// 1. Preflight
	preflight := personalos.RunMediaPreflight(personalos.PreflightRequest{
		Platform: plat,
		Caption:  input.Body.Caption,
		Media:    input.Body.Media,
		Policy:   policy,
	})

	// 2. Mandatory human approval check (load persisted approval when approval_state is omitted)
	appState := personalos.ApprovalState(strings.TrimSpace(input.Body.ApprovalState))
	if appState == "" && h.coordinator != nil && h.coordinator.Repo != nil && ws != "" && pubID != "" {
		if rows, listErr := h.coordinator.Repo.ListPublicationApprovals(ctx, ws, ""); listErr == nil {
			for _, rec := range rows {
				if rec.PublicationID == pubID {
					appState = rec.State
					break
				}
			}
		}
	}
	if appState == "" {
		appState = personalos.ApprovalPending
	}
	approval := personalos.PublicationApproval{
		PublicationID: pubID,
		WorkspaceID:   ws,
		State:         appState,
	}
	appErr := personalos.EnsureDispatchAllowed(policy, plat, approval)
	appAllowed := appErr == nil
	appErrStr := ""
	if appErr != nil {
		appErrStr = appErr.Error()
	}

	// 3. Cadence evaluation
	rule := personalos.PlatformCadenceRule{
		Platform:             plat,
		Enabled:              true,
		MaxPostsPerWeek:      5,
		MinHoursBetweenPosts: 1,
		AllowedWeekdays:      []time.Weekday{time.Sunday, time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday},
		PreferredStartHour:   0,
		PreferredEndHour:     23,
		Timezone:             "UTC",
	}
	if input.Body.Rule != nil {
		rule = *input.Body.Rule
		if rule.Platform == "" {
			rule.Platform = plat
		}
	} else if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		if rules, listErr := h.coordinator.Repo.ListPlatformCadences(ctx, ws); listErr == nil {
			for _, saved := range rules {
				if strings.EqualFold(saved.Platform, plat) {
					rule = saved
					break
				}
			}
		}
	}
	hasContent := strings.TrimSpace(input.Body.Caption) != ""
	if input.Body.HasQualifyingContent != nil {
		hasContent = *input.Body.HasQualifyingContent
	}
	cadence := personalos.EvaluateCadenceSlotWithCooldown(rule, now, nil, hasContent, rule.RateLimitedUntil)

	// 4. SandboxDispatcher (guaranteed zero external network calls)
	dispatched := false
	extPostID := ""
	if preflight.Passed && appAllowed && cadence.Decision == personalos.SlotScheduled {
		dispatcher := &personalos.SandboxDispatcher{}
		delivery := personalos.DestinationDelivery{
			ID:                  fmt.Sprintf("sandbox-del-%s-%s", pubID, plat),
			WorkspaceID:         ws,
			SourcePublicationID: pubID,
			Platform:            plat,
			IdempotencyKey:      fmt.Sprintf("%s:%s:sandbox", pubID, plat),
			State:               personalos.DeliveryScheduled,
			MaxAttempts:         3,
		}
		outcome := dispatcher.Dispatch(ctx, delivery)
		dispatched = outcome.ConfirmedPublished
		extPostID = outcome.ExternalPostID
	}

	// 5. Secret-redacted notification preview
	notifyTitle := strings.TrimSpace(input.Body.NotifyTitle)
	if notifyTitle == "" {
		notifyTitle = fmt.Sprintf("Sandbox dry-run (%s)", plat)
	}
	notifyBody := strings.TrimSpace(input.Body.NotifyBody)
	if notifyBody == "" {
		if dispatched {
			notifyBody = fmt.Sprintf("Sandbox published %s as %s (0 external network calls)", pubID, extPostID)
		} else {
			notifyBody = fmt.Sprintf("Sandbox blocked %s before dispatch (preflight=%v approval=%v cadence=%s)", pubID, preflight.Passed, appAllowed, cadence.Decision)
		}
	}
	notifyCfg, err := h.loadNotificationConfig(ctx, ws)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load notification config", err)
	}
	dryCh := &personalos.DryRunNotificationChannel{ChannelName: "in_app"}
	notifier := &personalos.SecretRedactingNotifier{
		Channels:   []personalos.NotificationChannel{dryCh},
		QuietHours: notifyCfg.QuietHours,
	}
	sent, suppressed, _ := notifier.Dispatch(ctx, personalos.NotificationMessage{
		WorkspaceID: ws,
		EventType:   personalos.NotifyPublishSucceeded,
		Title:       notifyTitle,
		Body:        notifyBody,
		Urgent:      true,
		OccurredAt:  now,
	})
	redTitle := personalos.RedactSecrets(notifyTitle)
	redBody := personalos.RedactSecrets(notifyBody)
	if len(dryCh.Captured) > 0 {
		redTitle = dryCh.Captured[0].Title
		redBody = dryCh.Captured[0].Body
	}

	out := &SandboxPublishDryRunOutput{}
	out.Body.SandboxMode = true
	out.Body.ExternalNetworkCalls = 0
	out.Body.Preflight = preflight
	out.Body.ApprovalAllowed = appAllowed
	out.Body.ApprovalError = appErrStr
	out.Body.Cadence = cadence
	out.Body.Dispatched = dispatched
	out.Body.ExternalPostID = extPostID
	out.Body.NotificationPreview = SandboxNotificationPreview{
		RedactedTitle: redTitle,
		RedactedBody:  redBody,
		SentCount:     sent,
		Suppressed:    suppressed,
	}
	h.storeIdempotency(ctx, "sandbox_publish_dry_run", input.IdempotencyKey, input.Body, out)
	return out, nil
}

type ListTemplatesInput struct {
	WorkspaceID string `query:"workspace_id"`
}

type ListTemplatesOutput struct {
	Body struct {
		Templates []personalos.TextTemplate `json:"templates"`
		Total     int                       `json:"total"`
	}
}

func (h *PersonalOSHandler) handleListTemplates(ctx context.Context, input *ListTemplatesInput) (*ListTemplatesOutput, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		items, err := h.coordinator.Repo.ListTemplates(ctx, ws)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list templates", err)
		}
		out := &ListTemplatesOutput{}
		out.Body.Templates = items
		out.Body.Total = len(items)
		return out, nil
	}

	h.mu.RLock()
	items := make([]personalos.TextTemplate, 0, len(h.templates))
	for _, t := range h.templates {
		if ws != "" && t.WorkspaceID != ws {
			continue
		}
		items = append(items, t)
	}
	h.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })

	out := &ListTemplatesOutput{}
	out.Body.Templates = items
	out.Body.Total = len(items)
	return out, nil
}

type ListHashtagGroupsInput struct {
	WorkspaceID string `query:"workspace_id"`
	Platform    string `query:"platform"`
}

type ListHashtagGroupsOutput struct {
	Body struct {
		Groups []personalos.HashtagGroup `json:"groups"`
		Total  int                       `json:"total"`
	}
}

func (h *PersonalOSHandler) handleListHashtagGroups(ctx context.Context, input *ListHashtagGroupsInput) (*ListHashtagGroupsOutput, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	plat := strings.ToLower(strings.TrimSpace(input.Platform))
	if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		items, err := h.coordinator.Repo.ListHashtagGroups(ctx, ws, plat)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list hashtag groups", err)
		}
		out := &ListHashtagGroupsOutput{}
		out.Body.Groups = items
		out.Body.Total = len(items)
		return out, nil
	}

	h.mu.RLock()
	items := make([]personalos.HashtagGroup, 0, len(h.hashtagGroups))
	for k, g := range h.hashtagGroups {
		if ws != "" && !strings.HasPrefix(k, ws+"::") {
			continue
		}
		if plat != "" && g.Platform != plat {
			continue
		}
		items = append(items, g)
	}
	h.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool {
		if items[i].Platform != items[j].Platform {
			return items[i].Platform < items[j].Platform
		}
		return items[i].Name < items[j].Name
	})

	out := &ListHashtagGroupsOutput{}
	out.Body.Groups = items
	out.Body.Total = len(items)
	return out, nil
}

type ListPillarSlotsInput struct {
	WorkspaceID string `query:"workspace_id"`
	Status      string `query:"status"`
}

type ListPillarSlotsOutput struct {
	Body struct {
		Slots []personalos.DraftTopicQueueItem `json:"slots"`
		Total int                              `json:"total"`
	}
}

func (h *PersonalOSHandler) handleListPillarSlots(ctx context.Context, input *ListPillarSlotsInput) (*ListPillarSlotsOutput, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	status := strings.TrimSpace(input.Status)
	if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		items, err := h.coordinator.Repo.ListDraftTopicSlots(ctx, ws, status)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list pillar slots", err)
		}
		out := &ListPillarSlotsOutput{}
		out.Body.Slots = items
		out.Body.Total = len(items)
		return out, nil
	}

	h.mu.RLock()
	items := make([]personalos.DraftTopicQueueItem, 0, len(h.pillarSlots))
	for _, s := range h.pillarSlots {
		if ws != "" && s.WorkspaceID != ws {
			continue
		}
		if status != "" && s.Status != status {
			continue
		}
		items = append(items, s)
	}
	h.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })

	out := &ListPillarSlotsOutput{}
	out.Body.Slots = items
	out.Body.Total = len(items)
	return out, nil
}

type ListCadenceRulesInput struct {
	WorkspaceID string `query:"workspace_id"`
}

type ListCadenceRulesOutput struct {
	Body struct {
		Rules []personalos.PlatformCadenceRule `json:"rules"`
		Total int                              `json:"total"`
	}
}

func (h *PersonalOSHandler) handleListCadenceRules(ctx context.Context, input *ListCadenceRulesInput) (*ListCadenceRulesOutput, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	if h.coordinator != nil && h.coordinator.Repo != nil && ws != "" {
		rules, err := h.coordinator.Repo.ListPlatformCadences(ctx, ws)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list platform cadence rules", err)
		}
		out := &ListCadenceRulesOutput{}
		out.Body.Rules = rules
		out.Body.Total = len(rules)
		return out, nil
	}

	h.mu.RLock()
	rules := make([]personalos.PlatformCadenceRule, 0, len(h.cadenceRules))
	for k, r := range h.cadenceRules {
		if ws != "" && !strings.HasPrefix(k, ws+"::") {
			continue
		}
		rules = append(rules, r)
	}
	h.mu.RUnlock()
	sort.Slice(rules, func(i, j int) bool { return rules[i].Platform < rules[j].Platform })

	out := &ListCadenceRulesOutput{}
	out.Body.Rules = rules
	out.Body.Total = len(rules)
	return out, nil
}

type UpsertCadenceRuleInput struct {
	IdempotencyKey string `header:"Idempotency-Key"`
	Body           struct {
		WorkspaceID          string `json:"workspace_id"`
		Platform             string `json:"platform"`
		Enabled              bool   `json:"enabled" required:"false"`
		MaxPostsPerWeek      int    `json:"max_posts_per_week" required:"false"`
		MinHoursBetweenPosts int    `json:"min_hours_between_posts" required:"false"`
		AllowedWeekdays      []int  `json:"allowed_weekdays,omitempty" required:"false"`
		PreferredStartHour   int    `json:"preferred_start_hour" required:"false"`
		PreferredEndHour     int    `json:"preferred_end_hour" required:"false"`
		Timezone             string `json:"timezone,omitempty" required:"false"`
	}
}

type UpsertCadenceRuleOutput struct {
	Body personalos.PlatformCadenceRule
}

func (h *PersonalOSHandler) handleUpsertCadenceRule(ctx context.Context, input *UpsertCadenceRuleInput) (*UpsertCadenceRuleOutput, error) {
	var cached UpsertCadenceRuleOutput
	if hit, err := h.checkIdempotency(ctx, "cadence_rules", input.IdempotencyKey, input.Body, &cached); err != nil {
		return nil, err
	} else if hit {
		return &cached, nil
	}

	ws := strings.TrimSpace(input.Body.WorkspaceID)
	plat := strings.ToLower(strings.TrimSpace(input.Body.Platform))
	if ws == "" || plat == "" {
		return nil, huma.Error422UnprocessableEntity("workspace_id and platform are required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	if _, ok := personalos.TargetPlatformCapabilities[plat]; !ok {
		return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("unsupported platform %q", plat))
	}
	if input.Body.MaxPostsPerWeek < 0 || input.Body.MinHoursBetweenPosts < 0 {
		return nil, huma.Error422UnprocessableEntity("max_posts_per_week and min_hours_between_posts must be non-negative")
	}
	if input.Body.PreferredStartHour < 0 || input.Body.PreferredStartHour > 23 || input.Body.PreferredEndHour < 0 || input.Body.PreferredEndHour > 23 {
		return nil, huma.Error422UnprocessableEntity("preferred_start_hour and preferred_end_hour must be between 0 and 23")
	}

	tz := strings.TrimSpace(input.Body.Timezone)
	if tz == "" {
		tz = "Asia/Kolkata"
	}
	weekdays := make([]time.Weekday, 0, len(input.Body.AllowedWeekdays))
	if len(input.Body.AllowedWeekdays) == 0 {
		weekdays = []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday}
	} else {
		for _, wd := range input.Body.AllowedWeekdays {
			if wd < 0 || wd > 6 {
				return nil, huma.Error422UnprocessableEntity("allowed_weekdays values must be between 0 (Sun) and 6 (Sat)")
			}
			weekdays = append(weekdays, time.Weekday(wd))
		}
	}

	rule := personalos.PlatformCadenceRule{
		Platform:             plat,
		Enabled:              input.Body.Enabled,
		MaxPostsPerWeek:      input.Body.MaxPostsPerWeek,
		MinHoursBetweenPosts: input.Body.MinHoursBetweenPosts,
		AllowedWeekdays:      weekdays,
		PreferredStartHour:   input.Body.PreferredStartHour,
		PreferredEndHour:     input.Body.PreferredEndHour,
		Timezone:             tz,
	}

	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.UpsertPlatformCadence(ctx, ws, rule); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist platform cadence rule", err)
		}
	}

	h.mu.Lock()
	if h.cadenceRules == nil {
		h.cadenceRules = make(map[string]personalos.PlatformCadenceRule)
	}
	h.cadenceRules[ws+"::"+plat] = rule
	h.mu.Unlock()

	out := &UpsertCadenceRuleOutput{Body: rule}
	h.storeIdempotency(ctx, "cadence_rules", input.IdempotencyKey, input.Body, out)
	return out, nil
}


type GetWorkspacePolicyInput struct {
	WorkspaceID string `query:"workspace_id"`
}

type UpsertWorkspacePolicyInput struct {
	CallerHeader   string `header:"X-OpenPost-Caller"`
	IdempotencyKey string `header:"Idempotency-Key"`
	Body           struct {
		WorkspaceID           string   `json:"workspace_id"`
		HumanApprovalRequired *bool    `json:"human_approval_required,omitempty" required:"false"`
		AllowSyntheticMedia   *bool    `json:"allow_synthetic_media,omitempty" required:"false"`
		WorkspacePaused       *bool    `json:"workspace_paused,omitempty" required:"false"`
		PausedPlatforms       []string `json:"paused_platforms,omitempty" required:"false"`
		Caller                string   `json:"caller,omitempty" required:"false"`
	}
}

type WorkspacePolicyOutput struct {
	Body struct {
		WorkspaceID           string    `json:"workspace_id"`
		HumanApprovalRequired bool      `json:"human_approval_required"`
		AllowSyntheticMedia   bool      `json:"allow_synthetic_media"`
		WorkspacePaused       bool      `json:"workspace_paused"`
		PausedPlatforms       []string  `json:"paused_platforms"`
		UpdatedAt             time.Time `json:"updated_at"`
	}
}

func (h *PersonalOSHandler) handleGetWorkspacePolicy(ctx context.Context, input *GetWorkspacePolicyInput) (*WorkspacePolicyOutput, error) {
	if err := h.requireWorkspaceAccess(ctx, input.WorkspaceID, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	policy, err := h.loadWorkspacePolicy(ctx, input.WorkspaceID)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load workspace policy", err)
	}
	out := &WorkspacePolicyOutput{}
	out.Body.WorkspaceID = policy.WorkspaceID
	out.Body.HumanApprovalRequired = policy.HumanApprovalRequired
	out.Body.AllowSyntheticMedia = policy.AllowSyntheticMedia
	out.Body.WorkspacePaused = policy.WorkspacePaused
	out.Body.PausedPlatforms = sortedPausedPlatformsSlice(policy.PausedPlatforms)
	out.Body.UpdatedAt = time.Now().UTC()
	return out, nil
}

func (h *PersonalOSHandler) handleUpsertWorkspacePolicy(ctx context.Context, input *UpsertWorkspacePolicyInput) (*WorkspacePolicyOutput, error) {
	caller := resolveCallerKind(input.CallerHeader, input.Body.Caller)
	if caller != personalos.CallerHumanWeb {
		return nil, huma.Error403Forbidden("human web caller required to update workspace policy")
	}
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	if ws == "" {
		return nil, huma.Error400BadRequest("workspace_id is required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelAdminister); err != nil {
		return nil, err
	}

	var replayed WorkspacePolicyOutput
	if hit, err := h.checkIdempotency(ctx, "policy:"+ws, input.IdempotencyKey, input.Body, &replayed); err != nil {
		return nil, err
	} else if hit {
		return &replayed, nil
	}

	policy, err := h.loadWorkspacePolicy(ctx, ws)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load current workspace policy", err)
	}
	policy.WorkspaceID = ws
	if input.Body.HumanApprovalRequired != nil {
		policy.HumanApprovalRequired = *input.Body.HumanApprovalRequired
	}
	if input.Body.AllowSyntheticMedia != nil {
		policy.AllowSyntheticMedia = *input.Body.AllowSyntheticMedia
	}
	if input.Body.WorkspacePaused != nil {
		policy.WorkspacePaused = *input.Body.WorkspacePaused
	}
	if input.Body.PausedPlatforms != nil {
		nextPaused := make(map[string]bool, len(input.Body.PausedPlatforms))
		for _, p := range input.Body.PausedPlatforms {
			if norm := strings.ToLower(strings.TrimSpace(p)); norm != "" {
				nextPaused[norm] = true
			}
		}
		policy.PausedPlatforms = nextPaused
	} else if policy.PausedPlatforms == nil {
		policy.PausedPlatforms = make(map[string]bool)
	}

	if h.coordinator != nil && h.coordinator.Repo != nil {
		if err := h.coordinator.Repo.UpsertWorkspacePolicy(ctx, policy, ai.ProviderGemini, ai.DefaultGeminiModel, true); err != nil {
			return nil, huma.Error500InternalServerError("failed to persist workspace policy", err)
		}
	}
	h.mu.Lock()
	h.workspacePolicies[ws] = policy
	h.mu.Unlock()

	out := &WorkspacePolicyOutput{}
	out.Body.WorkspaceID = policy.WorkspaceID
	out.Body.HumanApprovalRequired = policy.HumanApprovalRequired
	out.Body.AllowSyntheticMedia = policy.AllowSyntheticMedia
	out.Body.WorkspacePaused = policy.WorkspacePaused
	out.Body.PausedPlatforms = sortedPausedPlatformsSlice(policy.PausedPlatforms)
	out.Body.UpdatedAt = time.Now().UTC()
	h.storeIdempotency(ctx, "policy:"+ws, input.IdempotencyKey, input.Body, out)
	return out, nil
}
