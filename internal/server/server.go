// Package server exposes the dashboard, the JSON API, auth, the GitHub
// webhook, health checks and Prometheus metrics.
package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mergecheck/internal/ai"
	"mergecheck/internal/config"
	"mergecheck/internal/eval"
	"mergecheck/internal/github"
	"mergecheck/internal/insights"
	"mergecheck/internal/metrics"
	"mergecheck/internal/pipeline"
	"mergecheck/internal/scan"
	"mergecheck/internal/store"
)

//go:embed web/index.html
var indexHTML []byte

//go:embed web/chart.umd.min.js
var chartJS []byte

type Server struct {
	cfg   config.Config
	repo  store.Repo
	p     *pipeline.Pipeline
	reg   *metrics.Registry
	hooks *metrics.Counter
	httpc *http.Client
}

func New(cfg config.Config, repo store.Repo, p *pipeline.Pipeline, reg *metrics.Registry) http.Handler {
	s := &Server{cfg: cfg, repo: repo, p: p, reg: reg, httpc: &http.Client{Timeout: 20 * time.Second}}
	s.hooks = reg.Counter("mergecheck_webhooks_total", "Webhook deliveries by event and result.")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.index)
	mux.HandleFunc("GET /assets/chart.umd.min.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(chartJS)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /healthz/json", s.healthJSON)
	mux.HandleFunc("GET /version", s.version)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("GET /metrics", s.metrics)
	mux.HandleFunc("GET /auth/login", s.login)
	mux.HandleFunc("GET /auth/callback", s.callback)
	mux.HandleFunc("POST /auth/logout", s.logout)
	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("GET /api/reviews", s.guard(s.list))
	mux.HandleFunc("GET /api/reviews/{id}", s.guard(s.get))
	mux.HandleFunc("GET /api/stats", s.guard(s.stats))
	mux.HandleFunc("GET /api/insights", s.guard(s.insights))
	mux.HandleFunc("GET /api/public/insights", s.publicInsights)
	mux.HandleFunc("GET /api/audit", s.guard(s.auditLog))
	mux.HandleFunc("POST /api/reviews", s.guard(s.submit))
	mux.HandleFunc("POST /api/reviews/{id}/retry-ai", s.guard(s.retryAI))
	mux.HandleFunc("POST /webhook/github", s.webhook)
	return secure(logging(mux))
}

func (s *Server) index(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(indexHTML)
}

func (s *Server) version(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"built_at": s.cfg.BuildTime,
		"commit":   s.cfg.GitCommit,
	})
}

func (s *Server) ready(w http.ResponseWriter, _ *http.Request) {
	if err := s.repo.Ping(); err != nil {
		writeJSON(w, 503, map[string]string{"error": "database unavailable"})
		return
	}
	_, _ = w.Write([]byte("ready"))
}

// metrics is off unless METRICS_TOKEN is set, so a fresh deployment never
// exposes internals by accident.
func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	tok := s.cfg.MetricsToken
	if tok == "" {
		http.NotFound(w, r)
		return
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(got), []byte(tok)) != 1 {
		http.Error(w, "unauthorized", 401)
		return
	}
	s.reg.Handler().ServeHTTP(w, r)
}

type handler func(w http.ResponseWriter, r *http.Request, sess Session)

// guard requires a session (always present when AUTH_MODE=none).
func (s *Server) guard(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, ok := s.session(r)
		if !ok {
			writeJSON(w, 401, map[string]string{"error": "sign in required"})
			return
		}
		h(w, r, sess)
	}
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.session(r)
	writeJSON(w, 200, map[string]any{"authenticated": ok, "login": sess.Login, "admin": sess.Admin,
		"auth_mode": s.cfg.AuthMode, "installations": len(sess.Installations)})
}

func (s *Server) list(w http.ResponseWriter, r *http.Request, sess Session) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 5000 {
		limit = 5000
	}
	writeJSON(w, 200, map[string]any{"reviews": s.repo.List(limit, scopeOf(sess))})
}

func (s *Server) get(w http.ResponseWriter, r *http.Request, sess Session) {
	rv, ok := s.repo.Get(r.PathValue("id"))
	if !ok || !scopeOf(sess).Allows(rv) { // 404, not 403: don't reveal other tenants' ids
		writeJSON(w, 404, map[string]string{"error": "review not found"})
		return
	}
	writeJSON(w, 200, rv)
}

func (s *Server) stats(w http.ResponseWriter, _ *http.Request, sess Session) {
	writeJSON(w, 200, s.repo.Stats(scopeOf(sess)))
}

var repoFilterPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func (s *Server) insights(w http.ResponseWriter, r *http.Request, sess Session) {
	days := insights.DefaultWindowDays
	if raw := r.URL.Query().Get("days"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > insights.MaxWindowDays {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "days must be between 1 and 365"})
			return
		}
		days = n
	}
	repoFilter := r.URL.Query().Get("repo")
	if repoFilter != "" && !repoFilterPattern.MatchString(repoFilter) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "repo must be in owner/repository format"})
		return
	}
	report, err := eval.PublishedBenchmark()
	if err != nil {
		slog.Error("load published evaluation benchmark", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "benchmark report unavailable"})
		return
	}
	reviews := s.repo.List(5000, scopeOf(sess))
	writeJSON(w, http.StatusOK, map[string]any{
		"review":    insights.Build(reviews, days, repoFilter, time.Now()),
		"benchmark": report,
	})
}

func (s *Server) publicInsights(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.PublicAnalytics {
		http.NotFound(w, r)
		return
	}
	report, err := eval.PublishedBenchmark()
	if err != nil {
		slog.Error("load published evaluation benchmark", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "benchmark report unavailable"})
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, insights.BuildPublic(s.repo.List(5000, store.Scope{All: true}), report, time.Now()))
}

func (s *Server) auditLog(w http.ResponseWriter, _ *http.Request, sess Session) {
	if !sess.Admin {
		writeJSON(w, 403, map[string]string{"error": "admins only"})
		return
	}
	writeJSON(w, 200, map[string]any{"entries": s.repo.AuditList(200)})
}

func (s *Server) retryAI(w http.ResponseWriter, r *http.Request, sess Session) {
	rv, ok := s.repo.Get(r.PathValue("id"))
	if !ok || !scopeOf(sess).Allows(rv) {
		writeJSON(w, 404, map[string]string{"error": "review not found"})
		return
	}
	_ = s.repo.Update(rv.ID, func(r *store.Review) {
		r.Status, r.AIModel, r.AIComments = "queued", "", nil
	})
	writeJSON(w, 200, map[string]string{"status": "queued"})
}

func (s *Server) submit(w http.ResponseWriter, r *http.Request, sess Session) {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeJSON(w, 415, map[string]string{"error": "Content-Type must be application/json"}) // blocks cross-site form posts
		return
	}
	var in struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		writeJSON(w, 400, map[string]string{"error": "send JSON like {\"url\": \"https://github.com/owner/repo/pull/1\"}"})
		return
	}
	owner, repo, num, err := github.ParsePRURL(in.URL)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	var installation int64
	if s.cfg.AuthMode == "github" && !sess.Admin {
		// members may only review repos covered by one of their own installations
		id := int64(0)
		if s.p.App != nil {
			id, _ = s.p.App.InstallationForRepo(r.Context(), owner, repo)
		}
		allowed := false
		for _, i := range sess.Installations {
			allowed = allowed || (id != 0 && i == id)
		}
		if !allowed {
			writeJSON(w, 403, map[string]string{"error": "that repository is not covered by an installation you belong to"})
			return
		}
		installation = id
	}
	s.enqueue(w, r, owner, repo, num, sess.Login, installation)
}

func (s *Server) enqueue(w http.ResponseWriter, r *http.Request, owner, repo string, num int, actor string, installation int64) {
	rv, dup, err := s.p.Submit(r.Context(), owner, repo, num, actor, installation)
	switch {
	case errors.Is(err, pipeline.ErrNotAllowed):
		writeJSON(w, 403, map[string]string{"error": err.Error()})
	case err != nil:
		writeJSON(w, 502, map[string]string{"error": "could not load that pull request: " + err.Error()})
	default:
		writeJSON(w, 202, map[string]any{"review": rv, "duplicate": dup})
	}
}

// VerifySignature checks GitHub's X-Hub-Signature-256 header.
func VerifySignature(secret string, body []byte, header string) bool {
	if secret == "" || !strings.HasPrefix(header, "sha256=") {
		return false
	}
	got, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	event := r.Header.Get("X-GitHub-Event")
	reply := func(code int, result string, v any) {
		s.hooks.Inc("event", event, "result", result)
		writeJSON(w, code, v)
	}
	if s.cfg.WebhookSecret == "" {
		reply(503, "disabled", map[string]string{"error": "webhook disabled: set WEBHOOK_SECRET"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || !VerifySignature(s.cfg.WebhookSecret, body, r.Header.Get("X-Hub-Signature-256")) {
		reply(401, "bad_signature", map[string]string{"error": "bad signature"})
		return
	}
	// GitHub redelivers on timeouts and on manual request; process each delivery once.
	if id := r.Header.Get("X-GitHub-Delivery"); id != "" {
		if seen, err := s.repo.SeenDelivery(id); err == nil && seen {
			reply(200, "duplicate", map[string]string{"ignored": "duplicate delivery"})
			return
		}
	}
	var ev struct {
		Action       string `json:"action"`
		Number       int    `json:"number"`
		Installation struct {
			ID      int64 `json:"id"`
			Account struct {
				Login string `json:"login"`
			} `json:"account"`
		} `json:"installation"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
		PullRequest struct {
			Draft bool   `json:"draft"`
			Body  string `json:"body"`
			Title string `json:"title"`
		} `json:"pull_request"`
	}
	if json.Unmarshal(body, &ev) != nil {
		reply(400, "bad_payload", map[string]string{"error": "bad payload"})
		return
	}
	switch event {
	case "ping":
		reply(200, "ok", map[string]string{"ok": "pong"})
	case "installation", "installation_repositories":
		_ = s.repo.Audit(store.AuditEntry{Actor: "github-webhook", Action: "app." + event + "." + ev.Action,
			Target: ev.Installation.Account.Login, Detail: "installation " + strconv.FormatInt(ev.Installation.ID, 10)})
		reply(200, "ok", map[string]string{"recorded": event})
	case "pull_request":
		switch ev.Action {
		case "opened", "synchronize", "reopened", "ready_for_review":
		default:
			reply(200, "ignored", map[string]string{"ignored": "action " + ev.Action})
			return
		}
		if ev.PullRequest.Draft {
			reply(200, "ignored", map[string]string{"ignored": "draft pull request"})
			return
		}
		owner, repo, ok := strings.Cut(ev.Repository.FullName, "/")
		if !ok {
			reply(400, "bad_payload", map[string]string{"error": "bad repository"})
			return
		}
		if ev.Action == "opened" && ev.PullRequest.Body == "" && s.p.AI.Enabled() {
			go s.autoDescribe(owner, repo, ev.Number, ev.PullRequest.Title, ev.Installation.ID)
		}
		rv, dup, err := s.p.Submit(r.Context(), owner, repo, ev.Number, "github-webhook", ev.Installation.ID)
		switch {
		case errors.Is(err, pipeline.ErrNotAllowed):
			reply(403, "not_allowed", map[string]string{"error": err.Error()})
		case err != nil:
			reply(502, "error", map[string]string{"error": err.Error()})
		default:
			reply(202, "queued", map[string]any{"review": rv.ID, "duplicate": dup})
		}
	default:
		reply(200, "ignored", map[string]string{"ignored": "event not handled"})
	}
}

func (s *Server) autoDescribe(owner, repo string, num int, title string, instID int64) {
	ctx := context.Background()
	gh, _, err := s.p.ClientFor(ctx, instID)
	if err != nil {
		return
	}
	diff, err := gh.GetDiff(ctx, owner, repo, num)
	if err != nil {
		return
	}
	// Use the AI client to generate a summary
	// Note: We are using a simplified prompt for the description.
	res, err := s.p.AI.Review(ctx, ai.Input{
		Repo:          owner + "/" + repo,
		Title:         title,
		AnnotatedDiff: scan.Annotate(diff, 30_000),
	})
	if err != nil {
		return
	}

	// Prepend a marker and the summary
	body := fmt.Sprintf("%s\n\n## Summary\n%s", github.Marker, res.Summary)
	_ = gh.UpdatePRBody(ctx, owner, repo, num, body)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; "+
			"font-src https://fonts.gstatic.com; script-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(c int) { w.code = c; w.ResponseWriter.WriteHeader(c) }

func logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: 200}
		next.ServeHTTP(sw, r)
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || (r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/")) {
			return
		}
		slog.Info("http", "method", r.Method, "path", r.URL.Path, "status", sw.code, "ms", time.Since(start).Milliseconds())
	})
}

func (s *Server) healthJSON(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"backend": s.cfg.Backend,
		"workers": s.cfg.Workers,
	})
}
