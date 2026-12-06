// mc-crbench runs a blind AI-only evaluation on the pinned CR-Bench Verified set.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"mergecheck/internal/ai"
	"mergecheck/internal/eval"
	"mergecheck/internal/scan"
)

const (
	datasetRowsURL = "https://datasets-server.huggingface.co/rows"
	githubAPIURL   = "https://api.github.com"
	maxReviewDiff  = 60_000
)

type datasetResponse struct {
	Total int `json:"num_rows_total"`
	Rows  []struct {
		Row eval.CRBenchCase `json:"row"`
	} `json:"rows"`
}

func main() {
	limit := flag.Int("limit", 174, "number of cases to select (category-balanced, deterministic)")
	seed := flag.String("seed", "mergecheck-crbench-v1", "deterministic sample seed")
	model := flag.String("model", os.Getenv("GEMINI_MODEL"), "Gemini reviewer model")
	judgeModel := flag.String("judge-model", os.Getenv("GEMINI_JUDGE_MODEL"), "separate Gemini judge model")
	out := flag.String("out", "eval/crbench-verified.json", "aggregate JSON report path")
	flag.Parse()

	if *limit < 1 {
		fail("-limit must be at least 1")
	}
	if os.Getenv("GEMINI_API_KEY") == "" {
		fail("GEMINI_API_KEY is required")
	}
	if *model == "" {
		*model = "gemini-3.5-flash-lite"
	}
	if *judgeModel == "" {
		*judgeModel = "gemini-3.1-flash-lite"
	}
	if *model == *judgeModel {
		fail("reviewer and judge must use different Gemini models")
	}

	ctx := context.Background()
	httpClient := &http.Client{Timeout: 90 * time.Second}
	allCases, err := loadDataset(ctx, httpClient)
	if err != nil {
		fail(err.Error())
	}
	fingerprint, err := eval.DatasetFingerprint(allCases)
	if err != nil {
		fail(err.Error())
	}
	selected := eval.SelectCRBench(allCases, *limit, *seed)
	reviewer := ai.New(os.Getenv("GEMINI_API_KEY"), *model)
	judge := ai.New(os.Getenv("GEMINI_API_KEY"), *judgeModel)
	reviewer.HTTP.Timeout = 45 * time.Second
	judge.HTTP.Timeout = 45 * time.Second
	outcomes := make([]eval.CRBenchOutcome, 0, len(selected))
	saveProgress := func() error {
		report := eval.SummarizeCRBench(outcomes, len(selected), len(allCases), fingerprint, *seed, *model, *judgeModel, time.Now())
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(*out, append(data, '\n'), 0o644)
	}
	record := func(outcome eval.CRBenchOutcome) {
		outcomes = append(outcomes, outcome)
		if err := saveProgress(); err != nil {
			fail(fmt.Sprintf("save progress report: %v", err))
		}
	}
	quotaLimited := false

	for i, c := range selected {
		outcome := eval.CRBenchOutcome{Case: c}
		diff, err := fetchPullRequestDiff(ctx, httpClient, c.Repo, c.PR)
		if err != nil {
			outcome.DiffSkip = true
			fmt.Fprintf(os.Stderr, "case %d/%d: diff unavailable: %v\n", i+1, len(selected), err)
			record(outcome)
			continue
		}
		outcome.DiffFetched = true
		if len(diff) > maxReviewDiff {
			outcome.DiffSkip = true
			fmt.Fprintf(os.Stderr, "case %d/%d: diff exceeds review-size limit\n", i+1, len(selected))
			record(outcome)
			continue
		}
		if containsSecret(diff) {
			outcome.SensitiveSkip = true
			fmt.Fprintf(os.Stderr, "case %d/%d: skipped due to potential secret in added lines\n", i+1, len(selected))
			record(outcome)
			continue
		}

		time.Sleep(2 * time.Second)
		review, err := reviewer.Review(ctx, ai.Input{
			Repo: "benchmark", Title: "Code change", Author: "contributor",
			AnnotatedDiff: scan.Annotate(diff, maxReviewDiff), TestsStatus: "not run (review detection benchmark)",
		})
		if err != nil {
			outcome.ReviewError = true
			fmt.Fprintf(os.Stderr, "case %d/%d: reviewer failed: %v\n", i+1, len(selected), err)
			record(outcome)
			quotaLimited = isQuotaError(err)
			if quotaLimited {
				break
			}
			continue
		}
		outcome.Verdict = review.Verdict

		time.Sleep(2 * time.Second)
		judgment, err := judge.JudgeDefect(ctx, c.Description, review)
		if err != nil {
			outcome.JudgeError = true
			fmt.Fprintf(os.Stderr, "case %d/%d: judge failed: %v\n", i+1, len(selected), err)
			record(outcome)
			quotaLimited = isQuotaError(err)
			if quotaLimited {
				break
			}
			continue
		}
		outcome.Detected = &judgment.Detected
		record(outcome)
		fmt.Fprintf(os.Stderr, "evaluated %d/%d\n", i+1, len(selected))
	}

	if err := saveProgress(); err != nil {
		fail(err.Error())
	}
	report := eval.SummarizeCRBench(outcomes, len(selected), len(allCases), fingerprint, *seed, *model, *judgeModel, time.Now())
	if quotaLimited {
		fail(fmt.Sprintf("Gemini quota/rate limit reached; partial report saved to %s", *out))
	}
	if report.Evaluated == 0 {
		fail(fmt.Sprintf("no cases were successfully evaluated; failure report written to %s", *out))
	}
	fmt.Printf("Wrote aggregate report: %s (%d/%d evaluated, %d/%d KDDR; %d%% coverage)\n",
		*out, report.Evaluated, report.Requested, report.Detected, report.Evaluated, int(100*float64(report.Evaluated)/float64(report.Requested)))
}

func isQuotaError(err error) bool {
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "429") || strings.Contains(message, "quota exceeded")
}

func loadDataset(ctx context.Context, client *http.Client) ([]eval.CRBenchCase, error) {
	var all []eval.CRBenchCase
	expectedTotal := -1
	for offset := 0; ; offset += 100 {
		query := url.Values{
			"dataset":  {eval.CRBenchDataset},
			"config":   {"default"},
			"split":    {"train"},
			"offset":   {fmt.Sprint(offset)},
			"length":   {"100"},
			"revision": {eval.CRBenchDatasetRevision},
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, datasetRowsURL+"?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		raw, err := doRequest(client, req)
		if err != nil {
			return nil, fmt.Errorf("load CR-Bench Verified rows: %w", err)
		}
		var page datasetResponse
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("decode CR-Bench Verified rows: %w", err)
		}
		if expectedTotal < 0 {
			expectedTotal = page.Total
		}
		for _, row := range page.Rows {
			all = append(all, row.Row)
		}
		if len(all) >= expectedTotal || len(page.Rows) == 0 {
			break
		}
	}
	if expectedTotal != 174 || len(all) != expectedTotal {
		return nil, fmt.Errorf("pinned dataset expected 174 rows, got %d reported / %d loaded", expectedTotal, len(all))
	}
	for i, c := range all {
		if c.Repo == "" || c.PR < 1 || strings.TrimSpace(c.Description) == "" || strings.TrimSpace(c.Category) == "" {
			return nil, fmt.Errorf("invalid dataset row %d", i)
		}
	}
	return all, nil
}

func fetchPullRequestDiff(ctx context.Context, client *http.Client, repo string, number int) (string, error) {
	if !strings.Contains(repo, "/") || strings.Contains(repo, "..") {
		return "", fmt.Errorf("invalid repository name")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("%s/repos/%s/pulls/%d", githubAPIURL, repo, number), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github.v3.diff")
	req.Header.Set("User-Agent", "mergecheck-crbench")
	if token := os.Getenv("GITHUB_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	raw, err := doRequest(client, req)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func doRequest(client *http.Client, req *http.Request) ([]byte, error) {
	for attempt := 0; attempt < 3; attempt++ {
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			if attempt < 2 {
				time.Sleep(time.Duration(attempt+1) * 3 * time.Second)
				continue
			}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("HTTP %s", resp.Status)
		}
		return raw, nil
	}
	return nil, fmt.Errorf("request unavailable after retries")
}

func containsSecret(diff string) bool {
	files, _, _ := scan.ParseDiff(diff)
	for _, finding := range scan.Scan(files) {
		switch finding.Rule {
		case "aws-access-key", "private-key", "github-token", "hardcoded-secret", "env-secret":
			return true
		}
	}
	return false
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
