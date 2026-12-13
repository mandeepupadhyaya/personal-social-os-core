package commands

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestPersonalOSCLI_SubcommandsAgainstHTTPTestServer(t *testing.T) {
	type capturedRequest struct {
		method         string
		path           string
		query          url.Values
		caller         string
		idempotencyKey string
		body           map[string]any
		callCount      int
	}

	var mu sync.Mutex
	var state capturedRequest

	snapshot := func() capturedRequest {
		mu.Lock()
		defer mu.Unlock()
		return state
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{}
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}

		mu.Lock()
		state = capturedRequest{
			method:         r.Method,
			path:           r.URL.Path,
			query:          r.URL.Query(),
			caller:         r.Header.Get("X-OpenPost-Caller"),
			idempotencyKey: r.Header.Get("Idempotency-Key"),
			body:           body,
			callCount:      state.callCount + 1,
		}
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/personal-os/summary":
			_, _ = w.Write([]byte(`{"human_approval_required":true,"ai_provider":"gemini","mcp_tools_count":10}`))
		case "/api/v1/personal-os/preflight":
			_, _ = w.Write([]byte(`{"passed":true,"recommend_skip":false,"platform":"instagram"}`))
		case "/api/v1/personal-os/cadence/rules":
			if r.Method == http.MethodPost {
				_, _ = w.Write([]byte(`{"Platform":"linkedin","Enabled":true,"MaxPostsPerWeek":3,"Timezone":"Asia/Kolkata"}`))
			} else {
				_, _ = w.Write([]byte(`{"rules":[{"Platform":"linkedin","Enabled":true,"MaxPostsPerWeek":3,"Timezone":"Asia/Kolkata"}],"total":1}`))
			}
		case "/api/v1/personal-os/cadence/evaluate":
			_, _ = w.Write([]byte(`{"decision":"skipped","reason":"no qualifying content"}`))
		case "/api/v1/personal-os/providers/health":
			_, _ = w.Write([]byte(`{"reports":[{"platform":"threads","status":"degraded"}]}`))
		case "/api/v1/personal-os/approvals":
			_, _ = w.Write([]byte(`{"approvals":[{"PublicationID":"pub-1","State":"pending_approval"}],"total":1}`))
		case "/api/v1/personal-os/posts/pub-1/reject":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"detail":"human web caller required to reject publication"}`))
		case "/api/v1/personal-os/deliveries":
			_, _ = w.Write([]byte(`{"deliveries":[{"ID":"del-1","State":"uncertain_timeout"}],"total":1}`))
		case "/api/v1/personal-os/templates":
			_, _ = w.Write([]byte(`{"Name":"weekly-build","RequiredVariables":["feature"]}`))
		case "/api/v1/personal-os/templates/render":
			_, _ = w.Write([]byte(`{"rendered":"Shipped Personal Social OS #golang"}`))
		case "/api/v1/personal-os/hashtags":
			_, _ = w.Write([]byte(`{"formatted":"#golang #openpost"}`))
		case "/api/v1/personal-os/pillars":
			_, _ = w.Write([]byte(`{"ID":"slot-7","DraftOnly":true,"Status":"draft_queued"}`))
		case "/api/v1/personal-os/pillars/slots/slot-7/skip":
			_, _ = w.Write([]byte(`{"id":"slot-7","status":"skipped"}`))
		case "/api/v1/personal-os/media/assets":
			if r.Method == http.MethodPost {
				_, _ = w.Write([]byte(`{"id":"asset-1","is_immutable":true,"collection_name":"field-notes"}`))
			} else {
				_, _ = w.Write([]byte(`{"assets":[{"id":"asset-1"}],"total":1}`))
			}
		case "/api/v1/personal-os/notifications/test-dispatch":
			_, _ = w.Write([]byte(`{"dry_run":true,"sent_count":1,"suppressed":false,"redacted_body":"[REDACTED]"}`))
		case "/api/v1/personal-os/analytics/ingest":
			_, _ = w.Write([]byte(`{"Platform":"linkedin","Source":"official_api","Impressions":900}`))
		case "/api/v1/personal-os/autopilot/grants":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"detail":"human web caller required to grant or modify bounded autopilot"}`))
		case "/api/v1/personal-os/autopilot/audit":
			_, _ = w.Write([]byte(`{"entries":[{"Platform":"linkedin","Allowed":false,"DecisionReason":"revoked"}],"total":1}`))
		case "/api/v1/personal-os/sandbox/publish-dry-run":
			_, _ = w.Write([]byte(`{"sandbox_mode":true,"external_network_calls":0,"dispatched":true,"external_post_id":"sandbox_linkedin_1"}`))
		case "/api/v1/personal-os/deliveries/del-42/retry-failed":
			_, _ = w.Write([]byte(`{"state":"scheduled","id":"del-42"}`))
		case "/api/v1/personal-os/autopilot/revoke":
			_, _ = w.Write([]byte(`{"revoked":true,"platform":"linkedin"}`))
		case "/api/v1/personal-os/ai/variants":
			_, _ = w.Write([]byte(`{"variants":{"linkedin":"Draft caption"},"usage":{"provider":"gemini","execution_mode":"live"}}`))
		case "/api/v1/personal-os/media/assets/asset-1/organize":
			_, _ = w.Write([]byte(`{"id":"asset-1","collection_name":"campus-builds","is_favorite":true,"tags":["go","build"]}`))
		case "/api/v1/personal-os/analytics/metrics":
			_, _ = w.Write([]byte(`{"metrics":[{"platform":"linkedin","source":"official_api","impressions":800,"likes":42}],"total":1}`))
		case "/api/v1/personal-os/recommendations":
			_, _ = w.Write([]byte(`{"platform":"linkedin","recommended_cadence":"3/week","confidence":"medium"}`))
		case "/api/v1/personal-os/policy":
			if r.Method == http.MethodPost {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"detail":"human web caller required to update workspace policy"}`))
			} else {
				_, _ = w.Write([]byte(`{"workspace_id":"ws-1","human_approval_required":true,"allow_synthetic_media":false,"workspace_paused":false,"paused_platforms":["x"]}`))
			}
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	defer srv.Close()

	run := func(args ...string) (string, capturedRequest, error) {
		cmd := NewPersonalOSCommand(srv.URL, srv.Client())
		var stdout bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetErr(&stdout)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return stdout.String(), snapshot(), err
	}

	out, req, err := run("usage", "--workspace", "ws-1")
	if err != nil || req.method != http.MethodGet || req.path != "/api/v1/personal-os/summary" || req.caller != "cli" || !strings.Contains(out, `"ai_provider":"gemini"`) {
		t.Fatalf("unexpected usage response: %s %s caller=%s out=%s err=%v", req.method, req.path, req.caller, out, err)
	}

	if _, _, err := run("autopilot-grant", "--workspace", "ws-1", "--platform", "linkedin", "--enabled", "--categories", "build-in-public"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected autopilot-grant from CLI to receive 403 human-only block, got err=%v", err)
	}

	out, req, err = run("autopilot-audit", "--workspace", "ws-1", "--platform", "linkedin")
	if err != nil || req.method != http.MethodGet || req.path != "/api/v1/personal-os/autopilot/audit" || !strings.Contains(out, `"total":1`) {
		t.Fatalf("unexpected autopilot-audit response: %s %s out=%s err=%v", req.method, req.path, out, err)
	}

	out, req, err = run("sandbox-dry-run", "--workspace", "ws-1", "--publication-id", "pub-1", "--platform", "linkedin", "--caption", "Dry run", "--approval-state", "approved")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/sandbox/publish-dry-run" || !strings.Contains(out, `"external_network_calls":0`) {
		t.Fatalf("unexpected sandbox-dry-run response: %s %s out=%s err=%v", req.method, req.path, out, err)
	}

	out, req, err = run("approvals-list", "--workspace", "ws-1", "--state", "pending_approval")
	if err != nil || req.path != "/api/v1/personal-os/approvals" || !strings.Contains(out, `"total":1`) {
		t.Fatalf("unexpected approvals-list response: %s out=%s err=%v", req.path, out, err)
	}

	if _, _, err := run("post-reject", "--post-id", "pub-1", "--workspace", "ws-1", "--user-id", "u1", "--reason", "not ready"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected post-reject from CLI to receive 403 human-only block, got err=%v", err)
	}

	out, req, err = run("deliveries-list", "--workspace", "ws-1", "--state", "uncertain_timeout")
	if err != nil || req.path != "/api/v1/personal-os/deliveries" || !strings.Contains(out, `"uncertain_timeout"`) {
		t.Fatalf("unexpected deliveries-list response: %s out=%s err=%v", req.path, out, err)
	}

	beforeCalls := snapshot().callCount
	if _, req, err = run("analytics-ingest", "--workspace", "ws-1", "--platform", "linkedin", "--external-post-id", "li-1", "--source", "scraper"); err == nil {
		t.Fatal("expected CLI analytics-ingest to reject non-official_api source locally")
	}
	if req.callCount != beforeCalls {
		t.Fatalf("expected zero HTTP calls when blocking scraped analytics source, got %d new calls", req.callCount-beforeCalls)
	}

	out, req, err = run("retry-confirmed", "--delivery-id", "del-42", "--inspected-state", "failed_confirmed")
	if err != nil || req.path != "/api/v1/personal-os/deliveries/del-42/retry-failed" || req.body["inspected_state"] != "failed_confirmed" {
		t.Fatalf("unexpected retry request: path=%s body=%+v err=%v", req.path, req.body, err)
	}

	out, req, err = run("revoke-autopilot", "--workspace", "ws-1", "--platform", "linkedin", "--reason", "pause now")
	if err != nil || req.path != "/api/v1/personal-os/autopilot/revoke" || !strings.Contains(out, `"revoked":true`) {
		t.Fatalf("unexpected revoke response: path=%s out=%s err=%v", req.path, out, err)
	}

	out, req, err = run("cadence-set", "--workspace", "ws-1", "--platform", "linkedin", "--max-per-week", "3", "--start-hour", "9", "--end-hour", "21", "--timezone", "Asia/Kolkata")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/cadence/rules" || !strings.Contains(out, `"Asia/Kolkata"`) {
		t.Fatalf("unexpected cadence-set response: %s %s out=%s err=%v", req.method, req.path, out, err)
	}

	out, req, err = run("cadence-list", "--workspace", "ws-1")
	if err != nil || req.method != http.MethodGet || req.path != "/api/v1/personal-os/cadence/rules" || !strings.Contains(out, `"total":1`) {
		t.Fatalf("unexpected cadence-list response: %s %s out=%s err=%v", req.method, req.path, out, err)
	}

	// Verify Slice 37 subcommands, --rate-limited-until, and --idempotency-key
	rootCmd := NewPersonalOSCommand(srv.URL, srv.Client())
	if len(rootCmd.Commands()) != 29 || len(PersonalOSCLIEndpoints) != 29 {
		t.Fatalf("expected 29 registered CLI subcommands and endpoint entries, got cmds=%d map=%d", len(rootCmd.Commands()), len(PersonalOSCLIEndpoints))
	}

	out, req, err = run("ai-variants", "--workspace", "ws-1", "--title", "Slice 37", "--notes", "CLI parity", "--platforms", "linkedin,x", "--has-authentic-media", "--idempotency-key", "idem-ai-37")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/ai/variants" || req.idempotencyKey != "idem-ai-37" || !strings.Contains(out, `"Draft caption"`) {
		t.Fatalf("unexpected ai-variants response: %s %s idem=%s out=%s err=%v", req.method, req.path, req.idempotencyKey, out, err)
	}

	out, req, err = run("media-organize", "--id", "asset-1", "--workspace", "ws-1", "--tags", "go,build", "--collection", "campus-builds", "--favorite", "--attribution", "shot on phone")
	if err != nil || req.method != http.MethodPatch || req.path != "/api/v1/personal-os/media/assets/asset-1/organize" || !strings.Contains(out, `"campus-builds"`) {
		t.Fatalf("unexpected media-organize response: %s %s out=%s err=%v", req.method, req.path, out, err)
	}

	out, req, err = run("analytics-metrics", "--workspace", "ws-1", "--platform", "linkedin")
	if err != nil || req.method != http.MethodGet || req.path != "/api/v1/personal-os/analytics/metrics" || !strings.Contains(out, `"total":1`) {
		t.Fatalf("unexpected analytics-metrics response: %s %s out=%s err=%v", req.method, req.path, out, err)
	}

	beforeRecCalls := snapshot().callCount
	out, req, err = run("recommendations", "--workspace", "ws-1", "--platform", "linkedin")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/recommendations" || req.callCount-beforeRecCalls != 2 || !strings.Contains(out, `"recommended_cadence"`) {
		t.Fatalf("unexpected recommendations response: %s %s calls=%d out=%s err=%v", req.method, req.path, req.callCount-beforeRecCalls, out, err)
	}

	cooldownTS := "2026-12-14T12:00:00Z"
	out, req, err = run("cadence-set", "--workspace", "ws-1", "--platform", "x", "--rate-limited-until", cooldownTS, "--idempotency-key", "idem-cad-37")
	if err != nil || req.idempotencyKey != "idem-cad-37" || req.body["rate_limited_until"] != cooldownTS {
		t.Fatalf("unexpected cadence-set with cooldown: idem=%s body=%+v out=%s err=%v", req.idempotencyKey, req.body, out, err)
	}

	out, req, err = run("cadence-evaluate", "--platform", "x", "--rate-limited-until", cooldownTS)
	if err != nil || req.path != "/api/v1/personal-os/cadence/evaluate" {
		t.Fatalf("unexpected cadence-evaluate with cooldown: path=%s out=%s err=%v", req.path, out, err)
	}
	if ruleMap, ok := req.body["rule"].(map[string]any); !ok || ruleMap["rate_limited_until"] != cooldownTS {
		t.Fatalf("expected rule.rate_limited_until=%s, got %+v", cooldownTS, req.body["rule"])
	}

	beforeInvalidCalls := snapshot().callCount
	if _, req, err = run("cadence-evaluate", "--platform", "x", "--rate-limited-until", "not-a-timestamp"); err == nil {
		t.Fatal("expected invalid --rate-limited-until to fail locally")
	}
	if req.callCount != beforeInvalidCalls {
		t.Fatalf("expected zero HTTP calls for invalid --rate-limited-until, got %d", req.callCount-beforeInvalidCalls)
	}

	out, req, err = run("policy-get", "--workspace", "ws-1")
	if err != nil || req.method != http.MethodGet || req.path != "/api/v1/personal-os/policy" || req.caller != "cli" || !strings.Contains(out, `"paused_platforms":["x"]`) {
		t.Fatalf("unexpected policy-get response: %s %s caller=%s out=%s err=%v", req.method, req.path, req.caller, out, err)
	}

	if _, _, err := run("policy-set", "--workspace", "ws-1", "--workspace-paused", "--paused-platforms", "x,instagram"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected policy-set from CLI to receive 403 human-only block, got err=%v", err)
	}

	// Slice 63: cover the remaining 10 CLI subcommands for full 29/29 execution coverage
	out, req, err = run("preflight", "--workspace", "ws-1", "--platform", "instagram", "--caption", "Field note", "--media-filename", "sunrise.jpg", "--media-mime", "image/jpeg", "--media-provenance", "user_original")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/preflight" || req.caller != "cli" || req.body["workspace_id"] != "ws-1" || req.body["platform"] != "instagram" || req.body["caption"] != "Field note" || !strings.Contains(out, `"passed":true`) {
		t.Fatalf("unexpected preflight response: %s %s caller=%s body=%+v out=%s err=%v", req.method, req.path, req.caller, req.body, out, err)
	}
	if mediaSlice, ok := req.body["media"].([]any); !ok || len(mediaSlice) != 1 {
		t.Fatalf("expected 1 media entry in preflight payload, got %+v", req.body["media"])
	}

	out, req, err = run("provider-health", "--platform", "threads", "--enabled", "--paused", "--connected=false", "--last-error-reason", "401 token expired")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/providers/health" || req.caller != "cli" || !strings.Contains(out, `"degraded"`) {
		t.Fatalf("unexpected provider-health response: %s %s caller=%s body=%+v out=%s err=%v", req.method, req.path, req.caller, req.body, out, err)
	}
	snaps, ok := req.body["snapshots"].([]any)
	if !ok || len(snaps) != 1 {
		t.Fatalf("expected 1 snapshot in provider-health payload, got %+v", req.body["snapshots"])
	}
	snap0, _ := snaps[0].(map[string]any)
	if snap0["platform"] != "threads" || snap0["enabled"] != true || snap0["paused"] != true || snap0["connected"] != false || snap0["last_error_reason"] != "401 token expired" {
		t.Fatalf("unexpected provider-health snapshot payload: %+v", snap0)
	}

	out, req, err = run("templates-create", "--workspace", "ws-1", "--name", "weekly-build", "--body", "Shipped {{feature}}", "--pillar", "build-in-public", "--idempotency-key", "idem-tpl-63")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/templates" || req.caller != "cli" || req.idempotencyKey != "idem-tpl-63" || req.body["workspace_id"] != "ws-1" || req.body["name"] != "weekly-build" || req.body["pillar_label"] != "build-in-public" || !strings.Contains(out, `"weekly-build"`) {
		t.Fatalf("unexpected templates-create response: %s %s caller=%s idem=%s body=%+v out=%s err=%v", req.method, req.path, req.caller, req.idempotencyKey, req.body, out, err)
	}

	out, req, err = run("template-render", "--name", "weekly-build", "--body", "Shipped {{feature}}", "--platform", "linkedin", "--var", "feature=Personal Social OS", "--tags", "golang,openpost")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/templates/render" || req.caller != "cli" || req.body["platform"] != "linkedin" || !strings.Contains(out, `"rendered"`) {
		t.Fatalf("unexpected template-render response: %s %s caller=%s body=%+v out=%s err=%v", req.method, req.path, req.caller, req.body, out, err)
	}
	if vals, ok := req.body["values"].(map[string]any); !ok || vals["feature"] != "Personal Social OS" {
		t.Fatalf("expected template-render values.feature, got %+v", req.body["values"])
	}
	if hg, ok := req.body["hashtag_group"].(map[string]any); !ok || hg["platform"] != "linkedin" {
		t.Fatalf("expected template-render hashtag_group for linkedin, got %+v", req.body["hashtag_group"])
	}

	out, req, err = run("hashtags-create", "--workspace", "ws-1", "--platform", "linkedin", "--name", "dev-log", "--tags", "golang,openpost")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/hashtags" || req.caller != "cli" || req.body["workspace_id"] != "ws-1" || req.body["platform"] != "linkedin" || req.body["name"] != "dev-log" || !strings.Contains(out, `#golang`) {
		t.Fatalf("unexpected hashtags-create response: %s %s caller=%s body=%+v out=%s err=%v", req.method, req.path, req.caller, req.body, out, err)
	}

	out, req, err = run("pillars-create", "--id", "slot-7", "--workspace", "ws-1", "--pillar", "build-in-public", "--prompt", "Share Slice 63 notes", "--platforms", "linkedin,x", "--idempotency-key", "idem-pil-63")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/pillars" || req.caller != "cli" || req.idempotencyKey != "idem-pil-63" || req.body["id"] != "slot-7" || req.body["workspace_id"] != "ws-1" || req.body["pillar_label"] != "build-in-public" || req.body["topic_prompt"] != "Share Slice 63 notes" || !strings.Contains(out, `"draft_queued"`) {
		t.Fatalf("unexpected pillars-create response: %s %s caller=%s idem=%s body=%+v out=%s err=%v", req.method, req.path, req.caller, req.idempotencyKey, req.body, out, err)
	}

	out, req, err = run("slot-skip", "--workspace", "ws-1", "--slot-id", "slot-7", "--reason", "defer to next week")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/pillars/slots/slot-7/skip" || req.caller != "cli" || req.body["workspace_id"] != "ws-1" || req.body["reason"] != "defer to next week" || !strings.Contains(out, `"skipped"`) {
		t.Fatalf("unexpected slot-skip response: %s %s caller=%s body=%+v out=%s err=%v", req.method, req.path, req.caller, req.body, out, err)
	}

	sha := strings.Repeat("a", 64)
	out, req, err = run("media-register", "--workspace", "ws-1", "--sha256", sha, "--filename", "sunrise.jpg", "--mime", "image/jpeg", "--tags", "assam,field", "--collection", "field-notes", "--favorite", "--attribution", "Pixel camera")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/media/assets" || req.caller != "cli" || req.body["workspace_id"] != "ws-1" || req.body["content_sha256"] != sha || req.body["original_filename"] != "sunrise.jpg" || req.body["provenance"] != "user_original" || req.body["is_immutable"] != true || req.body["is_favorite"] != true || req.body["collection_name"] != "field-notes" || !strings.Contains(out, `"asset-1"`) {
		t.Fatalf("unexpected media-register response: %s %s caller=%s body=%+v out=%s err=%v", req.method, req.path, req.caller, req.body, out, err)
	}

	out, req, err = run("media-list", "--workspace", "ws-1", "--tag", "assam", "--collection", "field-notes", "--favorite-only")
	if err != nil || req.method != http.MethodGet || req.path != "/api/v1/personal-os/media/assets" || req.caller != "cli" || req.query.Get("workspace_id") != "ws-1" || req.query.Get("tag") != "assam" || req.query.Get("collection") != "field-notes" || req.query.Get("favorite_only") != "true" || !strings.Contains(out, `"total":1`) {
		t.Fatalf("unexpected media-list response: %s %s query=%v caller=%s out=%s err=%v", req.method, req.path, req.query, req.caller, out, err)
	}

	out, req, err = run("notify-test", "--workspace", "ws-1", "--title", "Alert check", "--body", "Bearer secret_123", "--urgent")
	if err != nil || req.method != http.MethodPost || req.path != "/api/v1/personal-os/notifications/test-dispatch" || req.caller != "cli" || req.body["workspace_id"] != "ws-1" || req.body["title"] != "Alert check" || req.body["body"] != "Bearer secret_123" || req.body["urgent"] != true || !strings.Contains(out, `"[REDACTED]"`) {
		t.Fatalf("unexpected notify-test response: %s %s caller=%s body=%+v out=%s err=%v", req.method, req.path, req.caller, req.body, out, err)
	}
}
