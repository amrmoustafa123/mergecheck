// Package store holds review records, the durable work queue, webhook
// idempotency keys and the audit log. Two implementations share one contract:
// a JSON-file store for single-node use and Postgres for real deployments.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"sort"
	"time"
)

var ErrLeaseLost = errors.New("lease lost: another worker owns this review")

type Stage struct {
	Name       string `json:"name"`
	Status     string `json:"status"` // pending|running|done|failed|skipped
	DurationMS int64  `json:"duration_ms"`
	Detail     string `json:"detail,omitempty"`
}

type Finding struct {
	Rule     string `json:"rule"`
	Source   string `json:"source,omitempty"` // builtin|semgrep|gitleaks
	Severity string `json:"severity"`         // high|medium|low
	File     string `json:"file"`
	Line     int    `json:"line"`
	Message  string `json:"message"`
	Snippet  string `json:"snippet,omitempty"`
}

type AIComment struct {
	File       string `json:"file"`
	Line       int    `json:"line"`
	Severity   string `json:"severity"`
	Message    string `json:"message"`
	Blocking   bool   `json:"blocking"`
	Confidence string `json:"confidence,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
}

type Metrics struct {
	TotalMS       int64    `json:"total_ms"`
	Language      string   `json:"language,omitempty"`
	TestCommand   string   `json:"test_command,omitempty"`
	TestsStatus   string   `json:"tests_status"` // passed|failed|timeout|skipped|error
	TestMS        int64    `json:"test_ms"`
	PeakMemMB     float64  `json:"peak_mem_mb"`
	CPUTimeMS     int64    `json:"cpu_time_ms"`
	CPUTracked    bool     `json:"cpu_tracked"`
	LoadStatus    string   `json:"load_status,omitempty"` // passed|failed|timeout|skipped
	LoadMS        int64    `json:"load_ms,omitempty"`
	LoadRequests  int64    `json:"load_requests,omitempty"`
	LoadErrors    int64    `json:"load_errors,omitempty"`
	LoadRPS       float64  `json:"load_rps,omitempty"`
	LoadP50MS     int64    `json:"load_p50_ms,omitempty"`
	LoadP95MS     int64    `json:"load_p95_ms,omitempty"`
	LoadP99MS     int64    `json:"load_p99_ms,omitempty"`
	LoadMaxMS     int64    `json:"load_max_ms,omitempty"`
	SecurityScans []string `json:"security_scans,omitempty"`
	FilesChanged  int      `json:"files_changed"`
	Additions     int      `json:"additions"`
	Deletions     int      `json:"deletions"`
}

type Review struct {
	ID             string      `json:"id"`
	Owner          string      `json:"owner"`
	Repo           string      `json:"repo"`
	Number         int         `json:"number"`
	Revision       int         `json:"revision"`
	Title          string      `json:"title"`
	Author         string      `json:"author"`
	HeadSHA        string      `json:"head_sha"`
	BaseRef        string      `json:"base_ref,omitempty"`
	URL            string      `json:"url"`
	InstallationID int64       `json:"installation_id,omitempty"` // tenant: the GitHub App installation
	Status         string      `json:"status"`                    // queued|running|done|error
	Attempts       int         `json:"attempts"`
	Verdict        string      `json:"verdict,omitempty"`
	Summary        string      `json:"summary,omitempty"`
	Reasons        []string    `json:"reasons,omitempty"`
	AIModel        string      `json:"ai_model,omitempty"`
	ConfigSource   string      `json:"config_source,omitempty"` // "base branch" or "defaults"
	Stages         []Stage     `json:"stages"`
	Findings       []Finding   `json:"findings"`
	AIComments     []AIComment `json:"ai_comments"`
	Metrics        Metrics     `json:"metrics"`
	LogTail        string      `json:"log_tail,omitempty"`
	CommentURL     string      `json:"comment_url,omitempty"`
	Error          string      `json:"error,omitempty"`
	CreatedAt      time.Time   `json:"created_at"`
	StartedAt      *time.Time  `json:"started_at,omitempty"`
	FirstStartedAt *time.Time  `json:"first_started_at,omitempty"`
	FinishedAt     *time.Time  `json:"finished_at,omitempty"`
}

func nextRevision(maxRevision, distinctHeads, previousRevision int, sameHead bool) int {
	latest := maxRevision
	if distinctHeads > latest {
		latest = distinctHeads
	}
	if sameHead {
		if previousRevision > 0 {
			return previousRevision
		}
		return latest
	}
	return latest + 1
}

// Scope limits which tenants' reviews a caller can see.
type Scope struct {
	All           bool
	Installations []int64
}

func (s Scope) Allows(r *Review) bool {
	if s.All {
		return true
	}
	for _, id := range s.Installations {
		if id == r.InstallationID {
			return true
		}
	}
	return false
}

type AuditEntry struct {
	Time   time.Time `json:"time"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Target string    `json:"target,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

// Repo is the storage and queue contract.
type Repo interface {
	// Insert queues a review. If an unfinished review exists for the same
	// commit it returns that one and true instead.
	Insert(r *Review) (*Review, bool, error)
	Update(id string, fn func(*Review)) error
	Get(id string) (*Review, bool)
	List(limit int, scope Scope) []*Review
	Stats(scope Scope) Stats

	// Claim leases the oldest runnable review (queued, or running with an
	// expired lease). Reviews that exhausted maxAttempts are failed instead.
	Claim(worker string, lease time.Duration, maxAttempts int) (*Review, error)
	Heartbeat(id, worker string, lease time.Duration) error
	Release(id string, retryAfter time.Duration) error // back to queued
	Depth() (queued, running int)

	SeenDelivery(id string) (bool, error) // records id; true if already seen
	Audit(e AuditEntry) error
	AuditList(limit int) []AuditEntry
	Ping() error
	Close() error
}

func NewID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type Stats struct {
	Total         int     `json:"total"`
	Approved      int     `json:"approved"`
	Blocked       int     `json:"blocked"`
	Errored       int     `json:"errored"`
	Active        int     `json:"active"`
	BlockRate     float64 `json:"block_rate"`
	MedianMS      int64   `json:"median_ms"`
	P95MS         int64   `json:"p95_ms"`
	FindingsTotal int     `json:"findings_total"`
	HighFindings  int     `json:"high_findings"`
	LinesScanned  int     `json:"lines_scanned"`
	TestsRun      int     `json:"tests_run"`
	TestsFailed   int     `json:"tests_failed"`
	AvgPeakMemMB  float64 `json:"avg_peak_mem_mb"`
}

func computeStats(items []*Review) Stats {
	var st Stats
	var durs []int64
	var memSum float64
	var memN int
	for _, r := range items {
		st.Total++
		switch {
		case r.Status == "queued" || r.Status == "running":
			st.Active++
			continue
		case r.Status == "error":
			st.Errored++
			continue
		case r.Verdict == "APPROVE":
			st.Approved++
		case r.Verdict == "BLOCK":
			st.Blocked++
		}
		durs = append(durs, r.Metrics.TotalMS)
		st.FindingsTotal += len(r.Findings)
		st.LinesScanned += r.Metrics.Additions + r.Metrics.Deletions
		for _, f := range r.Findings {
			if f.Severity == "high" {
				st.HighFindings++
			}
		}
		switch r.Metrics.TestsStatus {
		case "passed", "failed", "timeout":
			st.TestsRun++
			if r.Metrics.TestsStatus != "passed" {
				st.TestsFailed++
			}
			if r.Metrics.PeakMemMB > 0 {
				memSum += r.Metrics.PeakMemMB
				memN++
			}
		}
	}
	if done := st.Approved + st.Blocked; done > 0 {
		st.BlockRate = float64(st.Blocked) / float64(done)
	}
	if n := len(durs); n > 0 {
		sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
		st.MedianMS = durs[n/2]
		st.P95MS = durs[int(math.Ceil(0.95*float64(n)))-1]
	}
	if memN > 0 {
		st.AvgPeakMemMB = memSum / float64(memN)
	}
	return st
}
