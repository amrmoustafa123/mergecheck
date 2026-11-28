package loadtest

import (
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// Worker runs concurrent HTTP load tests against a target URL.
type Worker struct {
	Concurrency int
	Duration    time.Duration
}

// Result holds the outcome of a load test run.
type Result struct {
	TotalRequests  int
	Successful     int
	Failed         int
	P95LatencyMs   float64
	P99LatencyMs   float64
	AvgLatencyMs   float64
	RequestsPerSec float64
	PeakMemoryMB   float64
}

// NewWorker creates a load test worker.
func NewWorker(concurrency int, duration time.Duration) *Worker {
	return &Worker{
		Concurrency: concurrency,
		Duration:    duration,
	}
}

// Run executes a load test against the target URL and returns results.
func (w *Worker) Run(targetURL string) (*Result, error) {
	var (
		mu        sync.Mutex
		latencies []time.Duration
		success   int
		failed    int
	)

	start := time.Now()
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})

	// Launch concurrent workers
	var wg sync.WaitGroup
	for i := 0; i < w.Concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			client := &http.Client{Timeout: 10 * time.Second}
			for {
				select {
				case <-stopCh:
					return
				default:
				}
				reqStart := time.Now()
				resp, err := client.Get(targetURL)
				if err != nil {
					mu.Lock()
					failed++
					mu.Unlock()
					continue
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				latency := time.Since(reqStart)
				mu.Lock()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					success++
				} else {
					failed++
				}
				latencies = append(latencies, latency)
				mu.Unlock()
			}
		}()
	}

	// Run for the specified duration
	time.Sleep(w.Duration)
	close(stopCh)
	wg.Wait()
	close(doneCh)

	total := success + failed
	elapsed := time.Since(start).Seconds()

	// Calculate latency percentiles
	result := &Result{
		TotalRequests:  total,
		Successful:     success,
		Failed:         failed,
		RequestsPerSec: float64(total) / elapsed,
	}

	if len(latencies) > 0 {
		result.P95LatencyMs = float64(percentile(latencies, 95)) / 1e6
		result.P99LatencyMs = float64(percentile(latencies, 99)) / 1e6
		result.AvgLatencyMs = float64(avg(latencies)) / 1e6
	}

	logResult(result)
	return result, nil
}

// percentile computes the p-th percentile of a sorted slice of durations.
func percentile(latencies []time.Duration, p float64) time.Duration {
	sorted := make([]time.Duration, len(latencies))
	copy(sorted, latencies)
	sortDurations(sorted)
	idx := int(float64(len(sorted)) * p / 100.0)
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func avg(latencies []time.Duration) time.Duration {
	var total time.Duration
	for _, l := range latencies {
		total += l
	}
	return time.Duration(int64(total) / int64(len(latencies)))
}

func sortDurations(s []time.Duration) {
	for i := 0; i < len(s); i++ {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
}

func logResult(r *Result) {
	fmt.Printf("Load test results: %d requests (%.0f/s), %d success, %d failed, p95=%.2fms, p99=%.2fms\n",
		r.TotalRequests, r.RequestsPerSec, r.Successful, r.Failed, r.P95LatencyMs, r.P99LatencyMs)
}
