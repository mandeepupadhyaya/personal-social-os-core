package personalos

import "testing"

func TestApproval_MandatoryByDefaultBlocksUnapprovedDispatch(t *testing.T) {
	policy := DefaultWorkspacePolicy("ws-1")
	approval := NewPublicationApproval("ws-1", "pub-1", policy)

	if approval.State != ApprovalPending {
		t.Fatalf("expected pending_approval by default, got %s", approval.State)
	}
	if err := EnsureDispatchAllowed(policy, "x", approval); err == nil {
		t.Fatalf("expected unapproved publication to be blocked")
	}

	if err := approval.Approve("user-mandeep", "looks authentic"); err != nil {
		t.Fatalf("unexpected approve error: %v", err)
	}
	if err := EnsureDispatchAllowed(policy, "x", approval); err != nil {
		t.Fatalf("expected approved publication to pass, got %v", err)
	}
}

func TestApproval_WorkspaceAndPlatformPauseBlockDispatchEvenWhenApproved(t *testing.T) {
	policy := DefaultWorkspacePolicy("ws-1")
	approval := NewPublicationApproval("ws-1", "pub-2", policy)
	_ = approval.Approve("user-mandeep", "approved")

	policy.PausedPlatforms["linkedin"] = true
	if err := EnsureDispatchAllowed(policy, "linkedin", approval); err == nil {
		t.Fatalf("expected paused platform to block dispatch")
	}
	if err := EnsureDispatchAllowed(policy, "x", approval); err != nil {
		t.Fatalf("expected unpaused sibling platform to pass, got %v", err)
	}

	policy.WorkspacePaused = true
	if err := EnsureDispatchAllowed(policy, "x", approval); err == nil {
		t.Fatalf("expected workspace pause to block all platforms")
	}
}

func TestApproval_SkippedSlotIsBlockedFromDispatch(t *testing.T) {
	policy := DefaultWorkspacePolicy("ws-1")
	approval := NewPublicationApproval("ws-1", "pub-3", policy)
	_ = approval.Skip("no authentic media for slot")

	if err := EnsureDispatchAllowed(policy, "instagram", approval); err == nil {
		t.Fatalf("expected skipped publication to be blocked from dispatch")
	}
}

func TestApproval_RejectedAndSkippedAlwaysBlockedEvenWhenHumanApprovalDisabled(t *testing.T) {
	policy := DefaultWorkspacePolicy("ws-1")
	policy.HumanApprovalRequired = false

	rejected := PublicationApproval{
		WorkspaceID:   "ws-1",
		PublicationID: "pub-rejected",
		State:         ApprovalRejected,
		Reason:        "rejected by human reviewer",
	}
	if err := EnsureDispatchAllowed(policy, "linkedin", rejected); err == nil {
		t.Fatalf("expected explicitly rejected publication to be blocked even when HumanApprovalRequired is false")
	}

	skipped := PublicationApproval{
		WorkspaceID:   "ws-1",
		PublicationID: "pub-skipped",
		State:         ApprovalSkipped,
		Reason:        "intentionally skipped slot",
	}
	if err := EnsureDispatchAllowed(policy, "linkedin", skipped); err == nil {
		t.Fatalf("expected skipped publication to be blocked even when HumanApprovalRequired is false")
	}
}
