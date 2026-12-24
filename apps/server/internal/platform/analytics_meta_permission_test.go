package platform

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestInstagramFetchContentAnalytics_ShortCircuitsOnPermissionError(t *testing.T) {
	originalClient := httpClient
	t.Cleanup(func() { httpClient = originalClient })
	var insightCalls atomic.Int32
	httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "/insights") {
			insightCalls.Add(1)
			return jsonResponseWithStatus(req, http.StatusForbidden, `{"error":{"message":"Application does not have permission for this action","type":"OAuthException","code":10}}`), nil
		}
		return jsonResponse(req, `{"like_count":20,"comments_count":15}`), nil
	})}

	adapter := NewInstagramAdapter("cid", "secret", "https://example.com/cb")
	vals, err := adapter.FetchContentAnalytics(context.Background(), "tok", ContentAnalyticsRequest{
		AccountID:   "ig-1",
		ExternalIDs: []string{"17901311424419350"},
	})
	if err != nil {
		t.Fatalf("expected likes/comments to succeed despite insights 403, got err=%v", err)
	}
	if vals[MetricLikes] != 20 || vals[MetricComments] != 15 {
		t.Fatalf("expected likes=20 comments=15, got %+v", vals)
	}
	if got := insightCalls.Load(); got != 1 {
		t.Fatalf("expected immediate short-circuit after 1 insights 403 call, got %d calls", got)
	}
}
