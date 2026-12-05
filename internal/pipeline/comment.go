package pipeline

import (
	"fmt"
	"strings"
	"time"

	"mergecheck/internal/github"
	"mergecheck/internal/store"
)

func fmtMS(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	if d < time.Second {
		return fmt.Sprintf("%dms", ms)
	}
	return d.Round(100 * time.Millisecond).String()
}

func md(s string) string { return strings.NewReplacer("|", "\\|", "\n", " ", "`", "'").Replace(s) }

type LatencySummary struct {
	Samples int
	P95MS   int64
	P99MS   int64
}

func RenderStartedComment(dashboard string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n## ⏳ MergeCheck review started\n\nMergeCheck picked up this pull request and started a review.", github.Marker)
	if dashboard != "" {
		fmt.Fprintf(&b, "\n\n[View job progress](%s)", dashboard)
	}
	b.WriteByte('\n')
	return b.String()
}

// RenderComment builds the Markdown report posted on the pull request.
func RenderComment(r *store.Review, dashboard string, histories ...LatencySummary) string {
	var b strings.Builder
	var history LatencySummary
	if len(histories) > 0 {
		history = histories[0]
	}
	b.WriteString(github.Marker + "\n")
	icon := "🟢"
	if r.Verdict == "BLOCK" {
		icon = "🔴"
	}
	fmt.Fprintf(&b, "## %s MergeCheck: %s\n\n", icon, r.Verdict)
	if r.Summary != "" {
		b.WriteString(r.Summary + "\n\n")
	}
	if len(r.Reasons) > 0 {
		fmt.Fprintf(&b, "**Blocking because:** %s\n\n", strings.Join(r.Reasons, "; "))
	}
	b.WriteString("### Course of action\n")
	for i, action := range courseOfAction(r) {
		fmt.Fprintf(&b, "%d. %s\n", i+1, action)
	}
	b.WriteByte('\n')
	m := r.Metrics
	tests := map[string]string{"passed": "✅ passed", "failed": "❌ failed", "timeout": "⏱️ timed out",
		"error": "⚠️ could not run", "skipped": "⏭️ not run"}[m.TestsStatus]
	if m.TestsStatus == "passed" || m.TestsStatus == "failed" || m.TestsStatus == "timeout" {
		tests += fmt.Sprintf(" in %s (%s)", fmtMS(m.TestMS), m.Language)
	}
	memory, cpu := "not measured", "not measured"
	if m.PeakMemMB > 0 {
		memory = fmt.Sprintf("%.0f MB peak", m.PeakMemMB)
	}
	if m.CPUTracked {
		cpu = fmt.Sprintf("%.2f CPU-s", float64(m.CPUTimeMS)/1000)
	}
	latency := fmt.Sprintf("this review's pipeline time %s", fmtMS(m.TotalMS))
	if history.Samples > 0 {
		latency += fmt.Sprintf("; same-repo history p95 %s, p99 %s (n=%d)", fmtMS(history.P95MS), fmtMS(history.P99MS), history.Samples)
	} else {
		latency += "; same-repo p95/p99 unavailable (no prior completed reviews)"
	}
	high, medium, low := 0, 0, 0
	for _, f := range r.Findings {
		switch f.Severity {
		case "high":
			high++
		case "medium":
			medium++
		case "low":
			low++
		}
	}
	scans := "not run"
	if len(m.SecurityScans) > 0 {
		scans = strings.Join(m.SecurityScans, ", ")
	}
	load := "not run"
	switch m.LoadStatus {
	case "passed":
		load = fmt.Sprintf("passed in %s", fmtMS(m.LoadMS))
		if m.LoadRequests > 0 {
			load += fmt.Sprintf("; %d requests, %d errors, %.1f req/s", m.LoadRequests, m.LoadErrors, m.LoadRPS)
			load += fmt.Sprintf("; latency p50 %s, p95 %s, p99 %s, max %s", fmtMS(m.LoadP50MS), fmtMS(m.LoadP95MS), fmtMS(m.LoadP99MS), fmtMS(m.LoadMaxMS))
		}
	case "failed", "timeout":
		load = m.LoadStatus
	case "skipped":
		load = "skipped (no load_test command defined)"
	}
	b.WriteString("| Check | Result |\n|---|---|\n")
	fmt.Fprintf(&b, "| Review latency | %s |\n", latency)
	fmt.Fprintf(&b, "| Tests (sandboxed, no network) | %s |\n", tests)
	fmt.Fprintf(&b, "| Sandbox test peak memory | %s |\n", memory)
	fmt.Fprintf(&b, "| Sandbox test CPU time | %s |\n", cpu)
	fmt.Fprintf(&b, "| Application load test | %s |\n", load)
	fmt.Fprintf(&b, "| Security scans | %s; %d high, %d medium, %d low finding(s) |\n", scans, high, medium, low)
	fmt.Fprintf(&b, "| Diff | %d files, +%d −%d |\n", m.FilesChanged, m.Additions, m.Deletions)
	fmt.Fprintf(&b, "| Reviewer | %s |\n\n", r.AIModel)

	if len(r.Findings) > 0 {
		b.WriteString("### Static findings\n")
		for i, f := range r.Findings {
			if i == 15 {
				fmt.Fprintf(&b, "- …and %d more on the dashboard\n", len(r.Findings)-15)
				break
			}
			src := ""
			if f.Source != "" && f.Source != "builtin" {
				src = " _(" + f.Source + ")_"
			}
			fmt.Fprintf(&b, "- **%s** `%s:%d` %s%s\n", f.Severity, f.File, f.Line, md(f.Message), src)
		}
		b.WriteString("\n")
	}
	if len(r.AIComments) > 0 {
		b.WriteString("### Reviewer comments\n")
		for _, c := range r.AIComments {
			fmt.Fprintf(&b, "- **%s** `%s:%d` %s\n", c.Severity, c.File, c.Line, md(c.Message))
		}
		b.WriteString("\n")
	}
	short := r.HeadSHA
	if len(short) > 7 {
		short = short[:7]
	}
	if r.Revision > 0 {
		fmt.Fprintf(&b, "<sub>Revision #%d · Commit `%s`, reviewed in %s.", r.Revision, short, fmtMS(m.TotalMS))
	} else {
		fmt.Fprintf(&b, "<sub>Commit `%s`, reviewed in %s.", short, fmtMS(m.TotalMS))
	}
	if dashboard != "" {
		fmt.Fprintf(&b, " [Full report](%s)", dashboard)
	}
	b.WriteString("</sub>\n")
	out := b.String()
	if len(out) > 60000 {
		out = out[:60000] + "\n…(truncated)</sub>"
	}
	return out
}

func courseOfAction(r *store.Review) []string {
	if r.Verdict == "APPROVE" {
		return []string{"No MergeCheck blockers remain. Review the diff and merge if the other required checks are green."}
	}
	if r.Verdict == "SKIP" {
		return []string{"Confirm this PR is intentionally outside the configured review paths; no MergeCheck remediation is needed."}
	}

	actions := make([]string, 0, 8)
	seen := map[string]bool{}
	add := func(action string) {
		if action != "" && !seen[action] {
			seen[action] = true
			actions = append(actions, action)
		}
	}
	if r.Metrics.TestsStatus == "failed" {
		add("Ask the author to fix the failing sandboxed tests, then rerun CI and MergeCheck.")
	}
	if r.Metrics.TestsStatus == "timeout" {
		add("Ask the author to reduce test runtime or adjust the test timeout on the base branch, then rerun MergeCheck.")
	}
	if r.Metrics.LoadStatus == "failed" {
		add("Ask the author to fix the application load-test failure or its threshold checks, then rerun MergeCheck.")
	}
	if r.Metrics.LoadStatus == "timeout" {
		add("Ask the author to improve load-test runtime or raise the load-test timeout on the base branch, then rerun MergeCheck.")
	}
	mediumBlocks := strings.Contains(strings.Join(r.Reasons, " "), "high or medium severity")
	for _, finding := range r.Findings {
		if finding.Severity != "high" && !(mediumBlocks && finding.Severity == "medium") {
			continue
		}
		add(fmt.Sprintf("Request a fix for the blocking %s finding at `%s:%d`: %s", finding.Severity, md(finding.File), finding.Line, md(finding.Message)))
	}
	aiBlockers := 0
	for _, comment := range r.AIComments {
		if !comment.Blocking {
			continue
		}
		aiBlockers++
		if comment.Suggestion != "" {
			add(fmt.Sprintf("Review the inline suggestion at `%s:%d`; apply it or request an equivalent fix, then rerun MergeCheck.", md(comment.File), comment.Line))
		} else {
			add(fmt.Sprintf("Ask the author to resolve the AI-blocking issue at `%s:%d`: %s", md(comment.File), comment.Line, md(comment.Message)))
		}
	}
	if strings.Contains(strings.Join(r.Reasons, " "), "AI reviewer found a defect") && aiBlockers == 0 {
		add("Review the AI-blocking summary above, request the reported correction, then rerun MergeCheck.")
	}
	if len(actions) == 0 {
		add("Resolve the blocking reason above and rerun MergeCheck.")
	}
	if len(actions) > 8 {
		remaining := len(actions) - 7
		actions = append(actions[:7], fmt.Sprintf("Address the remaining %d blocking issue(s) listed above, then rerun MergeCheck.", remaining))
	}
	return actions
}
