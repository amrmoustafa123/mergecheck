// Package pipeline runs reviews: fetch, scan, sandbox, AI review, report.
// Workers pull from the durable queue in the store, so a crash, restart or
// second instance never loses or duplicates work.
package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"math"
	"mergecheck/internal/ai"
	"mergecheck/internal/config"
	"mergecheck/internal/github"
	"mergecheck/internal/repocfg"
	"mergecheck/internal/sandbox"
	"mergecheck/internal/scan"
	"mergecheck/internal/store"
	"sort"
)

var ErrNotAllowed = errors.New("repository is not in ALLOWED_REPOS")

var stageNames = []string{"Fetch", "Scan", "Sandbox", "Load Test", "AI review", "Report"}

const loadMetricsMarker = "__MC_LOAD__"

type loadMetrics struct {
	OK       bool    `json:"ok"`
	Requests int64   `json:"requests"`
	Errors   int64   `json:"errors"`
	RPS      float64 `json:"rps"`
	P50MS    int64   `json:"p50_ms"`
	P95MS    int64   `json:"p95_ms"`
	P99MS    int64   `json:"p99_ms"`
	MaxMS    int64   `json:"max_ms"`
}

func parseLoadMetrics(output string) (loadMetrics, bool) {
	var last loadMetrics
	found := false
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, loadMetricsMarker) {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, loadMetricsMarker))
		var m loadMetrics
		if json.Unmarshal([]byte(payload), &m) == nil && m.Requests >= 0 && m.Errors >= 0 && m.RPS >= 0 &&
			m.P50MS >= 0 && m.P95MS >= 0 && m.P99MS >= 0 && m.MaxMS >= 0 {
			last, found = m, true
		}
	}
	return last, found
}

func newStages() []store.Stage {
	st := make([]store.Stage, len(stageNames))
	for i, n := range stageNames {
		st[i] = store.Stage{Name: n, Status: "pending"}
	}
	return st
}

type retryableError struct{ error }

func (r retryableError) Unwrap() error { return r.error }
func retryable(err error) error        { return retryableError{err} }
func isRetryable(err error) bool {
	var r retryableError
	var a ai.ErrRetryable
	return errors.As(err, &r) || errors.As(err, &a)
}

type Pipeline struct {
	Cfg  config.Config
	Repo store.Repo
	GH   *github.Client
	App  *github.App     // optional: per-installation tokens
	SB   sandbox.Backend // nil when the sandbox is off
	AI   *ai.Client
	M    *Metrics

	Poll    time.Duration
	Lease   time.Duration
	Backoff func(attempt int) time.Duration
	wg      sync.WaitGroup
}

func New(cfg config.Config, repo store.Repo, gh *github.Client, app *github.App, sb sandbox.Backend, a *ai.Client, m *Metrics) *Pipeline {
	return &Pipeline{Cfg: cfg, Repo: repo, GH: gh, App: app, SB: sb, AI: a, M: m,
		Poll: 500 * time.Millisecond, Lease: 90 * time.Second,
		Backoff: func(n int) time.Duration {
			d := 10 * time.Second << (n - 1)
			if d > 2*time.Minute {
				d = 2 * time.Minute
			}
			return d
		}}
}

// Start launches the workers; they stop when ctx is cancelled.
func (p *Pipeline) Start(ctx context.Context, host string) {
	for i := 0; i < p.Cfg.Workers; i++ {
		id := fmt.Sprintf("%s-%d", host, i)
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			for ctx.Err() == nil {
				rv, err := p.Repo.Claim(id, p.Lease, p.Cfg.MaxAttempts)
				if err != nil {
					slog.Error("claim failed", "err", err)
				}
				if rv == nil {
					select {
					case <-ctx.Done():
						return
					case <-time.After(p.Poll):
					}
					continue
				}
				p.process(ctx, rv, id)
			}
		}()
	}
}

func (p *Pipeline) Wait() { p.wg.Wait() }

func (p *Pipeline) audit(actor, action, target, detail string) {
	_ = p.Repo.Audit(store.AuditEntry{Actor: actor, Action: action, Target: target, Detail: detail})
}

// ClientFor returns a GitHub client for the review: an installation-scoped
// token when the GitHub App covers the repo, otherwise the base client.
func (p *Pipeline) ClientFor(ctx context.Context, installation int64) (*github.Client, string, error) {
	if installation != 0 && p.App != nil {
		tok, err := p.App.InstallationToken(ctx, installation)
		if err != nil {
			return nil, "", err
		}
		return p.GH.WithToken(tok), tok, nil
	}
	return p.GH, p.GH.Token, nil
}

// canComment: an app installation is the owner's consent; in token mode only
// allowlisted repos get comments, so pasting a stranger's PR never posts on it.
func (p *Pipeline) canComment(rv *store.Review, gh *github.Client) bool {
	if !gh.HasToken() {
		return false
	}
	return (rv.InstallationID != 0 && p.App != nil) || p.Cfg.AllowsComment(rv.Owner, rv.Repo)
}

// Submit validates the PR and queues a review. The bool is true when an
// identical review (same commit) is already queued or running.
func (p *Pipeline) Submit(ctx context.Context, owner, repo string, num int, actor string, installation int64) (*store.Review, bool, error) {
	if !p.Cfg.AllowsSubmit(owner, repo) {
		return nil, false, ErrNotAllowed
	}
	if installation == 0 && p.App != nil {
		if id, err := p.App.InstallationForRepo(ctx, owner, repo); err == nil {
			installation = id
		}
	}
	gh, _, err := p.ClientFor(ctx, installation)
	if err != nil {
		return nil, false, err
	}
	pr, err := gh.GetPR(ctx, owner, repo, num)
	if err != nil {
		return nil, false, err
	}
	rv := &store.Review{ID: store.NewID(), Owner: owner, Repo: repo, Number: num, Title: pr.Title, Author: pr.Author,
		HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef, URL: pr.URL, InstallationID: installation, Status: "queued",
		CreatedAt: time.Now().UTC(), Stages: newStages(), Findings: []store.Finding{}, AIComments: []store.AIComment{},
		Metrics: store.Metrics{TestsStatus: "skipped"}}
	ex, dup, err := p.Repo.Insert(rv)
	if err != nil {
		return nil, false, err
	}
	if dup {
		return ex, true, nil
	}
	p.audit(actor, "review.queued", fmt.Sprintf("%s/%s#%d", owner, repo, num), "commit "+short(pr.HeadSHA))
	return rv, false, nil
}

func short(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func (p *Pipeline) historicalLatency(current *store.Review) LatencySummary {
	scope := store.Scope{All: true}
	if current.InstallationID != 0 {
		scope = store.Scope{Installations: []int64{current.InstallationID}}
	}
	return summarizeLatency(current, p.Repo.List(5000, scope))
}

func summarizeLatency(current *store.Review, reviews []*store.Review) LatencySummary {
	var durations []int64
	for _, review := range reviews {
		if review.ID != current.ID && review.Owner == current.Owner && review.Repo == current.Repo &&
			review.Status == "done" && review.Metrics.TotalMS > 0 {
			durations = append(durations, review.Metrics.TotalMS)
		}
	}
	if len(durations) == 0 {
		return LatencySummary{}
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	percentile := func(pct float64) int64 { return durations[int(math.Ceil(pct*float64(len(durations))))-1] }
	return LatencySummary{Samples: len(durations), P95MS: percentile(0.95), P99MS: percentile(0.99)}
}

func (p *Pipeline) process(ctx context.Context, rv *store.Review, worker string) {
	rctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	var lost atomic.Bool
	go func() {
		t := time.NewTicker(p.Lease / 3)
		defer t.Stop()
		for {
			select {
			case <-rctx.Done():
				return
			case <-t.C:
				if err := p.Repo.Heartbeat(rv.ID, worker, p.Lease); errors.Is(err, store.ErrLeaseLost) {
					lost.Store(true)
					cancel()
					return
				}
			}
		}
	}()

	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("internal error: %v", r)
			}
		}()
		err = p.run(rctx, rv)
	}()

	switch {
	case lost.Load():
		slog.Warn("lease lost, abandoning review", "review", rv.ID)
	case ctx.Err() != nil: // shutting down: hand the review straight back
		_ = p.Repo.Release(rv.ID, 0)
	case err == nil:
	case isRetryable(err) && rv.Attempts < p.Cfg.MaxAttempts:
		delay := p.Backoff(rv.Attempts)
		slog.Warn("transient failure, will retry", "review", rv.ID, "attempt", rv.Attempts, "in", delay, "err", err)
		if p.M != nil {
			p.M.Retries.Inc()
		}
		_ = p.Repo.Release(rv.ID, delay)
	default:
		p.fail(rv, err)
	}
}

func (p *Pipeline) fail(rv *store.Review, err error) {
	var final *store.Review
	_ = p.Repo.Update(rv.ID, func(r *store.Review) {
		t := time.Now().UTC()
		r.Status, r.Error, r.FinishedAt = "error", err.Error(), &t
		final = r
	})
	if final != nil && p.M != nil {
		p.M.done(final)
	}
	if gh, _, cerr := p.ClientFor(context.Background(), rv.InstallationID); cerr == nil && p.canComment(rv, gh) {
		_ = gh.SetStatus(context.Background(), rv.Owner, rv.Repo, rv.HeadSHA, "error", "MergeCheck could not finish", p.link(rv.ID))
	}
	slog.Error("review failed", "review", rv.ID, "err", err)
}

func (p *Pipeline) link(id string) string {
	if p.Cfg.PublicURL == "" {
		return ""
	}
	return p.Cfg.PublicURL + "/#" + id
}

type ghLister struct {
	c                *github.Client
	owner, repo, ref string
}

func (l ghLister) ListDir(ctx context.Context, path string) ([]string, error) {
	return l.c.ListDir(ctx, l.owner, l.repo, path, l.ref)
}
func (l ghLister) ReadFile(ctx context.Context, path string) ([]byte, error) {
	return l.c.GetFile(ctx, l.owner, l.repo, path, l.ref)
}

// loadConfig reads .mergecheck.yml from the PR's base branch. A malformed
// file falls back to defaults and is reported; a transient API error is returned for retry.
func (p *Pipeline) loadConfig(ctx context.Context, gh *github.Client, rv *store.Review) (*repocfg.Config, string, error) {
	for _, name := range []string{".mergecheck.yml", ".mergecheck.yaml"} {
		data, err := gh.GetFile(ctx, rv.Owner, rv.Repo, name, rv.BaseRef)
		switch {
		case err == nil:
			c, perr := repocfg.Parse(data)
			if perr != nil {
				return repocfg.Default(), "invalid " + name + ", using defaults: " + perr.Error(), nil
			}
			return c, name + " on " + rv.BaseRef, nil
		case github.IsNotFound(err):
			continue
		case github.Transient(err):
			return nil, "", err
		}
	}
	return repocfg.Default(), "defaults", nil
}

func (p *Pipeline) run(ctx context.Context, rv *store.Review) error {
	id := rv.ID
	start := time.Now()
	started := start.UTC()
	_ = p.Repo.Update(id, func(r *store.Review) { // a retry starts from a clean slate
		r.Status, r.StartedAt, r.FinishedAt, r.Error = "running", &started, nil, ""
		r.Stages, r.Findings, r.AIComments = newStages(), []store.Finding{}, []store.AIComment{}
		r.Metrics, r.LogTail, r.Verdict, r.Summary, r.Reasons, r.CommentURL = store.Metrics{TestsStatus: "skipped"}, "", "", "", nil, ""
	})
	gh, token, err := p.ClientFor(ctx, rv.InstallationID)
	if err != nil {
		return retryable(err)
	}
	canWrite := p.canComment(rv, gh)
	target := p.link(id)
	if canWrite {
		_ = gh.SetStatus(ctx, rv.Owner, rv.Repo, rv.HeadSHA, "pending", "MergeCheck review in progress", target)
		if url, err := gh.UpsertComment(ctx, rv.Owner, rv.Repo, rv.Number, RenderStartedComment(target)); err == nil {
			_ = p.Repo.Update(id, func(r *store.Review) { r.CommentURL = url })
		}
	}

	var fatal error
	step := func(i int, fn func() (string, string)) {
		if fatal != nil {
			return
		}
		_ = p.Repo.Update(id, func(r *store.Review) { r.Stages[i].Status = "running" })
		t := time.Now()
		status, detail := fn()
		d := time.Since(t)
		_ = p.Repo.Update(id, func(r *store.Review) {
			r.Stages[i].Status, r.Stages[i].Detail, r.Stages[i].DurationMS = status, detail, d.Milliseconds()
		})
		if p.M != nil {
			p.M.StageDur.Observe(d.Seconds(), "stage", stageNames[i])
		}
	}

	// One checkout shared by the scanners and the test run, opened on first use.
	var sess sandbox.Session
	var sessErr error
	opened := false
	getSession := func() (sandbox.Session, error) {
		if !opened {
			opened = true
			if p.SB == nil {
				sessErr = errors.New("sandbox disabled")
			} else {
				sess, sessErr = p.SB.Open(ctx, sandbox.Source{Owner: rv.Owner, Repo: rv.Repo, Number: rv.Number, Token: token})
			}
		}
		return sess, sessErr
	}
	defer func() {
		if sess != nil {
			sess.Close()
		}
	}()

	// 1. Fetch the diff and the repo's settings.
	var diff string
	var files []scan.FileDiff
	rcfg := repocfg.Default()
	step(0, func() (string, string) {
		d, err := gh.GetDiff(ctx, rv.Owner, rv.Repo, rv.Number)
		if err != nil {
			if github.Transient(err) {
				fatal = retryable(err)
			} else {
				fatal = err
			}
			return "failed", err.Error()
		}
		diff = d
		var adds, dels int
		files, adds, dels = scan.ParseDiff(d)
		c, src, err := p.loadConfig(ctx, gh, rv)
		if err != nil {
			fatal = retryable(err)
			return "failed", err.Error()
		}
		rcfg = c
		_ = p.Repo.Update(id, func(r *store.Review) {
			r.Metrics.FilesChanged, r.Metrics.Additions, r.Metrics.Deletions = len(files), adds, dels
			r.ConfigSource = src
		})
		return "done", fmt.Sprintf("%d files, +%d −%d; config: %s", len(files), adds, dels, src)
	})
	if fatal != nil {
		return fatal
	}
	var changed []string
	for _, f := range files {
		changed = append(changed, f.Path)
	}
	if !rcfg.Relevant(changed) {
		return p.finishSkipped(ctx, rv, gh, canWrite, start, "No changed file matches the `paths` in .mergecheck.yml, so this PR was not reviewed.")
	}

	// 2. Static analysis: built-in rules, plus gitleaks and Semgrep in the sandbox.
	var findings []store.Finding
	step(1, func() (string, string) {
		keep := func(f store.Finding) bool {
			if rcfg.Ignored(f.File) || rcfg.RuleDisabled(f.Rule) {
				return false
			}
			if i := strings.Index(f.Rule, ":"); i >= 0 && rcfg.RuleDisabled(f.Rule[i+1:]) {
				return false
			}
			return true
		}
		lists := [][]store.Finding{}
		var notes []string
		var scanResults []string
		if p.Cfg.HasScanner("builtin") {
			lists = append(lists, scan.Scan(files))
			scanResults = append(scanResults, "built-in: completed")
		}
		type ext struct {
			name, image, cmd string
			network          bool
			parse            func([]byte) ([]store.Finding, error)
		}
		var exts []ext
		if p.Cfg.HasScanner("gitleaks") {
			exts = append(exts, ext{"gitleaks", p.Cfg.GitleaksImage, firstNonEmpty(p.Cfg.GitleaksCmd, scan.GitleaksCmd), false, scan.ParseGitleaks})
		}
		if p.Cfg.HasScanner("semgrep") {
			exts = append(exts, ext{"semgrep", p.Cfg.SemgrepImage, firstNonEmpty(p.Cfg.SemgrepCmd, scan.SemgrepCmd), true, scan.ParseSemgrep})
		}
		if len(exts) > 0 {
			if p.SB == nil {
				for _, scanner := range exts {
					scanResults = append(scanResults, scanner.name+": skipped (sandbox disabled)")
				}
			} else if s, err := getSession(); err != nil {
				notes = append(notes, "external scanners skipped: "+err.Error())
				for _, scanner := range exts {
					scanResults = append(scanResults, scanner.name+": failed")
				}
			} else {
				for _, e := range exts {
					res, err := s.Exec(ctx, sandbox.Step{Name: e.name, Image: e.image, Script: e.cmd, Network: e.network,
						CaptureStdout: true, MemoryMB: p.Cfg.ScannerMemory, Timeout: 180 * time.Second, Workdir: ""})
					if err != nil || res.TimedOut || (res.ExitCode != 0 && len(res.Stdout) == 0) {
						scanResults = append(scanResults, e.name+": failed")
						why := "failed"
						if err != nil {
							why = err.Error()
						} else if res.TimedOut {
							why = "timed out"
						}
						notes = append(notes, e.name+" "+why)
						continue
					}
					fs, err := e.parse(res.Stdout)
					if err != nil {
						scanResults = append(scanResults, e.name+": failed")
						notes = append(notes, e.name+": "+err.Error())
						continue
					}
					scanResults = append(scanResults, e.name+": completed")
					lists = append(lists, scan.DeclassifySyntheticSecrets(scan.OnChangedLines(fs, files), files))
				}
			}
		}
		for _, f := range scan.Merge(lists...) {
			if keep(f) {
				findings = append(findings, f)
			}
		}
		if len(scanResults) == 0 {
			scanResults = append(scanResults, "none configured")
		}
		_ = p.Repo.Update(id, func(r *store.Review) {
			r.Findings = findings
			r.Metrics.SecurityScans = scanResults
		})
		detail := fmt.Sprintf("%d finding(s)", len(findings))
		if len(notes) > 0 {
			detail += "; " + strings.Join(notes, "; ")
		}
		return "done", detail
	})

	// 3. Run the project's tests.
	testsStatus, testOut := "skipped", ""
	step(2, func() (string, string) {
		setStatus := func(s string) {
			testsStatus = s
			_ = p.Repo.Update(id, func(r *store.Review) { r.Metrics.TestsStatus = s })
		}
		if p.SB == nil {
			return "skipped", "sandbox disabled (SANDBOX=off)"
		}
		proj, reason := p.project(ctx, gh, rv, rcfg)
		if proj == nil {
			return "skipped", reason
		}
		s, err := getSession()
		if err != nil {
			setStatus("error")
			return "failed", "checkout failed: " + err.Error()
		}
		_ = p.Repo.Update(id, func(r *store.Review) { r.Metrics.Language, r.Metrics.TestCommand = proj.Language, proj.Test })
		if proj.Setup != "" {
			res, err := s.Exec(ctx, sandbox.Step{Name: "setup", Image: proj.Image, Script: proj.Setup, Workdir: rcfg.Test.Workdir,
				Env: rcfg.Test.Env, Network: true, Persist: true, Timeout: p.Cfg.SetupTimeout})
			if err != nil || res.ExitCode != 0 || res.TimedOut {
				setStatus("error")
				msg := "dependency install failed"
				if err != nil {
					msg += ": " + err.Error()
				}
				testOut = res.Output
				_ = p.Repo.Update(id, func(r *store.Review) { r.LogTail = tailStr(res.Output, 6000) })
				return "failed", msg
			}
		}
		timeout := p.Cfg.SandboxTimeout
		if rcfg.Test.Timeout > 0 {
			timeout = rcfg.Test.Timeout
		}
		res, err := s.Exec(ctx, sandbox.Step{Name: "test", Image: proj.Image, Script: proj.Test, Workdir: rcfg.Test.Workdir,
			Env: rcfg.Test.Env, TrackMem: true, TrackCPU: true, Timeout: timeout})
		if err != nil {
			setStatus("error")
			return "failed", err.Error()
		}
		testOut = res.Output
		switch {
		case res.TimedOut:
			testsStatus = "timeout"
		case res.ExitCode == 0 || (proj.Language == "python" && res.ExitCode == 5): // pytest: no tests collected
			testsStatus = "passed"
		default:
			testsStatus = "failed"
		}
		_ = p.Repo.Update(id, func(r *store.Review) {
			r.Metrics.TestsStatus, r.Metrics.TestMS, r.Metrics.PeakMemMB = testsStatus, res.Duration.Milliseconds(), res.PeakMemMB
			r.Metrics.CPUTimeMS, r.Metrics.CPUTracked = res.CPUTimeMS, res.CPUTracked
			r.LogTail = tailStr(res.Output, 6000)
		})
		detail := fmt.Sprintf("%s in %s, peak %.0f MB", testsStatus, res.Duration.Round(100*time.Millisecond), res.PeakMemMB)
		if testsStatus == "passed" {
			return "done", detail
		}
		return "failed", detail
	})

	// 4. Load Test
	loadStatus := "skipped"
	step(3, func() (string, string) {
		if rcfg.LoadTest.Command == "" {
			_ = p.Repo.Update(id, func(r *store.Review) { r.Metrics.LoadStatus = "skipped" })
			return "skipped", "no load_test command defined"
		}
		s, err := getSession()
		if err != nil {
			loadStatus = "failed"
			_ = p.Repo.Update(id, func(r *store.Review) { r.Metrics.LoadStatus = loadStatus })
			return "failed", err.Error()
		}
		t := rcfg.LoadTest.Timeout
		if t == 0 {
			t = 5 * time.Minute
		}
		loadImage := rcfg.LoadTest.Image
		if loadImage == "" {
			loadImage = "alpine/curl"
		}
		out, err := s.Exec(ctx, sandbox.Step{Name: "load", Image: loadImage, Script: rcfg.LoadTest.Command, Network: true, Timeout: t})
		if err != nil {
			loadStatus = "failed"
			_ = p.Repo.Update(id, func(r *store.Review) { r.Metrics.LoadStatus = loadStatus })
			return "failed", err.Error()
		}
		if out.TimedOut {
			loadStatus = "timeout"
			_ = p.Repo.Update(id, func(r *store.Review) { r.Metrics.LoadStatus = loadStatus })
			return "failed", "load test timed out"
		}
		metrics, structured := parseLoadMetrics(out.Output)
		_ = p.Repo.Update(id, func(r *store.Review) {
			r.Metrics.LoadMS = out.Duration.Milliseconds()
			if structured {
				r.Metrics.LoadRequests, r.Metrics.LoadErrors, r.Metrics.LoadRPS = metrics.Requests, metrics.Errors, metrics.RPS
				r.Metrics.LoadP50MS, r.Metrics.LoadP95MS, r.Metrics.LoadP99MS, r.Metrics.LoadMaxMS = metrics.P50MS, metrics.P95MS, metrics.P99MS, metrics.MaxMS
			}
		})
		if out.ExitCode != 0 || (structured && !metrics.OK) {
			loadStatus = "failed"
			_ = p.Repo.Update(id, func(r *store.Review) { r.Metrics.LoadStatus = loadStatus })
			return "failed", fmt.Sprintf("exit code %d: %s", out.ExitCode, out.Output)
		}
		loadStatus = "passed"
		_ = p.Repo.Update(id, func(r *store.Review) { r.Metrics.LoadStatus = loadStatus })
		if structured {
			return "done", fmt.Sprintf("passed: %d requests, %d errors, %.1f req/s, p95 %s", metrics.Requests, metrics.Errors, metrics.RPS, fmtMS(metrics.P95MS))
		}
		return "done", "passed (no structured metrics emitted)"
	})

	// 5. AI review (optional).
	var aiRes *ai.Result
	step(4, func() (string, string) {
		if !p.AI.Enabled() {
			return "skipped", "no GEMINI_API_KEY, using rules-only verdict"
		}
		// If the AI review was already successfully completed, skip.
		// Note: The UI can trigger a retry by clearing r.AIModel/r.AIComments.
		if rv.AIModel != "" && rv.AIModel != "rules-only" {
			aiRes = &ai.Result{Verdict: rv.Verdict, Summary: rv.Summary, Comments: rv.AIComments}
			return "done", "already completed"
		}

		res, err := p.AI.Review(ctx, ai.Input{Repo: rv.Owner + "/" + rv.Repo, Number: rv.Number, Title: rv.Title,
			Author: rv.Author, AnnotatedDiff: scan.Annotate(diff, 60_000), Findings: findings,
			TestsStatus: testsStatus, TestOutput: testOut})
		if err != nil {
			// If it's a retryable transient error, return it so the whole pipeline retries.
			if _, ok := err.(ai.ErrRetryable); ok {
				return "failed", err.Error()
			}
			// For permanent errors, return "failed" but don't cause a pipeline retry.
			return "failed", err.Error() + " (falling back to rules-only verdict)"
		}
		aiRes = &res
		return "done", fmt.Sprintf("%s, %d comment(s)", p.AI.Model, len(res.Comments))
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}

	verdict, reasons := Decide(findings, testsStatus, aiRes, rcfg.Scan.FailOn)
	if loadStatus == "failed" || loadStatus == "timeout" {
		verdict = "BLOCK"
		if loadStatus == "timeout" {
			reasons = append(reasons, "load test timed out")
		} else {
			reasons = append(reasons, "load test failed")
		}
	}
	model, summary := "rules-only", ruleSummary(findings, testsStatus)
	var comments []store.AIComment
	if aiRes != nil {
		model, summary = p.AI.Model, aiRes.Summary
		comments = grounded(aiRes.Comments, files)
	}
	_ = p.Repo.Update(id, func(r *store.Review) {
		r.Verdict, r.Reasons, r.Summary, r.AIModel, r.AIComments = verdict, reasons, summary, model, comments
		r.Metrics.TotalMS = time.Since(start).Milliseconds()
	})

	// 5. Report back to GitHub.
	step(5, func() (string, string) {
		switch {
		case !gh.HasToken():
			return "skipped", "no GitHub credentials, results stay on the dashboard"
		case !canWrite:
			return "skipped", "repo not covered by the GitHub App or ALLOWED_REPOS, nothing posted to GitHub"
		}
		cur, _ := p.Repo.Get(id)
		url, err := gh.UpsertComment(ctx, rv.Owner, rv.Repo, rv.Number, RenderComment(cur, target, p.historicalLatency(cur)))
		if err != nil {
			return "failed", err.Error()
		}
		if suggestions := inlineSuggestions(cur, rcfg.Scan.FailOn); len(suggestions) > 0 {
			if err := gh.UpsertReviewComments(ctx, rv.Owner, rv.Repo, rv.Number, github.ReviewRequest{
				CommitID: rv.HeadSHA,
				Event:    "COMMENT",
				Comments: suggestions,
			}); err != nil {
				slog.Warn("could not post inline suggestions", "review", id, "err", err)
			}
		}
		state, desc := "success", "Approved: no blocking issues found"
		if verdict == "BLOCK" {
			state, desc = "failure", "Blocked: "+strings.Join(reasons, ", ")
		}
		_ = p.Repo.Update(id, func(r *store.Review) { r.CommentURL = url })
		if err := gh.SetStatus(ctx, rv.Owner, rv.Repo, rv.HeadSHA, state, desc, target); err != nil {
			return "failed", "comment posted, status failed: " + err.Error()
		}
		return "done", "comment posted and commit status set"
	})

	var final *store.Review
	_ = p.Repo.Update(id, func(r *store.Review) {
		t := time.Now().UTC()
		r.Status, r.FinishedAt, r.Metrics.TotalMS = "done", &t, time.Since(start).Milliseconds()
		final = r
	})
	if final != nil && p.M != nil {
		p.M.done(final)
	}
	slog.Info("review finished", "review", id, "repo", rv.Owner+"/"+rv.Repo, "pr", rv.Number, "verdict", verdict,
		"duration_ms", time.Since(start).Milliseconds(), "attempt", rv.Attempts)
	return nil
}

func (p *Pipeline) finishSkipped(ctx context.Context, rv *store.Review, gh *github.Client, canWrite bool, start time.Time, why string) error {
	if canWrite {
		_ = gh.SetStatus(ctx, rv.Owner, rv.Repo, rv.HeadSHA, "success", "No relevant changes, review skipped", p.link(rv.ID))
	}
	var final *store.Review
	if err := p.Repo.Update(rv.ID, func(r *store.Review) {
		for i := 1; i < len(r.Stages); i++ {
			r.Stages[i].Status, r.Stages[i].Detail = "skipped", "not needed"
		}
		t := time.Now().UTC()
		r.Status, r.Verdict, r.Summary, r.FinishedAt = "done", "SKIP", why, &t
		r.Metrics.TotalMS = time.Since(start).Milliseconds()
		final = r
<<<<<<< HEAD
	if err := p.Repo.Update(rv.ID, func(r *store.Review) {
		for i := 1; i < len(r.Stages); i++ {
			r.Stages[i].Status, r.Stages[i].Detail = "skipped", "not needed"
		}
		t := time.Now().UTC()
		r.Status, r.Verdict, r.Summary, r.FinishedAt = "done", "SKIP", why, &t
		r.Metrics.TotalMS = time.Since(start).Milliseconds()
		final = r
	}); err != nil {
		return err
	}
	if canWrite {
		_ = gh.SetStatus(ctx, rv.Owner, rv.Repo, rv.HeadSHA, "success", "Review skipped: "+why, p.link(rv.ID))
		if final != nil {
			if url, err := gh.UpsertComment(ctx, rv.Owner, rv.Repo, rv.Number, RenderComment(final, p.link(rv.ID))); err == nil {
				_ = p.Repo.Update(rv.ID, func(r *store.Review) { r.CommentURL = url })
			}
		}
	}
	if final != nil && p.M != nil {
		p.M.done(final)
	}
	return nil
}

// project decides what to run: the base branch's explicit command if set,
// otherwise auto-detection from the files at the PR head.
func (p *Pipeline) project(ctx context.Context, gh *github.Client, rv *store.Review, c *repocfg.Config) (*sandbox.Project, string) {
	det, reason := sandbox.Detect(ctx, ghLister{gh, rv.Owner, rv.Repo, rv.HeadSHA}, c.Test.Workdir, p.Cfg.Images)
	if c.Test.Command != "" {
		pr := &sandbox.Project{Language: "custom", Image: c.Test.Image, Setup: c.Test.Setup, Test: c.Test.Command}
		if det != nil {
			pr.Language = det.Language
			if pr.Image == "" {
				pr.Image = det.Image
			}
		}
		if pr.Image == "" {
			return nil, "set test.image in .mergecheck.yml (no language detected to pick one)"
		}
		return pr, ""
	}
	if det == nil {
		return nil, reason
	}
	if c.Test.Image != "" {
		det.Image = c.Test.Image
	}
	if c.Test.Setup != "" {
		det.Setup = c.Test.Setup
	}
	return det, ""
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Decide gates the verdict on hard evidence. The AI can raise a block but can
// never talk the pipeline out of one, so a prompt-injected diff can't approve itself.
func Decide(findings []store.Finding, tests string, res *ai.Result, failOn string) (string, []string) {
	var reasons []string
	n := 0
	for _, f := range findings {
		if f.Severity == "high" || (failOn == "medium" && f.Severity == "medium") {
			n++
		}
	}
	if n > 0 {
		label := "high-severity"
		if failOn == "medium" {
			label = "high or medium severity"
		}
		reasons = append(reasons, fmt.Sprintf("%d %s finding(s)", n, label))
	}
	switch tests {
	case "failed":
		reasons = append(reasons, "tests failed")
	case "timeout":
		reasons = append(reasons, "tests timed out")
	}
	if res != nil && res.Verdict == "BLOCK" {
		highConfidenceBlock := false
		for _, comment := range res.Comments {
			if comment.Blocking && comment.Confidence == "high" {
				highConfidenceBlock = true
				break
			}
		}
		if highConfidenceBlock {
			reasons = append(reasons, "AI reviewer found a defect")
		}
	}
	if len(reasons) > 0 {
		return "BLOCK", reasons
	}
	return "APPROVE", nil
}

func ruleSummary(f []store.Finding, tests string) string {
	t := map[string]string{"passed": "Tests passed.", "failed": "Tests failed.", "timeout": "Tests timed out.",
		"error": "Tests could not run.", "skipped": "Tests were not run."}[tests]
	return fmt.Sprintf("Rules-only review (no AI key): %d static finding(s). %s", len(f), t)
}

// grounded drops AI comments that point at files not in the diff.
func grounded(in []store.AIComment, files []scan.FileDiff) []store.AIComment {
	added := map[string]map[int]string{}
	for _, f := range files {
		added[f.Path] = map[int]string{}
		for _, line := range f.Added {
			added[f.Path][line.Num] = line.Text
		}
	}
	var out []store.AIComment
	for _, c := range in {
		lines, exists := added[c.File]
		if !exists {
			continue
		}
		original, changed := lines[c.Line]
		if !changed {
			c.Suggestion = ""
		} else {
			c.Suggestion = safeSuggestion(c.File, c.Line, original, c.Suggestion)
		}
		out = append(out, c)
	}
	return out
}

func safeSuggestion(path string, line int, original, suggestion string) string {
	if strings.TrimSpace(suggestion) == "" || len(suggestion) > 2000 ||
		strings.ContainsAny(suggestion, "\r\n") || strings.Contains(suggestion, "```") ||
		strings.TrimSpace(suggestion) == strings.TrimSpace(original) {
		return ""
	}
	findings := scan.Scan([]scan.FileDiff{{Path: path, Added: []scan.AddedLine{{Num: line, Text: suggestion}}}})
	for _, finding := range findings {
		if finding.Severity == "high" {
			return ""
		}
	}
	return strings.TrimRight(suggestion, " \t")
}

func inlineSuggestions(review *store.Review, failOn string) []github.InlineComment {
	if review == nil || review.Verdict != "BLOCK" {
		return nil
	}
	var comments []github.InlineComment
	seen := map[string]bool{}
	for _, comment := range review.AIComments {
		blockingSeverity := comment.Severity == "high" || (failOn == "medium" && comment.Severity == "medium")
		if (!comment.Blocking && !blockingSeverity) || comment.Suggestion == "" {
			continue
		}
		key := fmt.Sprintf("%s:%d", comment.File, comment.Line)
		if seen[key] {
			continue
		}
		seen[key] = true
		pathHash := sha256.Sum256([]byte(comment.File))
		marker := fmt.Sprintf("<!-- mergecheck-suggestion:%s:%x:%d -->", review.HeadSHA, pathHash, comment.Line)
		body := fmt.Sprintf("Potential fix for this blocking issue:\n\n```suggestion\n%s\n```\n\n%s", comment.Suggestion, marker)
		comments = append(comments, github.InlineComment{Path: comment.File, Line: comment.Line, Side: "RIGHT", Body: body, Marker: "<!-- mergecheck-suggestion:"})
	}
	return comments
}

func tailStr(s string, n int) string {
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}
