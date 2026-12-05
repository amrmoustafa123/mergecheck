package pipeline

import (
	"strings"
	"testing"

	"mergecheck/internal/ai"
	"mergecheck/internal/github"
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
		{"ai can block", nil, "passed", &ai.Result{Verdict: "BLOCK"}, "high", "BLOCK"},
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
		Metrics:  store.Metrics{TestsStatus: "failed", TestMS: 1500, Language: "go", FilesChanged: 2, Additions: 5},
		Findings: []store.Finding{{Severity: "high", File: "a.go", Line: 3, Message: "x | y", Source: "gitleaks"}}}
	out := RenderComment(r, "http://x/#1")
	for _, want := range []string{"<!-- mergecheck -->", "MergeCheck: BLOCK", "`a.go:3`", "x \\| y", "_(gitleaks)_", "abcdef1", "[Full report]"} {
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
