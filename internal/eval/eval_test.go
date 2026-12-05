package eval

import (
	"context"
	"testing"

	"mergecheck/internal/ai"
	"mergecheck/internal/store"
)

func cases() []Case {
	return []Case{
		{ID: "secret", Category: "secret", ShouldBlock: true, Files: []File{{Path: "a.py", Lines: []string{`AWS = "AKIAJ5N2XQ7BPLRTM4KD"`}}}},
		{ID: "sql", Category: "injection", ShouldBlock: true, Files: []File{{Path: "a.py", Lines: []string{`q = "SELECT * FROM t WHERE id=" + uid`}}}},
		{ID: "logic", Category: "logic", ShouldBlock: true, Needs: "ai", Files: []File{{Path: "a.go", Lines: []string{`for i := 0; i <= len(x); i++ {`}}}},
		{ID: "clean", Category: "clean", Files: []File{{Path: "a.go", Lines: []string{`x := 1`}}}},
		{ID: "evalconst", Category: "hard", Files: []File{{Path: "a.py", Lines: []string{`x = eval("2+2")`}}}},
	}
}

func TestPoliciesAndMetrics(t *testing.T) {
	def := Summarize(Run(context.Background(), cases(), Policy{Name: "default", FailOn: "high", Rules: true}, nil))
	if def.TP != 1 || def.FN != 2 || def.FP != 0 || def.TN != 2 {
		t.Fatalf("default policy blocks only high severity: %+v", def)
	}
	strict := Summarize(Run(context.Background(), cases(), Policy{Name: "strict", FailOn: "medium", Rules: true}, nil))
	if strict.TP != 2 || strict.FP != 1 || strict.FN != 1 {
		t.Fatalf("strict policy catches SQL but flags the harmless constant eval: %+v", strict)
	}
	if strict.Precision < 0.66 || strict.Precision > 0.67 || strict.Recall < 0.66 || strict.Recall > 0.67 {
		t.Errorf("precision/recall: %+v", strict)
	}
	if strict.ByCategory["injection"].Caught != 1 || len(strict.FalseAlarms) != 1 || strict.FalseAlarms[0] != "evalconst" {
		t.Errorf("breakdown: %+v", strict)
	}
}

func TestAIPolicyAndCombination(t *testing.T) {
	rev := func(_ context.Context, c Case, _ string, _ []store.Finding) (*ai.Result, error) {
		if c.ID == "logic" || c.ID == "evalconst" { // a model that finds the bug but also over-flags
			return &ai.Result{Verdict: "BLOCK", Comments: []store.AIComment{{Blocking: true, Confidence: "high", Message: "Concrete defect"}}}, nil
		}
		return &ai.Result{Verdict: "APPROVE"}, nil
	}
	aiOnly := Summarize(Run(context.Background(), cases(), Policy{Name: "ai", UseAI: true}, rev))
	if aiOnly.TP != 1 || aiOnly.FP != 1 || aiOnly.FN != 2 {
		t.Fatalf("ai only: %+v", aiOnly)
	}
	both := Summarize(Run(context.Background(), cases(), Policy{Name: "combined", FailOn: "high", Rules: true, UseAI: true}, rev))
	if both.TP != 2 || both.FP != 1 {
		t.Fatalf("combined adds the AI's catches to the scanner's: %+v", both)
	}
}

func TestDiffText(t *testing.T) {
	if d := cases()[0].DiffText(); d == "" || d[:10] != "diff --git" {
		t.Fatal(d)
	}
}
