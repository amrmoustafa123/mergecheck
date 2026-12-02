package github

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

func TestAppAuth(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	var minted int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
		if len(parts) != 3 {
			http.Error(w, "no jwt", 401)
			return
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
			http.Error(w, "bad signature", 401)
			return
		}
		claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
		var c struct {
			Iss int64 `json:"iss"`
			Exp int64 `json:"exp"`
		}
		json.Unmarshal(claims, &c)
		if c.Iss != 4242 || c.Exp-time.Now().Unix() > 600 {
			http.Error(w, "bad claims", 401)
			return
		}
		switch {
		case r.Method == "POST" && r.URL.Path == "/app/installations/99/access_tokens":
			atomic.AddInt32(&minted, 1)
			json.NewEncoder(w).Encode(map[string]any{"token": "ghs_tok", "expires_at": time.Now().Add(time.Hour)})
		case r.URL.Path == "/repos/acme/web/installation":
			w.Write([]byte(`{"id":99}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	app, err := NewApp(4242, strings.ReplaceAll(pemKey, "\n", `\n`)) // literal \n as in an env var
	if err != nil {
		t.Fatal(err)
	}
	app.Base = srv.URL
	ctx := context.Background()
	if id, err := app.InstallationForRepo(ctx, "acme", "web"); err != nil || id != 99 {
		t.Fatalf("installation lookup: %d %v", id, err)
	}
	for i := 0; i < 3; i++ {
		if tok, err := app.InstallationToken(ctx, 99); err != nil || tok != "ghs_tok" {
			t.Fatalf("token: %q %v", tok, err)
		}
	}
	if minted != 1 {
		t.Fatalf("token should be cached, minted %d times", minted)
	}
	if _, err := app.InstallationForRepo(ctx, "nobody", "nothing"); !IsNotFound(err) {
		t.Fatalf("want not found, got %v", err)
	}
	if _, err := NewApp(1, "garbage"); err == nil {
		t.Fatal("invalid PEM accepted")
	}
}

func TestTransient(t *testing.T) {
	if !Transient(&APIError{Status: 502}) || !Transient(&APIError{Status: 429}) || Transient(&APIError{Status: 404}) || Transient(nil) {
		t.Fatal("transient classification wrong")
	}
}
