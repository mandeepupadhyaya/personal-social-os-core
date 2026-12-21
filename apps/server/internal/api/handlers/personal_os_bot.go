package handlers

import (
	"context"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/ai"
	"github.com/openpost/backend/internal/api/middleware"
)

type BotChatInput struct {
	Body ai.BotChatRequest
}

type BotChatOutput struct {
	Body ai.BotChatResponse
}

func (h *PersonalOSHandler) handleBotChat(ctx context.Context, input *BotChatInput) (*BotChatOutput, error) {
	userID := strings.TrimSpace(middleware.GetUserID(ctx))
	if userID == "" {
		return nil, huma.Error401Unauthorized("sign in to chat with Alex")
	}
	if strings.TrimSpace(input.Body.Message) == "" && strings.TrimSpace(input.Body.AudioBase64) == "" {
		return nil, huma.Error400BadRequest("message or audio is required")
	}
	if len(input.Body.AudioBase64) > 6*1024*1024 {
		return nil, huma.Error400BadRequest("voice clip is too long; keep recordings under 45 seconds")
	}

	req := input.Body
	req.WorkspaceID = userID

	bot := ai.NewBotAgentFromEnv()
	resp, err := bot.Chat(ctx, req)
	if err != nil {
		return nil, huma.Error502BadGateway("Alex is temporarily unavailable", err)
	}
	return &BotChatOutput{Body: *resp}, nil
}

type AICommentRepliesInput struct {
	Body ai.CommentReplyRequest
}

type AICommentRepliesOutput struct {
	Body ai.CommentReplyResponse
}

func (h *PersonalOSHandler) handleAICommentReplies(ctx context.Context, input *AICommentRepliesInput) (*AICommentRepliesOutput, error) {
	userID := strings.TrimSpace(middleware.GetUserID(ctx))
	if userID == "" {
		return nil, huma.Error401Unauthorized("sign in to draft AI comment replies")
	}
	if strings.TrimSpace(input.Body.CommentText) == "" {
		return nil, huma.Error400BadRequest("comment_text is required")
	}
	req := input.Body
	req.WorkspaceID = userID
	resp, err := ai.DraftCommentReplies(ctx, req)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	return &AICommentRepliesOutput{Body: *resp}, nil
}
