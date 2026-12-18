package crypto

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type noopVault struct{}

func (noopVault) PutSecret(context.Context, string, string) error { return nil }
func (noopVault) GetSecret(context.Context, string) (string, error) {
	return "", nil
}
func (noopVault) DeleteSecret(context.Context, string) error { return nil }

func TestTokenEncryptor_InfisicalVaultRoundTripAndDelete(t *testing.T) {
	var mu sync.Mutex
	store := make(map[string]string)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer inf-test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/api/v3/secrets/raw/")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPost:
			var body struct {
				SecretValue string `json:"secretValue"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			store[name] = body.SecretValue
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"secret":{"secretKey":"` + name + `"}}`))
		case http.MethodGet:
			val, ok := store[name]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"secret": map[string]string{"secretValue": val},
			})
		case http.MethodDelete:
			delete(store, name)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"deleted":true}`))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	te := NewTokenEncryptor("test-master-key")
	te.SetVault(&InfisicalVaultClient{
		BaseURL:     srv.URL,
		Token:       "inf-test-token",
		ProjectID:   "proj-123",
		Environment: "prod",
		SecretPath:  "/liftx-oauth",
		HTTPClient:  srv.Client(),
	})

	secretToken := "oauth_live_access_token_xyz"
	storedRef, err := te.Encrypt(secretToken)
	if err != nil {
		t.Fatalf("Encrypt via vault failed: %v", err)
	}
	if _, isRef := IsVaultReference(storedRef); !isRef {
		t.Fatalf("expected vault reference pointer in DB, got %q", string(storedRef))
	}
	if strings.Contains(string(storedRef), secretToken) {
		t.Fatalf("raw token leaked into stored DB reference")
	}

	got, err := te.Decrypt(storedRef)
	if err != nil {
		t.Fatalf("Decrypt via vault failed: %v", err)
	}
	if got != secretToken {
		t.Fatalf("expected %q, got %q", secretToken, got)
	}

	if err := te.DeleteVaultSecret(storedRef); err != nil {
		t.Fatalf("DeleteVaultSecret failed: %v", err)
	}
	if _, err := te.Decrypt(storedRef); err == nil {
		t.Fatalf("expected error decrypting deleted vault secret")
	}
}

func TestTokenEncryptor_LegacyCiphertextStillDecryptsWhenVaultEnabled(t *testing.T) {
	legacy := NewTokenEncryptor("test-master-key")
	legacyCipher, err := legacy.Encrypt("legacy-oauth-token")
	if err != nil {
		t.Fatalf("legacy encrypt failed: %v", err)
	}

	withVault := NewTokenEncryptor("test-master-key")
	withVault.SetVault(noopVault{})
	got, err := withVault.Decrypt(legacyCipher)
	if err != nil || got != "legacy-oauth-token" {
		t.Fatalf("expected seamless legacy decrypt, got %q err=%v", got, err)
	}
}
