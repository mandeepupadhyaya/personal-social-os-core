package personalos

import (
	"errors"
	"testing"
	"time"
)

type stubAccountDir struct {
	connected map[string]bool
}

func (s *stubAccountDir) IsConnected(workspaceID, accountID, platform string) bool {
	return s.connected[workspaceID+"::"+accountID+"::"+platform]
}

func TestAgentContract_AgentCannotSelfApprove(t *testing.T) {
	dir := &stubAccountDir{connected: map[string]bool{"ws-1::acc-x::x": true}}
	gw := NewAgentPublishGateway(dir)
	policy := DefaultWorkspacePolicy("ws-1")

	_, approval, _, err := gw.SubmitDraftOrQueue(policy, AgentPublishRequest{
		Caller:               CallerMCPAgent,
		WorkspaceID:          "ws-1",
		SourcePublicationID:  "pub-agent-1",
		DestinationAccountID: "acc-x",
		Platform:             "x",
		SlotKey:              "slot-1",
		Caption:              "Authentic build update drafted via MCP.",
	})
	if err != nil {
		t.Fatalf("unexpected submit error: %v", err)
	}
	if approval.State != ApprovalPending {
		t.Fatalf("expected pending_approval, got %s", approval.State)
	}

	// MCP agent and CLI cannot self-approve
	if err := gw.ApprovePublication(CallerMCPAgent, "agent-bot", &approval, "self-approve"); !errors.Is(err, ErrAgentCannotSelfApprove) {
		t.Fatalf("expected ErrAgentCannotSelfApprove for MCP, got %v", err)
	}
	if err := gw.ApprovePublication(CallerCLI, "cli-script", &approval, "self-approve"); !errors.Is(err, ErrAgentCannotSelfApprove) {
		t.Fatalf("expected ErrAgentCannotSelfApprove for CLI, got %v", err)
	}

	// Explicit human web caller succeeds
	if err := gw.ApprovePublication(CallerHumanWeb, "user-mandeep", &approval, "reviewed"); err != nil {
		t.Fatalf("expected human approval to succeed, got %v", err)
	}
}

func TestAgentContract_InspectBeforeRetryAndBlockUncertainTimeout(t *testing.T) {
	gw := NewAgentPublishGateway(&stubAccountDir{})
	now := time.Date(2026, 12, 13, 2, 10, 0, 0, time.UTC)

	// 1. Confirmed failure requires matching inspectedState before retry
	failed := DestinationDelivery{ID: "del-1", Platform: "x", State: DeliveryDispatching, MaxAttempts: 3}
	RecordDispatchOutcome(&failed, DispatchOutcome{ConfirmedFailure: true, ErrorCode: "503"}, now)

	if err := gw.RequestRetryWithInspection(CallerMCPAgent, &failed, ""); !errors.Is(err, ErrInspectStatusRequiredBeforeRetry) {
		t.Fatalf("expected inspect-before-retry error when inspectedState is empty, got %v", err)
	}
	if err := gw.RequestRetryWithInspection(CallerMCPAgent, &failed, DeliveryFailedConfirmed); err != nil {
		t.Fatalf("expected retry to succeed after inspecting failed_confirmed, got %v", err)
	}

	// 2. Uncertain timeout cannot be retried OR reconciled by MCP/CLI agents
	uncertain := DestinationDelivery{ID: "del-2", Platform: "threads", State: DeliveryDispatching, MaxAttempts: 3}
	RecordDispatchOutcome(&uncertain, DispatchOutcome{UncertainTimeout: true, ErrorCode: "TIMEOUT"}, now)

	if err := gw.RequestRetryWithInspection(CallerMCPAgent, &uncertain, DeliveryUncertainTimeout); !errors.Is(err, ErrUncertainTimeoutRequiresHuman) {
		t.Fatalf("expected ErrUncertainTimeoutRequiresHuman on retry, got %v", err)
	}
	if err := gw.ReconcileByCaller(CallerMCPAgent, &uncertain, "", true); !errors.Is(err, ErrUncertainTimeoutRequiresHuman) {
		t.Fatalf("expected ErrUncertainTimeoutRequiresHuman on agent reconcile, got %v", err)
	}
	if err := gw.ReconcileByCaller(CallerHumanWeb, &uncertain, "", true); err != nil {
		t.Fatalf("expected human reconciliation to succeed, got %v", err)
	}
}

func TestAgentContract_ConnectedAccountValidationAndPreflight(t *testing.T) {
	dir := &stubAccountDir{connected: map[string]bool{"ws-1::acc-ig::instagram": true}}
	gw := NewAgentPublishGateway(dir)
	policy := DefaultWorkspacePolicy("ws-1")

	// Unconnected account ID rejected
	_, _, _, err := gw.SubmitDraftOrQueue(policy, AgentPublishRequest{
		Caller:               CallerCLI,
		WorkspaceID:          "ws-1",
		SourcePublicationID:  "pub-2",
		DestinationAccountID: "acc-fake",
		Platform:             "x",
		Caption:              "Valid text",
	})
	if !errors.Is(err, ErrUnconnectedAccountID) {
		t.Fatalf("expected ErrUnconnectedAccountID, got %v", err)
	}

	// Connected Instagram account still blocked without authentic user media
	_, _, pre, err := gw.SubmitDraftOrQueue(policy, AgentPublishRequest{
		Caller:               CallerMCPAgent,
		WorkspaceID:          "ws-1",
		SourcePublicationID:  "pub-3",
		DestinationAccountID: "acc-ig",
		Platform:             "instagram",
		Caption:              "No media attached",
		Media:                nil,
	})
	if err == nil || !pre.RecommendSkip {
		t.Fatalf("expected Instagram preflight block + RecommendSkip, got err=%v pre=%+v", err, pre)
	}
}
