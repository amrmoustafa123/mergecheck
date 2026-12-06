package eval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"time"
)

const (
	CRBenchDataset         = "rghosh8/cr-bench-verified"
	CRBenchDatasetRevision = "be762b011956592b5f683c354c2b962c154d7028"
)

type CRBenchCase struct {
	Repo        string `json:"repo"`
	PR          int    `json:"bug_origin_pr"`
	Description string `json:"bug_description"`
	Category    string `json:"category"`
	Severity    string `json:"severity"`
	Impact      string `json:"impact"`
}

type CRBenchOutcome struct {
	Case          CRBenchCase
	Verdict       string
	Detected      *bool
	DiffFetched   bool
	ReviewError   bool
	JudgeError    bool
	SensitiveSkip bool
	DiffSkip      bool
}

type CRBenchCategoryScore struct {
	Category  string   `json:"category"`
	Detected  int      `json:"detected"`
	Evaluated int      `json:"evaluated"`
	Recall    float64  `json:"known_defect_detection_rate"`
	RecallCI  Interval `json:"recall_95_ci"`
}

type CRBenchReport struct {
	Dataset                string                 `json:"dataset"`
	DatasetRevision        string                 `json:"dataset_revision"`
	EvaluationMode         string                 `json:"evaluation_mode"`
	JudgeMethod            string                 `json:"judge_method"`
	CorpusScope            string                 `json:"corpus_scope"`
	SelectedMetadataSHA256 string                 `json:"selected_metadata_sha256"`
	EvaluatedAt            time.Time              `json:"evaluated_at"`
	SampleSeed             string                 `json:"sample_seed,omitempty"`
	Requested              int                    `json:"requested"`
	Unattempted            int                    `json:"unattempted"`
	SourceRows             int                    `json:"source_rows"`
	DiffsFetched           int                    `json:"diffs_fetched"`
	Reviewed               int                    `json:"reviewed"`
	DiffSkipped            int                    `json:"diff_skipped"`
	ReviewFailures         int                    `json:"review_failures"`
	JudgeFailures          int                    `json:"judge_failures"`
	SensitiveSkipped       int                    `json:"sensitive_skipped"`
	Evaluated              int                    `json:"evaluated"`
	Detected               int                    `json:"known_defects_detected"`
	Missed                 int                    `json:"known_defects_missed"`
	KDDR                   float64                `json:"known_defect_detection_rate"`
	KDDR95CI               Interval               `json:"kddr_95_ci"`
	Blocked                int                    `json:"blocked"`
	BlockRate              float64                `json:"block_rate"`
	ReviewerModel          string                 `json:"reviewer_model"`
	JudgeModel             string                 `json:"judge_model"`
	CategoryScores         []CRBenchCategoryScore `json:"category_scores"`
}

func DatasetFingerprint(cases []CRBenchCase) (string, error) {
	stable := append([]CRBenchCase(nil), cases...)
	sort.Slice(stable, func(i, j int) bool {
		if stable[i].Repo != stable[j].Repo {
			return stable[i].Repo < stable[j].Repo
		}
		return stable[i].PR < stable[j].PR
	})
	raw, err := json.Marshal(stable)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func SelectCRBench(cases []CRBenchCase, limit int, seed string) []CRBenchCase {
	groups := map[string][]CRBenchCase{}
	for _, c := range cases {
		groups[c.Category] = append(groups[c.Category], c)
	}
	categories := make([]string, 0, len(groups))
	for category := range groups {
		categories = append(categories, category)
	}
	sort.Strings(categories)
	rank := func(c CRBenchCase) string {
		sum := sha256.Sum256([]byte(seed + "\x00" + c.Repo + "\x00" + strconv.Itoa(c.PR)))
		return hex.EncodeToString(sum[:])
	}
	for _, category := range categories {
		sort.Slice(groups[category], func(i, j int) bool {
			return rank(groups[category][i]) < rank(groups[category][j])
		})
	}
	total := len(cases)
	if limit <= 0 || limit > total {
		limit = total
	}
	selected := make([]CRBenchCase, 0, limit)
	for round := 0; len(selected) < limit; round++ {
		added := false
		for _, category := range categories {
			if round < len(groups[category]) {
				selected = append(selected, groups[category][round])
				added = true
				if len(selected) == limit {
					break
				}
			}
		}
		if !added {
			break
		}
	}
	return selected
}

func SummarizeCRBench(outcomes []CRBenchOutcome, requested, sourceRows int, fingerprint, seed, reviewerModel, judgeModel string, evaluatedAt time.Time) CRBenchReport {
	report := CRBenchReport{
		Dataset: CRBenchDataset, DatasetRevision: CRBenchDatasetRevision, SelectedMetadataSHA256: fingerprint,
		EvaluationMode: "AI-only known-defect detection",
		JudgeMethod:    "separate Gemini model; automated judgment, not human-validated",
		CorpusScope:    "positive-only known-defect PRs; does not measure precision or false-positive rate",
		EvaluatedAt:    evaluatedAt.UTC(), SampleSeed: seed, Requested: requested,
		Unattempted: max(0, requested-len(outcomes)), SourceRows: sourceRows,
		ReviewerModel: reviewerModel, JudgeModel: judgeModel,
	}
	categories := map[string][]bool{}
	for _, outcome := range outcomes {
		if outcome.DiffFetched {
			report.DiffsFetched++
		}
		if outcome.Verdict == "BLOCK" && !outcome.ReviewError && !outcome.SensitiveSkip && !outcome.DiffSkip {
			report.Blocked++
		}
		switch {
		case outcome.SensitiveSkip:
			report.SensitiveSkipped++
		case outcome.DiffSkip:
			report.DiffSkipped++
		case outcome.ReviewError:
			report.ReviewFailures++
		case outcome.JudgeError || outcome.Detected == nil:
			report.JudgeFailures++
		default:
			report.Reviewed++
			report.Evaluated++
			categories[outcome.Case.Category] = append(categories[outcome.Case.Category], *outcome.Detected)
			if *outcome.Detected {
				report.Detected++
			} else {
				report.Missed++
			}
		}
	}
	report.Reviewed = report.Evaluated + report.JudgeFailures
	if report.Evaluated > 0 {
		report.KDDR = float64(report.Detected) / float64(report.Evaluated)
		report.KDDR95CI = IntervalFor(report.Detected, report.Evaluated)
	}
	if report.Reviewed > 0 {
		report.BlockRate = float64(report.Blocked) / float64(report.Reviewed)
	}
	names := make([]string, 0, len(categories))
	for category := range categories {
		names = append(names, category)
	}
	sort.Strings(names)
	for _, category := range names {
		values := categories[category]
		detected := 0
		for _, yes := range values {
			if yes {
				detected++
			}
		}
		report.CategoryScores = append(report.CategoryScores, CRBenchCategoryScore{
			Category: category, Detected: detected, Evaluated: len(values),
			Recall: float64(detected) / float64(len(values)), RecallCI: IntervalFor(detected, len(values)),
		})
	}
	return report
}
