package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"mergecheck/internal/store"
)

const (
	sessionCookie = "mc_session"
	stateCookie   = "mc_state"
	sessionTTL    = 8 * time.Hour
)

// Session is what a signed cookie carries: who the user is and which GitHub
// App installations (organizations / accounts) they can see.
type Session struct {
	Login         string  `json:"l"`
	Installations []int64 `json:"i"`
	Admin         bool    `json:"a"`
	Expires       int64   `json:"e"`
}

func (s *Server) sign(sess Session) string {
	payload, _ := json.Marshal(sess)
	p := base64.RawURLEncoding.EncodeToString(payload)
	return p + "." + s.mac(p)
}

func (s *Server) mac(p string) string {
	m := hmac.New(sha256.New, []byte(s.cfg.SessionSecret))
	m.Write([]byte(p))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *Server) verify(v string) (Session, error) {
	var sess Session
	p, sig, ok := strings.Cut(v, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.mac(p))) {
		return sess, errors.New("bad session signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil || json.Unmarshal(raw, &sess) != nil {
		return sess, errors.New("bad session payload")
	}
	if time.Now().Unix() > sess.Expires {
		return sess, errors.New("session expired")
	}
	return sess, nil
}

// session returns the caller's session. With AUTH_MODE=none everyone is a
// local admin (single-user development).
func (s *Server) session(r *http.Request) (Session, bool) {
	if s.cfg.AuthMode != "github" {
		return Session{Login: "local", Admin: true}, true
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return Session{}, false
	}
	sess, err := s.verify(c.Value)
	return sess, err == nil
}

func scopeOf(sess Session) store.Scope {
	if sess.Admin {
		return store.Scope{All: true}
	}
	return store.Scope{Installations: sess.Installations}
}

func (s *Server) secure() bool { return strings.HasPrefix(s.cfg.PublicURL, "https://") }

func (s *Server) setCookie(w http.ResponseWriter, name, value string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: s.secure(),
		SameSite: http.SameSiteLaxMode, MaxAge: int(ttl.Seconds())})
}

func (s *Server) callbackURL() string { return s.cfg.PublicURL + "/auth/callback" }

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AuthMode != "github" {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	state := hex.EncodeToString(b)
	s.setCookie(w, stateCookie, state, 10*time.Minute)
	q := url.Values{"client_id": {s.cfg.OAuthClientID}, "redirect_uri": {s.callbackURL()}, "state": {state}}
	http.Redirect(w, r, s.cfg.GitHubWebURL+"/login/oauth/authorize?"+q.Encode(), http.StatusFound)
}

func (s *Server) postJSON(ctx context.Context, u string, form url.Values, out any) error {
	req, _ := http.NewRequestWithContext(ctx, "POST", u, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("github oauth: %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (s *Server) getJSON(ctx context.Context, path, token string, out any) error {
	req, _ := http.NewRequestWithContext(ctx, "GET", s.cfg.GitHubAPIURL+path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := s.httpc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("github %s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// callback finishes the OAuth web flow. It must be the GitHub App's own
// client credentials: only a user-to-server token can list that user's installations.
func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(stateCookie)
	if err != nil || c.Value == "" || !hmac.Equal([]byte(c.Value), []byte(r.URL.Query().Get("state"))) {
		http.Error(w, "login state mismatch, start again at /auth/login", http.StatusBadRequest)
		return
	}
	s.setCookie(w, stateCookie, "", -time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var tok struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	err = s.postJSON(ctx, s.cfg.GitHubWebURL+"/login/oauth/access_token", url.Values{
		"client_id": {s.cfg.OAuthClientID}, "client_secret": {s.cfg.OAuthSecret},
		"code": {r.URL.Query().Get("code")}, "redirect_uri": {s.callbackURL()}}, &tok)
	if err != nil || tok.AccessToken == "" {
		http.Error(w, "GitHub rejected the login", http.StatusBadGateway)
		return
	}
	var user struct {
		Login string `json:"login"`
	}
	var inst struct {
		Installations []struct {
			ID int64 `json:"id"`
		} `json:"installations"`
	}
	if err := s.getJSON(ctx, "/user", tok.AccessToken, &user); err != nil || user.Login == "" {
		http.Error(w, "could not read your GitHub profile", http.StatusBadGateway)
		return
	}
	if err := s.getJSON(ctx, "/user/installations?per_page=100", tok.AccessToken, &inst); err != nil {
		http.Error(w, "could not list your installations", http.StatusBadGateway)
		return
	}
	sess := Session{Login: user.Login, Admin: s.cfg.IsAdmin(user.Login), Expires: time.Now().Add(sessionTTL).Unix()}
	for _, i := range inst.Installations {
		sess.Installations = append(sess.Installations, i.ID)
	}
	s.setCookie(w, sessionCookie, s.sign(sess), sessionTTL)
	_ = s.repo.Audit(store.AuditEntry{Actor: user.Login, Action: "auth.login",
		Detail: fmt.Sprintf("%d installation(s), admin=%v", len(sess.Installations), sess.Admin)})
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if sess, ok := s.session(r); ok {
		_ = s.repo.Audit(store.AuditEntry{Actor: sess.Login, Action: "auth.logout"})
	}
	s.setCookie(w, sessionCookie, "", -time.Second)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
