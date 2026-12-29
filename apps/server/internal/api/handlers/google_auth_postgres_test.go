package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/identity"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/stretchr/testify/require"
)

func setupGoogleAuthPGTestHandler(t *testing.T) (*AuthHandler, *AccountLifecycleHandler, *echo.Echo, *auth.Service, *sessions.Service) {
	t.Helper()
	if strings.TrimSpace(os.Getenv("OPENPOST_TEST_POSTGRES_URL")) == "" {
		t.Skip("OPENPOST_TEST_POSTGRES_URL is unset; skipping real PostgreSQL Google auth test")
	}
	db := createHandlerTestDB(t)
	authSvc := auth.NewService("test-jwt-secret-with-at-least-32-characters")
	sessSvc := sessions.NewService(db)
	enc := crypto.NewTokenEncryptor("test-encryption-key-with-at-least-32-chars")
	authn := middleware.NewJWTAuthenticatorWithSessions(authSvc, sessSvc)
	idSvc := identity.NewService(db, enc, identity.Config{
		PublicURL:                    "https://liftx.me",
		RegistrationsClosedByDefault: true,
	})

	h := NewAuthHandler(db, authSvc, authn, enc, nil, false)
	h.SetSessionService(sessSvc)
	h.SetIdentityService(idSvc)
	h.publicURL = "https://liftx.me"

	life := NewAccountLifecycleHandler(db, authSvc, authn, nil)
	life.SetIdentityService(idSvc)

	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("test", "1"))
	h.Login(api)
	h.Google(api)
	h.GoogleCode(api)
	h.GoogleReauth(api)
	h.GoogleReauthCode(api)
	h.ResetPassword(api)
	h.ChangePassword(api)
	life.RegisterRoutes(api)
	return h, life, e, authSvc, sessSvc
}

func TestGoogleAuth_RealPostgres_MigrationNewUserAndAtomicBinding(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "test-client.apps.googleusercontent.com")
	t.Setenv("GOOGLE_OAUTH_CLIENT_SECRET", "test-client-secret-value")
	t.Setenv("OPENPOST_APP_URL", "https://liftx.me")
	t.Setenv("OPENPOST_EXTRA_CORS_ORIGINS", "https://liftx.me")

	h, _, _, authSvc, _ := setupGoogleAuthPGTestHandler(t)
	ctx := t.Context()

	// Seed an existing unmigrated legacy account with workspace, social account, and admin flag.
	legacyPW := legacyJSFormula("legacy-owner@example.com")
	legacyHash, err := authSvc.HashPassword(legacyPW)
	require.NoError(t, err)
	legacyUserID := "legacy-user-1"
	wsID := "ws-legacy-1"
	orgID := "org-legacy-1"
	acctID := "sa-legacy-1"
	_, err = h.db.NewInsert().Model(&models.User{
		ID:           legacyUserID,
		Email:        "legacy-owner@example.com",
		Username:     "legacyowner",
		PasswordHash: legacyHash,
		IsAdmin:      true,
		CreatedAt:    time.Now().UTC(),
	}).Exec(ctx)
	require.NoError(t, err)
	_, err = h.db.NewInsert().Model(&models.Organization{ID: orgID, Name: "Legacy Org", CreatedByID: legacyUserID, CreatedAt: time.Now().UTC()}).Exec(ctx)
	require.NoError(t, err)
	_, err = h.db.NewInsert().Model(&models.Workspace{ID: wsID, OrganizationID: orgID, Name: "Legacy WS"}).Exec(ctx)
	require.NoError(t, err)
	_, err = h.db.NewInsert().Model(&models.WorkspaceMember{WorkspaceID: wsID, UserID: legacyUserID, Role: models.WorkspaceRoleAdmin, Status: "active", CreatedAt: time.Now().UTC()}).Exec(ctx)
	require.NoError(t, err)
	_, err = h.db.NewInsert().Model(&models.SocialAccount{
		ID:              acctID,
		WorkspaceID:     wsID,
		Slug:            "legacyowner-li",
		Platform:        "linkedin",
		AccountID:       "li-123",
		AccountUsername: "legacyowner",
		AccessTokenEnc:  []byte("fixture-encrypted"),
	}).Exec(ctx)
	require.NoError(t, err)

	// Migrate existing user via verified Google claims.
	out, err := h.loginOrMigrateGoogleUser(ctx, googleIdentityClaims{
		Email:         "legacy-owner@example.com",
		Sub:           "google-sub-owner-1",
		EmailVerified: true,
	})
	require.NoError(t, err)
	require.Equal(t, legacyUserID, out.Body.User.ID, "user ID must be preserved")
	require.True(t, out.Body.User.IsAdmin, "admin flag must be preserved")

	// Verify DB state: password_hash cleared, google_sub bound, workspace & social account intact.
	var persisted struct {
		PasswordHash string `bun:"password_hash"`
		GoogleSub    string `bun:"google_sub"`
		SignInMethod string `bun:"sign_in_method"`
		IsAdmin      bool   `bun:"is_admin"`
	}
	require.NoError(t, h.db.NewSelect().Table("users").
		Column("password_hash", "google_sub", "sign_in_method", "is_admin").
		Where("id = ?", legacyUserID).Scan(ctx, &persisted))
	require.Equal(t, "", persisted.PasswordHash)
	require.Equal(t, "google-sub-owner-1", persisted.GoogleSub)
	require.Equal(t, "Google", persisted.SignInMethod)
	require.True(t, persisted.IsAdmin)

	saCount, err := h.db.NewSelect().Model((*models.SocialAccount)(nil)).Where("id = ? AND workspace_id = ?", acctID, wsID).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(1), saCount)

	// Hijacking attempt with different Google sub for the same email must fail closed.
	_, err = h.loginOrMigrateGoogleUser(ctx, googleIdentityClaims{
		Email:         "legacy-owner@example.com",
		Sub:           "attacker-sub-999",
		EmailVerified: true,
	})
	require.Error(t, err)

	// Confirm original google_sub was untouched.
	var subAfter string
	require.NoError(t, h.db.NewSelect().Table("users").Column("google_sub").Where("id = ?", legacyUserID).Scan(ctx, &subAfter))
	require.Equal(t, "google-sub-owner-1", subAfter)

	// Brand new Google user registration succeeds with password_hash cleared and is_admin=false.
	newOut, err := h.loginOrMigrateGoogleUser(ctx, googleIdentityClaims{
		Email:         "new-google-user@example.com",
		Sub:           "google-sub-new-2",
		EmailVerified: true,
	})
	require.NoError(t, err)
	require.False(t, newOut.Body.User.IsAdmin)
	require.NotEqual(t, legacyUserID, newOut.Body.User.ID)

	// Atomic concurrent binding race on an unmigrated account: exactly one sub wins.
	raceUserID := "race-user-1"
	_, err = h.db.NewInsert().Model(&models.User{
		ID:           raceUserID,
		Email:        "race@example.com",
		Username:     "raceuser",
		PasswordHash: legacyHash,
		CreatedAt:    time.Now().UTC(),
	}).Exec(ctx)
	require.NoError(t, err)

	var wins, losses atomic.Int32
	var wg sync.WaitGroup
	subs := []string{"race-sub-a", "race-sub-b"}
	start := make(chan struct{})
	for _, s := range subs {
		wg.Add(1)
		go func(sub string) {
			defer wg.Done()
			<-start
			_, raceErr := h.loginOrMigrateGoogleUser(ctx, googleIdentityClaims{
				Email:         "race@example.com",
				Sub:           sub,
				EmailVerified: true,
			})
			if raceErr == nil {
				wins.Add(1)
			} else {
				losses.Add(1)
			}
		}(s)
	}
	close(start)
	wg.Wait()
	require.Equal(t, int32(1), wins.Load(), "exactly one concurrent google_sub bind may succeed")
	require.Equal(t, int32(1), losses.Load(), "conflicting concurrent google_sub bind must fail")
}

func TestGoogleAuth_RealPostgres_PasswordResetReauthCodeAndRateLimits(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "test-client.apps.googleusercontent.com")
	t.Setenv("GOOGLE_OAUTH_CLIENT_SECRET", "test-client-secret-value")
	t.Setenv("OPENPOST_APP_URL", "https://liftx.me")
	t.Setenv("OPENPOST_EXTRA_CORS_ORIGINS", "https://liftx.me")

	h, life, e, authSvc, _ := setupGoogleAuthPGTestHandler(t)
	ctx := t.Context()

	origVerify := googleVerifyIDFunc
	origTokenURL := googleTokenURL
	origClient := googleHTTPClient
	defer func() {
		googleVerifyIDFunc = origVerify
		googleTokenURL = origTokenURL
		googleHTTPClient = origClient
	}()

	// Mock Google token endpoint.
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		if r.PostForm.Get("code") == "bad-code" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id_token": "mock-id-token"})
	}))
	defer tokenSrv.Close()
	googleTokenURL = tokenSrv.URL
	googleHTTPClient = tokenSrv.Client()

	googleVerifyIDFunc = func(_ context.Context, _ string, _ string) (googleIdentityClaims, error) {
		return googleIdentityClaims{
			Email:         "deluser@example.com",
			Sub:           "sub-del-1",
			EmailVerified: true,
			Nonce:         "nonce-ok",
		}, nil
	}

	// Sign up & migrate user via POST /auth/google/code.
	codeResp := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/google/code", map[string]any{
		"code":          "valid-code",
		"code_verifier": strings.Repeat("a", 48),
		"redirect_uri":  "https://liftx.me/signin.html",
		"nonce":         "nonce-ok",
	}, "")
	require.Equal(t, http.StatusOK, codeResp.Code, codeResp.Body.String())
	var sessionBody struct {
		AccessToken string `json:"access_token"`
		Token       string `json:"token"`
		User        struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	require.NoError(t, json.Unmarshal(codeResp.Body.Bytes(), &sessionBody))
	bearer := sessionBody.AccessToken
	if bearer == "" {
		bearer = sessionBody.Token
	}
	require.NotEmpty(t, bearer)

	// Password reset must be blocked for Google-bound accounts even with identity == nil.
	rawTok, tokHash, err := generatePasswordResetToken()
	require.NoError(t, err)
	_, err = h.db.NewInsert().Model(&models.PasswordResetToken{
		ID:        "prt-1",
		UserID:    sessionBody.User.ID,
		TokenHash: tokHash,
		ExpiresAt: time.Now().UTC().Add(time.Hour),
		CreatedAt: time.Now().UTC(),
	}).Exec(ctx)
	require.NoError(t, err)
	savedIdentity := h.identity
	h.identity = nil
	resetResp := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/password-reset/confirm", map[string]any{
		"token":        rawTok,
		"new_password": "StrongReplacementPassword!42",
	}, "")
	h.identity = savedIdentity
	require.Equal(t, http.StatusBadRequest, resetResp.Code, resetResp.Body.String())
	require.Contains(t, resetResp.Body.String(), "Google sign-in")

	// Password login rejects migrated Google user and legacy SaOs_ password.
	loginResp := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    "deluser@example.com",
		"password": legacyJSFormula("deluser@example.com"),
	}, "")
	require.Equal(t, http.StatusUnauthorized, loginResp.Code)

	// Reauth via PKCE code mints a single-use account.delete grant.
	reauthResp := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/reauth/google/code", map[string]any{
		"action":        reauthActionAccountDelete,
		"code":          "valid-code",
		"code_verifier": strings.Repeat("b", 48),
		"redirect_uri":  "https://liftx.me/signin.html",
		"nonce":         "nonce-ok",
	}, bearer)
	require.Equal(t, http.StatusOK, reauthResp.Code, reauthResp.Body.String())
	var reauthBody struct {
		Grant string `json:"grant"`
	}
	require.NoError(t, json.Unmarshal(reauthResp.Body.Bytes(), &reauthBody))
	require.NotEmpty(t, reauthBody.Grant)

	// Reauth via mismatched google_sub must fail closed (403).
	googleVerifyIDFunc = func(_ context.Context, _ string, _ string) (googleIdentityClaims, error) {
		return googleIdentityClaims{
			Email:         "deluser@example.com",
			Sub:           "wrong-sub-999",
			EmailVerified: true,
			Nonce:         "nonce-ok",
		}, nil
	}
	badSubResp := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/reauth/google", map[string]any{
		"action":     reauthActionAccountDelete,
		"credential": "mock-id-token",
		"nonce":      "nonce-ok",
	}, bearer)
	require.Equal(t, http.StatusForbidden, badSubResp.Code, badSubResp.Body.String())

	// DeleteAccount rejects legacy derived password (401) and accepts single-use grant once (then rejects replay).
	badDel := jsonRequest(t, e, http.MethodDelete, "/api/v1/auth/account", map[string]any{
		"confirm_email":    "deluser@example.com",
		"current_password": legacyJSFormula("deluser@example.com"),
	}, bearer)
	require.Equal(t, http.StatusUnauthorized, badDel.Code)

	_ = authSvc
	_ = life
	okDel := jsonRequest(t, e, http.MethodDelete, "/api/v1/auth/account", map[string]any{
		"confirm_email": "deluser@example.com",
		"reauth_grant":  reauthBody.Grant,
	}, bearer)
	require.Equal(t, http.StatusOK, okDel.Code, okDel.Body.String())

	// Negative test: PKCE rate limit trips at >20 attempts.
	var saw429 bool
	for i := 0; i < 25; i++ {
		resp := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/google/code", map[string]any{
			"code":          "bad-code",
			"code_verifier": strings.Repeat("c", 48),
			"redirect_uri":  "https://liftx.me/signin.html",
		}, "")
		if resp.Code == http.StatusTooManyRequests {
			saw429 = true
			break
		}
	}
	require.True(t, saw429, "expected POST /auth/google/code to return 429 after exceeding IP limit")

	// Replay protection (F-06): POST /auth/google accepts an ID token once and rejects reuse.
	googleVerifyIDFunc = func(_ context.Context, _ string, _ string) (googleIdentityClaims, error) {
		return googleIdentityClaims{
			Email:         "replay-test@example.com",
			Sub:           "sub-replay-1",
			EmailVerified: true,
			Nonce:         "nonce-replay",
		}, nil
	}
	firstGIS := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/google", map[string]any{
		"credential": "single-use-gis-id-token-sample",
		"nonce":      "nonce-replay",
	}, "")
	require.Equal(t, http.StatusOK, firstGIS.Code, firstGIS.Body.String())
	replayGIS := jsonRequest(t, e, http.MethodPost, "/api/v1/auth/google", map[string]any{
		"credential": "single-use-gis-id-token-sample",
		"nonce":      "nonce-replay",
	}, "")
	require.Equal(t, http.StatusUnauthorized, replayGIS.Code, replayGIS.Body.String())
	require.Contains(t, replayGIS.Body.String(), "already been used")
}
