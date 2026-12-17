package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// LiveStory represents an active (24-hour) story returned by a provider along
// with best-effort engagement insights when the account has insights scopes.
type LiveStory struct {
	ID                string `json:"id"`
	MediaType         string `json:"media_type,omitempty"`
	MediaURL          string `json:"media_url,omitempty"`
	ThumbnailURL      string `json:"thumbnail_url,omitempty"`
	Permalink         string `json:"permalink,omitempty"`
	Caption           string `json:"caption,omitempty"`
	Timestamp         string `json:"timestamp,omitempty"`
	InsightsAvailable bool   `json:"insights_available"`
	Views             int64  `json:"views"`
	Reach             int64  `json:"reach"`
	Replies           int64  `json:"replies"`
	Shares            int64  `json:"shares"`
	Interactions      int64  `json:"interactions"`
	InsightsErrorCode string `json:"insights_error_code,omitempty"`
	InsightsError     string `json:"insights_error,omitempty"`
}

// LiveStoryReader is implemented by providers that expose active 24h stories.
type LiveStoryReader interface {
	ListLiveStories(ctx context.Context, accessToken, accountID string) ([]LiveStory, error)
}

func (i *InstagramAdapter) ListLiveStories(ctx context.Context, accessToken, accountID string) ([]LiveStory, error) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return nil, fmt.Errorf("instagram account id is required")
	}
	query := url.Values{
		"fields":              {"id,media_type,media_url,thumbnail_url,timestamp,permalink,caption"},
		oauthParamAccessToken: {accessToken},
	}
	body, err := doMetaRequest(ctx, http.MethodGet, i.graphURL(url.PathEscape(accountID)+"/stories")+"?"+query.Encode(), nil, nil)
	if err != nil {
		return nil, fmt.Errorf("instagram live stories: %w", normalizeMetaPublishError(err))
	}
	var resp struct {
		Data []struct {
			ID           string `json:"id"`
			MediaType    string `json:"media_type"`
			MediaURL     string `json:"media_url"`
			ThumbnailURL string `json:"thumbnail_url"`
			Timestamp    string `json:"timestamp"`
			Permalink    string `json:"permalink"`
			Caption      string `json:"caption"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decoding instagram live stories: %w", err)
	}
	limit := len(resp.Data)
	if limit > 10 {
		limit = 10
	}
	stories := make([]LiveStory, 0, limit)
	for _, item := range resp.Data[:limit] {
		story := LiveStory{
			ID:           strings.TrimSpace(item.ID),
			MediaType:    strings.TrimSpace(item.MediaType),
			MediaURL:     strings.TrimSpace(item.MediaURL),
			ThumbnailURL: strings.TrimSpace(item.ThumbnailURL),
			Permalink:    strings.TrimSpace(item.Permalink),
			Caption:      strings.TrimSpace(item.Caption),
			Timestamp:    strings.TrimSpace(item.Timestamp),
		}
		if story.ID != "" {
			insightsResp, insErr := fetchMetaInsights(
				ctx,
				i.graphURL(url.PathEscape(story.ID)+"/insights"),
				accessToken,
				[]string{"views", "reach", "replies", "shares", "total_interactions"},
			)
			if insErr == nil {
				story.InsightsAvailable = true
				for _, metric := range insightsResp.Data {
					raw := metric.TotalValue.Value
					if len(raw) == 0 && len(metric.Values) > 0 {
						raw = metric.Values[len(metric.Values)-1].Value
					}
					val, ok := analyticsInt(raw)
					if !ok {
						continue
					}
					switch metric.Name {
					case "views":
						story.Views = val
					case "reach":
						story.Reach = val
					case "replies":
						story.Replies = val
					case "shares":
						story.Shares = val
					case "total_interactions":
						story.Interactions = val
					}
				}
			} else {
				errText := strings.TrimSpace(insErr.Error())
				low := strings.ToLower(errText)
				if strings.Contains(low, "missing_scope") || strings.Contains(low, "permission") || strings.Contains(low, "(#10)") || strings.Contains(low, "(#200)") || strings.Contains(low, "manage_insights") {
					story.InsightsErrorCode = "missing_scope"
				} else {
					story.InsightsErrorCode = "unavailable"
				}
				if len(errText) > 220 {
					errText = errText[:220] + "…"
				}
				story.InsightsError = errText
			}
		}
		stories = append(stories, story)
	}
	return stories, nil
}
