package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/openpost/backend/internal/ai"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/services/workspaceaccess"
)

type BotChatInput struct {
	Body ai.BotChatRequest
}

type BotChatOutput struct {
	Body ai.BotChatResponse
}

var (
	feedbackWebhookClient = &http.Client{Timeout: 4 * time.Second}
	feedbackWebhookSem    = make(chan struct{}, 4)
)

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
	if err := h.checkScopedRateLimit("alex_bot", userID, aiEnvIntLimit("AI_BOT_RPM_LIMIT", 15), aiEnvIntLimit("AI_BOT_RPD_LIMIT", 120), time.Now().UTC()); err != nil {
		return nil, huma.Error429TooManyRequests(err.Error())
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
	if err := h.checkScopedRateLimit("comment_replies", userID, aiEnvIntLimit("AI_REPLY_RPM_LIMIT", 20), aiEnvIntLimit("AI_REPLY_RPD_LIMIT", 150), time.Now().UTC()); err != nil {
		return nil, huma.Error429TooManyRequests(err.Error())
	}
	req := input.Body
	if len(req.StyleExamples) == 0 && req.AIAdaptStyle == nil && req.IgnoreNegative == nil && h.db != nil {
		var saved *AutoCommentSettingsPayload
		if wsID := strings.TrimSpace(req.WorkspaceID); wsID != "" {
			if err := h.requireWorkspaceAccess(ctx, wsID, workspaceaccess.LevelRead); err != nil {
				return nil, err
			}
			if row, err := h.loadAutoCommentSettingsRow(ctx, wsID); err == nil && row != nil {
				p := autoCommentPayloadFromRow(*row)
				saved = &p
			}
		} else {
			saved = h.loadLatestUserAutoCommentSettings(ctx, userID)
		}
		if saved != nil && saved.OwnEnabled {
			examples := make([]string, 0, 3)
			for _, ex := range saved.OwnExamples {
				if strings.TrimSpace(ex) != "" {
					examples = append(examples, ex)
				}
			}
			req.StyleExamples = examples
			adapt := saved.OwnAIAdapt
			ignoreNeg := saved.OwnIgnoreNegative
			req.AIAdaptStyle = &adapt
			req.IgnoreNegative = &ignoreNeg
		}
	}
	req.WorkspaceID = userID
	resp, err := ai.DraftCommentReplies(ctx, req)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	return &AICommentRepliesOutput{Body: *resp}, nil
}

type FeedbackSubmitInput struct {
	Body struct {
		Category  string `json:"category,omitempty" required:"false"`
		Page      string `json:"page,omitempty" required:"false"`
		Message   string `json:"message"`
		UserAgent string `json:"user_agent,omitempty" required:"false"`
	}
}

type FeedbackSubmitOutput struct {
	Body struct {
		OK        bool   `json:"ok"`
		ID        string `json:"id"`
		Delivered bool   `json:"delivered"`
	}
}

func (h *PersonalOSHandler) handleSubmitFeedback(ctx context.Context, input *FeedbackSubmitInput) (*FeedbackSubmitOutput, error) {
	userID := strings.TrimSpace(middleware.GetUserID(ctx))
	if userID == "" {
		return nil, huma.Error401Unauthorized("sign in to submit feedback")
	}
	msg := strings.TrimSpace(input.Body.Message)
	if msg == "" {
		return nil, huma.Error400BadRequest("message is required")
	}
	if err := h.checkScopedRateLimit("feedback", userID, 5, 30, time.Now().UTC()); err != nil {
		return nil, huma.Error429TooManyRequests(err.Error())
	}
	if len(msg) > 2000 {
		msg = msg[:2000]
	}
	category := strings.TrimSpace(input.Body.Category)
	if category == "" {
		category = "bug"
	}
	page := strings.TrimSpace(input.Body.Page)
	if page == "" {
		page = "workspace"
	}
	feedbackID := uuid.NewString()
	now := time.Now().UTC()
	ua := strings.TrimSpace(input.Body.UserAgent)
	if len(ua) > 300 {
		ua = ua[:300]
	}

	stored := false
	if h.db != nil {
		var userEmail, userName string
		_ = h.db.NewSelect().Table("users").
			Column("email", "display_name").
			Where("id = ?", userID).
			Scan(ctx, &userEmail, &userName)
		uid := userID
		row := &userFeedbackRow{
			ID:        feedbackID,
			UserID:    &uid,
			UserEmail: strings.TrimSpace(userEmail),
			UserName:  strings.TrimSpace(userName),
			Category:  category,
			Page:      page,
			Message:   msg,
			UserAgent: ua,
			Status:    feedbackStatusNew,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if _, err := h.db.NewInsert().Model(row).Exec(ctx); err != nil {
			log.Printf("[LIFTX Feedback] failed to persist id=%s: %v", feedbackID, err)
		} else {
			stored = true
		}
	}

	log.Printf("[LIFTX Feedback] id=%s user=%s stored=%t category=%s page=%s message=%q", feedbackID, userID, stored, category, page, msg)

	delivered := stored
	if webhookURL := strings.TrimSpace(os.Getenv("LIFTX_FEEDBACK_WEBHOOK_URL")); webhookURL != "" {
		select {
		case feedbackWebhookSem <- struct{}{}:
			delivered = true
			go func(id, uid, cat, pg, text, clientUA, target string) {
				defer func() { <-feedbackWebhookSem }()
				summary := fmt.Sprintf("**[LIFTX %s]** (`%s`)\n%s\n_User:_ `%s` · _ID:_ `%s`", strings.ToUpper(cat), pg, text, uid, id)
				if clientUA != "" {
					summary += fmt.Sprintf("\n_Client:_ %s", clientUA)
				}
				body, _ := json.Marshal(map[string]string{
					"content": summary,
					"text":    summary,
				})
				reqCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				defer cancel()
				req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, target, bytes.NewReader(body))
				if err != nil {
					return
				}
				req.Header.Set("Content-Type", "application/json")
				resp, err := feedbackWebhookClient.Do(req)
				if err == nil && resp != nil {
					_ = resp.Body.Close()
				}
			}(feedbackID, userID, category, page, msg, ua, webhookURL)
		default:
			// All webhook slots busy; feedback is still safely recorded in DB/logs.
		}
	}

	out := &FeedbackSubmitOutput{}
	out.Body.OK = true
	out.Body.ID = feedbackID
	out.Body.Delivered = delivered
	return out, nil
}
