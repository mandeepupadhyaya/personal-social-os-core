package platform

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// X returns DM event timestamps with fractional seconds, which time.RFC3339
// rejects. The collected message must keep its sent time.
func TestNativePostAndMessageTimesSurviveProviderLayouts(t *testing.T) {
	t.Run("x direct message", func(t *testing.T) {
		// Override SSRF-guarded package httpClient so mock requests do not trip
		// loopback blocking after X migrated to doSignedRequestObserved (a0db61cb2).
		original := httpClient
		t.Cleanup(func() { httpClient = original })
		httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			require.Equal(t, "/2/dm_events", r.URL.Path)
			return jsonResponse(r, `{"data":[{"id":"event-1","text":"hello","created_at":"2026-10-20T09:00:00.000Z","sender_id":"222","dm_conversation_id":"111-222","event_type":"MessageCreate"}],"includes":{"users":[{"id":"222","username":"friend","name":"Friend"}]}}`), nil
		})}
		adapter := NewXAdapter("consumer", "secret", "")
		defer close(adapter.cleanupDone)
		adapter.apiBaseURL = "https://api.x.com"
		result, err := adapter.FetchMessages(t.Context(), "access|secret", FetchMessagesRequest{AccountID: "111"})
		require.NoError(t, err)
		require.Len(t, result.Conversations, 1)
		require.Len(t, result.Conversations[0].Messages, 1)
		require.True(t, result.Conversations[0].Messages[0].RemoteCreatedAt.Equal(time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)))
	})

	// Mastodon status timestamps include milliseconds too.
	t.Run("mastodon native post", func(t *testing.T) {
		original := httpClient
		t.Cleanup(func() { httpClient = original })
		httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			require.Contains(t, r.URL.Path, "/api/v1/accounts/me/statuses")
			return jsonResponse(r, `[{"id":"1","created_at":"2026-10-20T09:00:00.000Z","content":"<p>hello</p>","url":"https://social.example/@me/1","account":{"id":"me"}}]`), nil
		})}
		reader, ok := NewNativePostReader("mastodon", "https://social.example")
		require.True(t, ok)
		page, err := reader.ListNativePosts(t.Context(), "token", NativePostRequest{AccountID: "me", InstanceURL: "https://social.example", PageSize: 10})
		require.NoError(t, err)
		require.Len(t, page.Items, 1, "a fractional status timestamp must not skip the post")
		require.True(t, page.Items[0].PublishedAt.Equal(time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)))
	})
}

func TestGoogleOAuthReauthenticationSubtype(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusOK} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			stubGoogleBusinessClient(t, func(req *http.Request) (*http.Response, error) {
				resp := jsonResponse(req, `{"error":"invalid_grant","error_subtype":"invalid_rapt","error_description":"private provider detail"}`)
				resp.StatusCode = status
				return resp, nil
			})
			_, err := exchangeGoogleOAuthToken(t.Context(), map[string]string{"grant_type": "refresh_token"}, "refresh")
			var providerErr *HTTPError
			require.True(t, errors.As(err, &providerErr))
			require.Equal(t, "google:invalid_rapt", providerErr.Code)
			require.Equal(t, http.StatusUnauthorized, providerErr.StatusCode)
			require.NotContains(t, err.Error(), "private provider detail")
		})
	}
}
