package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/ai"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/personalos"
)

type stubAccountDirectory struct {
	connected map[string]bool
}

func (s stubAccountDirectory) IsConnected(workspaceID, accountID, platform string) bool {
	return s.connected[workspaceID+"|"+accountID+"|"+platform]
}

type failingSQLExecutor struct {
	err error
}

func (f failingSQLExecutor) ExecContext(_ context.Context, _ string, _ ...any) (sql.Result, error) {
	return nil, f.err
}

func (f failingSQLExecutor) QueryRowContext(_ context.Context, _ string, _ ...any) *sql.Row {
	return nil
}

type handlerSummaryDriver struct{}
type handlerSummaryConn struct{}
type handlerSummaryRows struct {
	done bool
}

func (handlerSummaryDriver) Open(_ string) (driver.Conn, error) { return handlerSummaryConn{}, nil }
func (handlerSummaryConn) Prepare(_ string) (driver.Stmt, error) {
	return nil, driver.ErrSkip
}
func (handlerSummaryConn) Close() error              { return nil }
func (handlerSummaryConn) Begin() (driver.Tx, error) { return nil, driver.ErrSkip }
type emptyPolicyRows struct{}

func (emptyPolicyRows) Columns() []string {
	return []string{"workspace_id", "human_approval_required", "allow_synthetic_media", "workspace_paused", "paused_platforms"}
}
func (emptyPolicyRows) Close() error              { return nil }
func (emptyPolicyRows) Next([]driver.Value) error { return io.EOF }

func (handlerSummaryConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "personal_os_workspace_policies") {
		return emptyPolicyRows{}, nil
	}
	return &handlerSummaryRows{}, nil
}
func (r *handlerSummaryRows) Columns() []string {
	return []string{
		"pending_approvals",
		"uncertain_timeouts",
		"active_autopilot_count",
		"gemini_total_calls",
		"gemini_total_tokens",
		"gemini_total_cost_usd",
	}
}
func (r *handlerSummaryRows) Close() error { return nil }
func (r *handlerSummaryRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	copy(dest, []driver.Value{int64(2), int64(1), int64(0), int64(5), int64(1800), float64(0.0042)})
	r.done = true
	return nil
}

func assertJSONBodyEqual(t *testing.T, label string, first, second any) {
	t.Helper()
	b1, err1 := json.Marshal(first)
	b2, err2 := json.Marshal(second)
	if err1 != nil || err2 != nil {
		t.Fatalf("%s: marshal replay comparison failed: err1=%v err2=%v", label, err1, err2)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("%s: replay body mismatch:\nwant: %s\ngot:  %s", label, string(b1), string(b2))
	}
}

func TestPersonalOSHandler_RegisterRoutesAndAuthBoundary(t *testing.T) {
	h := NewPersonalOSHandler(nil, nil)
	api := newPersonalOSEchoTestAPIWithAuth(t, h, true)

	expectedPostPaths := []string{
		"/personal-os/preflight",
		"/personal-os/cadence/evaluate",
		"/personal-os/providers/health",
		"/personal-os/ai/variants",
		"/personal-os/posts/{id}/approve",
		"/personal-os/posts/{id}/reject",
		"/personal-os/deliveries/{id}/reconcile",
		"/personal-os/deliveries/{id}/retry-failed",
		"/personal-os/templates",
		"/personal-os/templates/render",
		"/personal-os/hashtags",
		"/personal-os/pillars",
		"/personal-os/pillars/slots/{id}/skip",
		"/personal-os/media/assets",
		"/personal-os/notifications/config",
		"/personal-os/notifications/test-dispatch",
		"/personal-os/analytics/ingest",
		"/personal-os/recommendations",
		"/personal-os/autopilot/grants",
		"/personal-os/autopilot/revoke",
		"/personal-os/sandbox/publish-dry-run",
	}
	spec := api.OpenAPI()
	for _, p := range expectedPostPaths {
		item, ok := spec.Paths[p]
		if !ok || item == nil || item.Post == nil {
			t.Fatalf("expected POST route %s to be registered in OpenAPI", p)
		}
		if len(item.Post.Tags) == 0 || item.Post.Tags[0] != "PersonalSocialOS" {
			t.Fatalf("expected PersonalSocialOS tag on %s, got %v", p, item.Post.Tags)
		}
	}
	expectedGetPaths := []string{
		"/personal-os/summary",
		"/personal-os/approvals",
		"/personal-os/deliveries",
		"/personal-os/media/assets",
		"/personal-os/notifications/config",
		"/personal-os/analytics/metrics",
		"/personal-os/autopilot/grants",
		"/personal-os/autopilot/audit",
	}
	for _, p := range expectedGetPaths {
		item, ok := spec.Paths[p]
		if !ok || item == nil || item.Get == nil {
			t.Fatalf("expected GET route %s to be registered in OpenAPI", p)
		}
	}
	if item := spec.Paths["/personal-os/media/assets/{id}/organize"]; item == nil || item.Patch == nil {
		t.Fatal("expected PATCH /api/v1/personal-os/media/assets/{id}/organize to be registered in OpenAPI")
	}

	resp := api.Post("/api/v1/personal-os/preflight", map[string]any{
		"workspace_id": "ws-1",
		"platform":     "instagram",
		"caption":      "no media",
		"media":        []any{},
	})
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for unauthenticated preflight request, got %d (body=%s)", resp.Code, resp.Body.String())
	}
}

func TestPersonalOSHandler_AutopilotGrantsAuditAndSandboxDryRun(t *testing.T) {
	h := NewPersonalOSHandler(nil, nil)
	ctx := context.Background()

	// 1. Default grants are strictly off across all 5 platforms
	defGrants, err := h.handleListAutopilotGrants(ctx, &ListAutopilotGrantsInput{WorkspaceID: "ws-s18"})
	if err != nil || defGrants.Body.Total != 5 {
		t.Fatalf("expected 5 default autopilot grants, got %+v err=%v", defGrants, err)
	}
	for _, g := range defGrants.Body.Grants {
		if g.Enabled {
			t.Fatalf("expected autopilot grant for %s to be strictly disabled by default", g.Platform)
		}
	}

	// 2. MCP and CLI callers are blocked from creating/modifying autopilot grants
	mcpGrant := &UpsertAutopilotGrantInput{CallerHeader: "mcp_agent"}
	mcpGrant.Body.WorkspaceID = "ws-s18"
	mcpGrant.Body.Platform = "linkedin"
	mcpGrant.Body.Enabled = true
	mcpGrant.Body.AllowedCategories = []string{"build-in-public"}
	mcpGrant.Body.MaxAutoPerDay = 1
	mcpGrant.Body.MaxAutoPerWeek = 3
	if _, err := h.handleUpsertAutopilotGrant(ctx, mcpGrant); err == nil {
		t.Fatal("expected MCP autopilot grant modification to be blocked")
	}

	cliGrant := &UpsertAutopilotGrantInput{CallerHeader: "cli"}
	cliGrant.Body = mcpGrant.Body
	if _, err := h.handleUpsertAutopilotGrant(ctx, cliGrant); err == nil {
		t.Fatal("expected CLI autopilot grant modification to be blocked")
	}

	// 3. Human web caller can enable bounded autopilot; audit log records entry; revoke clears it
	humanGrant := &UpsertAutopilotGrantInput{CallerHeader: "human_web"}
	humanGrant.Body = mcpGrant.Body
	humanGrant.Body.Reason = "opt-in bounded linkedin build notes"
	grantOut, err := h.handleUpsertAutopilotGrant(ctx, humanGrant)
	if err != nil || !grantOut.Body.Enabled || grantOut.Body.MaxAutoPerDay != 1 {
		t.Fatalf("expected human autopilot grant to succeed, got out=%+v err=%v", grantOut, err)
	}

	auditOut, err := h.handleListAutopilotAudit(ctx, &ListAutopilotAuditInput{WorkspaceID: "ws-s18", Platform: "linkedin"})
	if err != nil || auditOut.Body.Total != 1 || !auditOut.Body.Entries[0].Allowed {
		t.Fatalf("expected 1 allowed audit entry, got %+v err=%v", auditOut, err)
	}

	// Revoke appends a second audit entry and disables the grant
	revIn := &RevokeAutopilotInput{}
	revIn.Body.WorkspaceID = "ws-s18"
	revIn.Body.Platform = "linkedin"
	revIn.Body.Reason = "instant kill switch"
	if _, err := h.handleRevokeAutopilot(ctx, revIn); err != nil {
		t.Fatalf("revoke failed: %v", err)
	}
	auditAfter, err := h.handleListAutopilotAudit(ctx, &ListAutopilotAuditInput{WorkspaceID: "ws-s18", Platform: "linkedin"})
	if err != nil || auditAfter.Body.Total != 2 || auditAfter.Body.Entries[0].Allowed {
		t.Fatalf("expected revocation audit entry first, got %+v err=%v", auditAfter, err)
	}

	// 4. Sandbox publish dry-run blocks when pending_approval (0 external network calls)
	dryBlocked := &SandboxPublishDryRunInput{}
	dryBlocked.Body.WorkspaceID = "ws-s18"
	dryBlocked.Body.PublicationID = "pub-dry-1"
	dryBlocked.Body.Platform = "x"
	dryBlocked.Body.Caption = "Authentic short update"
	dryBlocked.Body.ApprovalState = "pending_approval"
	dryBlocked.Body.NotifyBody = "Dry-run with Bearer secret_token_999"
	blockedOut, err := h.handleSandboxPublishDryRun(ctx, dryBlocked)
	if err != nil || !blockedOut.Body.SandboxMode || blockedOut.Body.ExternalNetworkCalls != 0 || blockedOut.Body.Dispatched || blockedOut.Body.ApprovalAllowed {
		t.Fatalf("expected pending_approval dry-run to block dispatch with 0 external calls, got %+v err=%v", blockedOut, err)
	}
	if strings.Contains(blockedOut.Body.NotificationPreview.RedactedBody, "secret_token_999") {
		t.Fatalf("secret leaked in sandbox notification preview: %+v", blockedOut.Body.NotificationPreview)
	}

	// 5. Sandbox publish dry-run dispatches locally when approved + valid preflight + open cadence
	dryOK := &SandboxPublishDryRunInput{}
	dryOK.Body.WorkspaceID = "ws-s18"
	dryOK.Body.PublicationID = "pub-dry-2"
	dryOK.Body.Platform = "linkedin"
	dryOK.Body.Caption = "Verified personal engineering update."
	dryOK.Body.ApprovalState = "approved"
	okOut, err := h.handleSandboxPublishDryRun(ctx, dryOK)
	if err != nil || !okOut.Body.SandboxMode || okOut.Body.ExternalNetworkCalls != 0 || !okOut.Body.Dispatched || !strings.HasPrefix(okOut.Body.ExternalPostID, "sandbox_linkedin_") {
		t.Fatalf("expected approved sandbox dry-run to dispatch locally, got %+v err=%v", okOut, err)
	}
}

func TestPersonalOSHandler_LiveWorkflowLoopApprovalsDeliveriesAndAnalytics(t *testing.T) {
	h := NewPersonalOSHandler(nil, nil)
	ctx := context.Background()

	mcpReject := &RejectPostInput{ID: "pub-99", CallerHeader: "mcp_agent"}
	mcpReject.Body.WorkspaceID = "ws-loop"
	mcpReject.Body.UserID = "bot"
	mcpReject.Body.Reason = "auto reject"
	if _, err := h.handleRejectPost(ctx, mcpReject); err == nil {
		t.Fatal("expected MCP post rejection to be blocked")
	}

	humanReject := &RejectPostInput{ID: "pub-99", CallerHeader: "human_web"}
	humanReject.Body.WorkspaceID = "ws-loop"
	humanReject.Body.UserID = "user-mandeep"
	humanReject.Body.Reason = "needs stronger personal story"
	rejOut, err := h.handleRejectPost(ctx, humanReject)
	if err != nil || rejOut.Body.State != personalos.ApprovalRejected {
		t.Fatalf("expected human rejection to succeed, got out=%+v err=%v", rejOut, err)
	}

	humanApprove := &ApprovePostInput{ID: "pub-100", CallerHeader: "human_web"}
	humanApprove.Body.WorkspaceID = "ws-loop"
	humanApprove.Body.UserID = "user-mandeep"
	humanApprove.Body.Reason = "ready"
	if _, err := h.handleApprovePost(ctx, humanApprove); err != nil {
		t.Fatalf("human approve failed: %v", err)
	}

	allApps, err := h.handleListApprovals(ctx, &ListApprovalsInput{WorkspaceID: "ws-loop"})
	if err != nil || allApps.Body.Total != 2 {
		t.Fatalf("expected 2 approvals, got %+v err=%v", allApps, err)
	}

	badSnap := &IngestAnalyticsInput{}
	badSnap.Body.WorkspaceID = "ws-loop"
	badSnap.Body.PublicationID = "pub-100"
	badSnap.Body.Platform = "linkedin"
	badSnap.Body.ExternalPostID = "li-1"
	badSnap.Body.Source = "html_scraper"
	if _, err := h.handleIngestAnalytics(ctx, badSnap); err == nil {
		t.Fatal("expected scraped analytics source to be rejected")
	}

	for i, extID := range []string{"li-1", "li-2", "li-3"} {
		ts := time.Date(2026, 12, 10+i, 9, 0, 0, 0, time.UTC)
		goodSnap := &IngestAnalyticsInput{}
		goodSnap.Body.WorkspaceID = "ws-loop"
		goodSnap.Body.PublicationID = "pub-100"
		goodSnap.Body.Platform = "linkedin"
		goodSnap.Body.ExternalPostID = extID
		goodSnap.Body.Source = personalos.AnalyticsSourceOfficialAPI
		goodSnap.Body.Impressions = 1000
		goodSnap.Body.Likes = 50
		goodSnap.Body.Comments = 10
		goodSnap.Body.Shares = 5
		goodSnap.Body.CollectedAt = &ts
		if _, err := h.handleIngestAnalytics(ctx, goodSnap); err != nil {
			t.Fatalf("expected official_api ingest %s to succeed, got %v", extID, err)
		}
	}

	recReq := &RecommendationsInput{}
	recReq.Body.WorkspaceID = "ws-loop"
	recReq.Body.Platform = "linkedin"
	recReq.Body.MinSample = 3
	recRes, err := h.handleRecommendations(ctx, recReq)
	if err != nil || recRes.Body.InsufficientData || recRes.Body.SampleSize != 3 {
		t.Fatalf("expected recommendations fallback to use 3 stored metrics, got %+v err=%v", recRes, err)
	}
}

func TestPersonalOSHandler_SummaryRepoAndErrorPropagation(t *testing.T) {
	ctx := context.Background()

	const drvName = "personal_os_handler_summary_driver"
	sql.Register(drvName, handlerSummaryDriver{})
	db, err := sql.Open(drvName, "")
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}
	defer db.Close()

	okCoord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	okCoord.Repo = personalos.NewRepository(db)
	okHandler := NewPersonalOSHandler(nil, okCoord)

	sumOut, err := okHandler.handleSummary(ctx, &SummaryInput{WorkspaceID: "ws-db-1"})
	if err != nil {
		t.Fatalf("handleSummary with Repo failed: %v", err)
	}
	if sumOut.Body.PendingApprovals != 2 || sumOut.Body.UncertainTimeouts != 1 || sumOut.Body.ActiveAutopilotCount != 0 ||
		sumOut.Body.GeminiTotalCalls != 5 || sumOut.Body.GeminiTotalTokens != 1800 || sumOut.Body.GeminiTotalCostUSD != 0.0042 {
		t.Fatalf("unexpected persisted summary counts: %+v", sumOut.Body)
	}

	failCoord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	failCoord.Repo = personalos.NewRepository(failingSQLExecutor{err: errors.New("db write failed")})
	failCoord.AI = &ai.GeminiClient{APIKey: "", Model: ai.DefaultGeminiModel, DeterministicFallback: true}
	failHandler := NewPersonalOSHandler(nil, failCoord)

	if _, err := failHandler.handleSummary(ctx, &SummaryInput{WorkspaceID: "ws-fail"}); err == nil {
		t.Fatal("expected handleSummary to propagate Repo error")
	}
	if _, err := failHandler.handleListAutopilotGrants(ctx, &ListAutopilotGrantsInput{WorkspaceID: "ws-fail"}); err == nil {
		t.Fatal("expected handleListAutopilotGrants to propagate Repo error")
	}
	if _, err := failHandler.handleListAutopilotAudit(ctx, &ListAutopilotAuditInput{WorkspaceID: "ws-fail"}); err == nil {
		t.Fatal("expected handleListAutopilotAudit to propagate Repo error")
	}

	grantFail := &UpsertAutopilotGrantInput{CallerHeader: "human_web"}
	grantFail.Body.WorkspaceID = "ws-fail"
	grantFail.Body.Platform = "linkedin"
	grantFail.Body.Enabled = true
	grantFail.Body.AllowedCategories = []string{"notes"}
	grantFail.Body.MaxAutoPerDay = 1
	grantFail.Body.MaxAutoPerWeek = 2
	if _, err := failHandler.handleUpsertAutopilotGrant(ctx, grantFail); err == nil {
		t.Fatal("expected handleUpsertAutopilotGrant to propagate Repo error")
	}
}

func TestPersonalOSMCP_ToolsCatalogAndGuardrails(t *testing.T) {
	specs := PersonalOSMCPTools()
	if len(specs) != 10 {
		t.Fatalf("expected 10 PersonalOS MCP tools, got %d", len(specs))
	}

	expectedNames := map[string]bool{
		"personal_os.preflight":                true,
		"personal_os.inspect_status":           true,
		"personal_os.submit_draft":             true,
		"personal_os.evaluate_cadence":         true,
		"personal_os.retry_confirmed_failure":  true,
		"personal_os.list_approvals":           true,
		"personal_os.list_deliveries":          true,
		"personal_os.list_media_assets":        true,
		"personal_os.official_recommendations": true,
		"personal_os.sandbox_dry_run":          true,
	}
	for _, s := range specs {
		if !expectedNames[s.Name] {
			t.Fatalf("unexpected MCP tool in catalog: %s", s.Name)
		}
		if isBlockedPersonalOSMCPTool(s.Name) {
			t.Fatalf("catalog must never expose blocked human-only tool: %s", s.Name)
		}
	}

	mcp := &MCPHandler{}

	// Blocked human-only MCP tool attempts must fail with -32602.
	for _, blocked := range []string{
		"personal_os.post_approve",
		"personal_os.post_reject",
		"personal_os.reconcile_delivery",
		"personal_os.autopilot_grant",
	} {
		raw, _ := json.Marshal(map[string]any{"name": blocked, "arguments": map[string]any{}})
		_, handled, mcpErr := mcp.tryCallPersonalOSMCPTool(raw)
		if !handled || mcpErr == nil || mcpErr.Code != -32602 {
			t.Fatalf("expected %s to be blocked with -32602, got handled=%v err=%+v", blocked, handled, mcpErr)
		}
	}

	// Read-only & sandbox MCP tools must succeed.
	readOnlyCalls := []map[string]any{
		{"name": "personal_os.list_approvals", "arguments": map[string]any{"workspace_id": "ws-mcp"}},
		{"name": "personal_os.list_deliveries", "arguments": map[string]any{"workspace_id": "ws-mcp"}},
		{"name": "personal_os.list_media_assets", "arguments": map[string]any{"workspace_id": "ws-mcp", "favorite_only": true}},
		{"name": "personal_os.official_recommendations", "arguments": map[string]any{"platform": "linkedin", "min_sample": 3}},
	}
	for _, payload := range readOnlyCalls {
		raw, _ := json.Marshal(payload)
		res, handled, mcpErr := mcp.tryCallPersonalOSMCPTool(raw)
		if !handled || mcpErr != nil || res == nil {
			t.Fatalf("expected %v to succeed, got handled=%v err=%+v res=%+v", payload["name"], handled, mcpErr, res)
		}
	}

	// Sandbox dry-run via MCP must guarantee 0 external calls and redact secrets.
	sbRaw, _ := json.Marshal(map[string]any{
		"name": "personal_os.sandbox_dry_run",
		"arguments": map[string]any{
			"workspace_id":   "ws-mcp",
			"publication_id": "pub-mcp-1",
			"platform":       "linkedin",
			"caption":        "Zero network sandbox check",
			"approval_state": "approved",
			"notify_body":    "Bearer super_secret_token_999",
		},
	})
	sbRes, handled, mcpErr := mcp.tryCallPersonalOSMCPTool(sbRaw)
	if !handled || mcpErr != nil {
		t.Fatalf("expected sandbox_dry_run via MCP to succeed, got handled=%v err=%+v", handled, mcpErr)
	}
	resMap, ok := sbRes.(map[string]any)
	if !ok {
		t.Fatalf("unexpected MCP result shape: %T", sbRes)
	}
	content := resMap["content"].([]map[string]any)
	text := content[0]["text"].(string)
	if strings.Contains(text, "super_secret_token_999") || !strings.Contains(text, `"external_network_calls":0`) || !strings.Contains(text, `"dispatched":true`) {
		t.Fatalf("unexpected sandbox_dry_run MCP payload: %s", text)
	}
}

func TestPersonalOSHandler_IdempotencyKeyReplayAndConflict(t *testing.T) {
	ctx := context.Background()
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	coord.AI = &ai.GeminiClient{APIKey: "", Model: ai.DefaultGeminiModel, DeterministicFallback: true}
	h := NewPersonalOSHandler(nil, coord)

	// 1. /pillars replay returns the exact same generated slot ID, conflict returns 409.
	p1 := &EnqueuePillarSlotInput{IdempotencyKey: "idem-pillar-1"}
	p1.Body.WorkspaceID = "ws-idem"
	p1.Body.PillarLabel = "engineering"
	p1.Body.TopicPrompt = "How we prevent duplicate publishes"
	p1.Body.TargetPlatforms = []string{"linkedin"}

	out1, err := h.handleEnqueuePillarSlot(ctx, p1)
	if err != nil {
		t.Fatalf("first pillar enqueue failed: %v", err)
	}
	out2, err := h.handleEnqueuePillarSlot(ctx, p1)
	if err != nil {
		t.Fatalf("replayed pillar enqueue failed: %v", err)
	}
	if out1.Body.ID != out2.Body.ID {
		t.Fatalf("expected replayed pillar ID %q, got %q", out1.Body.ID, out2.Body.ID)
	}

	pConflict := &EnqueuePillarSlotInput{IdempotencyKey: "idem-pillar-1"}
	pConflict.Body.WorkspaceID = "ws-idem"
	pConflict.Body.PillarLabel = "engineering"
	pConflict.Body.TopicPrompt = "Different payload reusing same key"
	pConflict.Body.TargetPlatforms = []string{"linkedin"}
	_, err = h.handleEnqueuePillarSlot(ctx, pConflict)
	if err == nil {
		t.Fatal("expected 409 Conflict when reusing Idempotency-Key with different payload")
	}
	if se, ok := err.(huma.StatusError); !ok || se.GetStatus() != http.StatusConflict {
		t.Fatalf("expected HTTP 409 StatusError, got %T (%v)", err, err)
	}

	// 2. /templates replay & conflict.
	t1 := &UpsertTemplateInput{IdempotencyKey: "idem-tmpl-1"}
	t1.Body.WorkspaceID = "ws-idem"
	t1.Body.Name = "weekly-recap"
	t1.Body.Body = "Shipped {{feature}} this week"
	tout1, err := h.handleUpsertTemplate(ctx, t1)
	if err != nil {
		t.Fatalf("first template upsert failed: %v", err)
	}
	tout2, err := h.handleUpsertTemplate(ctx, t1)
	if err != nil {
		t.Fatalf("cached template replay failed: %v", err)
	}
	assertJSONBodyEqual(t, "/templates replay", tout1.Body, tout2.Body)
	tConflict := &UpsertTemplateInput{IdempotencyKey: "idem-tmpl-1"}
	tConflict.Body.WorkspaceID = "ws-idem"
	tConflict.Body.Name = "weekly-recap"
	tConflict.Body.Body = "Changed template body {{other}}"
	if _, err := h.handleUpsertTemplate(ctx, tConflict); err == nil {
		t.Fatal("expected template Idempotency-Key conflict")
	}

	// 3. /ai/variants replay & conflict.
	aiReq := &AIVariantsInput{IdempotencyKey: "idem-ai-1"}
	aiReq.Body = ai.TextVariantRequest{
		WorkspaceID:   "ws-idem",
		PublicationID: "pub-idem-1",
		SourceTitle:   "Shipped Personal Social OS",
		SourceNotes:   "Idempotency replay test notes",
		Platforms:     []string{"linkedin"},
	}
	aiOut1, err := h.handleAIVariants(ctx, aiReq)
	if err != nil {
		t.Fatalf("first ai/variants failed: %v", err)
	}
	aiOut2, err := h.handleAIVariants(ctx, aiReq)
	if err != nil {
		t.Fatalf("cached ai/variants replay failed: %v", err)
	}
	assertJSONBodyEqual(t, "/ai/variants replay", aiOut1.Body, aiOut2.Body)
	aiConflict := &AIVariantsInput{IdempotencyKey: "idem-ai-1"}
	aiConflict.Body = ai.TextVariantRequest{
		WorkspaceID:   "ws-idem",
		PublicationID: "pub-idem-1",
		SourceTitle:   "Different source title",
		SourceNotes:   "Different source notes",
		Platforms:     []string{"linkedin"},
	}
	if _, err := h.handleAIVariants(ctx, aiConflict); err == nil {
		t.Fatal("expected ai/variants Idempotency-Key conflict")
	}

	// 4. /sandbox/publish-dry-run replay & conflict (and cross-endpoint key isolation).
	sbReq := &SandboxPublishDryRunInput{IdempotencyKey: "idem-pillar-1"}
	sbReq.Body.WorkspaceID = "ws-idem"
	sbReq.Body.PublicationID = "pub-sb-idem"
	sbReq.Body.Platform = "linkedin"
	sbReq.Body.Caption = "Sandbox replay check"
	sbReq.Body.ApprovalState = "approved"
	sbOut1, err := h.handleSandboxPublishDryRun(ctx, sbReq)
	if err != nil {
		t.Fatalf("first sandbox dry-run failed (cross-endpoint key should not collide): %v", err)
	}
	sbOut2, err := h.handleSandboxPublishDryRun(ctx, sbReq)
	if err != nil {
		t.Fatalf("cached sandbox dry-run replay failed: %v", err)
	}
	assertJSONBodyEqual(t, "/sandbox/publish-dry-run replay", sbOut1.Body, sbOut2.Body)
	sbConflict := &SandboxPublishDryRunInput{IdempotencyKey: "idem-pillar-1"}
	sbConflict.Body.WorkspaceID = "ws-idem"
	sbConflict.Body.PublicationID = "pub-sb-idem"
	sbConflict.Body.Platform = "linkedin"
	sbConflict.Body.Caption = "Mutated sandbox caption"
	sbConflict.Body.ApprovalState = "approved"
	if _, err := h.handleSandboxPublishDryRun(ctx, sbConflict); err == nil {
		t.Fatal("expected sandbox dry-run Idempotency-Key conflict")
	}
}

func TestPersonalOSHandler_ListTemplatesHashtagsAndPillars(t *testing.T) {
	ctx := context.Background()
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	h := NewPersonalOSHandler(nil, coord)

	tmplIn := &UpsertTemplateInput{}
	tmplIn.Body.WorkspaceID = "ws-list-0078"
	tmplIn.Body.Name = "weekly-ship"
	tmplIn.Body.Body = "Shipped {{milestone}} safely"
	tmplIn.Body.PillarLabel = "engineering"
	if _, err := h.handleUpsertTemplate(ctx, tmplIn); err != nil {
		t.Fatalf("handleUpsertTemplate failed: %v", err)
	}

	hashIn := &UpsertHashtagGroupInput{}
	hashIn.Body.WorkspaceID = "ws-list-0078"
	hashIn.Body.Platform = "linkedin"
	hashIn.Body.Name = "go-tags"
	hashIn.Body.Tags = []string{"#golang", "#buildinpublic"}
	if _, err := h.handleUpsertHashtagGroup(ctx, hashIn); err != nil {
		t.Fatalf("handleUpsertHashtagGroup failed: %v", err)
	}

	slotIn := &EnqueuePillarSlotInput{}
	slotIn.Body.WorkspaceID = "ws-list-0078"
	slotIn.Body.PillarLabel = "engineering"
	slotIn.Body.TopicPrompt = "Idempotency keys in Go APIs"
	slotIn.Body.TargetPlatforms = []string{"linkedin"}
	if _, err := h.handleEnqueuePillarSlot(ctx, slotIn); err != nil {
		t.Fatalf("handleEnqueuePillarSlot failed: %v", err)
	}

	tList, err := h.handleListTemplates(ctx, &ListTemplatesInput{WorkspaceID: "ws-list-0078"})
	if err != nil || tList.Body.Total != 1 || tList.Body.Templates[0].Name != "weekly-ship" {
		t.Fatalf("unexpected handleListTemplates result: %+v err=%v", tList, err)
	}

	gList, err := h.handleListHashtagGroups(ctx, &ListHashtagGroupsInput{WorkspaceID: "ws-list-0078", Platform: "linkedin"})
	if err != nil || gList.Body.Total != 1 || gList.Body.Groups[0].Name != "go-tags" {
		t.Fatalf("unexpected handleListHashtagGroups result: %+v err=%v", gList, err)
	}

	sList, err := h.handleListPillarSlots(ctx, &ListPillarSlotsInput{WorkspaceID: "ws-list-0078"})
	if err != nil || sList.Body.Total != 1 || !sList.Body.Slots[0].DraftOnly {
		t.Fatalf("unexpected handleListPillarSlots result: %+v err=%v", sList, err)
	}

	// Repo error propagation check
	failCoord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	failCoord.Repo = personalos.NewRepository(failingSQLExecutor{err: errors.New("db query failed")})
	fh := NewPersonalOSHandler(nil, failCoord)
	if _, err := fh.handleListTemplates(ctx, &ListTemplatesInput{WorkspaceID: "ws-fail"}); err == nil {
		t.Fatal("expected handleListTemplates to propagate Repo error")
	}
	if _, err := fh.handleListHashtagGroups(ctx, &ListHashtagGroupsInput{WorkspaceID: "ws-fail"}); err == nil {
		t.Fatal("expected handleListHashtagGroups to propagate Repo error")
	}
	if _, err := fh.handleListPillarSlots(ctx, &ListPillarSlotsInput{WorkspaceID: "ws-fail"}); err == nil {
		t.Fatal("expected handleListPillarSlots to propagate Repo error")
	}
}

func TestPersonalOSHandler_CadenceRulesCRUDAndIdempotency(t *testing.T) {
	ctx := context.Background()
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	h := NewPersonalOSHandler(nil, coord)

	// Invalid platform rejected
	bad := &UpsertCadenceRuleInput{}
	bad.Body.WorkspaceID = "ws-cad"
	bad.Body.Platform = "myspace"
	if _, err := h.handleUpsertCadenceRule(ctx, bad); err == nil {
		t.Fatal("expected unsupported platform to fail validation")
	}

	req := &UpsertCadenceRuleInput{IdempotencyKey: "idem-cadence-1"}
	req.Body.WorkspaceID = "ws-cad"
	req.Body.Platform = "linkedin"
	req.Body.Enabled = true
	req.Body.MaxPostsPerWeek = 3
	req.Body.MinHoursBetweenPosts = 24
	req.Body.AllowedWeekdays = []int{1, 3, 5}
	req.Body.PreferredStartHour = 9
	req.Body.PreferredEndHour = 19
	req.Body.Timezone = "Asia/Kolkata"

	out1, err := h.handleUpsertCadenceRule(ctx, req)
	if err != nil || out1.Body.Platform != "linkedin" || out1.Body.MaxPostsPerWeek != 3 {
		t.Fatalf("first handleUpsertCadenceRule failed: out=%+v err=%v", out1, err)
	}
	out2, err := h.handleUpsertCadenceRule(ctx, req)
	if err != nil {
		t.Fatalf("Idempotency-Key replay on cadence/rules failed: %v", err)
	}
	assertJSONBodyEqual(t, "/cadence/rules replay", out1.Body, out2.Body)

	conflict := &UpsertCadenceRuleInput{IdempotencyKey: "idem-cadence-1"}
	conflict.Body = req.Body
	conflict.Body.MaxPostsPerWeek = 5
	if _, err := h.handleUpsertCadenceRule(ctx, conflict); err == nil {
		t.Fatal("expected 409 Conflict on cadence/rules Idempotency-Key reuse with different payload")
	}

	listed, err := h.handleListCadenceRules(ctx, &ListCadenceRulesInput{WorkspaceID: "ws-cad"})
	if err != nil || listed.Body.Total != 1 || listed.Body.Rules[0].Timezone != "Asia/Kolkata" {
		t.Fatalf("unexpected handleListCadenceRules result: %+v err=%v", listed, err)
	}

	// Repo error propagation
	failCoord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	failCoord.Repo = personalos.NewRepository(failingSQLExecutor{err: errors.New("db error")})
	fh := NewPersonalOSHandler(nil, failCoord)
	if _, err := fh.handleListCadenceRules(ctx, &ListCadenceRulesInput{WorkspaceID: "ws-fail"}); err == nil {
		t.Fatal("expected handleListCadenceRules to propagate Repo error")
	}
}

func TestPersonalOSHandler_ResolveCallerKindFailClosed(t *testing.T) {
	cases := []struct {
		header string
		body   string
		want   personalos.CallerKind
	}{
		{"", "", personalos.CallerHumanWeb},
		{"human_web", "", personalos.CallerHumanWeb},
		{"mcp_agent", "", personalos.CallerMCPAgent},
		{"agent_mcp", "", personalos.CallerMCPAgent},
		{"mcp", "", personalos.CallerMCPAgent},
		{"agent", "", personalos.CallerMCPAgent},
		{"cli", "", personalos.CallerCLI},
		{"custom_bot", "", personalos.CallerKind("custom_bot")},
		{"", "unknown_client", personalos.CallerKind("unknown_client")},
	}
	for _, tc := range cases {
		got := resolveCallerKind(tc.header, tc.body)
		if got != tc.want {
			t.Fatalf("resolveCallerKind(%q, %q) = %q, want %q", tc.header, tc.body, got, tc.want)
		}
	}
}

func TestPersonalOSHandler_HumaHTTPContracts_AllRoutes(t *testing.T) {
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	h := NewPersonalOSHandler(nil, coord)
	api := newPersonalOSEchoTestAPI(t, h)

	ws := "11111111-1111-4111-8111-111111111111"
	pub := "22222222-2222-4222-8222-222222222222"
	sha := strings.Repeat("e", 64)

	// Minimal realistic client payloads (omitting server-populated timestamps & optional defaults)
	checks := []struct {
		name string
		code int
		respCode int
		body string
	}{}

	record := func(name string, want int, respCode int, body string) {
		checks = append(checks, struct {
			name string
			code int
			respCode int
			body string
		}{name, want, respCode, body})
	}

	r := api.Post("/api/v1/personal-os/media/assets", map[string]any{
		"workspace_id":      ws,
		"content_sha256":    sha,
		"original_filename": "photo.jpg",
		"mime_type":         "image/jpeg",
	})
	record("POST /media/assets (minimal)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/preflight", map[string]any{
		"workspace_id": ws,
		"platform":     "instagram",
		"media": []map[string]any{
			{"provenance": "user_original", "is_immutable": true, "original_filename": "photo.jpg"},
		},
	})
	record("POST /preflight (minimal)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/ai/variants", map[string]any{
		"workspace_id": ws,
		"source_title": "Shipped Slice 30",
		"platforms":    []string{"linkedin"},
	})
	record("POST /ai/variants (minimal)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/posts/"+pub+"/approve",
		"X-OpenPost-Caller: agent_mcp",
		map[string]any{"workspace_id": ws},
	)
	record("POST /posts/{id}/approve (agent_mcp -> 403)", http.StatusForbidden, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/posts/"+pub+"/approve",
		"X-OpenPost-Caller: human_web",
		map[string]any{"workspace_id": ws, "user_id": "33333333-3333-4333-8333-333333333333"},
	)
	record("POST /posts/{id}/approve (human_web minimal)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/cadence/rules", map[string]any{
		"workspace_id": ws,
		"platform":     "linkedin",
	})
	record("POST /cadence/rules (minimal)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/notifications/config", map[string]any{
		"workspace_id": ws,
	})
	record("POST /notifications/config (minimal)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/templates", map[string]any{
		"workspace_id": ws,
		"name":         "weekly",
		"body":         "Shipped {{item}}",
	})
	record("POST /templates (minimal)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/hashtags", map[string]any{
		"workspace_id": ws,
		"platform":     "linkedin",
		"name":         "go",
		"tags":         []string{"#golang"},
	})
	record("POST /hashtags (minimal)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/pillars", map[string]any{
		"workspace_id": ws,
		"pillar_label": "engineering",
		"topic_prompt": "Huma v2 optional tags",
	})
	record("POST /pillars (missing target_platforms -> 422)", http.StatusUnprocessableEntity, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/pillars", map[string]any{
		"workspace_id":     ws,
		"pillar_label":     "engineering",
		"topic_prompt":     "Huma v2 optional tags",
		"target_platforms": []string{"linkedin"},
	})
	record("POST /pillars (minimal valid)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/analytics/ingest", map[string]any{
		"workspace_id":     ws,
		"publication_id":   pub,
		"platform":         "linkedin",
		"external_post_id": "li-1",
		"source":           "official_api",
		"impressions":      500,
	})
	record("POST /analytics/ingest (minimal)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/recommendations", map[string]any{
		"platform": "linkedin",
		"metrics": []map[string]any{
			{"pillar_label": "engineering", "snapshot": map[string]any{"platform": "linkedin", "source": "official_api", "impressions": 500, "likes": 25}},
		},
	})
	record("POST /recommendations (minimal)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/deliveries/44444444-4444-4444-8444-444444444444/reconcile",
		"X-OpenPost-Caller: human_web",
		map[string]any{
			"delivery": map[string]any{
				"workspace_id":            ws,
				"source_publication_id":   pub,
				"destination_account_id":  "55555555-5555-4555-8555-555555555555",
				"platform":                "threads",
				"idempotency_key":         "idem-huma-1",
				"state":                   "uncertain_timeout",
				"reconciliation_required": true,
			},
			"confirmed_remote_post_id": "threads-99",
		},
	)
	record("POST /deliveries/{id}/reconcile (minimal)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/autopilot/grants",
		"X-OpenPost-Caller: human_web",
		map[string]any{
			"workspace_id":       ws,
			"platform":           "linkedin",
			"enabled":            true,
			"allowed_categories": []string{"engineering"},
		},
	)
	record("POST /autopilot/grants (enabled without caps -> 422)", http.StatusUnprocessableEntity, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/autopilot/grants",
		"X-OpenPost-Caller: human_web",
		map[string]any{
			"workspace_id":       ws,
			"platform":           "linkedin",
			"enabled":            true,
			"allowed_categories": []string{"engineering"},
			"max_auto_per_day":   1,
			"max_auto_per_week":  3,
		},
	)
	record("POST /autopilot/grants (valid bounded caps)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/autopilot/revoke", map[string]any{
		"workspace_id": ws,
	})
	record("POST /autopilot/revoke (minimal)", http.StatusOK, r.Code, r.Body.String())

	r = api.Post("/api/v1/personal-os/sandbox/publish-dry-run", map[string]any{
		"workspace_id": ws,
		"platform":     "linkedin",
		"caption":      "Sandbox dry-run",
	})
	record("POST /sandbox/publish-dry-run (minimal)", http.StatusOK, r.Code, r.Body.String())

	for _, c := range checks {
		if c.respCode != c.code {
			t.Fatalf("%s: expected HTTP %d, got %d (body=%s)", c.name, c.code, c.respCode, c.body)
		}
	}
}

func TestPersonalOSHandler_PluggableAIProviderAndCooldownHTTP(t *testing.T) {
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	h := NewPersonalOSHandler(nil, coord)
	api := newPersonalOSEchoTestAPI(t, h)

	ws := "11111111-1111-4111-8111-111111111111"

	// 1. PERSONAL_OS_AI_PROVIDER=disabled -> deterministic fallback, zero external calls
	t.Setenv("PERSONAL_OS_AI_PROVIDER", "disabled")
	t.Setenv("AI_PROVIDER", "")
	r := api.Post("/api/v1/personal-os/ai/variants", map[string]any{
		"workspace_id": ws,
		"source_title": "Disabled AI mode check",
		"source_notes": "Verifies deterministic fallback without network calls.",
		"platforms":    []string{"linkedin"},
	})
	if r.Code != http.StatusOK {
		t.Fatalf("POST /ai/variants (disabled): expected 200, got %d (body=%s)", r.Code, r.Body.String())
	}
	var disabledResp struct {
		Variants map[string]string `json:"variants"`
		Usage    ai.UsageRecord    `json:"usage"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &disabledResp); err != nil {
		t.Fatalf("unmarshal disabled response: %v", err)
	}
	if disabledResp.Usage.Provider != ai.ProviderDisabled || disabledResp.Usage.ExecutionMode != ai.ExecutionModeFallback {
		t.Fatalf("unexpected disabled usage: %+v", disabledResp.Usage)
	}
	if strings.TrimSpace(disabledResp.Variants["linkedin"]) == "" {
		t.Fatal("expected non-empty deterministic variant for linkedin")
	}

	// 2. PERSONAL_OS_AI_PROVIDER=openai_compat backed by local httptest server
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "llama3.2",
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": `{"linkedin":"OpenAI-compatible LinkedIn draft.","x":"OpenAI-compatible X draft."}`,
					},
				},
			},
			"usage": map[string]any{
				"prompt_tokens":     80,
				"completion_tokens": 24,
			},
		})
	}))
	defer srv.Close()

	t.Setenv("PERSONAL_OS_AI_PROVIDER", "openai_compat")
	t.Setenv("PERSONAL_OS_OPENAI_BASE_URL", srv.URL)
	t.Setenv("PERSONAL_OS_OPENAI_MODEL", "llama3.2")
	t.Setenv("PERSONAL_OS_OPENAI_API_KEY", "")

	r = api.Post("/api/v1/personal-os/ai/variants", map[string]any{
		"workspace_id": ws,
		"source_title": "Pluggable provider HTTP E2E",
		"source_notes": "Verifies openai_compat provider and /summary persistence.",
		"platforms":    []string{"linkedin", "x"},
	})
	if r.Code != http.StatusOK {
		t.Fatalf("POST /ai/variants (openai_compat): expected 200, got %d (body=%s)", r.Code, r.Body.String())
	}
	var compatResp struct {
		Variants map[string]string `json:"variants"`
		Usage    ai.UsageRecord    `json:"usage"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &compatResp); err != nil {
		t.Fatalf("unmarshal openai_compat response: %v", err)
	}
	if compatResp.Usage.Provider != ai.ProviderOpenAICompat || compatResp.Usage.Model != "llama3.2" || compatResp.Usage.ExecutionMode != ai.ExecutionModeLive {
		t.Fatalf("unexpected openai_compat usage: %+v", compatResp.Usage)
	}
	if compatResp.Usage.PromptTokens != 80 || compatResp.Usage.OutputTokens != 24 {
		t.Fatalf("expected 80/24 tokens, got %d/%d", compatResp.Usage.PromptTokens, compatResp.Usage.OutputTokens)
	}

	// 3. GET /summary reflects persisted UsageRecord provider, model, calls, and tokens
	r = api.Get("/api/v1/personal-os/summary?workspace_id=" + ws)
	if r.Code != http.StatusOK {
		t.Fatalf("GET /summary: expected 200, got %d (body=%s)", r.Code, r.Body.String())
	}
	var summaryResp struct {
		AIProvider        string `json:"ai_provider"`
		AIModel           string `json:"ai_model"`
		GeminiTotalCalls  int    `json:"gemini_total_calls"`
		GeminiTotalTokens int64  `json:"gemini_total_tokens"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &summaryResp); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if summaryResp.AIProvider != ai.ProviderOpenAICompat || summaryResp.AIModel != "llama3.2" {
		t.Fatalf("expected summary provider/model openai_compat/llama3.2, got %s/%s", summaryResp.AIProvider, summaryResp.AIModel)
	}
	if summaryResp.GeminiTotalCalls != 2 || summaryResp.GeminiTotalTokens != 104 {
		t.Fatalf("expected 2 calls & 104 tokens in summary, got calls=%d tokens=%d", summaryResp.GeminiTotalCalls, summaryResp.GeminiTotalTokens)
	}

	// 4. POST /cadence/evaluate with future rate_limited_until defers only the rate-limited platform
	now := time.Now().UTC()
	futureCooldown := now.Add(45 * time.Minute).Truncate(time.Second)
	expiredCooldown := now.Add(-10 * time.Minute).Truncate(time.Second)

	r = api.Post("/api/v1/personal-os/cadence/evaluate", map[string]any{
		"rule": map[string]any{
			"platform":                "x",
			"enabled":                 true,
			"max_posts_per_week":      10,
			"min_hours_between_posts": 1,
			"preferred_start_hour":    0,
			"preferred_end_hour":      24,
			"timezone":                "UTC",
			"rate_limited_until":      futureCooldown.Format(time.RFC3339),
		},
		"has_qualifying_content": true,
	})
	if r.Code != http.StatusOK {
		t.Fatalf("POST /cadence/evaluate (future cooldown): expected 200, got %d (body=%s)", r.Code, r.Body.String())
	}
	var xFutureEval personalos.CadenceEvaluation
	if err := json.Unmarshal(r.Body.Bytes(), &xFutureEval); err != nil {
		t.Fatalf("unmarshal xFutureEval: %v", err)
	}
	if xFutureEval.Decision != personalos.SlotScheduled || xFutureEval.RecommendedTime == nil || xFutureEval.RecommendedTime.Before(futureCooldown) {
		t.Fatalf("expected X slot deferred at/after %s, got %+v", futureCooldown.Format(time.RFC3339), xFutureEval)
	}

	// 5. Expired cooldown on X and nil cooldown on healthy sibling LinkedIn both schedule immediately
	r = api.Post("/api/v1/personal-os/cadence/evaluate", map[string]any{
		"rule": map[string]any{
			"platform":                "x",
			"enabled":                 true,
			"max_posts_per_week":      10,
			"min_hours_between_posts": 1,
			"preferred_start_hour":    0,
			"preferred_end_hour":      24,
			"timezone":                "UTC",
			"rate_limited_until":      expiredCooldown.Format(time.RFC3339),
		},
		"has_qualifying_content": true,
	})
	if r.Code != http.StatusOK {
		t.Fatalf("POST /cadence/evaluate (expired cooldown): expected 200, got %d (body=%s)", r.Code, r.Body.String())
	}
	var xExpiredEval personalos.CadenceEvaluation
	if err := json.Unmarshal(r.Body.Bytes(), &xExpiredEval); err != nil {
		t.Fatalf("unmarshal xExpiredEval: %v", err)
	}
	if xExpiredEval.Decision != personalos.SlotScheduled || xExpiredEval.RecommendedTime == nil || !xExpiredEval.RecommendedTime.Before(futureCooldown) {
		t.Fatalf("expected expired cooldown to schedule before %s, got %+v", futureCooldown.Format(time.RFC3339), xExpiredEval)
	}

	r = api.Post("/api/v1/personal-os/cadence/evaluate", map[string]any{
		"rule": map[string]any{
			"platform":                "linkedin",
			"enabled":                 true,
			"max_posts_per_week":      10,
			"min_hours_between_posts": 1,
			"preferred_start_hour":    0,
			"preferred_end_hour":      24,
			"timezone":                "UTC",
		},
		"has_qualifying_content": true,
	})
	if r.Code != http.StatusOK {
		t.Fatalf("POST /cadence/evaluate (healthy sibling linkedin): expected 200, got %d (body=%s)", r.Code, r.Body.String())
	}
	var liEval personalos.CadenceEvaluation
	if err := json.Unmarshal(r.Body.Bytes(), &liEval); err != nil {
		t.Fatalf("unmarshal liEval: %v", err)
	}
	if liEval.Decision != personalos.SlotScheduled || liEval.RecommendedTime == nil || !liEval.RecommendedTime.Before(futureCooldown) {
		t.Fatalf("expected healthy sibling LinkedIn to schedule immediately before %s, got %+v", futureCooldown.Format(time.RFC3339), liEval)
	}
}

func TestPersonalOSHandler_SummaryPrefersCoordinatorAI(t *testing.T) {
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	coord.AI = &ai.GeminiClient{Model: "gemini-2.5-pro", DeterministicFallback: true}
	h := NewPersonalOSHandler(nil, coord)
	api := newPersonalOSEchoTestAPI(t, h)

	// Even when env says disabled, injected coord.AI takes precedence in GET /summary.
	t.Setenv("PERSONAL_OS_AI_PROVIDER", "disabled")
	t.Setenv("AI_PROVIDER", "")
	r := api.Get("/api/v1/personal-os/summary?workspace_id=ws-ai-summary")
	if r.Code != http.StatusOK {
		t.Fatalf("GET /summary (injected gemini): expected 200, got %d (body=%s)", r.Code, r.Body.String())
	}
	var sum struct {
		AIProvider string `json:"ai_provider"`
		AIModel    string `json:"ai_model"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &sum); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if sum.AIProvider != ai.ProviderGemini || sum.AIModel != "gemini-2.5-pro" {
		t.Fatalf("expected gemini/gemini-2.5-pro from coord.AI, got %s/%s", sum.AIProvider, sum.AIModel)
	}

	// Switching injected coord.AI to OpenAI-compatible updates GET /summary immediately.
	coord.AI = &ai.OpenAICompatibleProvider{ProviderName: "ollama", Model: "qwen2.5", DeterministicFallback: true}
	r = api.Get("/api/v1/personal-os/summary?workspace_id=ws-ai-summary")
	if r.Code != http.StatusOK {
		t.Fatalf("GET /summary (injected ollama): expected 200, got %d", r.Code)
	}
	if err := json.Unmarshal(r.Body.Bytes(), &sum); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if sum.AIProvider != "ollama" || sum.AIModel != "qwen2.5" {
		t.Fatalf("expected ollama/qwen2.5 from coord.AI, got %s/%s", sum.AIProvider, sum.AIModel)
	}

	// When coord.AI is nil, GET /summary falls back to NewProviderFromEnv honoring GEMINI_MODEL.
	coord.AI = nil
	t.Setenv("PERSONAL_OS_AI_PROVIDER", "")
	t.Setenv("PERSONAL_OS_GEMINI_MODEL", "")
	t.Setenv("GEMINI_MODEL", "gemini-2.5-pro")
	r = api.Get("/api/v1/personal-os/summary?workspace_id=ws-ai-summary")
	if r.Code != http.StatusOK {
		t.Fatalf("GET /summary (env fallback): expected 200, got %d", r.Code)
	}
	if err := json.Unmarshal(r.Body.Bytes(), &sum); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if sum.AIProvider != ai.ProviderGemini || sum.AIModel != "gemini-2.5-pro" {
		t.Fatalf("expected gemini/gemini-2.5-pro from env fallback, got %s/%s", sum.AIProvider, sum.AIModel)
	}
}

func TestPersonalOSHandler_PillarSlotSkipUpdatesInMemoryCache(t *testing.T) {
	h := NewPersonalOSHandler(nil, nil)
	api := newPersonalOSEchoTestAPI(t, h)

	ws := "ws-pillar-mem"
	slotID := "slot-skip-mem-1"

	r := api.Post("/api/v1/personal-os/pillars", map[string]any{
		"id":               slotID,
		"workspace_id":     ws,
		"pillar_label":     "engineering",
		"topic_prompt":     "Verify in-memory skip parity",
		"target_platforms": []string{"linkedin"},
	})
	if r.Code != http.StatusOK {
		t.Fatalf("POST /pillars expected 200, got %d: %s", r.Code, r.Body.String())
	}

	r = api.Post("/api/v1/personal-os/pillars/slots/"+slotID+"/skip", map[string]any{
		"workspace_id": ws,
		"reason":       "defer to next week",
	})
	if r.Code != http.StatusOK {
		t.Fatalf("POST /pillars/slots/{id}/skip expected 200, got %d: %s", r.Code, r.Body.String())
	}

	r = api.Get("/api/v1/personal-os/pillars?workspace_id=" + ws + "&status=skipped")
	if r.Code != http.StatusOK {
		t.Fatalf("GET /pillars?status=skipped expected 200, got %d: %s", r.Code, r.Body.String())
	}
	var skippedList struct {
		Slots []personalos.DraftTopicQueueItem `json:"slots"`
		Total int                              `json:"total"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &skippedList); err != nil {
		t.Fatalf("unmarshal skipped pillars: %v", err)
	}
	if skippedList.Total != 1 || len(skippedList.Slots) != 1 || skippedList.Slots[0].ID != slotID || skippedList.Slots[0].Status != "skipped" {
		t.Fatalf("expected 1 skipped slot %s in-memory, got %+v", slotID, skippedList)
	}

	r = api.Get("/api/v1/personal-os/pillars?workspace_id=" + ws + "&status=draft_queued")
	if r.Code != http.StatusOK {
		t.Fatalf("GET /pillars?status=draft_queued expected 200, got %d: %s", r.Code, r.Body.String())
	}
	var queuedList struct {
		Slots []personalos.DraftTopicQueueItem `json:"slots"`
		Total int                              `json:"total"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &queuedList); err != nil {
		t.Fatalf("unmarshal queued pillars: %v", err)
	}
	if queuedList.Total != 0 || len(queuedList.Slots) != 0 {
		t.Fatalf("expected 0 draft_queued slots after skip, got %+v", queuedList)
	}
}

func TestLinkPreviewSecurityAndHTMLParser(t *testing.T) {
	blockedIPs := []string{
		"127.0.0.1", "10.0.0.1", "172.16.5.10", "192.168.1.1",
		"169.254.169.254", "100.64.0.1", "0.0.0.0", "::1", "fc00::1", "fe80::1", "::ffff:127.0.0.1",
	}
	for _, raw := range blockedIPs {
		addr := netip.MustParseAddr(raw)
		if isPublicPreviewIP(addr) {
			t.Fatalf("expected non-public IP %s to be blocked", raw)
		}
	}
	if !isPublicPreviewIP(netip.MustParseAddr("93.184.216.34")) {
		t.Fatal("expected public IPv4 93.184.216.34 to be allowed")
	}

	blockedURLs := []string{
		"",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"http://localhost/admin",
		"https://internal.service.local/secret",
		"https://user:pass@example.com/private",
		"http://169.254.169.254/latest/meta-data",
	}
	for _, raw := range blockedURLs {
		if _, err := validatePublicPreviewURL(raw); err == nil {
			t.Fatalf("expected URL %q to be rejected", raw)
		}
	}

	base, err := url.Parse("https://example.com/posts/launch")
	if err != nil {
		t.Fatal(err)
	}
	htmlDoc := `<!doctype html><html><head>
		<title>Fallback Title</title>
		<meta property="og:title" content="  LIFTX  Launch Story ">
		<meta name="description" content="Write once and publish calmly.">
		<meta property="og:image" content="/assets/card.png">
		<meta property="og:site_name" content="Example Blog">
	</head><body></body></html>`
	title, desc, img, site := parseLinkPreviewHTML(base, strings.NewReader(htmlDoc))
	if title != "LIFTX Launch Story" || desc != "Write once and publish calmly." || img != "https://example.com/assets/card.png" || site != "Example Blog" {
		t.Fatalf("unexpected parsed metadata: title=%q desc=%q img=%q site=%q", title, desc, img, site)
	}
}

func TestPersonalOSHandler_WorkspaceAccessEnforced(t *testing.T) {
	db := newHandlerSchemaTestDB(t)
	now := time.Now().UTC()
	for _, rec := range []any{
		&models.User{ID: "user-a", Email: "a@example.com", PasswordHash: "hash", CreatedAt: now},
		&models.User{ID: "user-b", Email: "b@example.com", PasswordHash: "hash", CreatedAt: now},
		&models.Organization{ID: "org-a", Name: "Org A", CreatedByID: "user-a", CreatedAt: now, UpdatedAt: now},
		&models.OrganizationMember{OrganizationID: "org-a", UserID: "user-a", Role: models.OrganizationRoleOwner, CreatedAt: now},
		&models.Workspace{ID: "ws-a", OrganizationID: "org-a", Name: "Workspace A", CreatedAt: now},
		&models.WorkspaceMember{WorkspaceID: "ws-a", UserID: "user-a", Role: models.WorkspaceRoleAdmin, Status: models.WorkspaceMemberStatusActive, CreatedAt: now},
	} {
		if _, err := db.NewInsert().Model(rec).Exec(context.Background()); err != nil {
			t.Fatalf("seed record: %v", err)
		}
	}

	h := NewPersonalOSHandler(nil, nil)
	h.SetDB(db)

	ctxA := context.WithValue(context.Background(), middleware.UserIDKey, "user-a")
	ctxB := context.WithValue(context.Background(), middleware.UserIDKey, "user-b")

	putIn := &WorkspaceStatePutInput{}
	putIn.Body.WorkspaceID = "ws-a"
	putIn.Body.State = map[string]any{"theme": "dark"}
	if _, err := h.handlePutWorkspaceState(ctxB, putIn); err == nil {
		t.Fatal("expected cross-tenant PUT /workspace-state to be denied for user-b")
	}
	if _, err := h.handleGetWorkspaceState(ctxB, &WorkspaceStateGetInput{WorkspaceID: "ws-a"}); err == nil {
		t.Fatal("expected cross-tenant GET /workspace-state to be denied for user-b")
	}
	if _, err := h.handlePutWorkspaceState(ctxA, putIn); err != nil {
		t.Fatalf("expected owner PUT /workspace-state to succeed for user-a, got %v", err)
	}
	got, err := h.handleGetWorkspaceState(ctxA, &WorkspaceStateGetInput{WorkspaceID: "ws-a"})
	if err != nil || got.Body.State["theme"] != "dark" {
		t.Fatalf("expected owner GET /workspace-state to return saved state, got %+v err=%v", got, err)
	}
}
