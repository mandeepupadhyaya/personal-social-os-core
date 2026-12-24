package handlers

import (
	"context"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/ai"
	"github.com/openpost/backend/internal/api/middleware"
)

type AINicheCommentsInput struct {
	Body ai.NicheCommentRequest
}

type AINicheCommentsOutput struct {
	Body ai.NicheCommentResponse
}

func (h *PersonalOSHandler) handleAINicheComments(ctx context.Context, input *AINicheCommentsInput) (*AINicheCommentsOutput, error) {
	userID := strings.TrimSpace(middleware.GetUserID(ctx))
	if userID == "" {
		return nil, huma.Error401Unauthorized("sign in to draft niche comments")
	}
	if strings.TrimSpace(input.Body.PostText) == "" {
		return nil, huma.Error400BadRequest("post_text is required")
	}
	if err := h.checkScopedRateLimit("niche_comments", userID, aiEnvIntLimit("AI_COMMENT_RPM_LIMIT", 15), aiEnvIntLimit("AI_COMMENT_RPD_LIMIT", 100), time.Now().UTC()); err != nil {
		return nil, huma.Error429TooManyRequests(err.Error())
	}
	req := input.Body
	req.WorkspaceID = userID
	resp, err := ai.DraftNicheComments(ctx, req)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	return &AINicheCommentsOutput{Body: *resp}, nil
}

type AINicheDiscoverInput struct {
	Body ai.NicheDiscoverRequest
}

type AINicheDiscoverOutput struct {
	Body ai.NicheDiscoverResponse
}

func (h *PersonalOSHandler) handleAINicheDiscover(ctx context.Context, input *AINicheDiscoverInput) (*AINicheDiscoverOutput, error) {
	userID := strings.TrimSpace(middleware.GetUserID(ctx))
	if userID == "" {
		return nil, huma.Error401Unauthorized("sign in to discover niche posts")
	}
	if strings.TrimSpace(input.Body.Niche) == "" {
		return nil, huma.Error400BadRequest("niche is required")
	}
	if err := h.checkScopedRateLimit("niche_discover", userID, aiEnvIntLimit("AI_DISCOVER_RPM_LIMIT", 6), aiEnvIntLimit("AI_DISCOVER_RPD_LIMIT", 30), time.Now().UTC()); err != nil {
		return nil, huma.Error429TooManyRequests(err.Error())
	}
	req := input.Body
	req.WorkspaceID = userID
	resp, err := ai.DiscoverNichePosts(ctx, "", "", nil, req)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	return &AINicheDiscoverOutput{Body: *resp}, nil
}
