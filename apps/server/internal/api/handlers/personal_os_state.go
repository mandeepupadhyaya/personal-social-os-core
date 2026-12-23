package handlers

import (
	"context"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/services/workspaceaccess"
)

type WorkspaceStateGetInput struct {
	WorkspaceID string `query:"workspace_id" required:"true"`
}

type WorkspaceStateOutput struct {
	Body struct {
		WorkspaceID string         `json:"workspace_id"`
		State       map[string]any `json:"state"`
		UpdatedAt   string         `json:"updated_at,omitempty"`
	}
}

type WorkspaceStatePutInput struct {
	Body struct {
		WorkspaceID string         `json:"workspace_id" required:"true"`
		State       map[string]any `json:"state" required:"true"`
	}
}

func (h *PersonalOSHandler) handleGetWorkspaceState(ctx context.Context, input *WorkspaceStateGetInput) (*WorkspaceStateOutput, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	if ws == "" {
		return nil, huma.Error400BadRequest("workspace_id is required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelRead); err != nil {
		return nil, err
	}
	out := &WorkspaceStateOutput{}
	out.Body.WorkspaceID = ws
	out.Body.State = map[string]any{}

	if h.coordinator != nil && h.coordinator.Repo != nil {
		state, updatedAt, err := h.coordinator.Repo.GetWorkspaceClientState(ctx, ws)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load workspace state", err)
		}
		if state != nil {
			out.Body.State = state
		}
		if !updatedAt.IsZero() {
			out.Body.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		}
		return out, nil
	}

	h.mu.RLock()
	if h.clientStates != nil && h.clientStates[ws] != nil {
		out.Body.State = h.clientStates[ws]
	}
	h.mu.RUnlock()
	return out, nil
}

func (h *PersonalOSHandler) handlePutWorkspaceState(ctx context.Context, input *WorkspaceStatePutInput) (*WorkspaceStateOutput, error) {
	ws := strings.TrimSpace(input.Body.WorkspaceID)
	if ws == "" {
		return nil, huma.Error400BadRequest("workspace_id is required")
	}
	if err := h.requireWorkspaceAccess(ctx, ws, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	state := input.Body.State
	if state == nil {
		state = map[string]any{}
	}
	out := &WorkspaceStateOutput{}
	out.Body.WorkspaceID = ws
	out.Body.State = state

	if h.coordinator != nil && h.coordinator.Repo != nil {
		updatedAt, err := h.coordinator.Repo.UpsertWorkspaceClientState(ctx, ws, state)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to save workspace state", err)
		}
		out.Body.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		return out, nil
	}

	h.mu.Lock()
	if h.clientStates == nil {
		h.clientStates = make(map[string]map[string]any)
	}
	h.clientStates[ws] = state
	h.mu.Unlock()
	out.Body.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return out, nil
}
