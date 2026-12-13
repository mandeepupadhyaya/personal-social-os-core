package personalos

import (
	"errors"
	"fmt"
	"time"
)

type ApprovalState string

const (
	ApprovalPending  ApprovalState = "pending_approval"
	ApprovalApproved ApprovalState = "approved"
	ApprovalRejected ApprovalState = "rejected"
	ApprovalSkipped  ApprovalState = "skipped"
)

// WorkspacePolicy mirrors personal_os_workspace_policies (migration 0074)
// and integrates with OpenPost migrations 0072/0073 pause states.
type WorkspacePolicy struct {
	WorkspaceID           string
	HumanApprovalRequired bool
	AllowSyntheticMedia   bool
	WorkspacePaused       bool
	PausedPlatforms       map[string]bool
}

// DefaultWorkspacePolicy enforces personal-first safety defaults.
func DefaultWorkspacePolicy(workspaceID string) WorkspacePolicy {
	return WorkspacePolicy{
		WorkspaceID:           workspaceID,
		HumanApprovalRequired: true,
		AllowSyntheticMedia:   false,
		WorkspacePaused:       false,
		PausedPlatforms:       map[string]bool{},
	}
}

// PublicationApproval tracks mandatory human review before scheduling/publishing.
type PublicationApproval struct {
	PublicationID    string
	WorkspaceID      string
	State            ApprovalState
	ApprovedByUserID string
	ApprovedAt       *time.Time
	Reason           string
}

// NewPublicationApproval initializes every new publication in pending_approval by default.
func NewPublicationApproval(workspaceID, publicationID string, policy WorkspacePolicy) PublicationApproval {
	if policy.HumanApprovalRequired {
		return PublicationApproval{
			PublicationID: publicationID,
			WorkspaceID:   workspaceID,
			State:         ApprovalPending,
			Reason:        "human approval required by workspace default",
		}
	}
	now := time.Now().UTC()
	return PublicationApproval{
		PublicationID: publicationID,
		WorkspaceID:   workspaceID,
		State:         ApprovalApproved,
		ApprovedAt:    &now,
		Reason:        "explicit opt-in autonomous policy",
	}
}

// Approve records explicit human approval for a pending publication.
func (a *PublicationApproval) Approve(userID, reason string) error {
	if userID == "" {
		return errors.New("approving user_id is required")
	}
	if a.State != ApprovalPending && a.State != ApprovalRejected {
		return fmt.Errorf("cannot approve publication in state %q", a.State)
	}
	now := time.Now().UTC()
	a.State = ApprovalApproved
	a.ApprovedByUserID = userID
	a.ApprovedAt = &now
	a.Reason = reason
	return nil
}

// Skip marks a publishing slot as intentionally skipped rather than forcing filler.
func (a *PublicationApproval) Skip(reason string) error {
	if a.State == ApprovalSkipped {
		return nil
	}
	a.State = ApprovalSkipped
	a.Reason = reason
	return nil
}

// EnsureDispatchAllowed enforces workspace pause (0072), per-platform pause (0073),
// and mandatory human approval (0074) before a publication can be enqueued or dispatched.
func EnsureDispatchAllowed(policy WorkspacePolicy, platform string, approval PublicationApproval) error {
	if policy.WorkspacePaused {
		return errors.New("workspace publishing is paused")
	}
	if policy.PausedPlatforms != nil && policy.PausedPlatforms[platform] {
		return fmt.Errorf("platform %q publishing is paused", platform)
	}
	if approval.State == ApprovalSkipped {
		return errors.New("publication slot was intentionally skipped")
	}
	if approval.State == ApprovalRejected {
		return errors.New("publication was explicitly rejected")
	}
	if policy.HumanApprovalRequired && approval.State != ApprovalApproved {
		return fmt.Errorf("publication requires explicit human approval (current state: %s)", approval.State)
	}
	return nil
}
