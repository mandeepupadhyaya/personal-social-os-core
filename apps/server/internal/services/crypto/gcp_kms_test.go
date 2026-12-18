package crypto

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTokenEncryptor_GCPKMSEnvelopeRoundTrip(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(priv),
	})

	masterKEK := deriveKey("simulated-google-hsm-master-key")
	kmsGCM, _ := newGCM(masterKEK)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "mock-gcp-access-token",
				"expires_in":   3600,
			})
		case strings.HasSuffix(r.URL.Path, ":encrypt"):
			if r.Header.Get("Authorization") != "Bearer mock-gcp-access-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var req struct {
				Plaintext string `json:"plaintext"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			dek, _ := base64.StdEncoding.DecodeString(req.Plaintext)
			nonce := make([]byte, kmsGCM.NonceSize())
			_, _ = rand.Read(nonce)
			wrapped := kmsGCM.Seal(nonce, nonce, dek, nil)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"ciphertext": base64.StdEncoding.EncodeToString(wrapped),
			})
		case strings.HasSuffix(r.URL.Path, ":decrypt"):
			if r.Header.Get("Authorization") != "Bearer mock-gcp-access-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var req struct {
				Ciphertext string `json:"ciphertext"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			raw, _ := base64.StdEncoding.DecodeString(req.Ciphertext)
			dek, err := kmsGCM.Open(nil, raw[:kmsGCM.NonceSize()], raw[kmsGCM.NonceSize():], nil)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"plaintext": base64.StdEncoding.EncodeToString(dek),
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	saJSON, _ := json.Marshal(map[string]string{
		"client_email": "liftx-kms@my-project.iam.gserviceaccount.com",
		"private_key":  string(pemBytes),
		"token_uri":    srv.URL + "/token",
	})

	keyName := "projects/liftx-prod/locations/global/keyRings/liftx/cryptoKeys/oauth-tokens"
	kmsClient, err := NewGCPKMSClient(keyName, saJSON, srv.URL, srv.Client())
	if err != nil {
		t.Fatalf("NewGCPKMSClient failed: %v", err)
	}

	te := NewTokenEncryptor("fallback-local-key")
	te.SetKMS(kmsClient)

	secret := "linkedin_live_oauth_token_12345"
	env1, err := te.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt via KMS failed: %v", err)
	}
	env2, err := te.Encrypt(secret)
	if err != nil {
		t.Fatalf("Second Encrypt via KMS failed: %v", err)
	}
	if !IsKMSEnvelope(env1) {
		t.Fatalf("expected LIFTX_KMS_V1 envelope, got %q", string(env1))
	}
	if string(env1) == string(env2) {
		t.Fatal("expected unique per-token DEK & nonce on every Encrypt call")
	}

	got, err := te.Decrypt(env1)
	if err != nil || got != secret {
		t.Fatalf("Decrypt via KMS failed: got %q err=%v", got, err)
	}

	// Verify legacy ciphertext still decrypts seamlessly alongside KMS.
	legacy := NewTokenEncryptor("fallback-local-key")
	legacyCipher, _ := legacy.Encrypt("legacy-token-abc")
	gotLegacy, err := te.Decrypt(legacyCipher)
	if err != nil || gotLegacy != "legacy-token-abc" {
		t.Fatalf("expected legacy decrypt compatibility, got %q err=%v", gotLegacy, err)
	}
}
