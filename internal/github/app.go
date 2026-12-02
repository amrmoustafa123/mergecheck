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
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// App authenticates as a GitHub App: a short-lived JWT signed with the app's
// private key is exchanged for per-installation tokens, so MergeCheck gets
// exactly the repos and permissions each customer granted.
type App struct {
	ID   int64
	Base string
	key  *rsa.PrivateKey
	http *http.Client

	mu     sync.Mutex
	tokens map[int64]cachedToken
}

type cachedToken struct {
	token   string
	expires time.Time
}

func NewApp(id int64, privateKeyPEM string) (*App, error) {
	privateKeyPEM = strings.ReplaceAll(privateKeyPEM, `\n`, "\n") // env vars often carry literal \n
	block, _ := pem.Decode([]byte(privateKeyPEM))
	if block == nil {
		return nil, errors.New("github app: private key is not valid PEM")
	}
	var key *rsa.PrivateKey
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		key = k
	} else if k8, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rk, ok := k8.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("github app: key is not RSA")
		}
		key = rk
	} else {
		return nil, errors.New("github app: cannot parse private key")
	}
	return &App{ID: id, Base: "https://api.github.com", key: key, http: &http.Client{Timeout: 20 * time.Second},
		tokens: map[int64]cachedToken{}}, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// JWT returns a 9-minute app JWT (RS256).
func (a *App) JWT() (string, error) {
	now := time.Now()
	hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": a.ID})
	unsigned := b64(hdr) + "." + b64(claims)
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return unsigned + "." + b64(sig), nil
}

func (a *App) call(ctx context.Context, method, path string, out any) error {
	jwt, err := a.JWT()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, a.Base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "mergecheck")
	resp, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return &APIError{Status: resp.StatusCode, Msg: fmt.Sprintf("github app %s %s: %s", method, path, resp.Status)}
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// InstallationToken returns a cached installation access token, refreshing it
// a minute before expiry.
func (a *App) InstallationToken(ctx context.Context, installation int64) (string, error) {
	a.mu.Lock()
	if t, ok := a.tokens[installation]; ok && time.Until(t.expires) > time.Minute {
		a.mu.Unlock()
		return t.token, nil
	}
	a.mu.Unlock()
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := a.call(ctx, "POST", fmt.Sprintf("/app/installations/%d/access_tokens", installation), &out); err != nil {
		return "", err
	}
	a.mu.Lock()
	a.tokens[installation] = cachedToken{out.Token, out.ExpiresAt}
	a.mu.Unlock()
	return out.Token, nil
}

// InstallationForRepo finds the installation that covers a repository.
func (a *App) InstallationForRepo(ctx context.Context, owner, repo string) (int64, error) {
	var out struct {
		ID int64 `json:"id"`
	}
	if err := a.call(ctx, "GET", fmt.Sprintf("/repos/%s/%s/installation", owner, repo), &out); err != nil {
		return 0, err
	}
	return out.ID, nil
}
