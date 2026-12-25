package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/identity"
)

type GoogleAuthInput struct {
	Body struct {
		Credential string `json:"credential" minLength:"1" doc:"Google Identity Services ID token"`
	}
}

type GoogleReauthInput struct {
	Body struct {
		Action      string `json:"action" doc:"Sensitive action identifier, for example account.delete or account.export"`
		Credential  string `json:"credential,omitempty" required:"false" doc:"Google Identity Services ID token"`
		AccessToken string `json:"access_token,omitempty" required:"false" doc:"Google OAuth2 access token with verified email scope"`
	}
}

func verifyGoogleIdentityTokenEmail(ctx context.Context, credential string) (string, error) {
	clientID := strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_ID"))
	if clientID == "" {
		return "", huma.Error404NotFound("Google authentication is not configured")
	}
	provider, err := oidc.NewProvider(ctx, "https://accounts.google.com")
	if err != nil {
		return "", huma.Error503ServiceUnavailable("Google authentication is temporarily unavailable")
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: clientID}).Verify(ctx, strings.TrimSpace(credential))
	if err != nil {
		return "", huma.Error401Unauthorized("invalid Google identity token")
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if err := idToken.Claims(&claims); err != nil || strings.TrimSpace(claims.Email) == "" || !claims.EmailVerified {
		return "", huma.Error401Unauthorized("Google account email is not verified")
	}
	return strings.ToLower(strings.TrimSpace(claims.Email)), nil
}

func verifyGoogleAccessTokenEmail(ctx context.Context, accessToken string) (string, error) {
	tok := strings.TrimSpace(accessToken)
	if tok == "" {
		return "", huma.Error401Unauthorized("Google access token is required")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "https://www.googleapis.com/oauth2/v3/userinfo", nil)
	if err != nil {
		return "", huma.Error401Unauthorized("invalid Google access token")
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return "", huma.Error503ServiceUnavailable("Google authentication is temporarily unavailable")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", huma.Error401Unauthorized("invalid or expired Google access token")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	if err != nil {
		return "", huma.Error502BadGateway("failed to read Google userinfo response")
	}
	var info struct {
		Email         string `json:"email"`
		EmailVerified *bool  `json:"email_verified"`
	}
	if err := json.Unmarshal(raw, &info); err != nil || strings.TrimSpace(info.Email) == "" {
		return "", huma.Error401Unauthorized("Google account did not return an email address")
	}
	if info.EmailVerified != nil && !*info.EmailVerified {
		return "", huma.Error401Unauthorized("Google account email is not verified")
	}
	return strings.ToLower(strings.TrimSpace(info.Email)), nil
}

// Google authenticates a Google Identity Services ID token and issues an OpenPost session.
func (h *AuthHandler) Google(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "google-auth",
		Method:      "POST",
		Path:        "/auth/google",
		Summary:     "Authenticate with a Google ID token",
		Tags:        []string{tagAuth},
		Middlewares: huma.Middlewares{middleware.RequestMetadataMiddleware()},
		Errors:      []int{400, 401, 403, 500},
	}, func(ctx context.Context, input *GoogleAuthInput) (*AuthOutput, error) {
		email, err := verifyGoogleIdentityTokenEmail(ctx, input.Body.Credential)
		if err != nil {
			return nil, err
		}
		user := new(models.User)
		err = h.db.NewSelect().Model(user).Where("email = ?", email).Scan(ctx)
		if err == nil {
			_, _ = h.db.NewUpdate().Table("users").Set("sign_in_method = ?", "Google").Where("id = ?", user.ID).Exec(ctx)
			return h.issueAuthResponse(ctx, user)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, huma.Error500InternalServerError("failed to load Google account")
		}
		user, err = h.registerUserWithPolicy(ctx, email, "", uuid.NewString()+uuid.NewString(), true, "")
		if err != nil {
			return nil, registrationHTTPError(err)
		}
		_, _ = h.db.NewUpdate().Table("users").Set("sign_in_method = ?", "Google").Where("id = ?", user.ID).Exec(ctx)
		return h.issueAuthResponse(ctx, user)
	})
}

// GoogleReauth mints a single-use action-bound reauthentication grant after
// confirming a fresh Google ID or OAuth2 access token belongs to the signed-in user.
func (h *AuthHandler) GoogleReauth(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "reauthenticate-with-google",
		Method:      http.MethodPost,
		Path:        "/auth/reauth/google",
		Summary:     "Create an action-bound reauthentication grant using Google verification",
		Tags:        []string{tagAuth},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.authenticator)},
		Errors:      []int{400, 401, 403, 500},
	}, func(ctx context.Context, input *GoogleReauthInput) (*ReauthGrantOutput, error) {
		if h.identity == nil {
			return nil, huma.Error500InternalServerError("identity service is unavailable")
		}
		action := strings.TrimSpace(input.Body.Action)
		if action == "" {
			return nil, huma.Error400BadRequest("reauthentication action is required")
		}
		user, err := h.getUserByID(ctx, middleware.GetUserID(ctx))
		if err != nil {
			return nil, huma.Error401Unauthorized("account not found")
		}
		var verifiedEmail string
		switch {
		case strings.TrimSpace(input.Body.AccessToken) != "":
			verifiedEmail, err = verifyGoogleAccessTokenEmail(ctx, input.Body.AccessToken)
		case strings.TrimSpace(input.Body.Credential) != "":
			verifiedEmail, err = verifyGoogleIdentityTokenEmail(ctx, input.Body.Credential)
		default:
			return nil, huma.Error400BadRequest("google credential or access_token is required")
		}
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(verifiedEmail, strings.TrimSpace(user.Email)) {
			return nil, huma.Error403Forbidden(fmt.Sprintf("Google verification email must match %s", user.Email))
		}
		grant, err := h.identity.CreateReauthGrant(
			ctx,
			user.ID,
			middleware.GetSessionID(ctx),
			middleware.GetTokenID(ctx),
			action,
			"google",
		)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to create reauthentication grant")
		}
		out := &ReauthGrantOutput{}
		out.Body.Grant = grant
		out.Body.ExpiresIn = int(identity.ReauthGrantTTL.Seconds())
		return out, nil
	})
}
