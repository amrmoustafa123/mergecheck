package pipeline

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mergecheck/internal/ai"
	"mergecheck/internal/config"
	"mergecheck/internal/github"
	"mergecheck/internal/pgtest"
	"mergecheck/internal/sandbox"
	"mergecheck/internal/store"
)

const diff = `diff --git a/app/config.py b/app/config.py
--- a/app/config.py
+++ b/app/config.py
@@ -1,2 +1,3 @@
 import os
+AWS_KEY = "AKIA_TEST_NOT_A_REAL_KEY"
 x = 1
`

// testRepo uses Postgres when PG_TEST_DSN is set, otherwise the file store.
func testRepo(t *testing.T) store.Repo {
	t.Helper()
	if dsn := os.Getenv("PG_TEST_DSN"); dsn != "" {
		r, err := store.OpenPG(pgtest.SchemaDSN(t, dsn))
		if r != nil {
			t.Cleanup(func() { r.Close() })
		}
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// harness is a fake GitHub (REST + App endpoints) and fake Gemini.
type harness struct {
	t         *testing.T
	srv       *httptest.Server
	mu        sync.Mutex
	posted    []string
	reviews   []string
	postAuth  []string
	statuses  []string
	cfgRefs   []string
	cfgYAML   string // served for .mergecheck.yml; empty = 404
	rootFiles []string
	diff503   int32 // number of 503s to return before serving the diff
	minted    int32
	repo      store.Repo
	p         *Pipeline
}

func newHarness(t *testing.T, cfg config.Config, withApp bool, sb sandbox.Backend, withAI bool) *harness {
	h := &harness{t: t, rootFiles: []string{"README.md"}}
	h.srv = httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.srv.Close)
	repo := testRepo(t)
	h.repo = repo
	gh := github.New("")
	if !withApp {
		gh = github.New("pat")
	}
	gh.Base = h.srv.URL
	var app *github.App
	if withApp {
		key, _ := rsa.GenerateKey(rand.Reader, 2048)
		pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
		app, _ = github.NewApp(1, pemKey)
		app.Base = h.srv.URL
	}
	a := ai.New("", "fake")
	if withAI {
		a = ai.New("k", "fake-model")
		a.Endpoint = h.srv.URL + "/gemini"
	}
	cfg.Workers, cfg.MaxAttempts = 1, 3
	if cfg.Scanners == nil {
		cfg.Scanners = []string{"builtin"}
	}
	h.p = New(cfg, repo, gh, app, sb, a, nil)
	h.p.Poll, h.p.Lease = 10*time.Millisecond, 5*time.Second
	h.p.Backoff = func(int) time.Duration { return 20 * time.Millisecond }
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.p.Start(ctx, "test")
	return h
}

func (h *harness) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	h.mu.Lock()
	defer h.mu.Unlock()
	p := r.URL.Path
	const pr = "/repos/me/app/pulls/7"
	switch {
	case r.Method == "POST" && p == "/app/installations/99/access_tokens":
		atomic.AddInt32(&h.minted, 1)
		json.NewEncoder(w).Encode(map[string]any{"token": "ghs_inst", "expires_at": time.Now().Add(time.Hour)})
	case p == "/repos/me/app/installation":
		w.Write([]byte(`{"id":99}`))
	case r.Method == "GET" && p == pr && strings.Contains(r.Header.Get("Accept"), "diff"):
		if h.diff503 > 0 {
			h.diff503--
			http.Error(w, "bad gateway", 503)
			return
		}
		w.Write([]byte(diff))
	case r.Method == "GET" && p == pr:
		w.Write([]byte(`{"title":"Add config","state":"open","html_url":"https://github.com/me/app/pull/7","user":{"login":"dev"},"head":{"sha":"abcdef1234567"},"base":{"ref":"main"}}`))
	case strings.HasPrefix(p, "/repos/me/app/contents"):
		name := strings.Trim(strings.TrimPrefix(p, "/repos/me/app/contents"), "/")
		switch name {
		case ".mergecheck.yml":
			h.cfgRefs = append(h.cfgRefs, r.URL.Query().Get("ref"))
			if h.cfgYAML == "" {
				http.NotFound(w, r)
				return
			}
			w.Write([]byte(h.cfgYAML))
		case "":
			var list []map[string]string
			for _, f := range h.rootFiles {
				list = append(list, map[string]string{"name": f})
			}
			json.NewEncoder(w).Encode(list)
		default:
			http.NotFound(w, r)
		}
	case r.Method == "GET" && strings.HasSuffix(p, "/comments"):
		w.Write([]byte(`[]`))
	case r.Method == "POST" && strings.HasSuffix(p, "/comments"):
		h.posted = append(h.posted, string(body))
		h.postAuth = append(h.postAuth, r.Header.Get("Authorization"))
		w.Write([]byte(`{"html_url":"https://github.com/me/app/pull/7#issuecomment-1"}`))
	case r.Method == "POST" && p == pr+"/reviews":
		h.reviews = append(h.reviews, string(body))
		w.Write([]byte(`{"id":123}`))
	case r.Method == "POST" && strings.Contains(p, "/statuses/"):
		h.statuses = append(h.statuses, string(body))
		w.Write([]byte(`{}`))
	case strings.HasPrefix(p, "/gemini/"):
		reply, _ := json.Marshal(map[string]any{"verdict": "BLOCK", "summary": "Hardcoded AWS key.", "comments": []map[string]any{
			{"file": "app/config.py", "line": 2, "severity": "high", "message": "Move the key to an environment variable.", "blocking": true, "confidence": "high", "suggestion": "AWS_KEY = os.getenv(\"AWS_KEY\")"},
			{"file": "not/in/diff.py", "line": 1, "severity": "low", "message": "hallucinated", "blocking": false, "suggestion": "x = 1"}}})
		out, _ := json.Marshal(map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{map[string]string{"text": string(reply)}}}}}})
		w.Write(out)
	default:
		http.NotFound(w, r)
	}
}

func (h *harness) wait(id string) *store.Review {
	h.t.Helper()
	for i := 0; i < 400; i++ {
		if r, _ := h.repo.Get(id); r != nil && (r.Status == "done" || r.Status == "error") {
			return r
		}
		time.Sleep(25 * time.Millisecond)
	}
	r, _ := h.repo.Get(id)
	h.t.Fatalf("review did not finish: %+v", r)
	return nil
}

func (h *harness) waitForGitHub(t *testing.T, comments, statuses int) {
	t.Helper()
<<<<<<< HEAD
	waitForCondition(t, "GitHub effects", 2*time.Second, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		done := len(h.posted) >= comments && len(h.statuses) >= statuses
		return done
	})
}

func waitForCondition(t *testing.T, description string, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if condition() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", description)
		}
		<-ticker.C
	}
=======
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		done := len(h.posted) >= comments && len(h.statuses) >= statuses
		h.mu.Unlock()
		if done {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for GitHub effects: comments=%d statuses=%d", comments, statuses)
>>>>>>> 80bc06d (fix(pipeline): persist skipped results before status update)
}

func (h *harness) submit(inst int64) *store.Review {
	h.t.Helper()
	rv, dup, err := h.p.Submit(context.Background(), "me", "app", 7, "tester", inst)
	if err != nil || dup {
		h.t.Fatalf("submit: %v dup=%v", err, dup)
	}
	return rv
}

func TestEndToEndTokenMode(t *testing.T) {
	h := newHarness(t, config.Config{AllowedRepos: []string{"me/*"}, PublicURL: "http://dash"}, false, nil, true)
	got := h.wait(h.submit(0).ID)
	if got.Status != "done" || got.Verdict != "BLOCK" {
		t.Fatalf("status=%s verdict=%s err=%s stages=%+v", got.Status, got.Verdict, got.Error, got.Stages)
	}
	if len(got.Findings) != 0 || len(got.AIComments) != 1 {
		t.Errorf("placeholder fixture should not be reported; hallucinated comment must be dropped: findings=%+v ai=%+v", got.Findings, got.AIComments)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.posted) != 2 || !strings.Contains(h.posted[0], "[View job progress](http://dash/#"+got.ID+")") ||
		!strings.Contains(h.posted[1], "MergeCheck: BLOCK") || strings.Contains(h.posted[1], "AKIA_TEST_NOT_A_REAL_KEY") {
		t.Errorf("bad PR comment (must be BLOCK and must not leak the key): %v", h.posted)
	}
	if len(h.statuses) != 2 || !strings.Contains(h.statuses[1], `"failure"`) {
		t.Errorf("expected pending then failure status, got %v", h.statuses)
	}
	if len(h.reviews) != 1 {
		t.Fatalf("expected one inline suggestion review, got %v", h.reviews)
	}
	var review github.ReviewRequest
	if err := json.Unmarshal([]byte(h.reviews[0]), &review); err != nil {
		t.Fatal(err)
	}
	if review.CommitID != got.HeadSHA || review.Event != "COMMENT" || len(review.Comments) != 1 {
		t.Fatalf("unexpected inline review: %+v", review)
	}
	inline := review.Comments[0]
	if inline.Path != "app/config.py" || inline.Line != 2 || inline.Side != "RIGHT" ||
		!strings.Contains(inline.Body, "```suggestion\nAWS_KEY = os.getenv(\"AWS_KEY\")\n```") ||
		strings.Contains(inline.Body, "AKIAABCDEFGHIJKLMNOP") {
		t.Errorf("invalid or unsafe inline suggestion: %+v", inline)
	}
	if _, _, err := h.p.Submit(context.Background(), "other", "repo", 1, "t", 0); err != ErrNotAllowed {
		t.Errorf("want ErrNotAllowed, got %v", err)
	}
	if a := h.repo.AuditList(5); len(a) == 0 || a[0].Action != "review.queued" || a[0].Actor != "tester" {
		t.Errorf("submission should be audited: %+v", a)
	}
}

func TestGitHubAppUsesInstallationToken(t *testing.T) {
	// No ALLOWED_REPOS: the app installation itself is the consent to comment.
	h := newHarness(t, config.Config{}, true, nil, false)
	rv := h.submit(0) // installation discovered from the repo
	if rv.InstallationID != 99 {
		t.Fatalf("installation should be looked up from the repo, got %d", rv.InstallationID)
	}
	got := h.wait(rv.ID)
	if got.Status != "done" || got.CommentURL == "" {
		t.Fatalf("%+v", got)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.postAuth) != 2 || h.postAuth[0] != "Bearer ghs_inst" || h.postAuth[1] != "Bearer ghs_inst" {
		t.Errorf("comment must use the installation token, got %v", h.postAuth)
	}
	if h.minted != 1 {
		t.Errorf("token should be minted once and cached, minted %d", h.minted)
	}
}

func TestTransientFailureIsRetried(t *testing.T) {
	h := newHarness(t, config.Config{AllowedRepos: []string{"me/*"}}, false, nil, false)
	h.diff503 = 2
	got := h.wait(h.submit(0).ID)
	if got.Status != "done" || got.Attempts != 3 {
		t.Fatalf("two 503s then success should finish on attempt 3: status=%s attempts=%d err=%s", got.Status, got.Attempts, got.Error)
	}
}

func TestRetriesExhaust(t *testing.T) {
	h := newHarness(t, config.Config{AllowedRepos: []string{"me/*"}}, false, nil, false)
	h.diff503 = 100
	got := h.wait(h.submit(0).ID)
	if got.Status != "error" || got.Attempts != 3 {
		t.Fatalf("should give up after MAX_ATTEMPTS: status=%s attempts=%d", got.Status, got.Attempts)
	}
}

func TestRepoConfigComesFromBaseBranch(t *testing.T) {
	h := newHarness(t, config.Config{AllowedRepos: []string{"me/*"}}, false, nil, false)
	h.cfgYAML = "scan:\n  disable:\n    - aws-access-key\n"
	got := h.wait(h.submit(0).ID)
	if got.Verdict != "APPROVE" || len(got.Findings) != 0 {
		t.Fatalf("disabled rule should not fire: verdict=%s findings=%+v", got.Verdict, got.Findings)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.cfgRefs) == 0 || h.cfgRefs[0] != "main" {
		t.Fatalf("config must be read from the base branch, requested refs: %v", h.cfgRefs)
	}
	if !strings.Contains(got.ConfigSource, ".mergecheck.yml on main") {
		t.Errorf("config source: %q", got.ConfigSource)
	}
}

func TestMonorepoPathsSkipReview(t *testing.T) {
	h := newHarness(t, config.Config{AllowedRepos: []string{"me/*"}}, false, nil, false)
	h.cfgYAML = "paths:\n  - docs/\n"
	got := h.wait(h.submit(0).ID)
	if got.Verdict != "SKIP" || got.Status != "done" {
		t.Fatalf("irrelevant PR should be skipped: %+v", got)
	}
<<<<<<< HEAD
	h.waitForGitHub(t, 2, 2)
=======
	h.waitForGitHub(t, 0, 2)
>>>>>>> 80bc06d (fix(pipeline): persist skipped results before status update)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.posted) != 2 || !strings.Contains(h.posted[0], "MergeCheck review started") ||
		!strings.Contains(h.posted[1], "MergeCheck: SKIP") || len(h.statuses) != 2 || !strings.Contains(h.statuses[1], `"success"`) {
		t.Errorf("skip should replace the progress comment with a result and set success: posted=%v statuses=%v", h.posted, h.statuses)
	}
}

// ---- fake sandbox backend ----

type fakeBackend struct {
	mu      sync.Mutex
	steps   []sandbox.Step
	results map[string]sandbox.Result
	closed  int32
}

func (b *fakeBackend) Name() string               { return "fake" }
func (b *fakeBackend) Ping(context.Context) error { return nil }
func (b *fakeBackend) Open(context.Context, sandbox.Source) (sandbox.Session, error) {
	return &fakeSession{b}, nil
}

type fakeSession struct{ b *fakeBackend }

func (s *fakeSession) Close() { atomic.AddInt32(&s.b.closed, 1) }
func (s *fakeSession) Exec(_ context.Context, st sandbox.Step) (sandbox.Result, error) {
	s.b.mu.Lock()
	defer s.b.mu.Unlock()
	s.b.steps = append(s.b.steps, st)
	return s.b.results[st.Name], nil
}

func TestSandboxScannersAndTests(t *testing.T) {
	fb := &fakeBackend{results: map[string]sandbox.Result{
		"gitleaks": {Stdout: []byte(`[{"RuleID":"aws-access-token","Description":"AWS Access Key","File":"/tmp/work/app/config.py","StartLine":2}]`)},
		"semgrep": {Stdout: []byte(`{"results":[
			{"check_id":"a.b.eval-detected","path":"app/config.py","start":{"line":2},"extra":{"message":"eval","severity":"WARNING"}},
			{"check_id":"a.b.old-issue","path":"app/config.py","start":{"line":1},"extra":{"message":"preexisting","severity":"ERROR"}}]}`)},
		"setup": {},
		"test":  {ExitCode: 1, PeakMemMB: 120, CPUTimeMS: 1500, CPUTracked: true, Duration: 3 * time.Second, Output: "FAIL: test_x"},
	}}
	cfg := config.Config{AllowedRepos: []string{"me/*"}, Scanners: []string{"builtin", "gitleaks", "semgrep"},
		Images: map[string]string{"go": "golang:1.27.1"}, SandboxTimeout: time.Minute, SetupTimeout: time.Minute}
	h := newHarness(t, cfg, false, fb, false)
	h.rootFiles = []string{"go.mod", "main.go"}
	got := h.wait(h.submit(0).ID)

	if got.Verdict != "BLOCK" || got.Metrics.TestsStatus != "failed" || got.Metrics.PeakMemMB != 120 ||
		!got.Metrics.CPUTracked || got.Metrics.CPUTimeMS != 1500 {
		t.Fatalf("%+v", got)
	}
	if strings.Join(got.Metrics.SecurityScans, ", ") != "built-in: completed, gitleaks: completed, semgrep: completed" {
		t.Errorf("security scan statuses = %v", got.Metrics.SecurityScans)
	}
	var sources []string
	for _, f := range got.Findings {
		sources = append(sources, f.Source+":"+f.Rule)
	}
	if len(got.Findings) != 2 {
		t.Fatalf("want gitleaks secret + semgrep eval (builtin duplicate and pre-existing line dropped), got %v", sources)
	}
	for _, f := range got.Findings {
		if f.Severity == "high" && f.Source != "gitleaks" {
			t.Errorf("specialist scanner should win the duplicate: %v", sources)
		}
		if strings.Contains(f.Rule, "old-issue") {
			t.Error("finding on an unchanged line must be dropped")
		}
	}

	byName := map[string]sandbox.Step{}
	for _, s := range fb.steps {
		byName[s.Name] = s
	}
	if s := byName["setup"]; !s.Network || !s.Persist {
		t.Errorf("dependency install needs network and must persist: %+v", s)
	}
	if s := byName["test"]; s.Network || !s.TrackMem || s.Image != "golang:1.27.1" {
		t.Errorf("tests must never get network: %+v", s)
	}
	if byName["gitleaks"].Network || !byName["semgrep"].Network {
		t.Errorf("gitleaks offline, semgrep needs rule download: %+v %+v", byName["gitleaks"], byName["semgrep"])
	}
<<<<<<< HEAD
	waitForCondition(t, "sandbox session close", 2*time.Second, func() bool {
		return atomic.LoadInt32(&fb.closed) != 0
	})
=======
	for i := 0; i < 100 && atomic.LoadInt32(&fb.closed) == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
>>>>>>> 80bc06d (fix(pipeline): persist skipped results before status update)
	if atomic.LoadInt32(&fb.closed) != 1 {
		t.Errorf("session must be closed exactly once, closed %d", fb.closed)
	}
}
