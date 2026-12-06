package eval

import (
	"reflect"
	"testing"
	"time"
)

func TestSelectCRBenchIsDeterministicAndCategoryBalanced(t *testing.T) {
	cases := []CRBenchCase{
		{Repo: "a/a", PR: 1, Category: "alpha"},
		{Repo: "a/a", PR: 2, Category: "alpha"},
		{Repo: "b/b", PR: 3, Category: "alpha"},
		{Repo: "c/c", PR: 4, Category: "beta"},
		{Repo: "c/c", PR: 5, Category: "beta"},
		{Repo: "d/d", PR: 6, Category: "gamma"},
	}
	first := SelectCRBench(cases, 4, "test-seed")
	second := SelectCRBench(cases, 4, "test-seed")
	if !reflect.DeepEqual(first, second) {
		t.Fatal("same seed should select the same sample")
	}
	counts := map[string]int{}
	for _, c := range first {
		counts[c.Category]++
	}
	if counts["alpha"] != 2 || counts["beta"] != 1 || counts["gamma"] != 1 {
		t.Fatalf("unexpected category balance: %v", counts)
	}
}

func TestSummarizeCRBenchKeepsFailuresOutOfKDDR(t *testing.T) {
	detected, missed := true, false
	report := SummarizeCRBench([]CRBenchOutcome{
		{Case: CRBenchCase{Category: "logic"}, Verdict: "BLOCK", Detected: &detected, DiffFetched: true},
		{Case: CRBenchCase{Category: "logic"}, Verdict: "APPROVE", Detected: &missed, DiffFetched: true},
		{ReviewError: true, DiffFetched: true},
		{JudgeError: true, Verdict: "BLOCK", DiffFetched: true},
		{SensitiveSkip: true, DiffFetched: true},
		{DiffSkip: true},
	}, 6, 174, "hash", "seed", "reviewer", "judge", time.Unix(1, 0))
	if report.Evaluated != 2 || report.Detected != 1 || report.Missed != 1 || report.KDDR != 0.5 {
		t.Fatalf("unexpected KDDR score: %+v", report)
	}
	if report.ReviewFailures != 1 || report.JudgeFailures != 1 || report.SensitiveSkipped != 1 || report.DiffSkipped != 1 {
		t.Fatalf("failures should be reported separately: %+v", report)
	}
	if report.Blocked != 2 || report.BlockRate < 0.66 || report.BlockRate > 0.67 || report.DiffsFetched != 5 {
		t.Fatalf("unexpected operational scores: %+v", report)
	}
}
