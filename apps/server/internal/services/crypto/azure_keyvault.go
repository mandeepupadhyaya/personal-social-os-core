package crypto

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	azureKVAPIVersion    = "7.4"
	azureKVScope         = "https://vault.azure.net/.default"
	azureKVWrapAlgorithm = "RSA-OAEP-256"
	azureKVTimeout       = 15 * time.Second
)

// AzureKeyVaultClient implements EnvelopeKMS against Microsoft Azure Key Vault
// REST API v7.4 using only the Go standard library (zero external SDK deps).
type AzureKeyVaultClient struct {
	VaultURL     string
	KeyName      string
	TenantID     string
	ClientID     string
	ClientSecret string
	TokenBaseURL string
	HTTPClient   *http.Client

	mu          sync.Mutex
	accessToken string
	tokenExpiry time.Time
}

// NewAzureKeyVaultFromEnv initializes an AzureKeyVaultClient when the Azure Key
// Vault environment variables are configured.
func NewAzureKeyVaultFromEnv() *AzureKeyVaultClient {
	vaultURL := strings.TrimRight(strings.TrimSpace(os.Getenv("AZURE_KEYVAULT_URL")), "/")
	keyName := strings.TrimSpace(os.Getenv("AZURE_KEYVAULT_KEY_NAME"))
	tenantID := strings.TrimSpace(os.Getenv("AZURE_TENANT_ID"))
	clientID := strings.TrimSpace(os.Getenv("AZURE_CLIENT_ID"))
	clientSecret := strings.TrimSpace(os.Getenv("AZURE_CLIENT_SECRET"))
	if vaultURL == "" || keyName == "" || tenantID == "" || clientID == "" || clientSecret == "" {
		return nil
	}
	return &AzureKeyVaultClient{
		VaultURL:     vaultURL,
		KeyName:      keyName,
		TenantID:     tenantID,
		ClientID:     clientID,
		ClientSecret: clientSecret,
		TokenBaseURL: "https://login.microsoftonline.com",
		HTTPClient:   &http.Client{Timeout: azureKVTimeout},
	}
}

func (c *AzureKeyVaultClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: azureKVTimeout}
}

func (c *AzureKeyVaultClient) KeyResource() string {
	return strings.TrimRight(c.VaultURL, "/") + "/keys/" + strings.TrimPrefix(c.KeyName, "/")
}

func (c *AzureKeyVaultClient) bearerToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.accessToken != "" && time.Now().Add(2*time.Minute).Before(c.tokenExpiry) {
		tok := c.accessToken
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()

	base := strings.TrimRight(strings.TrimSpace(c.TokenBaseURL), "/")
	if base == "" {
		base = "https://login.microsoftonline.com"
	}
	tokenURL := base + "/" + url.PathEscape(c.TenantID) + "/oauth2/v2.0/token"
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
		"scope":         {azureKVScope},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("azure entra token exchange: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("azure entra token exchange failed (status %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var tokResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tokResp); err != nil {
		return "", fmt.Errorf("decode azure token response: %w", err)
	}
	if tokResp.AccessToken == "" {
		return "", errors.New("azure entra returned empty access_token")
	}
	ttl := time.Duration(tokResp.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 50 * time.Minute
	}
	c.mu.Lock()
	c.accessToken = tokResp.AccessToken
	c.tokenExpiry = time.Now().Add(ttl)
	c.mu.Unlock()
	return tokResp.AccessToken, nil
}

func (c *AzureKeyVaultClient) keyEndpoint(keyResource, op string) string {
	res := strings.TrimRight(strings.TrimSpace(keyResource), "/")
	if res == "" {
		res = c.KeyResource()
	}
	return res + "/" + op + "?api-version=" + azureKVAPIVersion
}

func (c *AzureKeyVaultClient) WrapDEK(ctx context.Context, keyResource string, dek []byte) ([]byte, error) {
	tok, err := c.bearerToken(ctx)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]string{
		"alg":   azureKVWrapAlgorithm,
		"value": base64.RawURLEncoding.EncodeToString(dek),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.keyEndpoint(keyResource, "wrapkey"), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("azure keyvault wrapkey: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("azure keyvault wrapkey failed (status %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var decoded struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&decoded); err != nil {
		return nil, err
	}
	return base64.RawURLEncoding.DecodeString(decoded.Value)
}

func (c *AzureKeyVaultClient) UnwrapDEK(ctx context.Context, keyResource string, wrappedDEK []byte) ([]byte, error) {
	tok, err := c.bearerToken(ctx)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]string{
		"alg":   azureKVWrapAlgorithm,
		"value": base64.RawURLEncoding.EncodeToString(wrappedDEK),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.keyEndpoint(keyResource, "unwrapkey"), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("azure keyvault unwrapkey: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("azure keyvault unwrapkey failed (status %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var decoded struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&decoded); err != nil {
		return nil, err
	}
	return base64.RawURLEncoding.DecodeString(decoded.Value)
}
