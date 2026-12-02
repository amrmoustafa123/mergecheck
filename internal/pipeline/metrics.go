package pipeline

import (
	"mergecheck/internal/metrics"
	"mergecheck/internal/store"
)

// Metrics are the Prometheus series the pipeline maintains.
type Metrics struct {
	Reviews  *metrics.Counter
	Duration *metrics.Histogram
	StageDur *metrics.Histogram
	Tests    *metrics.Counter
	Findings *metrics.Counter
	Retries  *metrics.Counter
}

func NewMetrics(reg *metrics.Registry, repo store.Repo) *Metrics {
	m := &Metrics{
		Reviews:  reg.Counter("mergecheck_reviews_total", "Finished reviews by outcome."),
		Duration: reg.Histogram("mergecheck_review_duration_seconds", "End-to-end review time.", []float64{5, 15, 30, 60, 120, 300, 600}),
		StageDur: reg.Histogram("mergecheck_stage_duration_seconds", "Time spent per pipeline stage.", []float64{0.5, 2, 5, 15, 60, 180}),
		Tests:    reg.Counter("mergecheck_test_runs_total", "Sandboxed test runs by result."),
		Findings: reg.Counter("mergecheck_findings_total", "Findings by severity and scanner."),
		Retries:  reg.Counter("mergecheck_review_retries_total", "Reviews put back on the queue after a transient failure."),
	}
	reg.GaugeFunc("mergecheck_queue_depth", "Reviews waiting to run.", func() float64 { q, _ := repo.Depth(); return float64(q) })
	reg.GaugeFunc("mergecheck_reviews_running", "Reviews currently running.", func() float64 { _, r := repo.Depth(); return float64(r) })
	return m
}

func (m *Metrics) done(r *store.Review) {
	if m == nil {
		return
	}
	outcome := r.Verdict
	if r.Status == "error" {
		outcome = "ERROR"
	}
	m.Reviews.Inc("outcome", outcome)
	m.Duration.Observe(float64(r.Metrics.TotalMS)/1000, "outcome", outcome)
	m.Tests.Inc("status", r.Metrics.TestsStatus)
	for _, f := range r.Findings {
		m.Findings.Inc("severity", f.Severity, "source", f.Source)
	}
}
