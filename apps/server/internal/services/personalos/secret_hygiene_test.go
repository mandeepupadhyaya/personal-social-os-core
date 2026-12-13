package personalos

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var hygieneSecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`),
	regexp.MustCompile(`sk-[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`ghp_[A-Za-z0-9]{30,}`),
	regexp.MustCompile(`EAAG[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`(?i)GEMINI_API_KEY=\S+`),
}

func TestSecretHygiene_NoRealKeysInMigrationsEnvOrDefaults(t *testing.T) {
	// 1. Safe guardrail defaults must never relax or contain secrets.
	wsPolicy := DefaultWorkspacePolicy("ws-hygiene")
	if !wsPolicy.HumanApprovalRequired || wsPolicy.AllowSyntheticMedia {
		t.Fatalf("unsafe default workspace policy: %+v", wsPolicy)
	}
	autoPolicy := DefaultAutopilotPolicy("ws-hygiene", "linkedin")
	if autoPolicy.Enabled {
		t.Fatalf("autopilot must default to disabled: %+v", autoPolicy)
	}

	// 2. Scan migrations 0074-0079 for accidental real tokens/keys.
	schemaDir := filepath.Join("..", "..", "database", "schema")
	for _, prefix := range []string{"0074_", "0075_", "0076_", "0077_", "0078_", "0079_", "0080_", "0081_"} {
		matches, err := filepath.Glob(filepath.Join(schemaDir, prefix+"*.sql"))
		if err != nil || len(matches) == 0 {
			t.Fatalf("expected migration %s*.sql in %s", prefix, schemaDir)
		}
		raw, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatalf("failed reading %s: %v", matches[0], err)
		}
		content := string(raw)
		for _, pat := range hygieneSecretPatterns {
			if pat.MatchString(content) {
				t.Fatalf("potential secret matched %q in %s", pat.String(), matches[0])
			}
		}
	}

	// 3. Scan .env.example files when present in the repository layout.
	envCandidates := []string{
		filepath.Join("..", "..", "..", ".env.example"),
		filepath.Join("..", "..", "..", "..", "..", ".env.example"),
	}
	for _, envPath := range envCandidates {
		raw, err := os.ReadFile(envPath)
		if err != nil {
			continue
		}
		content := string(raw)
		for _, pat := range hygieneSecretPatterns {
			if pat.MatchString(content) {
				t.Fatalf("potential non-empty secret matched %q in %s", pat.String(), envPath)
			}
		}
		if strings.Contains(content, "PERSONAL_OS_SANDBOX_MODE=false") {
			t.Fatalf("%s must default PERSONAL_OS_SANDBOX_MODE=true for safe dry-run", envPath)
		}
	}
}


func TestWebhookNotificationChannel_RedactsSecretsAndRespectsSandbox(t *testing.T) {
	var hits atomic.Int32
	var lastMethod, lastContentType, lastBody string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		lastMethod = r.Method
		lastContentType = r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		lastBody = string(raw)
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("upstream failed with Bearer leaked_err_token_999"))
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	ctx := context.Background()
	msg := NotificationMessage{
		WorkspaceID: "ws-webhook",
		EventType:   NotifyDeliveryFailed,
		Title:       "Publish failed using Bearer super_secret_bearer_token",
		Body:        "Provider rejected api_key=AIzaSy123456789012345678901234567890 and token=my_secret_tok",
		Urgent:      true,
		OccurredAt:  time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC),
	}

	// 1. SandboxMode=true guarantees zero external network calls.
	sandboxCh := &WebhookNotificationChannel{
		ChannelName: "webhook",
		EndpointURL: srv.URL + "/ok",
		SandboxMode: true,
		HTTPClient:  srv.Client(),
	}
	if err := sandboxCh.Send(ctx, msg); err != nil {
		t.Fatalf("sandbox webhook Send returned unexpected error: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 external HTTP calls in SandboxMode, got %d", hits.Load())
	}

	// 2. DryRun=true also guarantees zero external network calls.
	dryCh := &WebhookNotificationChannel{
		EndpointURL: srv.URL + "/ok",
		DryRun:      true,
		HTTPClient:  srv.Client(),
	}
	if err := dryCh.Send(ctx, msg); err != nil {
		t.Fatalf("dry-run webhook Send returned unexpected error: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 external HTTP calls in DryRun, got %d", hits.Load())
	}

	// 3. Live non-sandbox webhook dispatches redacted JSON POST.
	liveCh := &WebhookNotificationChannel{
		EndpointURL: srv.URL + "/ok",
		SandboxMode: false,
		HTTPClient:  srv.Client(),
	}
	notifier := &SecretRedactingNotifier{Channels: []NotificationChannel{liveCh}}
	sent, suppressed, errs := notifier.Dispatch(ctx, msg)
	if sent != 1 || suppressed || len(errs) != 0 {
		t.Fatalf("expected live webhook Dispatch sent=1 suppressed=false errs=0, got sent=%d suppressed=%v errs=%v", sent, suppressed, errs)
	}
	if hits.Load() != 1 || lastMethod != http.MethodPost || !strings.Contains(lastContentType, "application/json") {
		t.Fatalf("unexpected webhook HTTP call: hits=%d method=%s ct=%s", hits.Load(), lastMethod, lastContentType)
	}
	for _, secret := range []string{"super_secret_bearer_token", "AIzaSy1234567890", "my_secret_tok"} {
		if strings.Contains(lastBody, secret) {
			t.Fatalf("webhook payload leaked secret %q: %s", secret, lastBody)
		}
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(lastBody), &decoded); err != nil {
		t.Fatalf("webhook payload was not valid JSON: %v (%s)", err, lastBody)
	}
	if decoded["workspace_id"] != "ws-webhook" || decoded["event_type"] != string(NotifyDeliveryFailed) {
		t.Fatalf("unexpected webhook JSON payload: %+v", decoded)
	}

	// 4. Error responses scrub both URL query secrets and response-body secrets.
	failCh := &WebhookNotificationChannel{
		EndpointURL: srv.URL + "/fail?token=url_query_secret_777",
		SandboxMode: false,
		HTTPClient:  srv.Client(),
	}
	err := failCh.Send(ctx, msg)
	if err == nil {
		t.Fatal("expected HTTP 500 webhook to return error")
	}
	for _, secret := range []string{"url_query_secret_777", "leaked_err_token_999"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("webhook error leaked secret %q: %s", secret, err.Error())
		}
	}

	// 5. NewNotifierFromEnv respects sandboxMode vs live env var.
	t.Setenv("PERSONAL_OS_NOTIFY_WEBHOOK_URL", srv.URL+"/ok")
	sbNotifier := NewNotifierFromEnv(true)
	if len(sbNotifier.Channels) != 1 {
		t.Fatalf("expected only in_app dry-run channel in sandbox mode, got %d", len(sbNotifier.Channels))
	}
	liveNotifier := NewNotifierFromEnv(false)
	if len(liveNotifier.Channels) != 2 || liveNotifier.Channels[1].Name() != "webhook" {
		t.Fatalf("expected in_app + webhook channels in live mode, got %d", len(liveNotifier.Channels))
	}
}
