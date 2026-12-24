package notifications

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestServiceAccountTokensMintCacheAndRefresh(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	var minted atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			http.Error(w, "bad grant", 400)
			return
		}
		parts := strings.Split(r.Form.Get("assertion"), ".")
		if len(parts) != 3 {
			http.Error(w, "bad jwt", 400)
			return
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
			http.Error(w, "bad signature", 401)
			return
		}
		raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
		var claims map[string]any
		_ = json.Unmarshal(raw, &claims)
		if claims["iss"] != "push@demo.iam.gserviceaccount.com" || claims["scope"] != fcmScope {
			http.Error(w, "bad claims", 401)
			return
		}
		n := minted.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-" + string(rune('0'+n)), "expires_in": 3600})
	}))
	defer srv.Close()

	keyFile, _ := json.Marshal(map[string]string{
		"project_id":   "demo",
		"client_email": "push@demo.iam.gserviceaccount.com",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri":    srv.URL,
	})
	sa, parsed, err := ParseServiceAccount(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if sa.ProjectID != "demo" {
		t.Fatalf("project id %q", sa.ProjectID)
	}
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	ts := &ServiceAccountTokens{Account: sa, Key: parsed, Now: func() time.Time { return now }}
	ctx := context.Background()

	if tok, err := ts.Token(ctx); err != nil || tok != "tok-1" {
		t.Fatalf("first token %q %v", tok, err)
	}
	now = now.Add(30 * time.Minute)
	if tok, _ := ts.Token(ctx); tok != "tok-1" {
		t.Fatalf("expected cached token, got %q", tok)
	}
	now = now.Add(29*time.Minute + 30*time.Second) // inside the refresh minute
	if tok, err := ts.Token(ctx); err != nil || tok != "tok-2" {
		t.Fatalf("expected refreshed token, got %q %v", tok, err)
	}
	if minted.Load() != 2 {
		t.Fatalf("minted %d tokens", minted.Load())
	}

	if _, _, err := ParseServiceAccount([]byte(`{"client_email":"x"}`)); err == nil {
		t.Fatal("accepted a key file without a private key")
	}
}
