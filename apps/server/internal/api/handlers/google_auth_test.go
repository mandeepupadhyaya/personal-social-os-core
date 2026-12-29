package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/stretchr/testify/require"
)

func legacyJSFormula(seed string) string {
	var hash int32 = 5381
	for i := 0; i < len(seed); i++ {
		hash = ((hash << 5) + hash) + int32(seed[i])
	}
	abs := int64(hash)
	if abs < 0 {
		abs = -abs
	}
	// Match JS Math.abs(hash).toString(36)
	base36 := ""
	if abs == 0 {
		base36 = "0"
	} else {
		const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
		v := abs
		for v > 0 {
			base36 = string(digits[v%36]) + base36
			v /= 36
		}
	}
	cleanSeed := regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(seed, "")
	out := fmt.Sprintf("SaOs_%s_%s_2026!", base36, cleanSeed)
	for len(out) < 18 {
		out += "X9"
	}
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

func TestIsLegacyDerivedLIFTXPassword(t *testing.T) {
	// Must block every output shape of the retired client-side derivation formula.
	samples := []string{
		"a@b.co",
		"owner@liftx.me",
		"user@example.com",
		"109876543210987654321", // 21-digit Google sub (truncated at 32 chars!)
		"112233445566778899001",
		"x",
	}
	for _, s := range samples {
		pw := legacyJSFormula(s)
		require.True(t, isLegacyDerivedLIFTXPassword(pw), "expected legacy password derived from %q (%q) to be rejected", s, pw)
	}
	// Must not block ordinary strong user passwords.
	for _, ok := range []string{
		"CorrectHorseBatteryStaple!9",
		"SaOs_custom_passphrase",
		"my-password-2026!",
		"",
	} {
		require.False(t, isLegacyDerivedLIFTXPassword(ok), "expected normal password %q not to match legacy pattern", ok)
	}
}

func TestVerifyGoogleIdentityTokenClaims_EnforcesNonceAndVerifiedSub(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "test-client.apps.googleusercontent.com")
	orig := googleVerifyIDFunc
	defer func() { googleVerifyIDFunc = orig }()

	googleVerifyIDFunc = func(ctx context.Context, credential, clientID string) (googleIdentityClaims, error) {
		require.Equal(t, "test-client.apps.googleusercontent.com", clientID)
		return googleIdentityClaims{
			Email:         "Alice@Example.com",
			Sub:           "google-sub-123",
			EmailVerified: true,
			Nonce:         "expected-nonce-abc",
		}, nil
	}

	claims, err := verifyGoogleIdentityTokenClaims(context.Background(), "tok", "expected-nonce-abc")
	require.NoError(t, err)
	require.Equal(t, "alice@example.com", claims.Email)
	require.Equal(t, "google-sub-123", claims.Sub)

	// Mismatched nonce must fail closed.
	_, err = verifyGoogleIdentityTokenClaims(context.Background(), "tok", "wrong-nonce")
	require.Error(t, err)

	// Missing sub must fail closed.
	googleVerifyIDFunc = func(ctx context.Context, credential, clientID string) (googleIdentityClaims, error) {
		return googleIdentityClaims{Email: "alice@example.com", Sub: "", EmailVerified: true}, nil
	}
	_, err = verifyGoogleIdentityTokenClaims(context.Background(), "tok", "")
	require.Error(t, err)

	// Unverified email must fail closed.
	googleVerifyIDFunc = func(ctx context.Context, credential, clientID string) (googleIdentityClaims, error) {
		return googleIdentityClaims{Email: "alice@example.com", Sub: "sub-1", EmailVerified: false}, nil
	}
	_, err = verifyGoogleIdentityTokenClaims(context.Background(), "tok", "")
	require.Error(t, err)
}

func TestVerifyGoogleAccessTokenClaims_EnforcesAudienceAndVerifiedEmail(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "expected-client.apps.googleusercontent.com")
	origURL := googleTokenInfoURL
	origClient := googleHTTPClient
	defer func() {
		googleTokenInfoURL = origURL
		googleHTTPClient = origClient
	}()

	var lastMethod string
	var lastQuery string
	var lastFormToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastQuery = r.URL.RawQuery
		require.NoError(t, r.ParseForm())
		lastFormToken = r.PostForm.Get("access_token")
		w.Header().Set("Content-Type", "application/json")
		switch lastFormToken {
		case "valid":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"aud":            "expected-client.apps.googleusercontent.com",
				"email":          "user@example.com",
				"email_verified": "true",
				"sub":            "sub-valid-1",
				"expires_in":     "3500",
			})
		case "wrong-aud":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"aud":            "other-attacker-app.apps.googleusercontent.com",
				"azp":            "other-attacker-app.apps.googleusercontent.com",
				"email":          "user@example.com",
				"email_verified": "true",
				"sub":            "sub-valid-1",
				"expires_in":     "3500",
			})
		case "missing-verified":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"aud":        "expected-client.apps.googleusercontent.com",
				"email":      "user@example.com",
				"sub":        "sub-valid-1",
				"expires_in": "3500",
			})
		case "missing-exp":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"aud":            "expected-client.apps.googleusercontent.com",
				"email":          "user@example.com",
				"email_verified": "true",
				"sub":            "sub-valid-1",
			})
		case "zero-exp":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"aud":            "expected-client.apps.googleusercontent.com",
				"email":          "user@example.com",
				"email_verified": "true",
				"sub":            "sub-valid-1",
				"expires_in":     "0",
			})
		case "bad-exp":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"aud":            "expected-client.apps.googleusercontent.com",
				"email":          "user@example.com",
				"email_verified": "true",
				"sub":            "sub-valid-1",
				"expires_in":     "not-a-number",
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	googleTokenInfoURL = srv.URL
	googleHTTPClient = srv.Client()

	claims, err := verifyGoogleAccessTokenClaims(context.Background(), "valid")
	require.NoError(t, err)
	require.Equal(t, http.MethodPost, lastMethod)
	require.Empty(t, lastQuery, "access token must never be passed in URL query string")
	require.Equal(t, "user@example.com", claims.Email)
	require.Equal(t, "sub-valid-1", claims.Sub)

	_, err = verifyGoogleAccessTokenClaims(context.Background(), "wrong-aud")
	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "audience"))

	_, err = verifyGoogleAccessTokenClaims(context.Background(), "missing-verified")
	require.Error(t, err)

	_, err = verifyGoogleAccessTokenClaims(context.Background(), "missing-exp")
	require.Error(t, err)

	_, err = verifyGoogleAccessTokenClaims(context.Background(), "zero-exp")
	require.Error(t, err)

	_, err = verifyGoogleAccessTokenClaims(context.Background(), "bad-exp")
	require.Error(t, err)
}

func TestGetCachedGoogleOIDCProvider_CachesAndSkipsErrors(t *testing.T) {
	origNew := googleOIDCNewProvider
	origNow := googleOIDCNow
	googleOIDCMu.Lock()
	origProv, origFetch := googleOIDCProvider, googleOIDCProviderFetch
	googleOIDCProvider, googleOIDCProviderFetch = nil, time.Time{}
	googleOIDCMu.Unlock()
	defer func() {
		googleOIDCNewProvider = origNew
		googleOIDCNow = origNow
		googleOIDCMu.Lock()
		googleOIDCProvider, googleOIDCProviderFetch = origProv, origFetch
		googleOIDCMu.Unlock()
	}()

	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	googleOIDCNow = func() time.Time { return now }

	var calls atomic.Int32
	fakeErr := context.DeadlineExceeded
	googleOIDCNewProvider = func(_ context.Context, _ string) (*oidc.Provider, error) {
		n := calls.Add(1)
		if n == 1 {
			return nil, fakeErr
		}
		return &oidc.Provider{}, nil
	}

	// Errors must never be cached.
	_, err := getCachedGoogleOIDCProvider(context.Background())
	require.ErrorIs(t, err, fakeErr)
	require.Equal(t, int32(1), calls.Load())

	// Success should be cached within TTL.
	p1, err := getCachedGoogleOIDCProvider(context.Background())
	require.NoError(t, err)
	require.NotNil(t, p1)
	p2, err := getCachedGoogleOIDCProvider(context.Background())
	require.NoError(t, err)
	require.Same(t, p1, p2)
	require.Equal(t, int32(2), calls.Load())

	// After TTL elapses, provider refreshes.
	now = now.Add(googleOIDCProviderTTL + time.Second)
	p3, err := getCachedGoogleOIDCProvider(context.Background())
	require.NoError(t, err)
	require.NotNil(t, p3)
	require.Equal(t, int32(3), calls.Load())
}

func TestIsAllowedGoogleRedirectURI(t *testing.T) {
	t.Setenv("OPENPOST_APP_URL", "https://api.example.com")
	t.Setenv("OPENPOST_EXTRA_CORS_ORIGINS", "https://liftx.me,https://mandeepupadhyaya.github.io")

	require.True(t, isAllowedGoogleRedirectURI("https://liftx.me/signin.html", ""))
	require.True(t, isAllowedGoogleRedirectURI("https://liftx.me/signin", ""))
	require.True(t, isAllowedGoogleRedirectURI("https://liftx.me/data-deletion.html", ""))
	require.True(t, isAllowedGoogleRedirectURI("https://api.example.com/signin", ""))

	require.False(t, isAllowedGoogleRedirectURI("https://evil.example/signin.html", ""))
	require.False(t, isAllowedGoogleRedirectURI("https://liftx.me/open-redirect", ""))
	require.False(t, isAllowedGoogleRedirectURI("http://liftx.me/signin.html", ""))
	require.False(t, isAllowedGoogleRedirectURI("https://liftx.me/signin.html?next=https://evil.com", ""))
}
