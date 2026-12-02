// Package eval measures how good MergeCheck's verdicts are against a labelled
// corpus of pull-request diffs: precision, recall, F1 and false-positive rate.
package eval

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"mergecheck/internal/ai"
	"mergecheck/internal/pipeline"
	"mergecheck/internal/scan"
	"mergecheck/internal/store"
)

type File struct {
	Path  string   `json:"path"`
	Lines []string `json:"lines"`
}

// Case is one labelled change. ShouldBlock is the ground truth: would a careful
// reviewer refuse to merge it? Needs says what it takes to catch it ("rules" or "ai").
type Case struct {
	ID          string `json:"id"`
	Category    string `json:"category"`
	Desc        string `json:"desc"`
	ShouldBlock bool   `json:"should_block"`
	Needs       string `json:"needs,omitempty"`
	Split       string `json:"split"` // dev | holdout
	Files       []File `json:"files,omitempty"`
	Diff        string `json:"diff,omitempty"` // raw unified diff, instead of Files
}

// DiffText renders the case as a unified diff where every line is added.
func (c Case) DiffText() string {
	if c.Diff != "" {
		return c.Diff
	}
	var b strings.Builder
	for _, f := range c.Files {
		fmt.Fprintf(&b, "diff --git a/%[1]s b/%[1]s\n--- /dev/null\n+++ b/%[1]s\n@@ -0,0 +1,%[2]d @@\n", f.Path, len(f.Lines))
		for _, l := range f.Lines {
			b.WriteString("+" + l + "\n")
		}
	}
	return b.String()
}

// Policy is one way of turning evidence into a verdict.
type Policy struct {
	Name   string
	FailOn string // "high" or "medium"
	Rules  bool   // use the static scanner's findings
	UseAI  bool
}

type Reviewer func(ctx context.Context, c Case, annotated string, findings []store.Finding) (*ai.Result, error)

type Outcome struct {
	Case     Case
	Blocked  bool
	Reasons  []string
	Findings []store.Finding
	Err      error
}

func Run(ctx context.Context, cases []Case, pol Policy, rev Reviewer) []Outcome {
	var out []Outcome
	for _, c := range cases {
		text := c.DiffText()
		files, _, _ := scan.ParseDiff(text)
		var findings []store.Finding
		if pol.Rules {
			findings = scan.Scan(files)
		}
		o := Outcome{Case: c, Findings: findings}
		var res *ai.Result
		if pol.UseAI && rev != nil {
			r, err := rev(ctx, c, scan.Annotate(text, 60_000), findings)
			if err != nil {
				o.Err = err
			}
			res = r
		}
		verdict, reasons := pipeline.Decide(findings, "skipped", res, pol.FailOn)
		if !pol.Rules && res != nil { // AI-only: ignore the scanner entirely
			verdict, reasons = "APPROVE", nil
			if res.Verdict == "BLOCK" {
				verdict, reasons = "BLOCK", []string{"AI reviewer found a defect"}
			}
		}
		o.Blocked, o.Reasons = verdict == "BLOCK", reasons
		out = append(out, o)
	}
	return out
}

type CatStat struct{ Caught, Total int }

type Summary struct {
	TP, FP, FN, TN             int
	Precision, Recall, F1, FPR float64
	ByCategory                 map[string]CatStat
	Missed, FalseAlarms        []string
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

func Summarize(outs []Outcome) Summary {
	s := Summary{ByCategory: map[string]CatStat{}}
	for _, o := range outs {
		switch {
		case o.Case.ShouldBlock && o.Blocked:
			s.TP++
		case o.Case.ShouldBlock && !o.Blocked:
			s.FN++
			s.Missed = append(s.Missed, o.Case.ID)
		case !o.Case.ShouldBlock && o.Blocked:
			s.FP++
			s.FalseAlarms = append(s.FalseAlarms, o.Case.ID)
		default:
			s.TN++
		}
		if o.Case.ShouldBlock {
			c := s.ByCategory[o.Case.Category]
			c.Total++
			if o.Blocked {
				c.Caught++
			}
			s.ByCategory[o.Case.Category] = c
		}
	}
	s.Precision, s.Recall = ratio(s.TP, s.TP+s.FP), ratio(s.TP, s.TP+s.FN)
	if s.Precision+s.Recall > 0 {
		s.F1 = 2 * s.Precision * s.Recall / (s.Precision + s.Recall)
	}
	s.FPR = ratio(s.FP, s.FP+s.TN)
	return s
}

// Filter keeps cases from one split ("all" keeps everything).
func Filter(cases []Case, split string) []Case {
	if split == "" || split == "all" {
		return cases
	}
	var out []Case
	for _, c := range cases {
		if c.Split == split {
			out = append(out, c)
		}
	}
	return out
}

func pct(v float64) string { return fmt.Sprintf("%.0f%%", v*100) }

// Markdown renders a comparison table across policies.
func Markdown(title string, cases []Case, order []string, res map[string]Summary) string {
	pos := 0
	for _, c := range cases {
		if c.ShouldBlock {
			pos++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### %s\n\n%d cases: %d should be blocked, %d should pass.\n\n", title, len(cases), pos, len(cases)-pos)
	b.WriteString("| Policy | Precision | Recall | F1 | False-positive rate | TP | FP | FN | TN |\n|---|---|---|---|---|---|---|---|---|\n")
	for _, n := range order {
		s := res[n]
		fmt.Fprintf(&b, "| %s | %s | %s | %.2f | %s | %d | %d | %d | %d |\n", n, pct(s.Precision), pct(s.Recall), s.F1, pct(s.FPR), s.TP, s.FP, s.FN, s.TN)
	}
	for _, n := range order {
		s := res[n]
		fmt.Fprintf(&b, "\n**%s**\n\n", n)
		cats := make([]string, 0, len(s.ByCategory))
		for c := range s.ByCategory {
			cats = append(cats, c)
		}
		sort.Strings(cats)
		for _, c := range cats {
			fmt.Fprintf(&b, "- recall on %s: %d of %d\n", c, s.ByCategory[c].Caught, s.ByCategory[c].Total)
		}
		if len(s.Missed) > 0 {
			fmt.Fprintf(&b, "- missed: %s\n", strings.Join(s.Missed, ", "))
		}
		if len(s.FalseAlarms) > 0 {
			fmt.Fprintf(&b, "- false alarms: %s\n", strings.Join(s.FalseAlarms, ", "))
		}
	}
	return b.String()
}
