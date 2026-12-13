package personalos

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

type NotificationEventType string

const (
	NotifyApprovalRequested  NotificationEventType = "approval_requested"
	NotifyDeliveryFailed     NotificationEventType = "delivery_failed"
	NotifyReconciliationNeed NotificationEventType = "reconciliation_required"
	NotifyAccountDegraded    NotificationEventType = "account_degraded"
	NotifySlotSkipped        NotificationEventType = "slot_skipped"
	NotifyPublishSucceeded   NotificationEventType = "publish_succeeded"
)

type NotificationMessage struct {
	WorkspaceID string
	EventType   NotificationEventType
	Title       string
	Body        string
	Urgent      bool
	OccurredAt  time.Time
}

// NotificationChannel is a decoupled Shoutrrr-inspired fan-out sink.
type NotificationChannel interface {
	Name() string
	Send(ctx context.Context, msg NotificationMessage) error
}

// QuietHoursConfig suppresses non-urgent notifications during rest hours.
type QuietHoursConfig struct {
	Enabled   bool   `json:"enabled" required:"false"`
	StartHour int    `json:"start_hour" required:"false"` // e.g. 22
	EndHour   int    `json:"end_hour" required:"false"`   // e.g. 8
	Timezone  string `json:"timezone,omitempty" required:"false"`
}

// SecretRedactingNotifier fans out sanitized notifications while respecting quiet hours.
type SecretRedactingNotifier struct {
	Channels   []NotificationChannel
	QuietHours QuietHoursConfig
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`AIza[0-9A-Za-z_\-]{20,}`),
	regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9\-._~+/]+=*`),
	regexp.MustCompile(`sk-[A-Za-z0-9]{16,}`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`(?i)(api[_-]?key|access[_-]?token|refresh[_-]?token|oauth[_-]?token|token|secret|password)\s*[:=]\s*[^\s,;\"&]+`),
}

// RedactSecrets scrubs API keys, Bearer tokens, OAuth secrets, query tokens, and passwords before dispatch or logging.
func RedactSecrets(input string) string {
	out := input
	for _, re := range secretPatterns {
		out = re.ReplaceAllStringFunc(out, func(match string) string {
			if idx := strings.IndexAny(match, ":="); idx > 0 && !strings.HasPrefix(strings.ToLower(match), "bearer ") {
				return match[:idx+1] + "[REDACTED]"
			}
			return "[REDACTED]"
		})
	}
	return out
}

func (n *SecretRedactingNotifier) IsQuietHour(at time.Time) bool {
	if !n.QuietHours.Enabled {
		return false
	}
	loc, err := time.LoadLocation(n.QuietHours.Timezone)
	if err != nil || n.QuietHours.Timezone == "" {
		loc = time.UTC
	}
	hour := at.In(loc).Hour()
	start, end := n.QuietHours.StartHour, n.QuietHours.EndHour
	if start == end {
		return false
	}
	if start < end {
		return hour >= start && hour < end
	}
	// Overnight wrap (e.g. 22:00 -> 08:00)
	return hour >= start || hour < end
}

// Dispatch sanitizes title/body and fans out to all channels unless suppressed by quiet hours.
func (n *SecretRedactingNotifier) Dispatch(ctx context.Context, msg NotificationMessage) (sentCount int, suppressed bool, errs []error) {
	ts := msg.OccurredAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	if !msg.Urgent && n.IsQuietHour(ts) {
		return 0, true, nil
	}

	sanitized := NotificationMessage{
		WorkspaceID: msg.WorkspaceID,
		EventType:   msg.EventType,
		Title:       RedactSecrets(msg.Title),
		Body:        RedactSecrets(msg.Body),
		Urgent:      msg.Urgent,
		OccurredAt:  ts,
	}

	for _, ch := range n.Channels {
		if ch == nil {
			continue
		}
		if err := ch.Send(ctx, sanitized); err != nil {
			errs = append(errs, err)
			continue
		}
		sentCount++
	}
	return sentCount, false, errs
}

// WebhookNotificationChannel posts secret-redacted JSON alerts to a configured HTTP webhook.
// It guarantees zero external network calls when SandboxMode or DryRun is enabled.
type WebhookNotificationChannel struct {
	ChannelName string
	EndpointURL string
	SandboxMode bool
	DryRun      bool
	HTTPClient  *http.Client
}

func (w *WebhookNotificationChannel) Name() string {
	if strings.TrimSpace(w.ChannelName) == "" {
		return "webhook"
	}
	return strings.TrimSpace(w.ChannelName)
}

func (w *WebhookNotificationChannel) Send(ctx context.Context, msg NotificationMessage) error {
	endpoint := strings.TrimSpace(w.EndpointURL)
	if w.SandboxMode || w.DryRun || endpoint == "" {
		return nil
	}
	ts := msg.OccurredAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	payload := map[string]any{
		"workspace_id": msg.WorkspaceID,
		"event_type":   string(msg.EventType),
		"title":        RedactSecrets(msg.Title),
		"body":         RedactSecrets(msg.Body),
		"urgent":       msg.Urgent,
		"occurred_at":  ts.UTC().Format(time.RFC3339),
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal webhook notification: %s", RedactSecrets(err.Error()))
	}

	client := w.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("build webhook request: %s", RedactSecrets(err.Error()))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("webhook dispatch failed: %s", RedactSecrets(err.Error()))
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("webhook %s returned HTTP %d: %s", RedactSecrets(endpoint), resp.StatusCode, RedactSecrets(strings.TrimSpace(string(snippet))))
	}
	return nil
}

// NewNotifierFromEnv constructs the Personal Social OS notifier with in_app dry-run capture
// plus an optional live WebhookNotificationChannel when PERSONAL_OS_NOTIFY_WEBHOOK_URL is set
// and sandboxMode is false.
func NewNotifierFromEnv(sandboxMode bool) *SecretRedactingNotifier {
	channels := []NotificationChannel{
		&DryRunNotificationChannel{ChannelName: "in_app"},
	}
	if webhookURL := strings.TrimSpace(os.Getenv("PERSONAL_OS_NOTIFY_WEBHOOK_URL")); !sandboxMode && webhookURL != "" {
		channels = append(channels, &WebhookNotificationChannel{
			ChannelName: "webhook",
			EndpointURL: webhookURL,
			SandboxMode: false,
		})
	}
	return &SecretRedactingNotifier{Channels: channels}
}
