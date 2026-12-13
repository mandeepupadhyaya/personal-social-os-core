package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// PersonalOSCLIEndpoints documents the OpenPost CLI subcommands (`openpost personal-os ...`)
// that call the same /api/v1/personal-os/* Huma endpoints proxied for web and MCP.
var PersonalOSCLIEndpoints = map[string]string{
	"usage":            "GET /api/v1/personal-os/summary",
	"preflight":        "POST /api/v1/personal-os/preflight",
	"cadence-evaluate": "POST /api/v1/personal-os/cadence/evaluate",
	"cadence-list":     "GET /api/v1/personal-os/cadence/rules",
	"cadence-set":      "POST /api/v1/personal-os/cadence/rules",
	"provider-health":  "POST /api/v1/personal-os/providers/health",
	"approvals-list":   "GET /api/v1/personal-os/approvals",
	"post-reject":      "POST /api/v1/personal-os/posts/{id}/reject",
	"deliveries-list":  "GET /api/v1/personal-os/deliveries",
	"templates-create": "POST /api/v1/personal-os/templates",
	"template-render":  "POST /api/v1/personal-os/templates/render",
	"hashtags-create":  "POST /api/v1/personal-os/hashtags",
	"pillars-create":   "POST /api/v1/personal-os/pillars",
	"slot-skip":        "POST /api/v1/personal-os/pillars/slots/{id}/skip",
	"media-register":   "POST /api/v1/personal-os/media/assets",
	"media-list":       "GET /api/v1/personal-os/media/assets",
	"notify-test":      "POST /api/v1/personal-os/notifications/test-dispatch",
	"analytics-ingest": "POST /api/v1/personal-os/analytics/ingest",
	"autopilot-grant":  "POST /api/v1/personal-os/autopilot/grants",
	"autopilot-audit":  "GET /api/v1/personal-os/autopilot/audit",
	"sandbox-dry-run":  "POST /api/v1/personal-os/sandbox/publish-dry-run",
	"retry-confirmed":  "POST /api/v1/personal-os/deliveries/{id}/retry-failed",
	"revoke-autopilot":  "POST /api/v1/personal-os/autopilot/revoke",
	"ai-variants":       "POST /api/v1/personal-os/ai/variants",
	"media-organize":    "PATCH /api/v1/personal-os/media/assets/{id}/organize",
	"analytics-metrics": "GET /api/v1/personal-os/analytics/metrics",
	"recommendations":   "POST /api/v1/personal-os/recommendations",
	"policy-get":        "GET /api/v1/personal-os/policy",
	"policy-set":        "POST /api/v1/personal-os/policy",
}

// NewPersonalOSCommand builds the `openpost personal-os` Cobra command tree.
func NewPersonalOSCommand(baseURL string, client *http.Client) *cobra.Command {
	if client == nil {
		client = http.DefaultClient
	}
	trimmedBase := strings.TrimRight(baseURL, "/")

	root := &cobra.Command{
		Use:   "personal-os",
		Short: "Personal Social OS summary, approvals, deliveries, analytics, autopilot, sandbox dry-run, and guardrails",
	}

	root.AddCommand(
		newPersonalOSUsageCmd(trimmedBase, client),
		newPersonalOSPreflightCmd(trimmedBase, client),
		newPersonalOSCadenceCmd(trimmedBase, client),
		newPersonalOSCadenceListCmd(trimmedBase, client),
		newPersonalOSCadenceSetCmd(trimmedBase, client),
		newPersonalOSProviderHealthCmd(trimmedBase, client),
		newPersonalOSApprovalsListCmd(trimmedBase, client),
		newPersonalOSPostRejectCmd(trimmedBase, client),
		newPersonalOSDeliveriesListCmd(trimmedBase, client),
		newPersonalOSTemplatesCreateCmd(trimmedBase, client),
		newPersonalOSTemplateRenderCmd(trimmedBase, client),
		newPersonalOSHashtagsCreateCmd(trimmedBase, client),
		newPersonalOSPillarsCreateCmd(trimmedBase, client),
		newPersonalOSSlotSkipCmd(trimmedBase, client),
		newPersonalOSMediaRegisterCmd(trimmedBase, client),
		newPersonalOSMediaListCmd(trimmedBase, client),
		newPersonalOSNotifyTestCmd(trimmedBase, client),
		newPersonalOSAnalyticsIngestCmd(trimmedBase, client),
		newPersonalOSAutopilotGrantCmd(trimmedBase, client),
		newPersonalOSAutopilotAuditCmd(trimmedBase, client),
		newPersonalOSSandboxDryRunCmd(trimmedBase, client),
		newPersonalOSRetryConfirmedCmd(trimmedBase, client),
		newPersonalOSRevokeAutopilotCmd(trimmedBase, client),
		newPersonalOSAIVariantsCmd(trimmedBase, client),
		newPersonalOSMediaOrganizeCmd(trimmedBase, client),
		newPersonalOSAnalyticsMetricsCmd(trimmedBase, client),
		newPersonalOSRecommendationsCmd(trimmedBase, client),
		newPersonalOSPolicyGetCmd(trimmedBase, client),
		newPersonalOSPolicySetCmd(trimmedBase, client),
	)
	return root
}

func doPersonalOSHTTP(cmd *cobra.Command, client *http.Client, method, targetURL string, payload any) error {
	return doPersonalOSHTTPWithHeaders(cmd, client, method, targetURL, payload, nil)
}

func doPersonalOSHTTPWithHeaders(cmd *cobra.Command, client *http.Client, method, targetURL string, payload any, headers map[string]string) error {
	respBytes, err := doPersonalOSHTTPRaw(cmd, client, method, targetURL, payload, headers)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(respBytes)))
	return err
}

func doPersonalOSHTTPRaw(cmd *cobra.Command, client *http.Client, method, targetURL string, payload any, headers map[string]string) ([]byte, error) {
	var bodyReader io.Reader
	if payload != nil {
		body, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(cmd.Context(), method, targetURL, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-OpenPost-Caller", "cli")
	for k, v := range headers {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			req.Header.Set(k, strings.TrimSpace(v))
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("server returned %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	return respBytes, nil
}

func idempotencyHeader(key string) map[string]string {
	if strings.TrimSpace(key) == "" {
		return nil
	}
	return map[string]string{"Idempotency-Key": strings.TrimSpace(key)}
}

func newPersonalOSUsageCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID string
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Fetch Personal Social OS workspace guardrail and Gemini usage summary",
		RunE: func(cmd *cobra.Command, _ []string) error {
			target := baseURL + "/api/v1/personal-os/summary"
			if strings.TrimSpace(workspaceID) != "" {
				target += "?workspace_id=" + url.QueryEscape(workspaceID)
			}
			return doPersonalOSHTTP(cmd, client, http.MethodGet, target, nil)
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	return cmd
}

func newPersonalOSPreflightCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, platform, caption, mediaProvenance, mediaMime, mediaFilename string
	cmd := &cobra.Command{
		Use:   "preflight",
		Short: "Run authentic-media and platform capability preflight",
		RunE: func(cmd *cobra.Command, _ []string) error {
			media := []map[string]any{}
			if mediaFilename != "" {
				media = append(media, map[string]any{
					"original_filename": mediaFilename,
					"mime_type":         mediaMime,
					"provenance":        mediaProvenance,
					"is_immutable":      true,
				})
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/preflight", map[string]any{
				"workspace_id": workspaceID,
				"platform":     platform,
				"caption":      caption,
				"media":        media,
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&platform, "platform", "", "Target platform (instagram, facebook, threads, x, linkedin)")
	cmd.Flags().StringVar(&caption, "caption", "", "Draft caption text")
	cmd.Flags().StringVar(&mediaProvenance, "media-provenance", "user_original", "Media provenance")
	cmd.Flags().StringVar(&mediaMime, "media-mime", "image/jpeg", "Media MIME type")
	cmd.Flags().StringVar(&mediaFilename, "media-filename", "", "Original media filename (omit for text-only)")
	return cmd
}

func newPersonalOSCadenceCmd(baseURL string, client *http.Client) *cobra.Command {
	var platform, timezone, rateLimitedUntil string
	var maxPerWeek, minHours int
	var hasContent bool
	cmd := &cobra.Command{
		Use:   "cadence-evaluate",
		Short: "Evaluate per-platform cadence and preferred publishing window",
		RunE: func(cmd *cobra.Command, _ []string) error {
			rule := map[string]any{
				"platform":                platform,
				"enabled":                 true,
				"max_posts_per_week":      maxPerWeek,
				"min_hours_between_posts": minHours,
				"timezone":                timezone,
			}
			if ts := strings.TrimSpace(rateLimitedUntil); ts != "" {
				if _, err := time.Parse(time.RFC3339, ts); err != nil {
					return fmt.Errorf("invalid --rate-limited-until (expected RFC3339): %w", err)
				}
				rule["rate_limited_until"] = ts
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/cadence/evaluate", map[string]any{
				"rule":                   rule,
				"has_qualifying_content": hasContent,
			})
		},
	}
	cmd.Flags().StringVar(&platform, "platform", "linkedin", "Target platform")
	cmd.Flags().IntVar(&maxPerWeek, "max-per-week", 3, "Maximum posts per week")
	cmd.Flags().IntVar(&minHours, "min-hours", 24, "Minimum hours between posts")
	cmd.Flags().StringVar(&timezone, "timezone", "Asia/Kolkata", "IANA timezone")
	cmd.Flags().BoolVar(&hasContent, "has-content", true, "Whether qualifying authentic content is ready")
	cmd.Flags().StringVar(&rateLimitedUntil, "rate-limited-until", "", "Optional RFC3339 cooldown timestamp for 429 rate-limit deferral")
	return cmd
}

func newPersonalOSProviderHealthCmd(baseURL string, client *http.Client) *cobra.Command {
	var platform, lastErrorReason string
	var enabled, paused, connected bool
	cmd := &cobra.Command{
		Use:   "provider-health",
		Short: "Check secret-redacted health across target platforms",
		RunE: func(cmd *cobra.Command, _ []string) error {
			snapshot := map[string]any{
				"platform":  platform,
				"enabled":   enabled,
				"paused":    paused,
				"connected": connected,
			}
			if reason := strings.TrimSpace(lastErrorReason); reason != "" {
				snapshot["last_error_reason"] = reason
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/providers/health", map[string]any{
				"snapshots": []map[string]any{snapshot},
			})
		},
	}
	cmd.Flags().StringVar(&platform, "platform", "instagram", "Target platform")
	cmd.Flags().BoolVar(&enabled, "enabled", true, "Whether the platform is enabled")
	cmd.Flags().BoolVar(&paused, "paused", false, "Whether the platform is paused")
	cmd.Flags().BoolVar(&connected, "connected", true, "Whether the platform account is connected")
	cmd.Flags().StringVar(&lastErrorReason, "last-error-reason", "", "Optional last error reason (redacted server-side)")
	return cmd
}

func newPersonalOSApprovalsListCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, state string
	cmd := &cobra.Command{
		Use:   "approvals-list",
		Short: "List publication approvals by workspace and optional state filter",
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := url.Values{}
			if strings.TrimSpace(workspaceID) != "" {
				q.Set("workspace_id", workspaceID)
			}
			if strings.TrimSpace(state) != "" {
				q.Set("state", state)
			}
			target := baseURL + "/api/v1/personal-os/approvals"
			if encoded := q.Encode(); encoded != "" {
				target += "?" + encoded
			}
			return doPersonalOSHTTP(cmd, client, http.MethodGet, target, nil)
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&state, "state", "", "Optional approval state filter")
	return cmd
}

func newPersonalOSPostRejectCmd(baseURL string, client *http.Client) *cobra.Command {
	var postID, workspaceID, userID, reason string
	cmd := &cobra.Command{
		Use:   "post-reject",
		Short: "Attempt publication rejection (enforces human web review guardrail; blocked from CLI)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(postID) == "" || strings.TrimSpace(reason) == "" {
				return errors.New("--post-id and --reason are required")
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/posts/"+postID+"/reject", map[string]any{
				"workspace_id": workspaceID,
				"user_id":      userID,
				"reason":       reason,
			})
		},
	}
	cmd.Flags().StringVar(&postID, "post-id", "", "Publication ID")
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&userID, "user-id", "", "Reviewer user ID")
	cmd.Flags().StringVar(&reason, "reason", "", "Rejection reason")
	return cmd
}

func newPersonalOSDeliveriesListCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, state string
	cmd := &cobra.Command{
		Use:   "deliveries-list",
		Short: "List destination deliveries by workspace and optional state filter",
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := url.Values{}
			if strings.TrimSpace(workspaceID) != "" {
				q.Set("workspace_id", workspaceID)
			}
			if strings.TrimSpace(state) != "" {
				q.Set("state", state)
			}
			target := baseURL + "/api/v1/personal-os/deliveries"
			if encoded := q.Encode(); encoded != "" {
				target += "?" + encoded
			}
			return doPersonalOSHTTP(cmd, client, http.MethodGet, target, nil)
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&state, "state", "", "Optional delivery state filter")
	return cmd
}

func newPersonalOSTemplatesCreateCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, name, body, pillar, idempotencyKey string
	cmd := &cobra.Command{
		Use:   "templates-create",
		Short: "Create or update a reusable Personal Social OS template",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(name) == "" || strings.TrimSpace(body) == "" {
				return errors.New("--workspace, --name, and --body are required")
			}
			return doPersonalOSHTTPWithHeaders(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/templates", map[string]any{
				"workspace_id": workspaceID,
				"name":         name,
				"body":         body,
				"pillar_label": pillar,
			}, idempotencyHeader(idempotencyKey))
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&name, "name", "", "Template name")
	cmd.Flags().StringVar(&body, "body", "", "Template body with {{variable}} placeholders")
	cmd.Flags().StringVar(&pillar, "pillar", "", "Optional content pillar label")
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "Optional Idempotency-Key header")
	return cmd
}

func newPersonalOSTemplateRenderCmd(baseURL string, client *http.Client) *cobra.Command {
	var name, body, platform string
	var vars, tags []string
	cmd := &cobra.Command{
		Use:   "template-render",
		Short: "Render a reusable template with strict variable validation (zero fabricated facts)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			values := map[string]string{}
			for _, kv := range vars {
				parts := strings.SplitN(kv, "=", 2)
				if len(parts) == 2 {
					values[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
				}
			}
			payload := map[string]any{
				"template": map[string]any{
					"name": name,
					"body": body,
				},
				"values":   values,
				"platform": platform,
			}
			if len(tags) > 0 {
				payload["hashtag_group"] = map[string]any{
					"platform": platform,
					"name":     "cli",
					"tags":     tags,
				}
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/templates/render", payload)
		},
	}
	cmd.Flags().StringVar(&name, "name", "custom", "Template name")
	cmd.Flags().StringVar(&body, "body", "", "Template body with {{variable}} placeholders")
	cmd.Flags().StringVar(&platform, "platform", "linkedin", "Target platform")
	cmd.Flags().StringArrayVar(&vars, "var", nil, "Variable assignment as key=value (repeatable)")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "Optional hashtag list")
	return cmd
}

func newPersonalOSHashtagsCreateCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, platform, name string
	var tags []string
	cmd := &cobra.Command{
		Use:   "hashtags-create",
		Short: "Create or update a per-platform hashtag group",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(platform) == "" || strings.TrimSpace(name) == "" {
				return errors.New("--workspace, --platform, and --name are required")
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/hashtags", map[string]any{
				"workspace_id": workspaceID,
				"platform":     platform,
				"name":         name,
				"tags":         tags,
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&platform, "platform", "linkedin", "Target platform")
	cmd.Flags().StringVar(&name, "name", "", "Hashtag group name")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "Hashtag list")
	return cmd
}

func newPersonalOSPillarsCreateCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, pillar, prompt, slotID, idempotencyKey string
	var platforms []string
	cmd := &cobra.Command{
		Use:   "pillars-create",
		Short: "Enqueue a strictly draft-only content pillar topic slot",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(pillar) == "" || strings.TrimSpace(prompt) == "" {
				return errors.New("--workspace, --pillar, and --prompt are required")
			}
			return doPersonalOSHTTPWithHeaders(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/pillars", map[string]any{
				"id":               slotID,
				"workspace_id":     workspaceID,
				"pillar_label":     pillar,
				"topic_prompt":     prompt,
				"target_platforms": platforms,
			}, idempotencyHeader(idempotencyKey))
		},
	}
	cmd.Flags().StringVar(&slotID, "id", "", "Optional slot ID")
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&pillar, "pillar", "", "Content pillar label")
	cmd.Flags().StringVar(&prompt, "prompt", "", "Draft topic prompt")
	cmd.Flags().StringSliceVar(&platforms, "platforms", []string{"linkedin"}, "Target platforms")
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "Optional Idempotency-Key header")
	return cmd
}

func newPersonalOSSlotSkipCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, slotID, reason string
	cmd := &cobra.Command{
		Use:   "slot-skip",
		Short: "Explicitly skip a draft-only content pillar topic slot",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(slotID) == "" {
				return errors.New("--workspace and --slot-id are required")
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/pillars/slots/"+slotID+"/skip", map[string]any{
				"workspace_id": workspaceID,
				"reason":       reason,
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&slotID, "slot-id", "", "Draft pillar slot ID")
	cmd.Flags().StringVar(&reason, "reason", "skipped via cli", "Skip reason")
	return cmd
}

func newPersonalOSMediaRegisterCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, sha256Hex, filename, mimeType, collection, attribution string
	var tags []string
	var favorite bool
	cmd := &cobra.Command{
		Use:   "media-register",
		Short: "Register an immutable original media asset with SHA-256 deduplication and tags",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(workspaceID) == "" || len(strings.TrimSpace(sha256Hex)) != 64 || strings.TrimSpace(filename) == "" {
				return errors.New("--workspace, 64-char --sha256, and --filename are required")
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/media/assets", map[string]any{
				"workspace_id":       workspaceID,
				"content_sha256":     sha256Hex,
				"provenance":         "user_original",
				"is_immutable":       true,
				"original_filename":  filename,
				"mime_type":          mimeType,
				"tags":               tags,
				"collection_name":    collection,
				"is_favorite":        favorite,
				"source_attribution": attribution,
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&sha256Hex, "sha256", "", "64-character SHA-256 content digest")
	cmd.Flags().StringVar(&filename, "filename", "", "Original filename")
	cmd.Flags().StringVar(&mimeType, "mime", "image/jpeg", "Media MIME type")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "Tags for reusable media library")
	cmd.Flags().StringVar(&collection, "collection", "", "Collection name")
	cmd.Flags().BoolVar(&favorite, "favorite", false, "Mark asset as favorite")
	cmd.Flags().StringVar(&attribution, "attribution", "", "Authentic source attribution")
	return cmd
}

func newPersonalOSMediaListCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, tag, collection string
	var favoriteOnly bool
	cmd := &cobra.Command{
		Use:   "media-list",
		Short: "List reusable immutable media library assets",
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := url.Values{}
			if strings.TrimSpace(workspaceID) != "" {
				q.Set("workspace_id", workspaceID)
			}
			if strings.TrimSpace(tag) != "" {
				q.Set("tag", tag)
			}
			if strings.TrimSpace(collection) != "" {
				q.Set("collection", collection)
			}
			if favoriteOnly {
				q.Set("favorite_only", "true")
			}
			target := baseURL + "/api/v1/personal-os/media/assets"
			if encoded := q.Encode(); encoded != "" {
				target += "?" + encoded
			}
			return doPersonalOSHTTP(cmd, client, http.MethodGet, target, nil)
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&tag, "tag", "", "Filter by tag")
	cmd.Flags().StringVar(&collection, "collection", "", "Filter by collection")
	cmd.Flags().BoolVar(&favoriteOnly, "favorite-only", false, "Only list favorite assets")
	return cmd
}

func newPersonalOSNotifyTestCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, title, body string
	var urgent bool
	cmd := &cobra.Command{
		Use:   "notify-test",
		Short: "Run a dry-run notification dispatch verifying secret redaction and quiet hours",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(workspaceID) == "" {
				return errors.New("--workspace is required")
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/notifications/test-dispatch", map[string]any{
				"workspace_id": workspaceID,
				"title":        title,
				"body":         body,
				"urgent":       urgent,
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&title, "title", "Personal Social OS dry-run check", "Test notification title")
	cmd.Flags().StringVar(&body, "body", "Dry-run notification body", "Test notification body")
	cmd.Flags().BoolVar(&urgent, "urgent", false, "Bypass quiet hours for urgent alerts")
	return cmd
}

func newPersonalOSAnalyticsIngestCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, publicationID, platform, externalPostID, source string
	var impressions, likes, comments, shares int64
	cmd := &cobra.Command{
		Use:   "analytics-ingest",
		Short: "Ingest an official_api analytics snapshot (rejects scraped sources)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(platform) == "" || strings.TrimSpace(externalPostID) == "" {
				return errors.New("--workspace, --platform, and --external-post-id are required")
			}
			if strings.TrimSpace(source) != "official_api" {
				return fmt.Errorf("source %q rejected: only official_api analytics are permitted", source)
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/analytics/ingest", map[string]any{
				"workspace_id":     workspaceID,
				"publication_id":   publicationID,
				"platform":         platform,
				"external_post_id": externalPostID,
				"source":           source,
				"impressions":      impressions,
				"likes":            likes,
				"comments":         comments,
				"shares":           shares,
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&publicationID, "publication-id", "", "Publication ID")
	cmd.Flags().StringVar(&platform, "platform", "linkedin", "Target platform")
	cmd.Flags().StringVar(&externalPostID, "external-post-id", "", "Official platform post ID")
	cmd.Flags().StringVar(&source, "source", "official_api", "Analytics source (must be official_api)")
	cmd.Flags().Int64Var(&impressions, "impressions", 0, "Official impressions count")
	cmd.Flags().Int64Var(&likes, "likes", 0, "Official likes count")
	cmd.Flags().Int64Var(&comments, "comments", 0, "Official comments count")
	cmd.Flags().Int64Var(&shares, "shares", 0, "Official shares count")
	return cmd
}

func newPersonalOSAutopilotGrantCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, platform, reason string
	var categories []string
	var enabled bool
	var maxDay, maxWeek int
	cmd := &cobra.Command{
		Use:   "autopilot-grant",
		Short: "Attempt bounded autopilot grant update (human web caller required; blocked from CLI)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(platform) == "" {
				return errors.New("--workspace and --platform are required")
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/autopilot/grants", map[string]any{
				"workspace_id":       workspaceID,
				"platform":           platform,
				"enabled":            enabled,
				"allowed_categories": categories,
				"max_auto_per_day":   maxDay,
				"max_auto_per_week":  maxWeek,
				"reason":             reason,
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&platform, "platform", "linkedin", "Target platform")
	cmd.Flags().BoolVar(&enabled, "enabled", false, "Enable opt-in bounded autopilot")
	cmd.Flags().StringSliceVar(&categories, "categories", nil, "Allowed pillar categories")
	cmd.Flags().IntVar(&maxDay, "max-per-day", 1, "Maximum autonomous posts per day")
	cmd.Flags().IntVar(&maxWeek, "max-per-week", 3, "Maximum autonomous posts per week")
	cmd.Flags().StringVar(&reason, "reason", "cli grant request", "Grant reason")
	return cmd
}

func newPersonalOSAutopilotAuditCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, platform string
	cmd := &cobra.Command{
		Use:   "autopilot-audit",
		Short: "List immutable bounded autopilot audit log entries",
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := url.Values{}
			if strings.TrimSpace(workspaceID) != "" {
				q.Set("workspace_id", workspaceID)
			}
			if strings.TrimSpace(platform) != "" {
				q.Set("platform", platform)
			}
			target := baseURL + "/api/v1/personal-os/autopilot/audit"
			if encoded := q.Encode(); encoded != "" {
				target += "?" + encoded
			}
			return doPersonalOSHTTP(cmd, client, http.MethodGet, target, nil)
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&platform, "platform", "", "Optional platform filter")
	return cmd
}

func newPersonalOSSandboxDryRunCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, publicationID, platform, caption, approvalState, mediaFilename, idempotencyKey string
	cmd := &cobra.Command{
		Use:   "sandbox-dry-run",
		Short: "Run full preflight -> approval -> cadence -> SandboxDispatcher dry-run (0 external network calls)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(platform) == "" {
				return errors.New("--platform is required")
			}
			media := []map[string]any{}
			if strings.TrimSpace(mediaFilename) != "" {
				media = append(media, map[string]any{
					"original_filename": mediaFilename,
					"mime_type":         "image/jpeg",
					"provenance":        "user_original",
					"is_immutable":      true,
				})
			}
			return doPersonalOSHTTPWithHeaders(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/sandbox/publish-dry-run", map[string]any{
				"workspace_id":   workspaceID,
				"publication_id": publicationID,
				"platform":       platform,
				"caption":        caption,
				"approval_state": approvalState,
				"media":          media,
			}, idempotencyHeader(idempotencyKey))
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "ws-sandbox", "Workspace ID")
	cmd.Flags().StringVar(&publicationID, "publication-id", "pub-sandbox-1", "Publication ID")
	cmd.Flags().StringVar(&platform, "platform", "linkedin", "Target platform")
	cmd.Flags().StringVar(&caption, "caption", "Sandbox dry-run update", "Draft caption")
	cmd.Flags().StringVar(&approvalState, "approval-state", "pending_approval", "Approval state (pending_approval or approved)")
	cmd.Flags().StringVar(&mediaFilename, "media-filename", "", "Optional original media filename")
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "Optional Idempotency-Key header")
	return cmd
}

func newPersonalOSRetryConfirmedCmd(baseURL string, client *http.Client) *cobra.Command {
	var deliveryID, inspectedState string
	cmd := &cobra.Command{
		Use:   "retry-confirmed",
		Short: "Request safe retry for an inspected failed_confirmed destination delivery",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(deliveryID) == "" {
				return errors.New("--delivery-id is required")
			}
			if strings.TrimSpace(inspectedState) == "" {
				return errors.New("--inspected-state is required before requesting retry")
			}
			if inspectedState == "uncertain_timeout" {
				return errors.New("uncertain_timeout cannot be retried via CLI; human reconciliation is required")
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/deliveries/"+deliveryID+"/retry-failed", map[string]any{
				"inspected_state": inspectedState,
			})
		},
	}
	cmd.Flags().StringVar(&deliveryID, "delivery-id", "", "Destination delivery ID")
	cmd.Flags().StringVar(&inspectedState, "inspected-state", "", "Previously inspected delivery state")
	return cmd
}

func newPersonalOSRevokeAutopilotCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, platform, reason string
	cmd := &cobra.Command{
		Use:   "revoke-autopilot",
		Short: "Immediately revoke opt-in bounded autopilot for a platform",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/autopilot/revoke", map[string]any{
				"workspace_id": workspaceID,
				"platform":     platform,
				"reason":       reason,
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&platform, "platform", "", "Target platform")
	cmd.Flags().StringVar(&reason, "reason", "manual cli revocation", "Revocation reason")
	return cmd
}

func newPersonalOSCadenceListCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID string
	cmd := &cobra.Command{
		Use:   "cadence-list",
		Short: "List persisted per-platform cadence caps and preferred posting windows",
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := url.Values{}
			if strings.TrimSpace(workspaceID) != "" {
				q.Set("workspace_id", workspaceID)
			}
			target := baseURL + "/api/v1/personal-os/cadence/rules"
			if encoded := q.Encode(); encoded != "" {
				target += "?" + encoded
			}
			return doPersonalOSHTTP(cmd, client, http.MethodGet, target, nil)
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	return cmd
}

func newPersonalOSCadenceSetCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, platform, timezone, rateLimitedUntil, idempotencyKey string
	var enabled bool
	var maxPerWeek, minHours, startHour, endHour int
	cmd := &cobra.Command{
		Use:   "cadence-set",
		Short: "Persist per-platform weekly cadence cap and preferred posting window",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(platform) == "" {
				return errors.New("--workspace and --platform are required")
			}
			payload := map[string]any{
				"workspace_id":            workspaceID,
				"platform":                platform,
				"enabled":                 enabled,
				"max_posts_per_week":      maxPerWeek,
				"min_hours_between_posts": minHours,
				"preferred_start_hour":    startHour,
				"preferred_end_hour":      endHour,
				"timezone":                timezone,
			}
			if ts := strings.TrimSpace(rateLimitedUntil); ts != "" {
				if _, err := time.Parse(time.RFC3339, ts); err != nil {
					return fmt.Errorf("invalid --rate-limited-until (expected RFC3339): %w", err)
				}
				payload["rate_limited_until"] = ts
			}
			return doPersonalOSHTTPWithHeaders(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/cadence/rules", payload, idempotencyHeader(idempotencyKey))
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&platform, "platform", "linkedin", "Target platform")
	cmd.Flags().BoolVar(&enabled, "enabled", true, "Enable cadence rule")
	cmd.Flags().IntVar(&maxPerWeek, "max-per-week", 3, "Maximum posts per week")
	cmd.Flags().IntVar(&minHours, "min-hours", 18, "Minimum hours between posts")
	cmd.Flags().IntVar(&startHour, "start-hour", 9, "Preferred window start hour (0-23)")
	cmd.Flags().IntVar(&endHour, "end-hour", 21, "Preferred window end hour (0-23)")
	cmd.Flags().StringVar(&timezone, "timezone", "Asia/Kolkata", "IANA timezone")
	cmd.Flags().StringVar(&rateLimitedUntil, "rate-limited-until", "", "Optional RFC3339 cooldown timestamp for 429 rate-limit deferral")
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "Optional Idempotency-Key header")
	return cmd
}

func newPersonalOSAIVariantsCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, publicationID, title, notes, idempotencyKey string
	var platforms []string
	var hasAuthenticMedia bool
	cmd := &cobra.Command{
		Use:   "ai-variants",
		Short: "Draft text-only per-platform captions via the configured AI provider with deterministic fallback",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(title) == "" && strings.TrimSpace(notes) == "" {
				return errors.New("at least one of --title or --notes is required")
			}
			payload := map[string]any{
				"workspace_id":        workspaceID,
				"source_title":        title,
				"source_notes":        notes,
				"platforms":           platforms,
				"has_authentic_media": hasAuthenticMedia,
			}
			if strings.TrimSpace(publicationID) != "" {
				payload["publication_id"] = strings.TrimSpace(publicationID)
			}
			return doPersonalOSHTTPWithHeaders(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/ai/variants", payload, idempotencyHeader(idempotencyKey))
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&publicationID, "publication-id", "", "Optional publication ID")
	cmd.Flags().StringVar(&title, "title", "", "Authentic source title")
	cmd.Flags().StringVar(&notes, "notes", "", "Authentic source notes")
	cmd.Flags().StringSliceVar(&platforms, "platforms", []string{"linkedin"}, "Target platforms")
	cmd.Flags().BoolVar(&hasAuthenticMedia, "has-authentic-media", false, "Whether authentic media is attached")
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "Optional Idempotency-Key header")
	return cmd
}

func newPersonalOSMediaOrganizeCmd(baseURL string, client *http.Client) *cobra.Command {
	var assetID, workspaceID, collection, attribution string
	var tags []string
	var favorite bool
	cmd := &cobra.Command{
		Use:   "media-organize",
		Short: "Update reusable Media Library tags, collection, favorite flag, and source attribution",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(assetID) == "" || strings.TrimSpace(workspaceID) == "" {
				return errors.New("--id and --workspace are required")
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPatch, baseURL+"/api/v1/personal-os/media/assets/"+url.PathEscape(strings.TrimSpace(assetID))+"/organize", map[string]any{
				"workspace_id":       workspaceID,
				"tags":               tags,
				"collection_name":    collection,
				"is_favorite":        favorite,
				"source_attribution": attribution,
			})
		},
	}
	cmd.Flags().StringVar(&assetID, "id", "", "Media asset ID")
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringSliceVar(&tags, "tags", nil, "Normalized tags for the reusable media library")
	cmd.Flags().StringVar(&collection, "collection", "", "Collection name")
	cmd.Flags().BoolVar(&favorite, "favorite", false, "Mark asset as favorite")
	cmd.Flags().StringVar(&attribution, "attribution", "", "Authentic source attribution")
	return cmd
}

func newPersonalOSAnalyticsMetricsCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, platform string
	cmd := &cobra.Command{
		Use:   "analytics-metrics",
		Short: "List official_api analytics metrics and per-platform summaries",
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := url.Values{}
			if strings.TrimSpace(workspaceID) != "" {
				q.Set("workspace_id", workspaceID)
			}
			if strings.TrimSpace(platform) != "" {
				q.Set("platform", platform)
			}
			target := baseURL + "/api/v1/personal-os/analytics/metrics"
			if encoded := q.Encode(); encoded != "" {
				target += "?" + encoded
			}
			return doPersonalOSHTTP(cmd, client, http.MethodGet, target, nil)
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&platform, "platform", "", "Optional platform filter")
	return cmd
}

func newPersonalOSRecommendationsCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, platform string
	var minSample int
	cmd := &cobra.Command{
		Use:   "recommendations",
		Short: "Fetch official_api metrics and compute deterministic platform recommendations in one command",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(platform) == "" {
				return errors.New("--platform is required")
			}
			q := url.Values{}
			if strings.TrimSpace(workspaceID) != "" {
				q.Set("workspace_id", workspaceID)
			}
			q.Set("platform", platform)
			metricsURL := baseURL + "/api/v1/personal-os/analytics/metrics?" + q.Encode()
			rawMetrics, err := doPersonalOSHTTPRaw(cmd, client, http.MethodGet, metricsURL, nil, nil)
			if err != nil {
				return err
			}
			var parsed struct {
				Metrics []map[string]any `json:"metrics"`
			}
			_ = json.Unmarshal(rawMetrics, &parsed)
			pillarMetrics := make([]map[string]any, 0, len(parsed.Metrics))
			for _, snap := range parsed.Metrics {
				pillarMetrics = append(pillarMetrics, map[string]any{
					"pillar_label": "general",
					"snapshot":     snap,
				})
			}
			payload := map[string]any{
				"workspace_id": workspaceID,
				"platform":     platform,
				"metrics":      pillarMetrics,
			}
			if minSample > 0 {
				payload["min_sample"] = minSample
			}
			return doPersonalOSHTTP(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/recommendations", payload)
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().StringVar(&platform, "platform", "linkedin", "Target platform")
	cmd.Flags().IntVar(&minSample, "min-sample", 0, "Optional minimum sample threshold")
	return cmd
}


func newPersonalOSPolicyGetCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID string
	cmd := &cobra.Command{
		Use:   "policy-get",
		Short: "Fetch persisted Personal Social OS workspace policy and pause controls",
		RunE: func(cmd *cobra.Command, _ []string) error {
			target := baseURL + "/api/v1/personal-os/policy"
			if strings.TrimSpace(workspaceID) != "" {
				target += "?workspace_id=" + url.QueryEscape(workspaceID)
			}
			return doPersonalOSHTTP(cmd, client, http.MethodGet, target, nil)
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	return cmd
}

func newPersonalOSPolicySetCmd(baseURL string, client *http.Client) *cobra.Command {
	var workspaceID, pausedPlatformsRaw, idempotencyKey string
	var workspacePaused, humanApprovalRequired, allowSyntheticMedia bool
	cmd := &cobra.Command{
		Use:   "policy-set",
		Short: "Attempt to update workspace policy (human-only; CLI callers receive 403 Forbidden)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(workspaceID) == "" {
				return errors.New("--workspace is required")
			}
			payload := map[string]any{
				"workspace_id": workspaceID,
			}
			if cmd.Flags().Changed("workspace-paused") {
				payload["workspace_paused"] = workspacePaused
			}
			if cmd.Flags().Changed("human-approval-required") {
				payload["human_approval_required"] = humanApprovalRequired
			}
			if cmd.Flags().Changed("allow-synthetic-media") {
				payload["allow_synthetic_media"] = allowSyntheticMedia
			}
			if cmd.Flags().Changed("paused-platforms") {
				paused := make([]string, 0)
				for _, p := range strings.Split(pausedPlatformsRaw, ",") {
					if norm := strings.ToLower(strings.TrimSpace(p)); norm != "" {
						paused = append(paused, norm)
					}
				}
				payload["paused_platforms"] = paused
			}
			var headers map[string]string
			if strings.TrimSpace(idempotencyKey) != "" {
				headers = map[string]string{"Idempotency-Key": strings.TrimSpace(idempotencyKey)}
			}
			return doPersonalOSHTTPWithHeaders(cmd, client, http.MethodPost, baseURL+"/api/v1/personal-os/policy", payload, headers)
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace ID")
	cmd.Flags().BoolVar(&workspacePaused, "workspace-paused", false, "Pause all publishing in workspace")
	cmd.Flags().StringVar(&pausedPlatformsRaw, "paused-platforms", "", "Comma-separated paused platforms (e.g. x,instagram)")
	cmd.Flags().BoolVar(&humanApprovalRequired, "human-approval-required", true, "Require explicit human approval before live dispatch")
	cmd.Flags().BoolVar(&allowSyntheticMedia, "allow-synthetic-media", false, "Allow synthetic AI media")
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "Optional Idempotency-Key header")
	return cmd
}
