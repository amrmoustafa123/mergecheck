package eval

import (
	_ "embed"
	"encoding/json"
)

//go:embed benchmark.json
var benchmarkJSON []byte

type PolicyScore struct {
	Name      string  `json:"name"`
	TP        int     `json:"tp"`
	FP        int     `json:"fp"`
	FN        int     `json:"fn"`
	TN        int     `json:"tn"`
	Precision float64 `json:"precision"`
	Recall    float64 `json:"recall"`
	F1        float64 `json:"f1"`
	FPR       float64 `json:"false_positive_rate"`
}

type BenchmarkReport struct {
	SchemaVersion int           `json:"schema_version"`
	Split         string        `json:"split"`
	SampleCount   int           `json:"sample_count"`
	CorpusSHA256  string        `json:"corpus_sha256"`
	Policies      []PolicyScore `json:"policies"`
}

// PublishedBenchmark returns the reproducible, committed holdout report.
func PublishedBenchmark() (BenchmarkReport, error) {
	var report BenchmarkReport
	if err := json.Unmarshal(benchmarkJSON, &report); err != nil {
		return report, err
	}
	return report, nil
}
