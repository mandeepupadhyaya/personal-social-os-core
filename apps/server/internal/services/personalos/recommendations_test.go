package personalos

import (
	"strings"
	"testing"
	"time"
)

func TestRecommendations_InsufficientDataNeverFabricatesMetrics(t *testing.T) {
	rec := GenerateDeterministicRecommendations("instagram", []PillarMetric{{
		PillarLabel: "build-log",
		Snapshot: OfficialMetricSnapshot{
			Platform: "instagram", Source: AnalyticsSourceOfficialAPI, Impressions: 100, Likes: 10,
		},
	}}, []DestinationDelivery{
		{Platform: "instagram", State: DeliverySkipped},
		{Platform: "instagram", State: DeliverySkipped},
		{Platform: "instagram", State: DeliveryPublished},
	}, 3)

	if !rec.InsufficientData {
		t.Fatalf("expected InsufficientData=true with only 1 official snapshot")
	}
	if rec.ObservedEngagementPct != 0 || rec.TopPillar != "" {
		t.Fatalf("expected zero fabricated metrics when insufficient data, got %+v", rec)
	}
	if !strings.Contains(rec.CadenceAdvice, "Reduce weekly cadence") {
		t.Fatalf("expected cadence reduction advice on 2/3 skipped slots, got %q", rec.CadenceAdvice)
	}
}

func TestRecommendations_ComputesTopPillarAndWindowFromOfficialAPIOnly(t *testing.T) {
	base := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	metrics := []PillarMetric{
		{PillarLabel: "architecture", Snapshot: OfficialMetricSnapshot{Platform: "x", Source: AnalyticsSourceOfficialAPI, Impressions: 1000, Likes: 80, Comments: 10, Shares: 10, CollectedAt: base}},
		{PillarLabel: "architecture", Snapshot: OfficialMetricSnapshot{Platform: "x", Source: AnalyticsSourceOfficialAPI, Impressions: 500, Likes: 40, Comments: 5, Shares: 5, CollectedAt: base.Add(24 * time.Hour)}},
		{PillarLabel: "updates", Snapshot: OfficialMetricSnapshot{Platform: "x", Source: AnalyticsSourceOfficialAPI, Impressions: 1000, Likes: 20, CollectedAt: base.Add(3 * time.Hour)}},
		// Non-official scraped entry must be ignored completely
		{PillarLabel: "scraped-fake", Snapshot: OfficialMetricSnapshot{Platform: "x", Source: "scraped", Impressions: 10, Likes: 9999, CollectedAt: base.Add(5 * time.Hour)}},
	}

	rec := GenerateDeterministicRecommendations("x", metrics, nil, 3)
	if rec.InsufficientData {
		t.Fatalf("expected sufficient data with 3 official snapshots")
	}
	if rec.SampleSize != 3 {
		t.Fatalf("expected scraped snapshot ignored (SampleSize=3), got %d", rec.SampleSize)
	}
	if rec.TopPillar != "architecture" {
		t.Fatalf("expected TopPillar=architecture, got %q", rec.TopPillar)
	}
	if !strings.Contains(rec.WindowAdvice, "14:00 UTC") {
		t.Fatalf("expected 14:00 UTC window advice, got %q", rec.WindowAdvice)
	}
}
