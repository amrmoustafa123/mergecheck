package insights

import (
	"testing"
	"time"

	"mergecheck/internal/eval"
	"mergecheck/internal/store"
)

func TestBuildSummarizesDurationsAndBlockedToAllowed(t *testing.T) {
	now := time.Date(2025, 3, 10, 12, 0, 0, 0, time.UTC)
	blockedAt := now.Add(-2 * time.Hour)
	allowedAt := now.Add(-time.Hour)
	startedAt := blockedAt
	reviews := []*store.Review{
		{Owner: "acme", Repo: "api", Number: 7, Revision: 1, Status: "done", Verdict: "BLOCK", CreatedAt: blockedAt.Add(-time.Minute), FinishedAt: &blockedAt, FirstStartedAt: &startedAt,
			Stages: []store.Stage{{Name: "Scan", Status: "done", DurationMS: 300}}, Findings: []store.Finding{
				{Rule: "sql-concat", Source: "builtin", Severity: "medium", File: "api.go", Line: 10, Message: "dynamic SQL"},
				{Rule: "unsafe-eval", Source: "semgrep", Severity: "high", File: "api.go", Line: 12, Message: "unsafe eval"},
			}, Metrics: store.Metrics{TotalMS: 2 * 60 * 1000}},
		{Owner: "acme", Repo: "api", Number: 7, Revision: 2, Status: "done", Verdict: "APPROVE", CreatedAt: allowedAt.Add(-time.Minute), FinishedAt: &allowedAt,
			Stages: []store.Stage{{Name: "Scan", Status: "done", DurationMS: 500}}, Findings: []store.Finding{
				{Rule: "sql-concat", Source: "builtin", Severity: "medium", File: "api.go", Line: 17, Message: "dynamic SQL"},
			}, Metrics: store.Metrics{TotalMS: 4 * 60 * 1000, PeakMemMB: 128}},
		{Owner: "acme", Repo: "worker", Number: 9, Status: "error", CreatedAt: now.Add(-30 * time.Minute), FinishedAt: ptrTime(now.Add(-30 * time.Minute)), Attempts: 2},
	}

	got := Build(reviews, 7, "", now)
	if got.Summary.Reviews != 3 || got.Summary.PullRequests != 2 || got.Summary.BlockedThenAllowed != 1 {
		t.Fatalf("unexpected summary: %+v", got.Summary)
	}
	if got.Summary.SuccessRate < .66 || got.Summary.SuccessRate > .67 || got.Summary.ErrorRate != 1.0/3 || got.Summary.RetryRate != 1.0/3 {
		t.Fatalf("unexpected success, error, and retry rates: %+v", got.Summary)
	}
	if got.Summary.DistinctRevisions != 3 || got.Summary.AverageRevisionsPerPR != 1.5 || got.Summary.BlockedPRs != 1 {
		t.Fatalf("unexpected revision and PR impact: %+v", got.Summary)
	}
	if got.Summary.TimeToGreenSamples != 1 || got.Summary.MedianTimeToGreenMS != int64(time.Hour/time.Millisecond) {
		t.Fatalf("unexpected time to green: %+v", got.Summary)
	}
	if got.Summary.ReviewDurationSample != 2 || got.Summary.MedianReviewMS != 4*60*1000 || got.Summary.P95ReviewMS != 4*60*1000 || got.Summary.P99ReviewMS != 4*60*1000 {
		t.Fatalf("unexpected duration percentiles: %+v", got.Summary)
	}
	if got.Summary.QueueWaitSamples != 1 || got.Summary.MedianQueueMS != int64(time.Minute/time.Millisecond) || got.Summary.P99QueueMS != int64(time.Minute/time.Millisecond) {
		t.Fatalf("unexpected queue wait: %+v", got.Summary)
	}
	if got.Summary.RetriedReviews != 1 || got.Summary.MemorySamples != 1 || got.Summary.PeakMemoryP95MB != 128 {
		t.Fatalf("unexpected retry and memory samples: %+v", got.Summary)
	}
	if got.Summary.FindingsResolved != 1 || got.Summary.FindingsRecurring != 1 || got.Summary.FindingComparisons != 1 {
		t.Fatalf("unexpected finding revision trend: %+v", got.Summary)
	}
	if got.Summary.FindingsTotal != 3 || got.Summary.FindingsBySource["builtin"] != 2 || got.Summary.FindingsBySeverity["high"] != 1 {
		t.Fatalf("unexpected finding totals: %+v", got.Summary)
	}
	if len(got.Stages) != 1 || got.Stages[0].Name != "Scan" || got.Stages[0].MedianMS != 500 || got.Stages[0].P95MS != 500 || got.Stages[0].P99MS != 500 {
		t.Fatalf("unexpected stage percentiles: %+v", got.Stages)
	}
	foundMemoryDay := false
	for _, point := range got.Daily {
		if point.MemorySamples == 1 && point.PeakMemoryMedianMB == 128 {
			foundMemoryDay = true
			break
		}
	}
	if !foundMemoryDay {
		t.Fatalf("daily memory trend did not include the measured review: %+v", got.Daily)
	}
	if got.SLO.SampleCount != 3 || got.SLO.MeasuredCount != 2 || got.SLO.UnmeasuredCount != 1 || got.SLO.WithinCount != 2 {
		t.Fatalf("SLO denominator must include unmeasured completed outcomes: %+v", got.SLO)
	}
	if got.SLO.Met {
		t.Fatal("review SLO must not pass when errors/unmeasured outcomes lower compliance below target")
	}
}

func TestBuildDoesNotTreatSameRevisionRerunAsProgress(t *testing.T) {
	now := time.Now().UTC()
	blockedAt := now.Add(-time.Hour)
	allowedAt := now.Add(-time.Minute)
	reviews := []*store.Review{
		{Owner: "acme", Repo: "api", Number: 7, Revision: 1, HeadSHA: "same-sha", Status: "done", Verdict: "BLOCK", CreatedAt: blockedAt, FinishedAt: &blockedAt},
		{Owner: "acme", Repo: "api", Number: 7, Revision: 1, HeadSHA: "same-sha", Status: "done", Verdict: "APPROVE", CreatedAt: allowedAt, FinishedAt: &allowedAt},
	}
	got := Build(reviews, 7, "", now)
	if got.Summary.BlockedThenAllowed != 0 || got.Summary.TimeToGreenSamples != 0 {
		t.Fatalf("a rerun of an unchanged revision is not PR progress: %+v", got.Summary)
	}
}

func TestBuildPublicSuppressesSmallAndIdentifyingSamples(t *testing.T) {
	now := time.Now().UTC()
	small := make([]*store.Review, 19)
	for i := range small {
		small[i] = &store.Review{Owner: "private-org", Repo: "secret", Number: i + 1, Status: "done", Verdict: "APPROVE", CreatedAt: now, Metrics: store.Metrics{TotalMS: 11 * 60 * 1000}}
	}
	got := BuildPublic(small, eval.BenchmarkReport{SchemaVersion: 1}, now)
	if got.Usage != nil {
		t.Fatalf("expected small sample suppression, got %+v", got.Usage)
	}
	if got.Benchmark.SchemaVersion != 1 {
		t.Fatal("expected public benchmark to remain available")
	}

	for i := 0; i < 10; i++ {
		small = append(small, &store.Review{Owner: "private-org", Repo: "secret", Number: 100 + i, Status: "done", Verdict: "BLOCK", CreatedAt: now, Metrics: store.Metrics{TotalMS: 11 * 60 * 1000}})
	}
	got = BuildPublic(small, eval.BenchmarkReport{}, now)
	if got.Usage == nil || got.Usage.SampleBand != "20-49" {
		t.Fatalf("expected coarse sample band, got %+v", got.Usage)
	}
	if got.Usage.ApprovalRatePercent == nil || *got.Usage.ApprovalRatePercent != 65 {
		t.Fatalf("expected rounded approval rate, got %+v", got.Usage.ApprovalRatePercent)
	}
	if got.Usage.P95ReviewMinutes == nil || *got.Usage.P95ReviewMinutes != 10 {
		t.Fatalf("expected rounded p95, got %+v", got.Usage.P95ReviewMinutes)
	}
	if got.Usage.P99ReviewMinutes == nil || *got.Usage.P99ReviewMinutes != 10 {
		t.Fatalf("expected rounded p99, got %+v", got.Usage.P99ReviewMinutes)
	}
	if len(got.Usage.OutcomeBands) != 2 || got.Usage.OutcomeBands[0].Band != "10-19" {
		t.Fatalf("expected coarse outcome bands, got %+v", got.Usage.OutcomeBands)
	}
}

func ptrTime(v time.Time) *time.Time { return &v }
