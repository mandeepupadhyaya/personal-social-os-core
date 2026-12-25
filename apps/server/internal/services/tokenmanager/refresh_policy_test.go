package tokenmanager

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAdaptiveRefreshLeadTime(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	// 60-day IG / Threads / LinkedIn token refreshes 7 days before expiry (Day 53).
	require.Equal(t, 7*24*time.Hour, adaptiveRefreshLeadTime(now, now.Add(60*24*time.Hour)))
	require.Equal(t, 7*24*time.Hour, adaptiveRefreshLeadTime(now, now.Add(14*24*time.Hour)))

	// Medium-lived tokens (3-13 days remaining) refresh 24 hours before expiry.
	require.Equal(t, 24*time.Hour, adaptiveRefreshLeadTime(now, now.Add(7*24*time.Hour)))
	require.Equal(t, 24*time.Hour, adaptiveRefreshLeadTime(now, now.Add(3*24*time.Hour)))

	// Short-lived tokens (e.g. X 2-hour tokens) keep the 5-minute lead time.
	require.Equal(t, 5*time.Minute, adaptiveRefreshLeadTime(now, now.Add(2*time.Hour)))
	require.Equal(t, 5*time.Minute, adaptiveRefreshLeadTime(now, now.Add(20*time.Minute)))
}

func TestShouldProactivelyRefresh(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	// Fresh 60-day token: wait until later.
	require.False(t, shouldProactivelyRefresh(now, now.Add(60*24*time.Hour), now))

	// Active 54-day-old 60-day token with 6 days remaining: refresh silently.
	require.True(t, shouldProactivelyRefresh(now, now.Add(6*24*time.Hour), now.Add(-54*24*time.Hour)))

	// Meta minimum age rule: brand-new token (<24h old) does not trigger early 7-day refresh.
	require.False(t, shouldProactivelyRefresh(now, now.Add(5*24*time.Hour), now.Add(-2*time.Hour)))

	// Short-lived token within 5 minutes of expiry refreshes regardless of age.
	require.True(t, shouldProactivelyRefresh(now, now.Add(3*time.Minute), now.Add(-1*time.Hour)))

	// Zero expiry never triggers proactive refresh.
	require.False(t, shouldProactivelyRefresh(now, time.Time{}, now.Add(-30*24*time.Hour)))
}
