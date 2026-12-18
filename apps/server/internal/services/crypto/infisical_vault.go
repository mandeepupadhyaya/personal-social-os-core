package crypto

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	vaultReferencePrefix   = "LIFTX_VAULT_V1:"
	defaultInfisicalURL    = "https://app.infisical.com"
	defaultInfisicalEnv    = "prod"
	defaultInfisicalPath   = "/liftx-oauth"
	infisicalHTTPTimeout   = 15 * time.Second
)

// SecretVault abstracts an external secrets vault (such as Infisical Cloud) so
// OAuth tokens never rest in the primary application database.
type SecretVault interface {
	PutSecret(ctx context.Context, name, value string) error
	GetSecret(ctx context.Context, name string) (string, error)
	DeleteSecret(ctx context.Context, name string) error
}

// InfisicalVaultClient talks to Infisical's v3 Raw Secrets REST API.
type InfisicalVaultClient struct {
	BaseURL     string
	Token       string
	ProjectID   string
	Environment string
	SecretPath  string
	HTTPClient  *http.Client
}

// NewInfisicalVaultFromEnv returns a configured InfisicalVaultClient when both
// INFISICAL_TOKEN and INFISICAL_PROJECT_ID are present in the environment.
func NewInfisicalVaultFromEnv() *InfisicalVaultClient {
	token := strings.TrimSpace(os.Getenv("INFISICAL_TOKEN"))
	projectID := strings.TrimSpace(os.Getenv("INFISICAL_PROJECT_ID"))
	if token == "" || projectID == "" {
		return nil
	}
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("INFISICAL_BASE_URL")), "/")
	if baseURL == "" {
		baseURL = defaultInfisicalURL
	}
	env := strings.TrimSpace(os.Getenv("INFISICAL_ENV"))
	if env == "" {
		env = defaultInfisicalEnv
	}
	secretPath := strings.TrimSpace(os.Getenv("INFISICAL_SECRET_PATH"))
	if secretPath == "" {
		secretPath = defaultInfisicalPath
	}
	return &InfisicalVaultClient{
		BaseURL:     baseURL,
		Token:       token,
		ProjectID:   projectID,
		Environment: env,
		SecretPath:  secretPath,
		HTTPClient:  &http.Client{Timeout: infisicalHTTPTimeout},
	}
}

func (c *InfisicalVaultClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: infisicalHTTPTimeout}
}

func (c *InfisicalVaultClient) secretEndpoint(name string) string {
	return strings.TrimRight(c.BaseURL, "/") + "/api/v3/secrets/raw/" + url.PathEscape(name)
}

func (c *InfisicalVaultClient) PutSecret(ctx context.Context, name, value string) error {
	payload := map[string]any{
		"workspaceId": c.ProjectID,
		"environment": c.Environment,
		"secretPath":  c.SecretPath,
		"secretValue": value,
		"type":        "shared",
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.secretEndpoint(name), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("infisical put secret: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("infisical put secret failed (status %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (c *InfisicalVaultClient) GetSecret(ctx context.Context, name string) (string, error) {
	q := url.Values{
		"workspaceId": {c.ProjectID},
		"environment": {c.Environment},
		"secretPath":  {c.SecretPath},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.secretEndpoint(name)+"?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("infisical get secret: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("infisical get secret failed (status %d)", resp.StatusCode)
	}
	var decoded struct {
		Secret struct {
			SecretValue string `json:"secretValue"`
		} `json:"secret"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&decoded); err != nil {
		return "", fmt.Errorf("infisical decode secret: %w", err)
	}
	if decoded.Secret.SecretValue == "" {
		return "", errors.New("infisical returned empty secret value")
	}
	return decoded.Secret.SecretValue, nil
}

func (c *InfisicalVaultClient) DeleteSecret(ctx context.Context, name string) error {
	payload := map[string]any{
		"workspaceId": c.ProjectID,
		"environment": c.Environment,
		"secretPath":  c.SecretPath,
		"type":        "shared",
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.secretEndpoint(name), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("infisical delete secret: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("infisical delete secret failed (status %d)", resp.StatusCode)
	}
	return nil
}

func newVaultSecretName() (string, error) {
	buf := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	return "LIFTX_TOK_" + strings.ToUpper(hex.EncodeToString(buf)), nil
}

// IsVaultReference reports whether a stored byte slice is an opaque Infisical
// vault reference pointer rather than inline database ciphertext.
func IsVaultReference(stored []byte) (string, bool) {
	if !bytes.HasPrefix(stored, []byte(vaultReferencePrefix)) {
		return "", false
	}
	name := strings.TrimSpace(string(stored[len(vaultReferencePrefix):]))
	if name == "" {
		return "", false
	}
	return name, true
}

// SetVault attaches a custom SecretVault (e.g., Infisical or test double) to
// the encryptor.
func (te *TokenEncryptor) SetVault(v SecretVault) {
	te.vault = v
}

// DeleteVaultSecret permanently removes the underlying secret from the external
// vault when the stored database value is a vault reference pointer.
func (te *TokenEncryptor) DeleteVaultSecret(stored []byte) error {
	secretName, ok := IsVaultReference(stored)
	if !ok || te.vault == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), infisicalHTTPTimeout)
	defer cancel()
	return te.vault.DeleteSecret(ctx, secretName)
}

func (te *TokenEncryptor) encryptViaVault(localCiphertext []byte) ([]byte, error) {
	secretName, err := newVaultSecretName()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), infisicalHTTPTimeout)
	defer cancel()
	encoded := base64.StdEncoding.EncodeToString(localCiphertext)
	if err := te.vault.PutSecret(ctx, secretName, encoded); err != nil {
		return nil, err
	}
	return []byte(vaultReferencePrefix + secretName), nil
}

func (te *TokenEncryptor) resolveVaultCiphertext(stored []byte) ([]byte, bool, error) {
	secretName, ok := IsVaultReference(stored)
	if !ok {
		return stored, false, nil
	}
	if te.vault == nil {
		return nil, true, errors.New("stored token references external vault, but INFISICAL_TOKEN/INFISICAL_PROJECT_ID is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), infisicalHTTPTimeout)
	defer cancel()
	encoded, err := te.vault.GetSecret(ctx, secretName)
	if err != nil {
		return nil, true, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, true, fmt.Errorf("invalid base64 ciphertext from vault: %w", err)
	}
	return raw, true, nil
}
