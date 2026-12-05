package pipeline

import (
	"fmt"
	"strings"
	"testing"

	"mergecheck/internal/ai"
	"mergecheck/internal/github"
	"mergecheck/internal/scan"
	"mergecheck/internal/store"
)

func TestDecide(t *testing.T) {
	high := []store.Finding{{Severity: "high"}}
	med := []store.Finding{{Severity: "medium"}}
	cases := []struct {
		name     string
		findings []store.Finding
		tests    string
		ai       *ai.Result
		failOn   string
		want     string
	}{
		{"clean", nil, "passed", nil, "high", "APPROVE"},
		{"skipped tests are not a block", nil, "skipped", nil, "high", "APPROVE"},
		{"failing tests", nil, "failed", nil, "high", "BLOCK"},
		{"timeout", nil, "timeout", nil, "high", "BLOCK"},
		{"high finding", high, "passed", nil, "high", "BLOCK"},
		{"medium passes by default", med, "passed", nil, "high", "APPROVE"},
		{"medium blocks when configured", med, "passed", nil, "medium", "BLOCK"},
		{"ai can block", nil, "passed", &ai.Result{Verdict: "BLOCK", Comments: []store.AIComment{{Blocking: true, Confidence: "high"}}}, "high", "BLOCK"},
		{"ai cannot override evidence", high, "failed", &ai.Result{Verdict: "APPROVE"}, "high", "BLOCK"},
	}
	for _, c := range cases {
		if got, _ := Decide(c.findings, c.tests, c.ai, c.failOn); got != c.want {
			t.Errorf("%s: got %s want %s", c.name, got, c.want)
		}
	}
}

func TestRenderComment(t *testing.T) {
	r := &store.Review{Verdict: "BLOCK", Summary: "Bad.", Reasons: []string{"tests failed"}, HeadSHA: "abcdef123456", AIModel: "rules-only",
		Metrics: store.Metrics{TotalMS: 3000, TestsStatus: "failed", TestMS: 1500, PeakMemMB: 120, CPUTimeMS: 750, CPUTracked: true,
			LoadStatus: "passed", LoadMS: 4200, LoadRequests: 1000, LoadErrors: 2, LoadRPS: 238.1, LoadP50MS: 80, LoadP95MS: 240, LoadP99MS: 310, LoadMaxMS: 420,
			Language: "go", FilesChanged: 2, Additions: 5, SecurityScans: []string{"built-in: completed", "gitleaks: completed"}},
		Findings: []store.Finding{{Severity: "high", File: "a.go", Line: 3, Message: "x | y", Source: "gitleaks"}, {Severity: "medium"}}}
	out := RenderComment(r, "http://x/#1", LatencySummary{Samples: 100, P95MS: 2500, P99MS: 4000})
	for _, want := range []string{"<!-- mergecheck -->", "MergeCheck: BLOCK", "### Course of action", "1. Ask the author to fix the failing sandboxed tests", "2. Request a fix for the blocking high finding at `a.go:3`", "`a.go:3`", "x \\| y", "_(gitleaks)_", "abcdef1", "[Full report]",
		"same-repo history p95 2.5s, p99 4s (n=100)", "120 MB peak", "0.75 CPU-s", "1000 requests, 2 errors, 238.1 req/s", "p50 80ms, p95 240ms, p99 310ms", "1 high, 1 medium, 0 low"} {
		if !strings.Contains(out, want) {
			t.Errorf("comment missing %q:\n%s", want, out)
		}
	}
}

func TestRenderStartedCommentIncludesReviewJobLink(t *testing.T) {
	out := RenderStartedComment("https://mergecheck.example/#review-123")
	for _, want := range []string{github.Marker, "review started", "[View job progress](https://mergecheck.example/#review-123)"} {
		if !strings.Contains(out, want) {
			t.Errorf("started comment missing %q:\n%s", want, out)
		}
	}
}

func TestParseLoadMetrics(t *testing.T) {
	m, ok := parseLoadMetrics("benchmark starting\n__MC_LOAD__{" + `"ok":true,"requests":1000,"errors":2,"rps":125.5,"p50_ms":80,"p95_ms":240,"p99_ms":310,"max_ms":420` + "}\n")
	if !ok || m.Requests != 1000 || m.Errors != 2 || m.RPS != 125.5 || m.P95MS != 240 || m.P99MS != 310 {
		t.Fatalf("unexpected load metrics: %+v, ok=%v", m, ok)
	}
	if _, ok := parseLoadMetrics("__MC_LOAD__not-json"); ok {
		t.Fatal("malformed load metrics should be rejected")
	}
}

func TestCourseOfActionListsOnlyMergeBlockers(t *testing.T) {
	r := &store.Review{
		Verdict: "BLOCK",
		Reasons: []string{"tests failed", "1 high-severity finding(s)", "AI reviewer found a defect"},
		Metrics: store.Metrics{TestsStatus: "failed"},
		Findings: []store.Finding{
			{Severity: "high", File: "auth.go", Line: 12, Message: "Hardcoded credential"},
			{Severity: "low", File: "auth.go", Line: 20, Message: "Style issue"},
		},
		AIComments: []store.AIComment{
			{File: "auth.go", Line: 12, Severity: "high", Message: "Use an environment variable", Blocking: true, Suggestion: `token := os.Getenv("TOKEN")`},
			{File: "auth.go", Line: 25, Severity: "low", Message: "Optional cleanup"},
		},
	}
	actions := courseOfAction(r)
	if len(actions) != 3 || !strings.Contains(actions[0], "failing sandboxed tests") ||
		!strings.Contains(actions[1], "auth.go:12") || !strings.Contains(actions[2], "inline suggestion") {
		t.Fatalf("unexpected blocking actions: %v", actions)
	}
}

func TestCourseOfActionForApprovedReview(t *testing.T) {
	actions := courseOfAction(&store.Review{Verdict: "APPROVE"})
	if len(actions) != 1 || !strings.Contains(actions[0], "No MergeCheck blockers remain") {
		t.Fatalf("unexpected approved actions: %v", actions)
	}
}

func TestCourseOfActionHonorsMediumFindingPolicy(t *testing.T) {
	review := &store.Review{Verdict: "BLOCK", Reasons: []string{"1 high-severity finding(s)"},
		Findings: []store.Finding{{Severity: "medium", File: "a.go", Line: 4, Message: "Medium issue"}}}
	if got := strings.Join(courseOfAction(review), "\n"); strings.Contains(got, "a.go:4") {
		t.Fatalf("medium finding should not block with high-only policy: %s", got)
	}
	review.Reasons = []string{"1 high or medium severity finding(s)"}
	if got := strings.Join(courseOfAction(review), "\n"); !strings.Contains(got, "a.go:4") {
		t.Fatalf("medium finding should be actionable with medium policy: %s", got)
	}
}

func TestSummarizeLatencyUsesCompletedReviewsFromSameRepository(t *testing.T) {
	current := &store.Review{ID: "current", Owner: "acme", Repo: "api"}
	history := make([]*store.Review, 0, 103)
	for duration := int64(1); duration <= 100; duration++ {
		history = append(history, &store.Review{ID: fmt.Sprint(duration), Owner: "acme", Repo: "api", Status: "done",
			Metrics: store.Metrics{TotalMS: duration}})
	}
	history = append(history,
		&store.Review{ID: "current", Owner: "acme", Repo: "api", Status: "done", Metrics: store.Metrics{TotalMS: 1000}},
		&store.Review{ID: "other-repo", Owner: "acme", Repo: "web", Status: "done", Metrics: store.Metrics{TotalMS: 2000}},
		&store.Review{ID: "active", Owner: "acme", Repo: "api", Status: "running", Metrics: store.Metrics{TotalMS: 3000}})
	got := summarizeLatency(current, history)
	if got.Samples != 100 || got.P95MS != 95 || got.P99MS != 99 {
		t.Fatalf("latency summary = %+v", got)
	}
}

func TestGroundedSuggestionsRequireAddedSafeSingleLine(t *testing.T) {
	files := []scan.FileDiff{{Path: "a.go", Added: []scan.AddedLine{
		{Num: 3, Text: "return nil"},
		{Num: 4, Text: `token := os.Getenv("TOKEN")`},
		{Num: 6, Text: "value := 1"},
	}}}
	comments := []store.AIComment{
		{File: "a.go", Line: 3, Severity: "high", Suggestion: "return result"},
		{File: "a.go", Line: 4, Severity: "high", Suggestion: `token := "ghp_` + `abcdefghijklmnopqrstuvwxyz0123456789"`},
		{File: "a.go", Line: 6, Severity: "high", Suggestion: "value := 2\nreturn value"},
		{File: "a.go", Line: 5, Severity: "high", Suggestion: "return false"},
		{File: "other.go", Line: 3, Severity: "high", Suggestion: "return nil"},
	}
	got := grounded(comments, files)
	if len(got) != 4 {
		t.Fatalf("expected comments from changed files only, got %+v", got)
	}
	if got[0].Suggestion != "return result" || got[1].Suggestion != "" || got[2].Suggestion != "" || got[3].Suggestion != "" {
		t.Fatalf("suggestions were not safely grounded: %+v", got)
	}
}

func TestInlineSuggestionsOnlyForBlockingFindings(t *testing.T) {
	review := &store.Review{Verdict: "BLOCK", AIComments: []store.AIComment{
		{File: "a.go", Line: 3, Severity: "high", Suggestion: "return result"},
		{File: "a.go", Line: 4, Severity: "medium", Suggestion: "return safe"},
		{File: "a.go", Line: 5, Severity: "low", Blocking: true, Suggestion: "return safe"},
	}}
	if got := inlineSuggestions(review, "high"); len(got) != 2 || got[0].Line != 3 || got[1].Line != 5 {
		t.Fatalf("high-only mode should post only high suggestions: %+v", got)
	}
	if got := inlineSuggestions(review, "medium"); len(got) != 3 || got[1].Line != 4 || got[2].Line != 5 {
		t.Fatalf("medium mode should include medium blockers: %+v", got)
	}
	review.Verdict = "APPROVE"
	if got := inlineSuggestions(review, "medium"); len(got) != 0 {
		t.Fatalf("approved reviews must not post suggestions: %+v", got)
	}
}
