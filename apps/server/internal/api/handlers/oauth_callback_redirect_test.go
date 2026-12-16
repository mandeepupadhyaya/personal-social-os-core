package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/oauthstate"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type directOAuthTestAdapter struct {
	tokenUserID   string
	profileID     string
	exchangeErr   error
	exchangeCalls int
}

func (a *directOAuthTestAdapter) GenerateAuthURL(state string) (string, map[string]string) {
	return "https://provider.example/oauth?state=" + url.QueryEscape(state), nil
}

func (a *directOAuthTestAdapter) ExchangeCode(context.Context, string, map[string]string) (*platform.TokenResult, error) {
	a.exchangeCalls++
	if a.exchangeErr != nil {
		return nil, a.exchangeErr
	}
	token := &platform.TokenResult{AccessToken: "access-token", TokenType: "Bearer"}
	if a.tokenUserID != "" {
		token.Extra = map[string]string{"user_id": a.tokenUserID}
	}
	return token, nil
}

func TestLinkedInOAuthCallbackExchangesAndSavesWithoutSessionCookie(t *testing.T) {
	adapter := &directOAuthTestAdapter{}
	e, state, db := newOAuthCallbackRedirectTestServer(t, "linkedin", adapter)

	// The auth-url helper sent a fresh Bearer JWT; the provider callback sends
	// neither that JWT nor a browser session cookie.
	rec := oauthSelectionRequest(t, e, http.MethodGet,
		"/api/v1/accounts/linkedin/callback?code=provider-code&state="+url.QueryEscape(state), nil, false)
	result := rec.Result()
	t.Cleanup(func() { _ = result.Body.Close() })

	require.Equal(t, http.StatusTemporaryRedirect, rec.Code)
	require.Equal(t, 1, adapter.exchangeCalls, "callback should reach token exchange")
	require.Contains(t, result.Header.Get("Location"), "workspace_id=ws-1")

	var accounts []models.SocialAccount
	require.NoError(t, db.NewSelect().Model(&accounts).Where("workspace_id = ? AND platform = ?", "ws-1", "linkedin").Scan(t.Context()))
	require.Len(t, accounts, 1, "callback should persist the linked account")
}

func TestOAuthCallbackConcurrentDuplicatesReuseFirstRedirect(t *testing.T) {
	adapter := &blockingOAuthCallbackAdapter{
		exchangeStarted: make(chan struct{}, 1),
		releaseExchange: make(chan struct{}),
	}
	e, state, db := newOAuthCallbackRedirectTestServer(t, "linkedin", adapter)
	callbackPath := "/api/v1/accounts/linkedin/callback?code=provider-code&state=" + url.QueryEscape(state)

	results := make(chan *httptest.ResponseRecorder, 4)
	runCallback := func() {
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, callbackPath, nil))
		results <- recorder
	}

	go runCallback()
	select {
	case <-adapter.exchangeStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("first callback did not reach token exchange")
	}

	for range 3 {
		go runCallback()
	}
	close(adapter.releaseExchange)

	var redirect string
	for range 4 {
		select {
		case recorder := <-results:
			require.Equal(t, http.StatusTemporaryRedirect, recorder.Code)
			if redirect == "" {
				redirect = recorder.Header().Get("Location")
			}
			require.Equal(t, redirect, recorder.Header().Get("Location"))
		case <-time.After(5 * time.Second):
			t.Fatal("duplicate callback did not finish")
		}
	}
	require.EqualValues(t, 1, adapter.calls.Load(), "duplicate callbacks must not exchange the code again")

	var accounts []models.SocialAccount
	require.NoError(t, db.NewSelect().Model(&accounts).Where("workspace_id = ? AND platform = ?", "ws-1", "linkedin").Scan(t.Context()))
	require.Len(t, accounts, 1, "duplicate callbacks must not persist another account")
}

type blockingOAuthCallbackAdapter struct {
	directOAuthTestAdapter
	calls           atomic.Int32
	exchangeStarted chan struct{}
	releaseExchange chan struct{}
}

func (a *blockingOAuthCallbackAdapter) ExchangeCode(ctx context.Context, _ string, _ map[string]string) (*platform.TokenResult, error) {
	a.calls.Add(1)
	select {
	case a.exchangeStarted <- struct{}{}:
	default:
	}
	select {
	case <-a.releaseExchange:
		return &platform.TokenResult{AccessToken: "access-token", TokenType: "Bearer"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestOAuthCallbackIncludesProviderDescriptionInRedirect(t *testing.T) {
	adapter := &directOAuthTestAdapter{
		exchangeErr: &platform.HTTPError{
			StatusCode:               http.StatusBadRequest,
			ProviderError:            "OAuthException",
			Code:                     "100",
			ProviderErrorDescription: "Invalid authorization code",
		},
	}
	e, state, _ := newOAuthCallbackRedirectTestServer(t, "linkedin", adapter)

	rec := oauthSelectionRequest(t, e, http.MethodGet,
		"/api/v1/accounts/linkedin/callback?code=provider-code&state="+url.QueryEscape(state), nil, false)
	result := rec.Result()
	t.Cleanup(func() { _ = result.Body.Close() })

	require.Equal(t, http.StatusTemporaryRedirect, result.StatusCode)
	redirect, err := url.Parse(result.Header.Get("Location"))
	require.NoError(t, err)
	require.Equal(t,
		"HTTP 400; provider_error=OAuthException; provider_error_description=Invalid authorization code; code=100",
		redirect.Query().Get("oauth_diagnostic"),
	)
}

func TestXOAuthCallbackAcceptsStoredPKCEStateWithoutSessionCookie(t *testing.T) {
	e, state, db := newOAuthCallbackRedirectTestServer(t, "x", platform.NewXAdapter(
		"x-client", "x-secret", "https://app.openpost.test/api/v1/accounts/x/callback",
	))
	var challenge models.AuthChallenge
	require.NoError(t, db.NewSelect().Model(&challenge).Where("id = ?", state).Scan(t.Context()))
	var payload oauthstate.Payload
	require.NoError(t, json.Unmarshal([]byte(challenge.Payload), &payload))
	require.Equal(t, "ws-1", payload.WorkspaceID)
	require.Equal(t, "user-1", payload.UserID)
	require.NotEmpty(t, payload.CodeVerifier)

	rec := oauthSelectionRequest(t, e, http.MethodGet,
		"/api/v1/accounts/x/callback?error=access_denied&state="+url.QueryEscape(state), nil, false)
	result := rec.Result()
	t.Cleanup(func() { _ = result.Body.Close() })
	require.Equal(t, http.StatusTemporaryRedirect, result.StatusCode)
	require.Contains(t, result.Header.Get("Location"), "oauth_status=cancelled")
	require.Contains(t, result.Header.Get("Location"), "workspace_id=ws-1")
}

func (a *directOAuthTestAdapter) RefreshCapability() platform.RefreshCapability {
	return platform.RefreshCapability{}
}

func (a *directOAuthTestAdapter) RefreshToken(context.Context, platform.RefreshTokenInput) (*platform.TokenResult, error) {
	return nil, nil
}

func (a *directOAuthTestAdapter) GetProfile(context.Context, string) (*platform.UserProfile, error) {
	profileID := a.profileID
	if profileID == "" {
		profileID = "provider-user"
	}
	return &platform.UserProfile{
		ID:        profileID,
		Username:  "openpost",
		AvatarURL: "https://cdn.provider.example/openpost.jpg",
	}, nil
}

func (a *directOAuthTestAdapter) UploadMedia(context.Context, string, string, string, io.Reader) (string, error) {
	return "", nil
}

func (a *directOAuthTestAdapter) Publish(context.Context, string, string, *platform.PublishRequest) (platform.PublishResult, error) {
	return platform.PublishResult{}, nil
}

func TestInstagramOAuthCallbackExplainsMissingPageLinkedAccount(t *testing.T) {
	t.Parallel()

	e, state, _ := newOAuthCallbackRedirectTestServer(t, "instagram", &selectionTestAdapter{
		listErr: platform.ErrNoInstagramProfessionalAccount,
	})
	rec := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts/instagram/callback?code=provider-code&state="+url.QueryEscape(state), nil, true)
	result := rec.Result()
	t.Cleanup(func() { _ = result.Body.Close() })

	require.Equal(t, http.StatusTemporaryRedirect, result.StatusCode)
	require.Equal(t,
		"https://app.openpost.test/settings?oauth_reason=instagram_no_page_linked_account&oauth_status=failed&tab=accounts&workspace_id=ws-1",
		result.Header.Get("Location"),
	)
}

func TestOAuthCallbackReauthorizationOfInactiveDestinationReturnsToAccounts(t *testing.T) {
	t.Parallel()

	e, state, db := newOAuthCallbackRedirectTestServer(t, "threads", &directOAuthTestAdapter{})
	_, err := db.NewInsert().Model(&models.SocialAccount{
		ID:             "inactive-destination",
		WorkspaceID:    "ws-1",
		Slug:           "openpost",
		Platform:       "threads",
		AccountID:      "provider-user",
		AccessTokenEnc: []byte("legacy-token"),
		IsActive:       false,
	}).Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.WorkspaceFirstConnection{
		WorkspaceID: "ws-1",
		AccountID:   "inactive-destination",
	}).Exec(t.Context())
	require.NoError(t, err)

	rec := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts/threads/callback?code=provider-code&state="+url.QueryEscape(state), nil, true)
	result := rec.Result()
	t.Cleanup(func() { _ = result.Body.Close() })

	require.Equal(t, http.StatusTemporaryRedirect, result.StatusCode)
	require.Equal(t, "https://app.openpost.test/settings?tab=accounts", result.Header.Get("Location"))
}

func TestOAuthCallbackProviderCancellationPreservesWorkspaceScope(t *testing.T) {
	t.Parallel()

	e, state, _ := newOAuthCallbackRedirectTestServer(t, "threads", &directOAuthTestAdapter{})
	rec := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts/threads/callback?error=access_denied&state="+url.QueryEscape(state), nil, false)
	result := rec.Result()
	t.Cleanup(func() { _ = result.Body.Close() })

	require.Equal(t, http.StatusTemporaryRedirect, result.StatusCode)
	require.Equal(t, "https://app.openpost.test/settings?oauth_status=cancelled&tab=accounts&workspace_id=ws-1", result.Header.Get("Location"))
}

func TestXOAuthCallbackDenialPreservesWorkspaceScope(t *testing.T) {
	t.Parallel()

	db := createHandlerTestDB(t, (*models.AuthChallenge)(nil))
	seedHandlerUsers(t, db, "user-1")
	_, err := db.NewInsert().Model(&models.Workspace{ID: "ws-1", Name: "Launch"}).Exec(t.Context())
	require.NoError(t, err)
	xAdapter := platform.NewXAdapter("client-id", "client-secret", "https://app.openpost.test/api/v1/accounts/x/callback")
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	stateStore := oauthstate.NewStore(db)
	handler := NewOAuthHandler(db, nil, map[string]platform.Adapter{
		"x": xAdapter,
	}, testAuthenticator{}, false, "https://app.openpost.test")
	handler.Callback(api)

	state, err := stateStore.Create(t.Context(), oauthstate.Payload{UserID: "user-1", WorkspaceID: "ws-1", Platform: "x", ExecutionIntent: "production", CodeVerifier: "test-verifier"})
	require.NoError(t, err)
	rec := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts/x/callback?error=access_denied&state="+url.QueryEscape(state), nil, false)
	result := rec.Result()
	t.Cleanup(func() { _ = result.Body.Close() })

	require.Equal(t, http.StatusTemporaryRedirect, result.StatusCode)
	require.Equal(t, "https://app.openpost.test/settings?oauth_status=cancelled&tab=accounts&workspace_id=ws-1", result.Header.Get("Location"))
}

func newOAuthCallbackRedirectTestServer(t *testing.T, providerName string, adapter platform.Adapter, modes ...string) (*echo.Echo, string, *bun.DB) {
	t.Helper()

	ctx := context.Background()
	db := createHandlerTestDB(t,
		(*models.WorkspaceMember)(nil),
		(*models.AuthChallenge)(nil),
		(*models.OAuthAccountSelection)(nil),
		(*models.SocialAccount)(nil),
		(*models.Job)(nil),
	)
	seedOAuthTestWorkspace(t, db)
	seedHandlerUsers(t, db, "user-1")
	_, err := db.NewInsert().Model(&models.WorkspaceMember{
		WorkspaceID: "ws-1",
		UserID:      "user-1",
		Role:        models.WorkspaceRoleAdmin,
	}).Exec(ctx)
	require.NoError(t, err)

	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	providerKey := providerName
	providerConfig := platform.AppConfig{Provider: providerName, ClientID: providerName + "-app"}
	authParams := url.Values{"workspace_id": {"ws-1"}}
	if len(modes) > 0 && modes[0] != "" {
		providerConfig.ConnectionMode = modes[0]
		providerConfig.ClientSecret = "client-secret"
		providerConfig.RedirectURI = "https://app.openpost.test/api/v1/accounts/" + providerName + "/callback"
		providerKey += ":" + modes[0]
		authParams.Set("connection_mode", modes[0])
	}
	if providerName == "discord" {
		providerKey = "discord:bot"
		providerConfig = platform.AppConfig{
			Provider: "discord", ConnectionMode: platform.ConnectionModeBot,
			ClientID: "discord-app", ClientSecret: "client-secret", BotToken: "bot-token",
			RedirectURI: "https://app.openpost.test/api/v1/accounts/discord/callback",
		}
	}
	handler := NewOAuthHandler(db, crypto.NewTokenEncryptor("0123456789abcdef0123456789abcdef"), map[string]platform.Adapter{
		providerKey: adapter,
	}, testAuthenticator{}, false, "https://app.openpost.test")
	handler.SetProviderReadiness(oauthConnectionReadiness(
		t,
		&oauthReadinessLedger{control: providerreadiness.RuntimeControlStateEnabled, approved: true},
		providerConfig,
	))
	handler.GetAuthURL(api)
	handler.Callback(api)

	authURLResp := oauthSelectionRequest(t, e, http.MethodGet, "/api/v1/accounts/"+providerName+"/auth-url?"+authParams.Encode(), nil, true)
	require.Equal(t, http.StatusOK, authURLResp.Code, authURLResp.Body.String())
	var authURLBody struct {
		URL string `json:"url"`
	}
	require.NoError(t, json.Unmarshal(authURLResp.Body.Bytes(), &authURLBody))
	parsedAuthURL, err := url.Parse(authURLBody.URL)
	require.NoError(t, err)
	state := parsedAuthURL.Query().Get("state")
	require.NotEmpty(t, state)

	return e, state, db
}

func seedOAuthTestWorkspace(t *testing.T, db *bun.DB) {
	const workspaceID = "ws-1"
	t.Helper()
	for _, model := range []any{(*models.Organization)(nil), (*models.Workspace)(nil)} {
		_, err := db.NewCreateTable().Model(model).IfNotExists().Exec(t.Context())
		require.NoError(t, err)
	}
	now := time.Now().UTC()
	organizationID := "oauth-org-" + workspaceID
	_, err := db.NewInsert().Model(&models.Organization{ID: organizationID, Name: "OAuth", CreatedByID: "user-1", CreatedAt: now, UpdatedAt: now}).On("CONFLICT DO NOTHING").Exec(t.Context())
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.Workspace{ID: workspaceID, OrganizationID: organizationID, Name: "OAuth", CreatedAt: now}).On("CONFLICT DO NOTHING").Exec(t.Context())
	require.NoError(t, err)
}
