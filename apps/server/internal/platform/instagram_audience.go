package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// AudienceBucket represents a single demographic slice (e.g. a city, country, or age/gender bucket).
type AudienceBucket struct {
	Label string  `json:"label"`
	Count int64   `json:"count"`
	Pct   float64 `json:"pct"`
}

// AudienceInsights captures account-level reach and follower demographics.
type AudienceInsights struct {
	Reach28d              int64            `json:"reach_28d"`
	AccountsEngaged28d    int64            `json:"accounts_engaged_28d"`
	TopCountries          []AudienceBucket `json:"top_countries"`
	TopCities             []AudienceBucket `json:"top_cities"`
	AgeGender             []AudienceBucket `json:"age_gender"`
	DemographicsAvailable bool             `json:"demographics_available"`
	ErrorCode             string           `json:"error_code,omitempty"`
	ErrorMessage          string           `json:"error_message,omitempty"`
}

// AudienceInsightsReader is implemented by providers that expose account audience demographics.
type AudienceInsightsReader interface {
	FetchAudienceInsights(ctx context.Context, accessToken, accountID string) (AudienceInsights, error)
}

type metaDemographicResponse struct {
	Data []struct {
		Name       string `json:"name"`
		TotalValue struct {
			Value      json.RawMessage `json:"value"`
			Breakdowns []struct {
				DimensionKeys []string `json:"dimension_keys"`
				Results       []struct {
					DimensionValues []string        `json:"dimension_values"`
					Value           json.RawMessage `json:"value"`
				} `json:"results"`
			} `json:"breakdowns"`
		} `json:"total_value"`
	} `json:"data"`
}

func (i *InstagramAdapter) FetchAudienceInsights(ctx context.Context, accessToken, accountID string) (AudienceInsights, error) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return AudienceInsights{}, fmt.Errorf("instagram account id is required")
	}
	out := AudienceInsights{
		TopCountries: []AudienceBucket{},
		TopCities:    []AudienceBucket{},
		AgeGender:    []AudienceBucket{},
	}

	// 1. Account-level 28-day reach and accounts engaged.
	now := time.Now().UTC()
	since := now.Add(-28 * 24 * time.Hour).Unix()
	until := now.Unix()
	reachQuery := url.Values{
		"metric":              {"reach,accounts_engaged"},
		"period":              {"day"},
		"metric_type":         {"total_value"},
		"since":               {fmt.Sprintf("%d", since)},
		"until":               {fmt.Sprintf("%d", until)},
		oauthParamAccessToken: {accessToken},
	}
	if body, err := doMetaRequest(ctx, http.MethodGet, i.graphURL(url.PathEscape(accountID)+"/insights")+"?"+reachQuery.Encode(), nil, nil); err == nil {
		var resp metaDemographicResponse
		if json.Unmarshal(body, &resp) == nil {
			for _, m := range resp.Data {
				if val, ok := analyticsInt(m.TotalValue.Value); ok {
					switch m.Name {
					case "reach":
						out.Reach28d = val
					case "accounts_engaged":
						out.AccountsEngaged28d = val
					}
				}
			}
		}
	}

	// 2. Follower demographics by country, city, and age/gender (requires 100+ followers & insights scope).
	var firstErr error
	fetchBreakdown := func(breakdown string, maxItems int) []AudienceBucket {
		q := url.Values{
			"metric":              {"follower_demographics"},
			"period":              {"lifetime"},
			"metric_type":         {"total_value"},
			"breakdown":           {breakdown},
			oauthParamAccessToken: {accessToken},
		}
		body, err := doMetaRequest(ctx, http.MethodGet, i.graphURL(url.PathEscape(accountID)+"/insights")+"?"+q.Encode(), nil, nil)
		if err != nil {
			if firstErr == nil {
				firstErr = normalizeMetaPublishError(err)
			}
			return []AudienceBucket{}
		}
		var resp metaDemographicResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			return []AudienceBucket{}
		}
		var raw []AudienceBucket
		var sum int64
		for _, m := range resp.Data {
			for _, bd := range m.TotalValue.Breakdowns {
				for _, res := range bd.Results {
					val, ok := analyticsInt(res.Value)
					if !ok || val <= 0 {
						continue
					}
					label := strings.Join(res.DimensionValues, " · ")
					if strings.TrimSpace(label) == "" {
						continue
					}
					raw = append(raw, AudienceBucket{Label: label, Count: val})
					sum += val
				}
			}
		}
		sort.Slice(raw, func(a, b int) bool { return raw[a].Count > raw[b].Count })
		if len(raw) > maxItems {
			raw = raw[:maxItems]
		}
		if sum > 0 {
			for idx := range raw {
				raw[idx].Pct = float64(int((float64(raw[idx].Count)/float64(sum))*1000+0.5)) / 10
			}
		}
		return raw
	}

	out.TopCities = fetchBreakdown("city", 5)
	out.TopCountries = fetchBreakdown("country", 5)
	out.AgeGender = fetchBreakdown("age,gender", 6)

	if len(out.TopCities) > 0 || len(out.TopCountries) > 0 || len(out.AgeGender) > 0 {
		out.DemographicsAvailable = true
	} else if firstErr != nil {
		msg := strings.TrimSpace(firstErr.Error())
		low := strings.ToLower(msg)
		if strings.Contains(low, "missing_scope") || strings.Contains(low, "permission") || strings.Contains(low, "(#10)") || strings.Contains(low, "(#200)") || strings.Contains(low, "manage_insights") {
			out.ErrorCode = "missing_scope"
		} else {
			out.ErrorCode = "unavailable"
		}
		if len(msg) > 220 {
			msg = msg[:220] + "…"
		}
		out.ErrorMessage = msg
	}
	return out, nil
}
