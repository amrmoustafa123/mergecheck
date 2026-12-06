package insights

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"mergecheck/internal/eval"
	"mergecheck/internal/store"
)

const (
	DefaultWindowDays = 30
	MaxWindowDays     = 365
	ReviewTargetMS    = int64(10 * time.Minute / time.Millisecond)
	ReviewTargetPct   = 95
	PublicMinSample   = 20
)

type Summary struct {
	Reviews               int            `json:"reviews"`
	PullRequests          int            `json:"pull_requests"`
	DistinctRevisions     int            `json:"distinct_revisions"`
	AverageRevisionsPerPR float64        `json:"average_revisions_per_pr"`
	Approved              int            `json:"approved"`
	Blocked               int            `json:"blocked"`
	Errors                int            `json:"errors"`
	Skipped               int            `json:"skipped"`
	BlockRate             float64        `json:"block_rate"`
	SuccessRate           float64        `json:"success_rate"`
	ErrorRate             float64        `json:"error_rate"`
	RetryRate             float64        `json:"retry_rate"`
	BlockedPRs            int            `json:"blocked_prs"`
	BlockedThenAllowed    int            `json:"blocked_then_allowed"`
	BlockedUnresolved     int            `json:"blocked_unresolved"`
	AllowedWithoutBlock   int            `json:"allowed_without_block"`
	MedianTimeToGreenMS   int64          `json:"median_time_to_green_ms"`
	TimeToGreenSamples    int            `json:"time_to_green_samples"`
	FindingsTotal         int            `json:"findings_total"`
	FindingsResolved      int            `json:"findings_resolved"`
	FindingsRecurring     int            `json:"findings_recurring"`
	FindingComparisons    int            `json:"finding_revision_comparisons"`
	FindingsBySource      map[string]int `json:"findings_by_source"`
	FindingsBySeverity    map[string]int `json:"findings_by_severity"`
	MedianReviewMS        int64          `json:"median_review_ms"`
	P95ReviewMS           int64          `json:"p95_review_ms"`
	P99ReviewMS           int64          `json:"p99_review_ms"`
	ReviewDurationSample  int            `json:"review_duration_samples"`
	MedianQueueMS         int64          `json:"median_queue_ms"`
	P95QueueMS            int64          `json:"p95_queue_ms"`
	P99QueueMS            int64          `json:"p99_queue_ms"`
	QueueWaitSamples      int            `json:"queue_wait_samples"`
	RetriedReviews        int            `json:"retried_reviews"`
	PeakMemoryMedianMB    float64        `json:"peak_memory_median_mb"`
	PeakMemoryP95MB       float64        `json:"peak_memory_p95_mb"`
	MemorySamples         int            `json:"memory_samples"`
}

type StageMetric struct {
	Name     string `json:"name"`
	Samples  int    `json:"samples"`
	MedianMS int64  `json:"median_ms"`
	P95MS    int64  `json:"p95_ms"`
	P99MS    int64  `json:"p99_ms"`
}

type DailyPoint struct {
	Date               string  `json:"date"`
	Reviews            int     `json:"reviews"`
	Approved           int     `json:"approved"`
	Blocked            int     `json:"blocked"`
	Errors             int     `json:"errors"`
	Skipped            int     `json:"skipped"`
	MedianMS           int64   `json:"median_review_ms"`
	DurationN          int     `json:"duration_samples"`
	PeakMemoryMedianMB float64 `json:"peak_memory_median_mb"`
	MemorySamples      int     `json:"memory_samples"`
}

type SLO struct {
	Name            string  `json:"name"`
	TargetMS        int64   `json:"target_ms"`
	TargetPct       int     `json:"target_pct"`
	SampleCount     int     `json:"sample_count"`
	MeasuredCount   int     `json:"measured_count"`
	UnmeasuredCount int     `json:"unmeasured_count"`
	WithinCount     int     `json:"within_count"`
	WithinPct       float64 `json:"within_pct"`
	Met             bool    `json:"met"`
}

type Response struct {
	WindowStart string        `json:"window_start"`
	WindowEnd   string        `json:"window_end"`
	WindowDays  int           `json:"window_days"`
	Summary     Summary       `json:"summary"`
	Daily       []DailyPoint  `json:"daily"`
	Stages      []StageMetric `json:"stages"`
	SLO         SLO           `json:"slo"`
}

type PublicResponse struct {
	WindowDays    int                  `json:"window_days"`
	MinimumSample int                  `json:"minimum_sample"`
	Usage         *PublicUsage         `json:"usage,omitempty"`
	Benchmark     eval.BenchmarkReport `json:"benchmark"`
	Privacy       string               `json:"privacy"`
}

type PublicUsage struct {
	SampleBand          string          `json:"sample_band"`
	ApprovalRatePercent *int            `json:"approval_rate_percent,omitempty"`
	P95ReviewMinutes    *int            `json:"p95_review_minutes,omitempty"`
	P99ReviewMinutes    *int            `json:"p99_review_minutes,omitempty"`
	OutcomeBands        []PublicOutcome `json:"outcome_bands,omitempty"`
}

type PublicOutcome struct {
	Name string `json:"name"`
	Band string `json:"band"`
}

// Build derives review and PR-level analytics from the already scoped review set.
func Build(reviews []*store.Review, days int, repoFilter string, now time.Time) Response {
	if days < 1 || days > MaxWindowDays {
		days = DefaultWindowDays
	}
	now = now.UTC()
	start := now.AddDate(0, 0, -days+1)
	start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	endExclusive := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)

	resultSet := make([]*store.Review, 0, len(reviews))
	dailyDurations := map[string][]int64{}
	dailyMemory := map[string][]float64{}
	dailyCounts := map[string]*DailyPoint{}
	for i := 0; i < days; i++ {
		day := start.AddDate(0, 0, i).Format("2006-01-02")
		dailyCounts[day] = &DailyPoint{Date: day}
	}
	for _, rv := range reviews {
		if rv == nil || !matchesRepo(rv, repoFilter) {
			continue
		}
		finished := rv.CreatedAt
		if rv.FinishedAt != nil {
			finished = *rv.FinishedAt
		}
		if finished.Before(start) || !finished.Before(endExclusive) || (rv.Status != "done" && rv.Status != "error") {
			continue
		}
		resultSet = append(resultSet, rv)
		day := finished.UTC().Format("2006-01-02")
		point := dailyCounts[day]
		if point == nil {
			continue
		}
		point.Reviews++
		switch {
		case rv.Status == "error":
			point.Errors++
		case rv.Verdict == "APPROVE":
			point.Approved++
		case rv.Verdict == "BLOCK":
			point.Blocked++
		case rv.Verdict == "SKIP":
			point.Skipped++
		}
		if rv.Metrics.TotalMS > 0 {
			dailyDurations[day] = append(dailyDurations[day], rv.Metrics.TotalMS)
			point.DurationN++
		}
		if rv.Metrics.PeakMemMB > 0 {
			dailyMemory[day] = append(dailyMemory[day], rv.Metrics.PeakMemMB)
			point.MemorySamples++
		}
	}

	out := Response{
		WindowStart: start.Format("2006-01-02"), WindowEnd: now.Format("2006-01-02"), WindowDays: days,
		Daily: make([]DailyPoint, 0, days),
		SLO:   SLO{Name: "Candidate: completed review duration", TargetMS: ReviewTargetMS, TargetPct: ReviewTargetPct},
	}
	durations, queues, memory := []int64{}, []int64{}, []float64{}
	stageDurations := map[string][]int64{}
	prs := map[string][]*store.Review{}
	findingsBySource, findingsBySeverity := map[string]int{}, map[string]int{}
	within := 0
	for _, rv := range resultSet {
		s := &out.Summary
		switch {
		case rv.Status == "error":
			s.Errors++
		case rv.Verdict == "APPROVE":
			s.Approved++
		case rv.Verdict == "BLOCK":
			s.Blocked++
		case rv.Verdict == "SKIP":
			s.Skipped++
		}
		if rv.Attempts > 1 {
			s.RetriedReviews++
		}
		if rv.Metrics.TotalMS > 0 {
			durations = append(durations, rv.Metrics.TotalMS)
			if rv.Metrics.TotalMS <= ReviewTargetMS {
				within++
			}
		}
		if rv.FirstStartedAt != nil && rv.CreatedAt.Before(*rv.FirstStartedAt) {
			queues = append(queues, rv.FirstStartedAt.Sub(rv.CreatedAt).Milliseconds())
		}
		if rv.Metrics.PeakMemMB > 0 {
			memory = append(memory, rv.Metrics.PeakMemMB)
		}
		for _, stage := range rv.Stages {
			if stage.DurationMS > 0 && stage.Status != "pending" && stage.Status != "running" {
				stageDurations[stage.Name] = append(stageDurations[stage.Name], stage.DurationMS)
			}
		}
		for _, finding := range rv.Findings {
			s.FindingsTotal++
			source := finding.Source
			if source == "" {
				source = "unknown"
			}
			findingsBySource[source]++
			findingsBySeverity[finding.Severity]++
		}
		key := strings.ToLower(rv.Owner+"/"+rv.Repo) + "#" + stringInt(rv.Number)
		prs[key] = append(prs[key], rv)
	}
	s := &out.Summary
	s.Reviews = len(resultSet)
	s.PullRequests = len(prs)
	s.FindingsBySource, s.FindingsBySeverity = findingsBySource, findingsBySeverity
	decisions := s.Approved + s.Blocked
	if decisions > 0 {
		s.BlockRate = float64(s.Blocked) / float64(decisions)
	}
	if s.Reviews > 0 {
		s.SuccessRate = float64(s.Reviews-s.Errors) / float64(s.Reviews)
		s.ErrorRate = float64(s.Errors) / float64(s.Reviews)
		s.RetryRate = float64(s.RetriedReviews) / float64(s.Reviews)
	}
	s.ReviewDurationSample = len(durations)
	s.MedianReviewMS, _ = median(durations)
	s.P95ReviewMS, _ = percentile(durations, .95)
	s.P99ReviewMS, _ = percentile(durations, .99)
	s.QueueWaitSamples = len(queues)
	s.MedianQueueMS, _ = median(queues)
	s.P95QueueMS, _ = percentile(queues, .95)
	s.P99QueueMS, _ = percentile(queues, .99)
	s.MemorySamples = len(memory)
	s.PeakMemoryMedianMB, _ = medianFloat(memory)
	s.PeakMemoryP95MB, _ = percentileFloat(memory, .95)
	stageNames := make([]string, 0, len(stageDurations))
	for name := range stageDurations {
		stageNames = append(stageNames, name)
	}
	sort.Strings(stageNames)
	for _, name := range stageNames {
		median, _ := median(stageDurations[name])
		p95, samples := percentile(stageDurations[name], .95)
		p99, _ := percentile(stageDurations[name], .99)
		out.Stages = append(out.Stages, StageMetric{Name: name, Samples: samples, MedianMS: median, P95MS: p95, P99MS: p99})
	}
	out.SLO.SampleCount = len(resultSet)
	out.SLO.MeasuredCount = len(durations)
	out.SLO.UnmeasuredCount = out.SLO.SampleCount - out.SLO.MeasuredCount
	out.SLO.WithinCount = within
	if out.SLO.SampleCount > 0 {
		out.SLO.WithinPct = 100 * float64(within) / float64(out.SLO.SampleCount)
		out.SLO.Met = out.SLO.WithinPct >= float64(out.SLO.TargetPct)
	}

	greenTimes := []int64{}
	for _, runs := range prs {
		uniqueRuns := uniqueRevisions(runs)
		s.DistinctRevisions += len(uniqueRuns)
		sawBlock, sawAllow, transitioned := false, false, false
		var firstBlock time.Time
		for i, rv := range uniqueRuns {
			t := reviewTime(rv)
			if rv.Status != "done" {
				continue
			}
			if rv.Verdict == "BLOCK" && firstBlock.IsZero() {
				firstBlock = t
			}
			if rv.Verdict == "BLOCK" {
				sawBlock = true
			}
			if rv.Verdict == "APPROVE" {
				sawAllow = true
				if !transitioned && !firstBlock.IsZero() && t.After(firstBlock) {
					s.BlockedThenAllowed++
					greenTimes = append(greenTimes, t.Sub(firstBlock).Milliseconds())
					transitioned = true
				}
			}
			if i > 0 && scanCompleted(uniqueRuns[i-1]) && scanCompleted(rv) {
				previous, current := findingFingerprints(uniqueRuns[i-1]), findingFingerprints(rv)
				s.FindingComparisons++
				for key := range previous {
					if _, remains := current[key]; remains {
						s.FindingsRecurring++
					} else {
						s.FindingsResolved++
					}
				}
			}
		}
		if sawBlock {
			s.BlockedPRs++
			if !transitioned {
				s.BlockedUnresolved++
			}
		} else if sawAllow {
			s.AllowedWithoutBlock++
		}
	}
	if s.PullRequests > 0 {
		s.AverageRevisionsPerPR = float64(s.DistinctRevisions) / float64(s.PullRequests)
	}
	s.TimeToGreenSamples = len(greenTimes)
	s.MedianTimeToGreenMS, _ = median(greenTimes)

	for _, point := range dailyCounts {
		point.MedianMS, _ = median(dailyDurations[point.Date])
		point.PeakMemoryMedianMB, _ = medianFloat(dailyMemory[point.Date])
		out.Daily = append(out.Daily, *point)
	}
	sort.Slice(out.Daily, func(i, j int) bool { return out.Daily[i].Date < out.Daily[j].Date })
	return out
}

// BuildPublic emits only thresholded, coarse aggregates; it never includes
// repository, PR, author, finding, or per-tenant identifiers.
func BuildPublic(reviews []*store.Review, benchmark eval.BenchmarkReport, now time.Time) PublicResponse {
	const days = 30
	now = now.UTC()
	cutoff := now.AddDate(0, 0, -days)
	statusCounts := map[string]int{"Approved": 0, "Blocked": 0, "Errors": 0, "Skipped": 0}
	durations := []int64{}
	total := 0
	approved, blocked := 0, 0
	for _, rv := range reviews {
		if rv == nil {
			continue
		}
		finished := rv.CreatedAt
		if rv.FinishedAt != nil {
			finished = *rv.FinishedAt
		}
		if finished.Before(cutoff) || (rv.Status != "done" && rv.Status != "error") {
			continue
		}
		total++
		switch {
		case rv.Status == "error":
			statusCounts["Errors"]++
		case rv.Verdict == "APPROVE":
			statusCounts["Approved"]++
			approved++
		case rv.Verdict == "BLOCK":
			statusCounts["Blocked"]++
			blocked++
		case rv.Verdict == "SKIP":
			statusCounts["Skipped"]++
		}
		if rv.Metrics.TotalMS > 0 {
			durations = append(durations, rv.Metrics.TotalMS)
		}
	}
	out := PublicResponse{
		WindowDays: days, MinimumSample: PublicMinSample, Benchmark: benchmark,
		Privacy: "Usage aggregates require at least 20 reviews; counts are shown in bands, small outcome groups and exact dates are suppressed.",
	}
	if total < PublicMinSample {
		return out
	}
	usage := &PublicUsage{SampleBand: countBand(total)}
	if approved >= 10 && blocked >= 10 {
		rate := int(math.Round(float64(approved)*20/float64(approved+blocked))) * 5
		usage.ApprovalRatePercent = &rate
	}
	for _, name := range []string{"Approved", "Blocked", "Errors", "Skipped"} {
		if statusCounts[name] >= 10 {
			usage.OutcomeBands = append(usage.OutcomeBands, PublicOutcome{Name: name, Band: countBand(statusCounts[name])})
		}
	}
	if len(durations) >= PublicMinSample {
		p95, _ := percentile(durations, .95)
		minutes := int(math.Round(float64(p95)/float64(time.Minute.Milliseconds())/5) * 5)
		usage.P95ReviewMinutes = &minutes
		p99, _ := percentile(durations, .99)
		p99Minutes := int(math.Round(float64(p99)/float64(time.Minute.Milliseconds())/5) * 5)
		usage.P99ReviewMinutes = &p99Minutes
	}
	out.Usage = usage
	return out
}

func uniqueRevisions(runs []*store.Review) []*store.Review {
	revisions := map[string]*store.Review{}
	for _, rv := range runs {
		revision := rv.HeadSHA
		if rv.Revision > 0 {
			revision = "revision-" + stringInt(rv.Revision)
		}
		if revision == "" {
			revision = rv.ID
		}
		current := revisions[revision]
		if current == nil || reviewTime(rv).After(reviewTime(current)) {
			revisions[revision] = rv
		}
	}
	unique := make([]*store.Review, 0, len(revisions))
	for _, rv := range revisions {
		unique = append(unique, rv)
	}
	sort.Slice(unique, func(i, j int) bool {
		if unique[i].Revision > 0 && unique[j].Revision > 0 && unique[i].Revision != unique[j].Revision {
			return unique[i].Revision < unique[j].Revision
		}
		return reviewTime(unique[i]).Before(reviewTime(unique[j]))
	})
	return unique
}

func scanCompleted(rv *store.Review) bool {
	for _, stage := range rv.Stages {
		if strings.EqualFold(stage.Name, "scan") {
			return stage.Status == "done"
		}
	}
	return false
}

func findingFingerprints(rv *store.Review) map[string]struct{} {
	fingerprints := make(map[string]struct{}, len(rv.Findings))
	for _, finding := range rv.Findings {
		key := strings.ToLower(strings.TrimSpace(finding.Source + "|" + finding.Rule + "|" + finding.File + "|" + finding.Message))
		fingerprints[key] = struct{}{}
	}
	return fingerprints
}

func countBand(count int) string {
	switch {
	case count < 10:
		return "suppressed"
	case count < 20:
		return "10-19"
	case count < 50:
		return "20-49"
	case count < 100:
		return "50-99"
	case count < 500:
		return "100-499"
	default:
		return "500+"
	}
}

func matchesRepo(rv *store.Review, filter string) bool {
	if filter == "" {
		return true
	}
	return strings.EqualFold(rv.Owner+"/"+rv.Repo, filter)
}

func reviewTime(rv *store.Review) time.Time {
	if rv.FinishedAt != nil {
		return rv.FinishedAt.UTC()
	}
	return rv.CreatedAt.UTC()
}

func percentile(values []int64, p float64) (int64, int) {
	if len(values) == 0 {
		return 0, 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	index := int(math.Ceil(p*float64(len(sorted)))) - 1
	if index < 0 {
		index = 0
	}
	return sorted[index], len(sorted)
}

func median(values []int64) (int64, int) {
	if len(values) == 0 {
		return 0, 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	return sorted[len(sorted)/2], len(sorted)
}

func percentileFloat(values []float64, p float64) (float64, int) {
	if len(values) == 0 {
		return 0, 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	index := int(math.Ceil(p*float64(len(sorted)))) - 1
	if index < 0 {
		index = 0
	}
	return sorted[index], len(sorted)
}

func medianFloat(values []float64) (float64, int) {
	if len(values) == 0 {
		return 0, 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	return sorted[len(sorted)/2], len(sorted)
}

func stringInt(v int) string {
	return strconv.Itoa(v)
}
