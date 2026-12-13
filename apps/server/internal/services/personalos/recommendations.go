package personalos

import (
	"fmt"
	"sort"
)

const DefaultMinRecommendationSample = 3

// PillarMetric pairs a verified official-API snapshot with its content-pillar label.
type PillarMetric struct {
	PillarLabel string                 `json:"pillar_label"`
	Snapshot    OfficialMetricSnapshot `json:"snapshot"`
}

// PlatformRecommendation holds deterministic, evidence-backed guidance with zero fabricated metrics.
type PlatformRecommendation struct {
	Platform              string  `json:"platform"`
	SampleSize            int     `json:"sample_size"`
	SkippedSlotCount      int     `json:"skipped_slot_count"`
	InsufficientData      bool    `json:"insufficient_data"`
	ObservedEngagementPct float64 `json:"observed_engagement_pct"`
	TopPillar             string  `json:"top_pillar,omitempty"`
	CadenceAdvice         string  `json:"cadence_advice"`
	WindowAdvice          string  `json:"window_advice"`
}

// GenerateDeterministicRecommendations computes cadence, window, and pillar guidance
// strictly from verified official-API snapshots and skipped-slot history.
// When sample size is below minSample, it reports InsufficientData instead of fabricating numbers.
func GenerateDeterministicRecommendations(
	platform string,
	metrics []PillarMetric,
	deliveries []DestinationDelivery,
	minSample int,
) PlatformRecommendation {
	if minSample <= 0 {
		minSample = DefaultMinRecommendationSample
	}

	var official []PillarMetric
	for _, m := range metrics {
		if m.Snapshot.Platform == platform && m.Snapshot.Source == AnalyticsSourceOfficialAPI {
			official = append(official, m)
		}
	}

	var skipped, totalSlots int
	for _, d := range deliveries {
		if d.Platform != platform {
			continue
		}
		totalSlots++
		if d.State == DeliverySkipped {
			skipped++
		}
	}

	rec := PlatformRecommendation{
		Platform:         platform,
		SampleSize:       len(official),
		SkippedSlotCount: skipped,
	}

	if totalSlots > 0 && float64(skipped)/float64(totalSlots) >= 0.40 {
		rec.CadenceAdvice = fmt.Sprintf("High intentional skip ratio (%d/%d slots). Reduce weekly cadence so slots match authentic material.", skipped, totalSlots)
	} else {
		rec.CadenceAdvice = "Current cadence aligns with authentic publishing volume."
	}

	if len(official) < minSample {
		rec.InsufficientData = true
		rec.WindowAdvice = fmt.Sprintf("Need at least %d official-API snapshots before recommending window shifts (have %d).", minSample, len(official))
		return rec
	}

	var totalImpr, totalEng int64
	pillarRates := map[string][]float64{}
	hourEngagement := map[int]int64{}

	for _, m := range official {
		eng := m.Snapshot.Likes + m.Snapshot.Comments + m.Snapshot.Shares
		totalImpr += m.Snapshot.Impressions
		totalEng += eng
		hourEngagement[m.Snapshot.CollectedAt.UTC().Hour()] += eng
		if m.PillarLabel != "" && m.Snapshot.Impressions > 0 {
			rate := (float64(eng) / float64(m.Snapshot.Impressions)) * 100.0
			pillarRates[m.PillarLabel] = append(pillarRates[m.PillarLabel], rate)
		}
	}

	if totalImpr > 0 {
		rec.ObservedEngagementPct = float64(int((float64(totalEng)/float64(totalImpr))*10000)) / 100.0
	}

	// Select highest mean engagement-rate pillar deterministically
	if len(pillarRates) > 0 {
		pillars := make([]string, 0, len(pillarRates))
		for k := range pillarRates {
			pillars = append(pillars, k)
		}
		sort.Strings(pillars)
		bestPillar := ""
		bestMean := -1.0
		for _, p := range pillars {
			rates := pillarRates[p]
			sum := 0.0
			for _, r := range rates {
				sum += r
			}
			mean := sum / float64(len(rates))
			if mean > bestMean {
				bestMean = mean
				bestPillar = p
			}
		}
		rec.TopPillar = bestPillar
	}

	bestHour := -1
	var bestHourEng int64 = -1
	hours := make([]int, 0, len(hourEngagement))
	for h := range hourEngagement {
		hours = append(hours, h)
	}
	sort.Ints(hours)
	for _, h := range hours {
		if hourEngagement[h] > bestHourEng {
			bestHourEng = hourEngagement[h]
			bestHour = h
		}
	}
	if bestHour >= 0 {
		rec.WindowAdvice = fmt.Sprintf("Highest observed official-API engagement clustered around %02d:00 UTC.", bestHour)
	}

	return rec
}
