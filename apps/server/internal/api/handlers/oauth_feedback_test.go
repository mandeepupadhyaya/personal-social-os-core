package handlers

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/openpost/backend/internal/platform"
	"github.com/stretchr/testify/require"
)

func TestOAuthDiagnosticNamesTheFailingExchangeStep(t *testing.T) {
	rejected := &platform.HTTPError{StatusCode: http.StatusBadRequest, Code: "1", TraceID: "AoLviBHM8szOIIhx"}
	err := fmt.Errorf("instagram: %w", &platform.OAuthStepError{Step: platform.OAuthStepLongLivedTokenExchange, Err: rejected})
	require.Equal(t, "HTTP 400; code=1; trace=AoLviBHM8szOIIhx; step=long_lived_token_exchange", oauthProviderDiagnostic(err))
	require.Equal(t, "HTTP 400; code=1; trace=AoLviBHM8szOIIhx", oauthProviderDiagnostic(rejected))
}

func TestOAuthDiagnosticIncludesSanitizedProviderOAuthError(t *testing.T) {
	err := &platform.HTTPError{
		StatusCode: 400, ProviderError: "invalid_grant",
		ProviderErrorDescription: "authorization code expired",
	}
	require.Equal(t, "HTTP 400; provider_error=invalid_grant; provider_error_description=authorization code expired", oauthProviderDiagnostic(err))
}
