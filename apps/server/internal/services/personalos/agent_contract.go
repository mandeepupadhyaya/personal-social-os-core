package personalos

import (
	"errors"
	"fmt"
	"strings"
)

type CallerKind string

const (
	CallerHumanWeb CallerKind = "human_web"
	CallerMCPAgent CallerKind = "mcp_agent"
	CallerCLI      CallerKind = "cli"
)

var (
	ErrAgentCannotSelfApprove         = errors.New("mcp/cli agents cannot self-approve publications; human approval is required")
	ErrUnconnectedAccountID           = errors.New("destination_account_id is not connected or does not belong to workspace")
	ErrInspectStatusRequiredBeforeRetry = errors.New("caller must inspect current delivery state before requesting retry")
	ErrUncertainTimeoutRequiresHuman  = errors.New("uncertain_timeout cannot be retried or bypassed by mcp/cli agents; human reconciliation required")
)

// ConnectedAccountDirectory validates that destination account IDs exist and are connected.
type ConnectedAccountDirectory interface {
	IsConnected(workspaceID, accountID, platform string) bool
}

// AgentPublishRequest is the unified publishing contract shared by Web, MCP (`openpost-mcp`), and CLI (`openpost`).
type AgentPublishRequest struct {
	Caller               CallerKind
	WorkspaceID          string
	SourcePublicationID  string
	DestinationAccountID string
	Platform             string
	SlotKey              string
	Caption              string
	Media                []OriginalMediaAsset
}

// AgentPublishGateway enforces parity across Web, MCP, and CLI callers.
type AgentPublishGateway struct {
	Accounts       ConnectedAccountDirectory
	SeenIdempotent map[string]DestinationDelivery
}

func NewAgentPublishGateway(accounts ConnectedAccountDirectory) *AgentPublishGateway {
	return &AgentPublishGateway{
		Accounts:       accounts,
		SeenIdempotent: make(map[string]DestinationDelivery),
	}
}

// SubmitDraftOrQueue runs identical connected-account validation, idempotency deduplication,
// authentic-media preflight, and mandatory human-approval defaults for Web, MCP, and CLI.
func (g *AgentPublishGateway) SubmitDraftOrQueue(
	policy WorkspacePolicy,
	req AgentPublishRequest,
) (DestinationDelivery, PublicationApproval, PreflightResult, error) {
	if g.Accounts == nil || !g.Accounts.IsConnected(req.WorkspaceID, req.DestinationAccountID, req.Platform) {
		return DestinationDelivery{}, PublicationApproval{}, PreflightResult{}, fmt.Errorf("%w: %s (%s)", ErrUnconnectedAccountID, req.DestinationAccountID, req.Platform)
	}

	pre := RunMediaPreflight(PreflightRequest{
		Platform: req.Platform,
		Caption:  req.Caption,
		Media:    req.Media,
		Policy:   policy,
	})
	if !pre.Passed {
		return DestinationDelivery{}, PublicationApproval{}, pre, fmt.Errorf("preflight blocked %s: %s", req.Platform, strings.Join(pre.BlockingReasons, "; "))
	}

	idemKey := BuildDestinationIdempotencyKey(req.SourcePublicationID, req.DestinationAccountID, req.Platform, req.SlotKey)
	if existing, ok := g.SeenIdempotent[idemKey]; ok {
		approval := NewPublicationApproval(req.WorkspaceID, req.SourcePublicationID, policy)
		return existing, approval, pre, nil
	}

	approval := NewPublicationApproval(req.WorkspaceID, req.SourcePublicationID, policy)
	initialState := DeliveryPendingApproval
	if !policy.HumanApprovalRequired && req.Caller == CallerHumanWeb {
		initialState = DeliveryScheduled
	}

	delivery := DestinationDelivery{
		ID:                   "del_" + idemKey,
		WorkspaceID:          req.WorkspaceID,
		SourcePublicationID:  req.SourcePublicationID,
		DestinationAccountID: req.DestinationAccountID,
		Platform:             req.Platform,
		IdempotencyKey:       idemKey,
		State:                initialState,
		MaxAttempts:          3,
	}
	g.SeenIdempotent[idemKey] = delivery
	return delivery, approval, pre, nil
}

// ApprovePublication strictly blocks MCP and CLI agents from self-approving publications.
func (g *AgentPublishGateway) ApprovePublication(caller CallerKind, userID string, approval *PublicationApproval, reason string) error {
	if caller != CallerHumanWeb {
		return ErrAgentCannotSelfApprove
	}
	if approval == nil {
		return errors.New("approval record is nil")
	}
	return approval.Approve(userID, reason)
}

// RequestRetryWithInspection enforces inspect-status-before-retry and blocks agents from
// bypassing uncertain_timeout reconciliation.
func (g *AgentPublishGateway) RequestRetryWithInspection(caller CallerKind, d *DestinationDelivery, inspectedState DeliveryState) error {
	if d == nil {
		return errors.New("delivery is nil")
	}
	if inspectedState == "" || inspectedState != d.State {
		return fmt.Errorf("%w (inspected=%q, actual=%q)", ErrInspectStatusRequiredBeforeRetry, inspectedState, d.State)
	}
	if d.State == DeliveryUncertainTimeout || d.ReconciliationRequired {
		return ErrUncertainTimeoutRequiresHuman
	}
	return PrepareSafeRetry(d)
}

// ReconcileByCaller ensures only an explicit human caller can resolve uncertain_timeout.
func (g *AgentPublishGateway) ReconcileByCaller(caller CallerKind, d *DestinationDelivery, confirmedRemotePostID string, markSkipped bool) error {
	if caller != CallerHumanWeb {
		return ErrUncertainTimeoutRequiresHuman
	}
	return ReconcileUncertainDelivery(d, confirmedRemotePostID, markSkipped)
}
