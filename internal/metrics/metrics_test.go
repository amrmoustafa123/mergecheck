package metrics

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExposition(t *testing.T) {
	r := New()
	c := r.Counter("mc_reviews_total", "Reviews.")
	c.Inc("verdict", "BLOCK")
	c.Inc("verdict", "BLOCK")
	c.Inc("verdict", `AP"PROVE`)
	h := r.Histogram("mc_dur_seconds", "Duration.", []float64{1, 5})
	h.Observe(0.5)
	h.Observe(3, "stage", "scan")
	h.Observe(9, "stage", "scan")
	r.GaugeFunc("mc_queue", "Queue.", func() float64 { return 7 })

	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	out := rec.Body.String()
	for _, want := range []string{
		`mc_reviews_total{verdict="BLOCK"} 2`,
		`mc_reviews_total{verdict="AP\"PROVE"} 1`,
		`# TYPE mc_dur_seconds histogram`,
		`mc_dur_seconds_bucket{le="1"} 1`,
		`mc_dur_seconds_bucket{stage="scan",le="5"} 1`,
		`mc_dur_seconds_bucket{stage="scan",le="+Inf"} 2`,
		`mc_dur_seconds_sum{stage="scan"} 12`,
		`mc_queue 7`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
