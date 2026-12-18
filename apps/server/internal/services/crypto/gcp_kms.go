package crypto

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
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
	kmsEnvelopePrefix = "LIFTX_KMS_V1:"
	defaultKMSBaseURL = "https://cloudkms.googleapis.com"
	defaultGCPTokenUR = "https://oauth2.googleapis.com/token"
	gcpKMSScope       = "https://www.googleapis.com/auth/cloudkms"
	gcpKMSTimeout     = 15 * time.Second
)

// EnvelopeKMS wraps and unwraps per-token 32-byte Data Encryption Keys (DEKs)
// using a cloud hardware-backed Key Encryption Key (KEK) that never leaves KMS.
type EnvelopeKMS interface {
	KeyResource() string
	WrapDEK(ctx context.Context, keyResource string, dek []byte) ([]byte, error)
	UnwrapDEK(ctx context.Context, keyResource string, wrappedDEK []byte) ([]byte, error)
}

type gcpServiceAccountCreds struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// GCPKMSClient implements EnvelopeKMS against Google Cloud KMS REST v1 using
// only the Go standard library (zero external SDK dependencies).
type GCPKMSClient struct {
	KeyName    string
	BaseURL    string
	TokenURI   string
	HTTPClient *http.Client

	clientEmail string
	privateKey  *rsa.PrivateKey

	mu          sync.Mutex
	accessToken string
	tokenExpiry time.Time
}

// NewGCPKMSFromEnv initializes a GCPKMSClient when GCP_KMS_KEY_NAME and
// GCP_KMS_SERVICE_ACCOUNT_JSON are set in the environment.
func NewGCPKMSFromEnv() (*GCPKMSClient, error) {
	keyName := strings.TrimSpace(os.Getenv("GCP_KMS_KEY_NAME"))
	rawJSON := strings.TrimSpace(os.Getenv("GCP_KMS_SERVICE_ACCOUNT_JSON"))
	if keyName == "" || rawJSON == "" {
		return nil, nil
	}
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("GCP_KMS_BASE_URL")), "/")
	if baseURL == "" {
		baseURL = defaultKMSBaseURL
	}
	return NewGCPKMSClient(keyName, []byte(rawJSON), baseURL, nil)
}

// NewGCPKMSClient parses a Google Cloud service account JSON credential and
// returns a ready-to-use GCPKMSClient.
func NewGCPKMSClient(keyName string, serviceAccountJSON []byte, baseURL string, httpClient *http.Client) (*GCPKMSClient, error) {
	keyName = strings.TrimSpace(keyName)
	if keyName == "" {
		return nil, errors.New("gcp kms key name is required")
	}
	var creds gcpServiceAccountCreds
	if err := json.Unmarshal(serviceAccountJSON, &creds); err != nil {
		return nil, fmt.Errorf("parse gcp service account json: %w", err)
	}
	if strings.TrimSpace(creds.ClientEmail) == "" || strings.TrimSpace(creds.PrivateKey) == "" {
		return nil, errors.New("gcp service account json missing client_email or private_key")
	}
	privKey, err := parseRSAPrivateKeyPEM(creds.PrivateKey)
	if err != nil {
		return nil, fmt.Errorf("parse gcp service account private key: %w", err)
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = defaultKMSBaseURL
	}
	tokenURI := strings.TrimSpace(creds.TokenURI)
	if tokenURI == "" {
		tokenURI = defaultGCPTokenUR
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: gcpKMSTimeout}
	}
	return &GCPKMSClient{
		KeyName:     keyName,
		BaseURL:     strings.TrimRight(baseURL, "/"),
		TokenURI:    tokenURI,
		HTTPClient:  httpClient,
		clientEmail: strings.TrimSpace(creds.ClientEmail),
		privateKey:  privKey,
	}, nil
}

func parseRSAPrivateKeyPEM(pemStr string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(strings.ReplaceAll(pemStr, `\n`, "\n")))
	if block == nil {
		return nil, errors.New("invalid PEM block")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if rsaKey, ok := key.(*rsa.PrivateKey); ok {
			return rsaKey, nil
		}
		return nil, errors.New("PKCS8 key is not RSA")
	}
	return x509.ParsePKCS1PrivateKey(block.Bytes)
}

func (c *GCPKMSClient) KeyResource() string {
	return c.KeyName
}

func (c *GCPKMSClient) bearerToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.accessToken != "" && time.Now().Add(2*time.Minute).Before(c.tokenExpiry) {
		tok := c.accessToken
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()

	now := time.Now().UTC()
	headerJSON, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claimsJSON, _ := json.Marshal(map[string]any{
		"iss":   c.clientEmail,
		"scope": gcpKMSScope,
		"aud":   c.TokenURI,
		"iat":   now.Unix(),
		"exp":   now.Add(55 * time.Minute).Unix(),
	})
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.privateKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign gcp jwt: %w", err)
	}
	assertion := signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)

	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {assertion},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("gcp oauth token exchange: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("gcp oauth token exchange status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var tokResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tokResp); err != nil {
		return "", fmt.Errorf("decode gcp oauth token: %w", err)
	}
	if tokResp.AccessToken == "" {
		return "", errors.New("gcp oauth returned empty access_token")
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

func (c *GCPKMSClient) WrapDEK(ctx context.Context, keyResource string, dek []byte) ([]byte, error) {
	if strings.TrimSpace(keyResource) == "" {
		keyResource = c.KeyName
	}
	tok, err := c.bearerToken(ctx)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]string{
		"plaintext": base64.StdEncoding.EncodeToString(dek),
	})
	endpoint := c.BaseURL + "/v1/" + strings.TrimPrefix(keyResource, "/") + ":encrypt"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gcp kms encrypt: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("gcp kms encrypt failed (status %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var decoded struct {
		Ciphertext string `json:"ciphertext"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&decoded); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(decoded.Ciphertext)
}

func (c *GCPKMSClient) UnwrapDEK(ctx context.Context, keyResource string, wrappedDEK []byte) ([]byte, error) {
	if strings.TrimSpace(keyResource) == "" {
		keyResource = c.KeyName
	}
	tok, err := c.bearerToken(ctx)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]string{
		"ciphertext": base64.StdEncoding.EncodeToString(wrappedDEK),
	})
	endpoint := c.BaseURL + "/v1/" + strings.TrimPrefix(keyResource, "/") + ":decrypt"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gcp kms decrypt: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("gcp kms decrypt failed (status %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var decoded struct {
		Plaintext string `json:"plaintext"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&decoded); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(decoded.Plaintext)
}

type kmsEnvelopeRecord struct {
	Key        string `json:"k"`
	WrappedDEK string `json:"edek"`
	Nonce      string `json:"n"`
	Ciphertext string `json:"ct"`
}

// SetKMS attaches a Cloud KMS envelope provider (e.g., GCPKMSClient) to TokenEncryptor.
func (te *TokenEncryptor) SetKMS(k EnvelopeKMS) {
	te.kms = k
}

// IsKMSEnvelope reports whether stored bytes use per-token Cloud KMS envelope encryption.
func IsKMSEnvelope(stored []byte) bool {
	return bytes.HasPrefix(stored, []byte(kmsEnvelopePrefix))
}

func (te *TokenEncryptor) encryptWithKMS(plaintext string) ([]byte, error) {
	dek := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, dek); err != nil {
		return nil, err
	}
	defer clear(dek)

	gcm, err := newGCM(dek)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	keyRes := te.kms.KeyResource()
	sealed := gcm.Seal(nil, nonce, []byte(plaintext), []byte(keyRes))

	ctx, cancel := context.WithTimeout(context.Background(), gcpKMSTimeout)
	defer cancel()
	wrappedDEK, err := te.kms.WrapDEK(ctx, keyRes, dek)
	if err != nil {
		return nil, err
	}

	rec := kmsEnvelopeRecord{
		Key:        keyRes,
		WrappedDEK: base64.StdEncoding.EncodeToString(wrappedDEK),
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(kmsEnvelopePrefix)+len(raw))
	out = append(out, kmsEnvelopePrefix...)
	out = append(out, raw...)
	return out, nil
}

func (te *TokenEncryptor) decryptWithKMS(stored []byte) (string, error) {
	if te.kms == nil {
		return "", errors.New("stored token uses Cloud KMS envelope encryption, but GCP_KMS_KEY_NAME / GCP_KMS_SERVICE_ACCOUNT_JSON is not configured")
	}
	var rec kmsEnvelopeRecord
	if err := json.Unmarshal(stored[len(kmsEnvelopePrefix):], &rec); err != nil {
		return "", fmt.Errorf("invalid kms envelope json: %w", err)
	}
	wrappedDEK, err := base64.StdEncoding.DecodeString(rec.WrappedDEK)
	if err != nil {
		return "", err
	}
	nonce, err := base64.StdEncoding.DecodeString(rec.Nonce)
	if err != nil {
		return "", err
	}
	ct, err := base64.StdEncoding.DecodeString(rec.Ciphertext)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), gcpKMSTimeout)
	defer cancel()
	dek, err := te.kms.UnwrapDEK(ctx, rec.Key, wrappedDEK)
	if err != nil {
		return "", err
	}
	defer clear(dek)

	gcm, err := newGCM(dek)
	if err != nil {
		return "", err
	}
	plain, err := gcm.Open(nil, nonce, ct, []byte(rec.Key))
	if err != nil {
		return "", fmt.Errorf("kms envelope authentication failed: %w", err)
	}
	return string(plain), nil
}
