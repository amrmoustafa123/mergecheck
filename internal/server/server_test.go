package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"mergecheck/internal/ai"
	"mergecheck/internal/config"
	"mergecheck/internal/github"
	"mergecheck/internal/metrics"
	"mergecheck/internal/pipeline"
	"mergecheck/internal/store"
)

func sig(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestVerifySignature(t *testing.T) {
	body := []byte(`{"a":1}`)
	good := sig("s3cret", body)
	if !VerifySignature("s3cret", body, good) {
		t.Fatal("valid signature rejected")
	}
	for _, bad := range []string{"", "sha256=00", "sha1=abc", good + "0"} {
		if VerifySignature("s3cret", body, bad) {
			t.Errorf("accepted %q", bad)
		}
	}
	if VerifySignature("", body, good) {
		t.Fatal("empty secret must never verify")
	}
}

// fakeGitHub serves PR metadata, the OAuth flow and the user API.
func fakeGitHub(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login/oauth/access_token":
			w.Write([]byte(`{"access_token":"utok"}`))
		case r.URL.Path == "/user":
			w.Write([]byte(`{"login":"alice"}`))
		case r.URL.Path == "/user/installations":
			w.Write([]byte(`{"installations":[{"id":10}]}`))
		case strings.HasPrefix(r.URL.Path, "/repos/acme/web/pulls/"):
			w.Write([]byte(`{"title":"T","user":{"login":"u"},"head":{"sha":"deadbeef00"},"base":{"ref":"main"},"html_url":"x"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newServer(t *testing.T, mutate func(*config.Config)) (*httptest.Server, store.Repo, config.Config) {
	gh := fakeGitHub(t)
	cfg := config.Config{AuthMode: "github", SessionSecret: "0123456789abcdef0123456789abcdef", OAuthClientID: "cid", OAuthSecret: "sec",
		PublicURL: "http://dash", GitHubWebURL: gh.URL, GitHubAPIURL: gh.URL, AdminLogins: []string{"root"},
		WebhookSecret: "hook", MetricsToken: "mtok", Workers: 1, MaxAttempts: 3, Scanners: []string{"builtin"}}
	if mutate != nil {
		mutate(&cfg)
	}
	repo, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	client := github.New("")
	client.Base = gh.URL
	reg := metrics.New()
	p := pipeline.New(cfg, repo, client, nil, nil, ai.New("", ""), pipeline.NewMetrics(reg, repo)) // workers not started
	srv := httptest.NewServer(New(cfg, repo, p, reg))
	t.Cleanup(srv.Close)
	return srv, repo, cfg
}

func cookieFor(s *Server, sess Session) *http.Cookie {
	return &http.Cookie{Name: sessionCookie, Value: s.sign(sess)}
}

func get(t *testing.T, srv *httptest.Server, path string, c *http.Cookie, hdr ...string) (int, string) {
	req, _ := http.NewRequest("GET", srv.URL+path, nil)
	if c != nil {
		req.AddCookie(c)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, b.String()
}

func TestSessionSigning(t *testing.T) {
	s := &Server{cfg: config.Config{SessionSecret: "k"}}
	good := s.sign(Session{Login: "a", Expires: time.Now().Add(time.Hour).Unix()})
	if sess, err := s.verify(good); err != nil || sess.Login != "a" {
		t.Fatalf("%v", err)
	}
	if _, err := s.verify(good + "x"); err == nil {
		t.Error("tampered signature accepted")
	}
	forged := strings.Replace(good, good[:4], "AAAA", 1)
	if _, err := s.verify(forged); err == nil {
		t.Error("forged payload accepted")
	}
	if _, err := s.verify(s.sign(Session{Login: "a", Expires: time.Now().Add(-time.Minute).Unix()})); err == nil {
		t.Error("expired session accepted")
	}
	other := &Server{cfg: config.Config{SessionSecret: "different"}}
	if _, err := other.verify(good); err == nil {
		t.Error("session signed with another secret accepted")
	}
}

func TestTenantScopingAndRoles(t *testing.T) {
	srv, repo, cfg := newServer(t, nil)
	s := &Server{cfg: cfg}
	now := time.Now().UTC()
	for id, inst := range map[string]int64{"mine": 10, "theirs": 20} {
		repo.Insert(&store.Review{ID: id, Owner: "o", Repo: id, Number: 1, HeadSHA: id, InstallationID: inst, Status: "done",
			Verdict: "APPROVE", CreatedAt: now, Stages: []store.Stage{}})
	}
	exp := time.Now().Add(time.Hour).Unix()
	member := cookieFor(s, Session{Login: "alice", Installations: []int64{10}, Expires: exp})
	admin := cookieFor(s, Session{Login: "root", Admin: true, Expires: exp})

	if code, _ := get(t, srv, "/api/reviews", nil); code != 401 {
		t.Errorf("anonymous must be rejected, got %d", code)
	}
	if code, body := get(t, srv, "/api/reviews", member); code != 200 || !strings.Contains(body, `"mine"`) || strings.Contains(body, `"theirs"`) {
		t.Errorf("member sees only own tenant: %d %s", code, body)
	}
	if code, _ := get(t, srv, "/api/reviews/theirs", member); code != 404 {
		t.Errorf("another tenant's review must be 404, got %d", code)
	}
	if code, _ := get(t, srv, "/api/reviews/mine", member); code != 200 {
		t.Errorf("own review readable, got %d", code)
	}
	if code, body := get(t, srv, "/api/reviews", admin); code != 200 || !strings.Contains(body, `"theirs"`) {
		t.Errorf("admin sees all: %d", code)
	}
	if code, _ := get(t, srv, "/api/audit", member); code != 403 {
		t.Errorf("audit log is admin-only, got %d", code)
	}
	if code, _ := get(t, srv, "/api/audit", admin); code != 200 {
		t.Errorf("admin reads audit, got %d", code)
	}
	var st store.Stats
	_, body := get(t, srv, "/api/stats", member)
	json.Unmarshal([]byte(body), &st)
	if st.Total != 1 {
		t.Errorf("stats must be scoped to the tenant, total=%d", st.Total)
	}

	// members cannot queue reviews for repos outside their installations
	req, _ := http.NewRequest("POST", srv.URL+"/api/reviews", strings.NewReader(`{"url":"https://github.com/acme/web/pull/1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(member)
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != 403 {
		t.Errorf("member submitting an uncovered repo should get 403, got %d", resp.StatusCode)
	}
	// and form-style cross-site posts are refused outright
	req, _ = http.NewRequest("POST", srv.URL+"/api/reviews", strings.NewReader(`url=x`))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(admin)
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != 415 {
		t.Errorf("non-JSON POST must be refused, got %d", resp.StatusCode)
	}
}

func TestInsightsTenantScopeAndPublicRedaction(t *testing.T) {
	srv, repo, cfg := newServer(t, func(cfg *config.Config) { cfg.PublicAnalytics = true })
	s := &Server{cfg: cfg}
	now := time.Now().UTC()
	for i := 1; i <= 20; i++ {
		verdict := "APPROVE"
		if i > 10 {
			verdict = "BLOCK"
		}
		finished := now.Add(-time.Duration(i) * time.Minute)
		findings := []store.Finding(nil)
		if i == 1 {
			findings = []store.Finding{{Rule: "private-rule", Source: "semgrep", Severity: "high", File: "private.env", Message: "private finding sentinel"}}
		}
		if _, _, err := repo.Insert(&store.Review{ID: "mine-" + strconv.Itoa(i), Owner: "private-owner", Repo: "private-repo", Number: i,
			InstallationID: 10, Status: "done", Verdict: verdict, CreatedAt: finished.Add(-time.Minute), FinishedAt: &finished,
			Findings: findings, Metrics: store.Metrics{TotalMS: 60_000}}); err != nil {
			t.Fatal(err)
		}
	}
	finished := now
	for i := 1; i <= 10; i++ {
		if _, _, err := repo.Insert(&store.Review{ID: "theirs-" + strconv.Itoa(i), Owner: "other-owner", Repo: "other-repo", Number: i,
			InstallationID: 20, Status: "done", Verdict: "APPROVE", CreatedAt: now, FinishedAt: &finished,
			Metrics: store.Metrics{TotalMS: 60_000}}); err != nil {
			t.Fatal(err)
		}
	}

	if code, _ := get(t, srv, "/api/insights", nil); code != http.StatusUnauthorized {
		t.Fatalf("private insights must require auth, got %d", code)
	}
	member := cookieFor(s, Session{Login: "alice", Installations: []int64{10}, Expires: now.Add(time.Hour).Unix()})
	if code, body := get(t, srv, "/api/insights?repo=private-owner/private-repo", member); code != http.StatusOK ||
		!strings.Contains(body, `"reviews":20`) || strings.Contains(body, "other-owner") {
		t.Fatalf("private insights must remain scoped: %d %s", code, body)
	}
	if code, body := get(t, srv, "/api/insights?days=999", member); code != http.StatusBadRequest || !strings.Contains(body, "days must") {
		t.Fatalf("invalid windows should be rejected: %d %s", code, body)
	}
	if code, body := get(t, srv, "/api/public/insights", nil); code != http.StatusOK {
		t.Fatalf("enabled public aggregate endpoint: %d %s", code, body)
	} else if strings.Contains(body, "private-owner") || strings.Contains(body, "private-repo") || strings.Contains(body, "other-owner") ||
		strings.Contains(body, "private.env") || strings.Contains(body, "private finding sentinel") || strings.Contains(body, `"daily"`) ||
		!strings.Contains(body, `"sample_band":"20-49"`) || !strings.Contains(body, `"sample_count":23`) {
		t.Fatalf("public endpoint leaked identifiers or omitted thresholded aggregate: %s", body)
	}
}

func TestPublicInsightsDisabledByDefault(t *testing.T) {
	srv, _, _ := newServer(t, nil)
	if code, _ := get(t, srv, "/api/public/insights", nil); code != http.StatusNotFound {
		t.Fatalf("public insights should be disabled unless explicitly enabled, got %d", code)
	}
}

func TestDashboardServesLocalChartBundle(t *testing.T) {
	srv, _, _ := newServer(t, nil)
	if code, body := get(t, srv, "/", nil); code != http.StatusOK || !strings.Contains(body, "benchmark-chart") || !strings.Contains(body, "/assets/chart.umd.min.js") {
		t.Fatalf("dashboard should include the analytics charts: %d", code)
	}
	if code, body := get(t, srv, "/assets/chart.umd.min.js", nil); code != http.StatusOK || len(body) < 100_000 {
		t.Fatalf("local chart library was not served: %d (%d bytes)", code, len(body))
	}
}

func TestOAuthLoginFlow(t *testing.T) {
	srv, repo, _ := newServer(t, nil)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, _ := client.Get(srv.URL + "/auth/login")
	loc, _ := url.Parse(resp.Header.Get("Location"))
	state := loc.Query().Get("state")
	if resp.StatusCode != 302 || state == "" || loc.Query().Get("client_id") != "cid" {
		t.Fatalf("login should redirect to GitHub with a state: %v", resp.Header)
	}
	stateCk := resp.Cookies()[0]

	// wrong state is refused
	req, _ := http.NewRequest("GET", srv.URL+"/auth/callback?code=c&state=wrong", nil)
	req.AddCookie(stateCk)
	if r, _ := client.Do(req); r.StatusCode != 400 {
		t.Errorf("state mismatch must be refused, got %d", r.StatusCode)
	}
	req, _ = http.NewRequest("GET", srv.URL+"/auth/callback?code=c&state="+state, nil)
	req.AddCookie(stateCk)
	r, _ := client.Do(req)
	var sessCk *http.Cookie
	for _, c := range r.Cookies() {
		if c.Name == sessionCookie {
			sessCk = c
		}
	}
	if r.StatusCode != 302 || sessCk == nil || !sessCk.HttpOnly {
		t.Fatalf("callback should set an HttpOnly session cookie: %d %v", r.StatusCode, r.Cookies())
	}
	code, body := get(t, srv, "/api/me", sessCk)
	if code != 200 || !strings.Contains(body, `"login":"alice"`) || !strings.Contains(body, `"installations":1`) {
		t.Fatalf("/api/me: %d %s", code, body)
	}
	if a := repo.AuditList(5); len(a) == 0 || a[0].Action != "auth.login" {
		t.Errorf("login must be audited: %+v", a)
	}
}

func TestWebhook(t *testing.T) {
	srv, repo, _ := newServer(t, nil)
	post := func(event, delivery, secret string, payload string) int {
		body := []byte(payload)
		req, _ := http.NewRequest("POST", srv.URL+"/webhook/github", strings.NewReader(payload))
		req.Header.Set("X-GitHub-Event", event)
		req.Header.Set("X-GitHub-Delivery", delivery)
		req.Header.Set("X-Hub-Signature-256", sig(secret, body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}
	pr := `{"action":"opened","number":5,"installation":{"id":10},"repository":{"full_name":"acme/web"},"pull_request":{"draft":false}}`
	if c := post("pull_request", "d1", "wrong", pr); c != 401 {
		t.Errorf("bad signature: %d", c)
	}
	if c := post("pull_request", "d1", "hook", pr); c != 202 {
		t.Fatalf("valid PR event should queue a review, got %d", c)
	}
	if q, _ := repo.Depth(); q != 1 {
		t.Errorf("review should be queued, depth %d", q)
	}
	if c := post("pull_request", "d1", "hook", pr); c != 200 {
		t.Errorf("redelivery must be acknowledged without queueing again, got %d", c)
	}
	if q, _ := repo.Depth(); q != 1 {
		t.Errorf("redelivery created a second review, depth %d", q)
	}
	if c := post("pull_request", "d2", "hook", strings.Replace(pr, `"draft":false`, `"draft":true`, 1)); c != 200 {
		t.Errorf("drafts are ignored: %d", c)
	}
	post("installation", "d3", "hook", `{"action":"created","installation":{"id":10,"account":{"login":"acme"}}}`)
	if a := repo.AuditList(3); len(a) == 0 || !strings.HasPrefix(a[0].Action, "app.installation") {
		t.Errorf("installation events are audited: %+v", a)
	}
}

func TestMetricsAndHealth(t *testing.T) {
	srv, _, _ := newServer(t, nil)
	if c, _ := get(t, srv, "/metrics", nil); c != 401 {
		t.Errorf("metrics without token: %d", c)
	}
	c, body := get(t, srv, "/metrics", nil, "Authorization", "Bearer mtok")
	if c != 200 || !strings.Contains(body, "mergecheck_queue_depth") {
		t.Errorf("metrics: %d %s", c, body)
	}
	srv2, _, _ := newServer(t, func(c *config.Config) { c.MetricsToken = "" })
	if c, _ := get(t, srv2, "/metrics", nil); c != 404 {
		t.Errorf("metrics must be off without a token, got %d", c)
	}
	if c, _ := get(t, srv, "/readyz", nil); c != 200 {
		t.Errorf("readyz: %d", c)
	}
	if c, _ := get(t, srv, "/healthz", nil); c != 200 {
		t.Errorf("healthz: %d", c)
	}
}

func TestHealthJSON(t *testing.T) {
	srv, _, _ := newServer(t, func(c *config.Config) {
		c.Backend = "docker"
		c.Workers = 2
	})
	res, err := http.Get(srv.URL + "/healthz/json")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", res.StatusCode)
	}
	var health struct {
		Status  string `json:"status"`
		Backend string `json:"backend"`
		Workers int    `json:"workers"`
	}
	if err := json.NewDecoder(res.Body).Decode(&health); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	if health.Status != "ok" || health.Backend != "docker" || health.Workers != 2 {
		t.Errorf("health response = %+v", health)
	}
}

func TestVersion(t *testing.T) {
	srv, _, _ := newServer(t, func(c *config.Config) {
		c.BuildTime = "2026-12-03T03:00:00Z"
		c.GitCommit = "abc1234"
	})
	code, body := get(t, srv, "/version", nil)
	if code != http.StatusOK {
		t.Fatalf("version status = %d, want %d", code, http.StatusOK)
	}

	var info struct {
		BuiltAt string `json:"built_at"`
		Commit  string `json:"commit"`
	}
	if err := json.Unmarshal([]byte(body), &info); err != nil {
		t.Fatalf("decode version: %v", err)
	}
	if info.BuiltAt != "2026-12-03T03:00:00Z" || info.Commit != "abc1234" {
		t.Errorf("version info = %+v", info)
	}
}
