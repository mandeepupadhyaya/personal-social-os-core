package crypto

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTokenEncryptor_AzureKeyVaultEnvelopeRoundTrip(t *testing.T) {
	masterKEK := deriveKey("simulated-azure-keyvault-hsm-key")
	kvGCM, _ := newGCM(masterKEK)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "mock-azure-token",
				"expires_in":   3600,
			})
		case strings.HasSuffix(r.URL.Path, "/wrapkey"):
			if r.Header.Get("Authorization") != "Bearer mock-azure-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var req struct {
				Alg   string `json:"alg"`
				Value string `json:"value"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			dek, _ := base64.RawURLEncoding.DecodeString(req.Value)
			nonce := make([]byte, kvGCM.NonceSize())
			_, _ = rand.Read(nonce)
			wrapped := kvGCM.Seal(nonce, nonce, dek, nil)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"value": base64.RawURLEncoding.EncodeToString(wrapped),
			})
		case strings.HasSuffix(r.URL.Path, "/unwrapkey"):
			if r.Header.Get("Authorization") != "Bearer mock-azure-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var req struct {
				Alg   string `json:"alg"`
				Value string `json:"value"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			raw, _ := base64.RawURLEncoding.DecodeString(req.Value)
			dek, err := kvGCM.Open(nil, raw[:kvGCM.NonceSize()], raw[kvGCM.NonceSize():], nil)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"value": base64.RawURLEncoding.EncodeToString(dek),
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	azClient := &AzureKeyVaultClient{
		VaultURL:     srv.URL,
		KeyName:      "liftx-oauth-master",
		TenantID:     "tenant-123",
		ClientID:     "client-123",
		ClientSecret: "secret-123",
		TokenBaseURL: srv.URL,
		HTTPClient:   srv.Client(),
	}

	te := NewTokenEncryptor("fallback-local-key")
	te.SetKMS(azClient)

	secret := "instagram_live_oauth_token_98765"
	env1, err := te.Encrypt(secret)
	if err != nil {
		t.Fatalf("Azure Key Vault Encrypt failed: %v", err)
	}
	env2, err := te.Encrypt(secret)
	if err != nil {
		t.Fatalf("Second Azure Key Vault Encrypt failed: %v", err)
	}
	if !IsKMSEnvelope(env1) {
		t.Fatalf("expected LIFTX_KMS_V1 envelope, got %q", string(env1))
	}
	if string(env1) == string(env2) {
		t.Fatal("expected unique per-token DEK on each Encrypt call")
	}
	got, err := te.Decrypt(env1)
	if err != nil || got != secret {
		t.Fatalf("Azure Key Vault Decrypt failed: got %q err=%v", got, err)
	}
}
