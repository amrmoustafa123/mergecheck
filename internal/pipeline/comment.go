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
func RenderComment(r *store.Review, dashboard string) string {
	var b strings.Builder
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
	m := r.Metrics
	tests := map[string]string{"passed": "✅ passed", "failed": "❌ failed", "timeout": "⏱️ timed out",
		"error": "⚠️ could not run", "skipped": "⏭️ not run"}[m.TestsStatus]
	if m.TestsStatus == "passed" || m.TestsStatus == "failed" || m.TestsStatus == "timeout" {
		tests += fmt.Sprintf(" in %s, peak memory %.0f MB (%s)", fmtMS(m.TestMS), m.PeakMemMB, m.Language)
	}
	high, other := 0, 0
	for _, f := range r.Findings {
		if f.Severity == "high" {
			high++
		} else {
			other++
		}
	}
	b.WriteString("| Check | Result |\n|---|---|\n")
	fmt.Fprintf(&b, "| Tests (sandboxed, no network) | %s |\n", tests)
	fmt.Fprintf(&b, "| Static scan | %d high, %d other |\n", high, other)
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
	fmt.Fprintf(&b, "<sub>Commit `%s`, reviewed in %s.", short, fmtMS(m.TotalMS))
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
