package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/openpost/backend/internal/services/personalos"
)

// PersonalOSMCPToolSpec describes server-side MCP tools exposed via apps/server's /mcp endpoint
// (proxied transparently by apps/cli/internal/mcpstdio/stdio.go).
// Deliberately omits self-approve, post_reject, uncertain_timeout reconciliation, and autopilot_grant
// so agents cannot bypass human-only gates.
type PersonalOSMCPToolSpec struct {
	Name        string
	Description string
	ReadOnly    bool
}

func PersonalOSMCPTools() []PersonalOSMCPToolSpec {
	return []PersonalOSMCPToolSpec{
		{
			Name:        "personal_os.preflight",
			Description: "Validate authentic-media and platform capability preflight before drafting or scheduling.",
			ReadOnly:    true,
		},
		{
			Name:        "personal_os.inspect_status",
			Description: "Inspect destination-level delivery states (including failed_confirmed and uncertain_timeout) before requesting retry.",
			ReadOnly:    true,
		},
		{
			Name:        "personal_os.submit_draft",
			Description: "Submit a source post and platform variants into pending_approval (human approval required).",
			ReadOnly:    false,
		},
		{
			Name:        "personal_os.evaluate_cadence",
			Description: "Evaluate per-platform cadence and preferred publishing window; returns scheduled slot or skipped outcome.",
			ReadOnly:    true,
		},
		{
			Name:        "personal_os.retry_confirmed_failure",
			Description: "Request safe retry for a failed_confirmed destination after inspecting status (blocked on uncertain_timeout).",
			ReadOnly:    false,
		},
		{
			Name:        "personal_os.list_approvals",
			Description: "List pending, approved, rejected, or skipped publication approvals (read-only; agents cannot approve or reject).",
			ReadOnly:    true,
		},
		{
			Name:        "personal_os.list_deliveries",
			Description: "List per-destination deliveries including partial-success, uncertain_timeout, and failed_confirmed states.",
			ReadOnly:    true,
		},
		{
			Name:        "personal_os.list_media_assets",
			Description: "List SHA-256 deduplicated immutable original media library assets by tag, collection, or favorite.",
			ReadOnly:    true,
		},
		{
			Name:        "personal_os.official_recommendations",
			Description: "Compute deterministic cadence, window, and pillar recommendations strictly from official-API metrics.",
			ReadOnly:    true,
		},
		{
			Name:        "personal_os.sandbox_dry_run",
			Description: "Run full preflight -> approval -> cadence -> SandboxDispatcher -> secret-redacted notification preview with zero external network calls.",
			ReadOnly:    true,
		},
	}
}

// DispatchPersonalOSMCPRetry enforces inspect-status-before-retry via AgentPublishGateway.
func DispatchPersonalOSMCPRetry(gw *personalos.AgentPublishGateway, d *personalos.DestinationDelivery, inspected personalos.DeliveryState) error {
	return gw.RequestRetryWithInspection(personalos.CallerMCPAgent, d, inspected)
}

// appendPersonalOSMCPTools appends Personal OS MCP tool definitions to MCPHandler's tools/list catalog.
func appendPersonalOSMCPTools(tools []map[string]any) []map[string]any {
	specs := PersonalOSMCPTools()
	out := make([]map[string]any, 0, len(tools)+len(specs))
	out = append(out, tools...)
	for _, spec := range specs {
		out = append(out, map[string]any{
			"name":        spec.Name,
			"description": spec.Description,
			"annotations": map[string]any{
				"readOnlyHint": spec.ReadOnly,
			},
		})
	}
	return out
}

func isBlockedPersonalOSMCPTool(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	blockedFragments := []string{
		"approve",
		"post_reject",
		"reject",
		"reconcile",
		"autopilot_grant",
		"autopilot.grant",
	}
	for _, frag := range blockedFragments {
		if strings.Contains(lower, frag) {
			return true
		}
	}
	return false
}

func (h *MCPHandler) personalOSRepo() *personalos.Repository {
	if h == nil || h.db == nil || h.db.DB == nil {
		return nil
	}
	return personalos.NewRepository(h.db.DB)
}

func loadMCPWorkspacePolicy(ctx context.Context, repo *personalos.Repository, workspaceID string) (personalos.WorkspacePolicy, *mcpError) {
	ws := strings.TrimSpace(workspaceID)
	policy := personalos.DefaultWorkspacePolicy(ws)
	if repo != nil && ws != "" {
		loaded, found, err := repo.GetWorkspacePolicy(ctx, ws)
		if err != nil {
			return personalos.WorkspacePolicy{}, &mcpError{
				Code:    -32603,
				Message: fmt.Sprintf("failed to load workspace policy: %v", err),
			}
		}
		if found {
			policy = loaded
		}
	}
	return policy, nil
}

// tryCallPersonalOSMCPTool handles personal_os.* MCP tool calls inside MCPHandler's tools/call dispatch.
// Non-personal_os tool names return handled=false so OpenPost's built-in callTool runs normally.
func (h *MCPHandler) tryCallPersonalOSMCPTool(rawParams json.RawMessage) (any, bool, *mcpError) {
	var call struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &call); err != nil {
		return nil, false, nil
	}
	if !strings.HasPrefix(call.Name, "personal_os.") {
		return nil, false, nil
	}
	if isBlockedPersonalOSMCPTool(call.Name) {
		return nil, true, &mcpError{
			Code:    -32602,
			Message: "human-only approval, post_reject, uncertain_timeout reconciliation, and autopilot_grant are blocked for MCP callers",
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	repo := h.personalOSRepo()

	switch call.Name {
	case "personal_os.preflight":
		var args struct {
			WorkspaceID string                          `json:"workspace_id"`
			Platform    string                          `json:"platform"`
			Caption     string                          `json:"caption"`
			Media       []personalos.OriginalMediaAsset `json:"media"`
		}
		_ = json.Unmarshal(call.Arguments, &args)
		policy, polErr := loadMCPWorkspacePolicy(ctx, repo, args.WorkspaceID)
		if polErr != nil {
			return nil, true, polErr
		}
		res := personalos.RunMediaPreflight(personalos.PreflightRequest{
			Platform: strings.ToLower(strings.TrimSpace(args.Platform)),
			Caption:  args.Caption,
			Media:    args.Media,
			Policy:   policy,
		})
		return mcpPersonalOSJSONResult(res), true, nil

	case "personal_os.submit_draft":
		var args struct {
			WorkspaceID   string                          `json:"workspace_id"`
			PublicationID string                          `json:"publication_id"`
			Platform      string                          `json:"platform"`
			Caption       string                          `json:"caption"`
			Media         []personalos.OriginalMediaAsset `json:"media"`
		}
		_ = json.Unmarshal(call.Arguments, &args)
		if strings.TrimSpace(args.Caption) == "" {
			return nil, true, &mcpError{Code: -32602, Message: "caption is required to submit a draft"}
		}
		ws := strings.TrimSpace(args.WorkspaceID)
		pubID := strings.TrimSpace(args.PublicationID)
		plat := strings.ToLower(strings.TrimSpace(args.Platform))
		if plat == "" {
			plat = "linkedin"
		}
		policy, polErr := loadMCPWorkspacePolicy(ctx, repo, ws)
		if polErr != nil {
			return nil, true, polErr
		}
		preflight := personalos.RunMediaPreflight(personalos.PreflightRequest{
			Platform: plat,
			Caption:  args.Caption,
			Media:    args.Media,
			Policy:   policy,
		})
		if !preflight.Passed {
			return nil, true, &mcpError{
				Code:    -32602,
				Message: fmt.Sprintf("preflight blocked draft submission for %s: %s", plat, strings.Join(preflight.BlockingReasons, "; ")),
			}
		}
		approval := personalos.NewPublicationApproval(ws, pubID, policy)
		if repo != nil && ws != "" && pubID != "" {
			if err := repo.UpsertPublicationApproval(ctx, approval); err != nil {
				return nil, true, &mcpError{Code: -32603, Message: fmt.Sprintf("failed to persist draft approval: %v", err)}
			}
		}
		return mcpPersonalOSJSONResult(map[string]any{
			"workspace_id":            ws,
			"publication_id":          pubID,
			"platform":                plat,
			"state":                   approval.State,
			"approval":                approval,
			"preflight":               preflight,
			"human_approval_required": policy.HumanApprovalRequired,
		}), true, nil

	case "personal_os.inspect_status":
		var args struct {
			WorkspaceID   string `json:"workspace_id"`
			DeliveryID    string `json:"delivery_id"`
			PublicationID string `json:"publication_id"`
			State         string `json:"state"`
		}
		_ = json.Unmarshal(call.Arguments, &args)
		ws := strings.TrimSpace(args.WorkspaceID)
		delID := strings.TrimSpace(args.DeliveryID)
		pubID := strings.TrimSpace(args.PublicationID)
		now := time.Now().UTC()

		matched := []personalos.DestinationDelivery{}
		if repo != nil && ws != "" {
			rows, err := repo.ListDestinationDeliveries(ctx, ws, strings.TrimSpace(args.State))
			if err != nil {
				return nil, true, &mcpError{Code: -32603, Message: fmt.Sprintf("failed to inspect deliveries: %v", err)}
			}
			for _, d := range rows {
				if delID != "" && d.ID != delID {
					continue
				}
				if pubID != "" && d.SourcePublicationID != pubID {
					continue
				}
				matched = append(matched, d)
			}
		}
		inspected := make([]map[string]any, 0, len(matched))
		for _, d := range matched {
			cooldownActive := personalos.IsRateLimitCooldownActive(d, now)
			retryable := d.State == personalos.DeliveryFailedConfirmed && d.AttemptCount < d.MaxAttempts && !cooldownActive
			requiresHuman := d.State == personalos.DeliveryUncertainTimeout || d.ReconciliationRequired
			inspected = append(inspected, map[string]any{
				"delivery":                      d,
				"retryable":                     retryable,
				"rate_limit_cooldown_active":    cooldownActive,
				"requires_human_reconciliation": requiresHuman,
			})
		}
		return mcpPersonalOSJSONResult(map[string]any{
			"workspace_id":                   ws,
			"deliveries":                     inspected,
			"total":                          len(inspected),
			"aggregate":                      personalos.SummarizeSourcePublication(matched),
			"reconciliation_blocked_for_mcp": true,
		}), true, nil

	case "personal_os.evaluate_cadence":
		var args struct {
			WorkspaceID          string                          `json:"workspace_id"`
			Platform             string                          `json:"platform"`
			Rule                 *personalos.PlatformCadenceRule `json:"rule"`
			RecentPublishedTimes []time.Time                     `json:"recent_published_times"`
			HasQualifyingContent bool                            `json:"has_qualifying_content"`
			RateLimitedUntil     *time.Time                      `json:"rate_limited_until"`
		}
		_ = json.Unmarshal(call.Arguments, &args)
		var rule personalos.PlatformCadenceRule
		if args.Rule != nil {
			rule = *args.Rule
		} else {
			plat := strings.ToLower(strings.TrimSpace(args.Platform))
			if plat == "" {
				plat = "linkedin"
			}
			rule = personalos.PlatformCadenceRule{
				Platform:             plat,
				Enabled:              true,
				MaxPostsPerWeek:      3,
				MinHoursBetweenPosts: 24,
				PreferredStartHour:   9,
				PreferredEndHour:     21,
				Timezone:             "UTC",
			}
			if repo != nil && strings.TrimSpace(args.WorkspaceID) != "" {
				if saved, err := repo.ListPlatformCadences(ctx, strings.TrimSpace(args.WorkspaceID)); err == nil {
					for _, r := range saved {
						if strings.EqualFold(r.Platform, plat) {
							rule = r
							break
						}
					}
				}
			}
		}
		cooldown := args.RateLimitedUntil
		if cooldown == nil {
			cooldown = rule.RateLimitedUntil
		}
		eval := personalos.EvaluateCadenceSlotWithCooldown(rule, time.Now().UTC(), args.RecentPublishedTimes, args.HasQualifyingContent, cooldown)
		return mcpPersonalOSJSONResult(eval), true, nil

	case "personal_os.retry_confirmed_failure":
		var args struct {
			DeliveryID     string                         `json:"delivery_id"`
			Delivery       personalos.DestinationDelivery `json:"delivery"`
			InspectedState personalos.DeliveryState       `json:"inspected_state"`
		}
		_ = json.Unmarshal(call.Arguments, &args)
		d := args.Delivery
		if id := strings.TrimSpace(args.DeliveryID); id != "" {
			d.ID = id
		}
		if repo != nil && strings.TrimSpace(d.ID) != "" {
			stored, found, err := repo.GetDestinationDeliveryByID(ctx, d.ID)
			if err != nil {
				return nil, true, &mcpError{Code: -32603, Message: fmt.Sprintf("failed to load authoritative delivery: %v", err)}
			}
			if found {
				d = stored
			}
		}
		if personalos.IsRateLimitCooldownActive(d, time.Now().UTC()) {
			return nil, true, &mcpError{Code: -32602, Message: fmt.Sprintf("rate-limit cooldown active until %s", d.NextRetryAt.UTC().Format(time.RFC3339))}
		}
		gw := personalos.NewAgentPublishGateway(nil)
		if err := DispatchPersonalOSMCPRetry(gw, &d, args.InspectedState); err != nil {
			return nil, true, &mcpError{Code: -32602, Message: err.Error()}
		}
		if repo != nil && d.ID != "" && d.WorkspaceID != "" {
			if err := repo.UpsertDestinationDelivery(ctx, d); err != nil {
				return nil, true, &mcpError{Code: -32603, Message: fmt.Sprintf("failed to persist retried delivery: %v", err)}
			}
		}
		return mcpPersonalOSJSONResult(d), true, nil

	case "personal_os.list_approvals":
		var args struct {
			WorkspaceID string `json:"workspace_id"`
			Status      string `json:"status"`
		}
		_ = json.Unmarshal(call.Arguments, &args)
		ws := strings.TrimSpace(args.WorkspaceID)
		approvals := []personalos.PublicationApproval{}
		if repo != nil && ws != "" {
			rows, err := repo.ListPublicationApprovals(ctx, ws, strings.TrimSpace(args.Status))
			if err != nil {
				return nil, true, &mcpError{Code: -32603, Message: fmt.Sprintf("failed to list approvals: %v", err)}
			}
			approvals = rows
		}
		if ws == "" {
			ws = "default"
		}
		return mcpPersonalOSJSONResult(map[string]any{
			"workspace_id":          ws,
			"status":                strings.TrimSpace(args.Status),
			"approvals":             approvals,
			"total":                 len(approvals),
			"read_only":             true,
			"human_action_required": true,
		}), true, nil

	case "personal_os.list_deliveries":
		var args struct {
			WorkspaceID string `json:"workspace_id"`
			State       string `json:"state"`
		}
		_ = json.Unmarshal(call.Arguments, &args)
		ws := strings.TrimSpace(args.WorkspaceID)
		deliveries := []personalos.DestinationDelivery{}
		if repo != nil && ws != "" {
			rows, err := repo.ListDestinationDeliveries(ctx, ws, strings.TrimSpace(args.State))
			if err != nil {
				return nil, true, &mcpError{Code: -32603, Message: fmt.Sprintf("failed to list deliveries: %v", err)}
			}
			deliveries = rows
		}
		if ws == "" {
			ws = "default"
		}
		return mcpPersonalOSJSONResult(map[string]any{
			"workspace_id":                   ws,
			"state":                          strings.TrimSpace(args.State),
			"deliveries":                     deliveries,
			"total":                          len(deliveries),
			"reconciliation_blocked_for_mcp": true,
		}), true, nil

	case "personal_os.list_media_assets":
		var args struct {
			WorkspaceID  string `json:"workspace_id"`
			Tag          string `json:"tag"`
			Collection   string `json:"collection"`
			FavoriteOnly bool   `json:"favorite_only"`
		}
		_ = json.Unmarshal(call.Arguments, &args)
		ws := strings.TrimSpace(args.WorkspaceID)
		assets := []personalos.MediaLibraryAsset{}
		if repo != nil && ws != "" {
			rows, err := repo.ListMediaLibraryAssets(ctx, ws, strings.TrimSpace(args.Tag), strings.TrimSpace(args.Collection), args.FavoriteOnly)
			if err != nil {
				return nil, true, &mcpError{Code: -32603, Message: fmt.Sprintf("failed to list media assets: %v", err)}
			}
			assets = rows
		}
		if ws == "" {
			ws = "default"
		}
		return mcpPersonalOSJSONResult(map[string]any{
			"workspace_id":             ws,
			"tag":                      strings.TrimSpace(args.Tag),
			"collection":               strings.TrimSpace(args.Collection),
			"favorite_only":            args.FavoriteOnly,
			"assets":                   assets,
			"total":                    len(assets),
			"immutable_originals_only": true,
		}), true, nil

	case "personal_os.official_recommendations":
		var args struct {
			WorkspaceID string                           `json:"workspace_id"`
			Platform    string                           `json:"platform"`
			Metrics     []personalos.PillarMetric        `json:"metrics"`
			Deliveries  []personalos.DestinationDelivery `json:"deliveries"`
			MinSample   int                              `json:"min_sample"`
		}
		_ = json.Unmarshal(call.Arguments, &args)
		ws := strings.TrimSpace(args.WorkspaceID)
		plat := strings.ToLower(strings.TrimSpace(args.Platform))
		if plat == "" {
			plat = "linkedin"
		}
		metrics := args.Metrics
		deliveries := args.Deliveries
		if repo != nil && ws != "" {
			if len(metrics) == 0 {
				snaps, err := repo.ListOfficialAnalytics(ctx, ws, plat)
				if err != nil {
					return nil, true, &mcpError{Code: -32603, Message: fmt.Sprintf("failed to load official analytics: %v", err)}
				}
				for _, s := range snaps {
					metrics = append(metrics, personalos.PillarMetric{
						PillarLabel: "general",
						Snapshot:    s,
					})
				}
			}
			if len(deliveries) == 0 {
				if rows, err := repo.ListDestinationDeliveries(ctx, ws, ""); err == nil {
					for _, d := range rows {
						if strings.EqualFold(d.Platform, plat) {
							deliveries = append(deliveries, d)
						}
					}
				}
			}
		}
		rec := personalos.GenerateDeterministicRecommendations(plat, metrics, deliveries, args.MinSample)
		return mcpPersonalOSJSONResult(rec), true, nil

	case "personal_os.sandbox_dry_run":
		var args struct {
			WorkspaceID          string                          `json:"workspace_id"`
			PublicationID        string                          `json:"publication_id"`
			Platform             string                          `json:"platform"`
			Caption              string                          `json:"caption"`
			Media                []personalos.OriginalMediaAsset `json:"media"`
			ApprovalState        personalos.ApprovalState        `json:"approval_state"`
			Rule                 *personalos.PlatformCadenceRule `json:"rule"`
			HasQualifyingContent *bool                           `json:"has_qualifying_content"`
			NotifyTitle          string                          `json:"notify_title"`
			NotifyBody           string                          `json:"notify_body"`
		}
		_ = json.Unmarshal(call.Arguments, &args)
		ws := strings.TrimSpace(args.WorkspaceID)
		if ws == "" {
			ws = "default"
		}
		pubID := strings.TrimSpace(args.PublicationID)
		if pubID == "" {
			pubID = "sandbox-mcp-pub-1"
		}
		plat := strings.ToLower(strings.TrimSpace(args.Platform))
		if plat == "" {
			plat = "linkedin"
		}
		now := time.Now().UTC()
		policy, polErr := loadMCPWorkspacePolicy(ctx, repo, ws)
		if polErr != nil {
			return nil, true, polErr
		}

		preflight := personalos.RunMediaPreflight(personalos.PreflightRequest{
			Platform: plat,
			Caption:  args.Caption,
			Media:    args.Media,
			Policy:   policy,
		})

		approval := personalos.NewPublicationApproval(ws, pubID, policy)
		if args.ApprovalState != "" {
			approval.State = args.ApprovalState
		} else if repo != nil && ws != "" && pubID != "" {
			if rows, listErr := repo.ListPublicationApprovals(ctx, ws, ""); listErr == nil {
				for _, rec := range rows {
					if rec.PublicationID == pubID {
						approval = rec
						break
					}
				}
			}
		}
		appErr := personalos.EnsureDispatchAllowed(policy, plat, approval)
		appAllowed := appErr == nil
		appErrStr := ""
		if appErr != nil {
			appErrStr = appErr.Error()
		}

		rule := personalos.PlatformCadenceRule{
			Platform:             plat,
			Enabled:              true,
			MaxPostsPerWeek:      10,
			MinHoursBetweenPosts: 4,
			PreferredStartHour:   0,
			PreferredEndHour:     23,
			Timezone:             "UTC",
		}
		if args.Rule != nil {
			rule = *args.Rule
			if rule.Platform == "" {
				rule.Platform = plat
			}
		} else if repo != nil && ws != "" {
			if rules, listErr := repo.ListPlatformCadences(ctx, ws); listErr == nil {
				for _, saved := range rules {
					if strings.EqualFold(saved.Platform, plat) {
						rule = saved
						break
					}
				}
			}
		}
		hasContent := strings.TrimSpace(args.Caption) != ""
		if args.HasQualifyingContent != nil {
			hasContent = *args.HasQualifyingContent
		}
		cadence := personalos.EvaluateCadenceSlotWithCooldown(rule, now, nil, hasContent, rule.RateLimitedUntil)

		dispatched := false
		extPostID := ""
		if preflight.Passed && appAllowed && cadence.Decision == personalos.SlotScheduled {
			dispatcher := &personalos.SandboxDispatcher{}
			outcome := dispatcher.Dispatch(context.Background(), personalos.DestinationDelivery{
				ID:                  fmt.Sprintf("sandbox-mcp-del-%s-%s", pubID, plat),
				WorkspaceID:         ws,
				SourcePublicationID: pubID,
				Platform:            plat,
				IdempotencyKey:      fmt.Sprintf("%s:%s:sandbox-mcp", pubID, plat),
				State:               personalos.DeliveryScheduled,
				MaxAttempts:         3,
			})
			dispatched = outcome.ConfirmedPublished
			extPostID = outcome.ExternalPostID
		}

		notifyTitle := strings.TrimSpace(args.NotifyTitle)
		if notifyTitle == "" {
			notifyTitle = fmt.Sprintf("MCP Sandbox dry-run (%s)", plat)
		}
		notifyBody := strings.TrimSpace(args.NotifyBody)
		if notifyBody == "" {
			if dispatched {
				notifyBody = fmt.Sprintf("Sandbox published %s as %s (0 external network calls)", pubID, extPostID)
			} else {
				notifyBody = fmt.Sprintf("Sandbox blocked %s before dispatch (preflight=%v approval=%v cadence=%s)", pubID, preflight.Passed, appAllowed, cadence.Decision)
			}
		}
		notifyCfg := personalos.DefaultNotificationConfig(ws)
		if repo != nil && ws != "" {
			if loadedCfg, found, cfgErr := repo.GetNotificationConfig(ctx, ws); cfgErr == nil && found {
				notifyCfg = loadedCfg
			}
		}
		dryCh := &personalos.DryRunNotificationChannel{ChannelName: "in_app"}
		notifier := &personalos.SecretRedactingNotifier{
			Channels:   []personalos.NotificationChannel{dryCh},
			QuietHours: notifyCfg.QuietHours,
		}
		sent, suppressed, _ := notifier.Dispatch(context.Background(), personalos.NotificationMessage{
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

		return mcpPersonalOSJSONResult(map[string]any{
			"sandbox_mode":           true,
			"external_network_calls": 0,
			"preflight":              preflight,
			"approval_allowed":       appAllowed,
			"approval_error":         appErrStr,
			"cadence":                cadence,
			"dispatched":             dispatched,
			"external_post_id":       extPostID,
			"notification_preview": map[string]any{
				"redacted_title": redTitle,
				"redacted_body":  redBody,
				"sent_count":     sent,
				"suppressed":     suppressed,
			},
		}), true, nil

	default:
		return mcpPersonalOSJSONResult(map[string]any{"tool": call.Name, "status": "accepted_pending_human_approval"}), true, nil
	}
}

func mcpPersonalOSJSONResult(v any) map[string]any {
	b, _ := json.Marshal(v)
	return map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": string(b)},
		},
	}
}
