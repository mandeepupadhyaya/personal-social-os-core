package handlers

import (
	"context"
	"fmt"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/workspaceaccess"
)

const accountStoriesPath = "/accounts/{id}/stories"

type ListAccountStoriesInput struct {
	PathID string `path:"id" doc:"Social Account ID"`
}

type AccountStoriesResponse struct {
	Stories []platform.LiveStory `json:"stories"`
}

type AccountStoriesOutput struct {
	Body AccountStoriesResponse
}

func (h *CommentHandler) listAccountStories(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "list-account-stories",
		Method:      http.MethodGet,
		Path:        accountStoriesPath,
		Summary:     "List active live stories and insights for a connected social account",
		Tags:        []string{tagPublications},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{400, 403, 404, 501, 502},
	}, func(ctx context.Context, input *ListAccountStoriesInput) (*AccountStoriesOutput, error) {
		var account models.SocialAccount
		if err := h.db.NewSelect().Model(&account).Where("id = ? AND is_active = ?", input.PathID, true).Scan(ctx); err != nil {
			return nil, huma.Error404NotFound("social account not found")
		}
		if err := requireWorkspaceLevel(ctx, h.db, account.WorkspaceID, middleware.GetUserID(ctx), workspaceaccess.LevelRead); err != nil {
			return nil, err
		}
		key := platform.AccountProviderKey(account.Platform, account.InstanceURL, account.CapabilityState)
		h.providersMu.RLock()
		provider := h.providers[key]
		h.providersMu.RUnlock()
		storyReader, ok := provider.(platform.LiveStoryReader)
		if !ok || storyReader == nil {
			return nil, huma.NewError(http.StatusNotImplemented, fmt.Sprintf("live stories are not supported for %s", account.Platform))
		}
		var accessToken string
		if h.tokenSource != nil {
			token, err := h.tokenSource.GetValidAccessToken(ctx, account.ID)
			if err != nil {
				return nil, huma.Error500InternalServerError("failed to load account token")
			}
			accessToken = token
		} else if h.encryptor != nil {
			token, err := h.encryptor.Decrypt(account.AccessTokenEnc)
			if err != nil {
				return nil, huma.Error500InternalServerError("failed to decrypt account token")
			}
			accessToken = token
		} else {
			return nil, huma.Error500InternalServerError("story provider tokens are unavailable")
		}
		stories, err := storyReader.ListLiveStories(ctx, accessToken, account.AccountID)
		if err != nil {
			return nil, huma.Error502BadGateway("failed to list live stories")
		}
		if stories == nil {
			stories = []platform.LiveStory{}
		}
		return &AccountStoriesOutput{Body: AccountStoriesResponse{Stories: stories}}, nil
	})
}
