package handlers

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
)

type GoogleAuthInput struct {
	Body struct {
		Credential string `json:"credential" minLength:"1" doc:"Google Identity Services ID token"`
	}
}

// Google authenticates a Google Identity Services ID token and issues an OpenPost session.
func (h *AuthHandler) Google(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "google-auth",
		Method: "POST",
		Path: "/auth/google",
		Summary: "Authenticate with a Google ID token",
		Tags: []string{tagAuth},
		Middlewares: huma.Middlewares{middleware.RequestMetadataMiddleware()},
		Errors: []int{400, 401, 403, 500},
	}, func(ctx context.Context, input *GoogleAuthInput) (*AuthOutput, error) {
		clientID := strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_ID"))
		if clientID == "" {
			return nil, huma.Error404NotFound("Google authentication is not configured")
		}
		provider, err := oidc.NewProvider(ctx, "https://accounts.google.com")
		if err != nil {
			return nil, huma.Error503ServiceUnavailable("Google authentication is temporarily unavailable")
		}
		idToken, err := provider.Verifier(&oidc.Config{ClientID: clientID}).Verify(ctx, strings.TrimSpace(input.Body.Credential))
		if err != nil {
			return nil, huma.Error401Unauthorized("invalid Google identity token")
		}
		var claims struct {
			Email         string `json:"email"`
			EmailVerified bool   `json:"email_verified"`
		}
		if err := idToken.Claims(&claims); err != nil || strings.TrimSpace(claims.Email) == "" || !claims.EmailVerified {
			return nil, huma.Error401Unauthorized("Google account email is not verified")
		}
		email := strings.ToLower(strings.TrimSpace(claims.Email))
		user := new(models.User)
		err = h.db.NewSelect().Model(user).Where("email = ?", email).Scan(ctx)
		if err == nil {
			return h.issueAuthResponse(ctx, user)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, huma.Error500InternalServerError("failed to load Google account")
		}
		user, err = h.registerUserWithPolicy(ctx, email, "", uuid.NewString()+uuid.NewString(), true, "")
		if err != nil {
			return nil, registrationHTTPError(err)
		}
		return h.issueAuthResponse(ctx, user)
	})
}
