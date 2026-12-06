package eval

import (
	_ "embed"
	"encoding/json"
	"math"
)

//go:embed benchmark.json
var benchmarkJSON []byte

type PolicyScore struct {
	Name           string          `json:"name"`
	TP             int             `json:"tp"`
	FP             int             `json:"fp"`
	FN             int             `json:"fn"`
	TN             int             `json:"tn"`
	Precision      float64         `json:"precision"`
	PrecisionCI    Interval        `json:"precision_95_ci"`
	Recall         float64         `json:"recall"`
	RecallCI       Interval        `json:"recall_95_ci"`
	F1             float64         `json:"f1"`
	FPR            float64         `json:"false_positive_rate"`
	FPRCI          Interval        `json:"false_positive_rate_95_ci"`
	CategoryRecall []CategoryScore `json:"category_recall"`
}

type DetectionScore struct {
	TP       int      `json:"tp"`
	FP       int      `json:"fp"`
	FN       int      `json:"fn"`
	TN       int      `json:"tn"`
	Recall   float64  `json:"recall"`
	RecallCI Interval `json:"recall_95_ci"`
	FPR      float64  `json:"false_positive_rate"`
	FPRCI    Interval `json:"false_positive_rate_95_ci"`
}

type Interval struct {
	Lower float64 `json:"lower"`
	Upper float64 `json:"upper"`
}

type CategoryScore struct {
	Name     string   `json:"name"`
	Caught   int      `json:"caught"`
	Total    int      `json:"total"`
	Recall   float64  `json:"recall"`
	RecallCI Interval `json:"recall_95_ci"`
}

type BenchmarkReport struct {
	SchemaVersion int            `json:"schema_version"`
	Split         string         `json:"split"`
	SampleCount   int            `json:"sample_count"`
	CorpusSHA256  string         `json:"corpus_sha256"`
	Detection     DetectionScore `json:"finding_detection"`
	Policies      []PolicyScore  `json:"policies"`
}

func IntervalFor(successes, total int) Interval {
	if total <= 0 {
		return Interval{}
	}
	const z = 1.959963984540054
	n := float64(total)
	p := float64(successes) / n
	z2 := z * z
	denominator := 1 + z2/n
	center := (p + z2/(2*n)) / denominator
	margin := z * math.Sqrt((p*(1-p)+z2/(4*n))/n) / denominator
	return Interval{Lower: math.Max(0, center-margin), Upper: math.Min(1, center+margin)}
}

// PublishedBenchmark returns the reproducible, committed holdout report.
func PublishedBenchmark() (BenchmarkReport, error) {
	var report BenchmarkReport
	if err := json.Unmarshal(benchmarkJSON, &report); err != nil {
		return report, err
	}
	return report, nil
}
