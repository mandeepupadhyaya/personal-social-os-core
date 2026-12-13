package personalos

import "testing"

func TestMediaPreflight_InstagramBlocksWithoutAuthenticMedia(t *testing.T) {
	policy := DefaultWorkspacePolicy("ws-1")
	res := RunMediaPreflight(PreflightRequest{
		Platform: "instagram",
		Caption:  "Shipping Personal Social OS Stage 3.",
		Media:    nil,
		Policy:   policy,
	})
	if res.Passed {
		t.Fatalf("expected Instagram preflight to fail without media")
	}
	if !res.RecommendSkip {
		t.Fatalf("expected RecommendSkip=true when Instagram lacks authentic media")
	}
}

func TestMediaPreflight_BlocksSyntheticImagesForOrdinaryPosts(t *testing.T) {
	policy := DefaultWorkspacePolicy("ws-1")
	_, err := RegisterOriginalMedia("ws-1", "m-syn", "ai.png", "image/png", []byte("fake"), ProvenanceAIGenerated)
	if err == nil {
		t.Fatalf("expected RegisterOriginalMedia to reject ai_generated provenance")
	}

	res := RunMediaPreflight(PreflightRequest{
		Platform: "instagram",
		Caption:  "Caption with synthetic image",
		Media: []OriginalMediaAsset{{
			MediaID:          "m-syn",
			OriginalFilename: "ai.png",
			Provenance:       ProvenanceAIGenerated,
			IsImmutable:      true,
		}},
		Policy: policy,
	})
	if res.Passed {
		t.Fatalf("expected synthetic media to fail preflight")
	}
}

func TestMediaPreflight_PassesInstagramWithImmutableOriginalAndAllowsTextOnlyXThreads(t *testing.T) {
	policy := DefaultWorkspacePolicy("ws-1")
	orig, err := RegisterOriginalMedia("ws-1", "m-1", "desk.jpg", "image/jpeg", []byte("real-photo-bytes"), ProvenanceUserOriginal)
	if err != nil {
		t.Fatalf("unexpected register error: %v", err)
	}

	igRes := RunMediaPreflight(PreflightRequest{
		Platform: "instagram",
		Caption:  "Real desk snapshot.",
		Media:    []OriginalMediaAsset{*orig},
		Policy:   policy,
	})
	if !igRes.Passed {
		t.Fatalf("expected Instagram with authentic original to pass, got %+v", igRes.BlockingReasons)
	}

	for _, plat := range []string{"x", "threads"} {
		res := RunMediaPreflight(PreflightRequest{
			Platform: plat,
			Caption:  "Concise authentic text-only update.",
			Media:    nil,
			Policy:   policy,
		})
		if !res.Passed {
			t.Fatalf("expected text-only %s post to pass, got %+v", plat, res.BlockingReasons)
		}
	}
}
