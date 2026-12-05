package store

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const maxKept = 500

type item struct {
	r          *Review
	lockedBy   string
	leaseUntil time.Time
	runAfter   time.Time
}

// File is a single-node store: everything in memory, reviews persisted to
// reviews.json, audit entries appended to audit.jsonl.
type File struct {
	mu         sync.Mutex
	path       string
	auditPath  string
	items      map[string]*item
	deliveries map[string]bool
	audit      []AuditEntry
}

func Open(dir string) (*File, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &File{path: filepath.Join(dir, "reviews.json"), auditPath: filepath.Join(dir, "audit.jsonl"),
		items: map[string]*item{}, deliveries: map[string]bool{}}
	b, err := os.ReadFile(s.path)
	switch {
	case err == nil:
		var list []*Review
		if err := json.Unmarshal(b, &list); err != nil {
			return nil, err
		}
		for _, r := range list {
			if r.Status == "running" { // the process died mid-review: make it runnable again
				r.Status = "queued"
			}
			s.items[r.ID] = &item{r: r}
		}
	case !os.IsNotExist(err):
		return nil, err
	}
	if f, err := os.Open(s.auditPath); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var e AuditEntry
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				s.audit = append(s.audit, e)
			}
		}
		f.Close()
	}
	return s, nil
}

func (s *File) save() {
	list := make([]*Review, 0, len(s.items))
	for _, it := range s.items {
		list = append(list, it.r)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
	if len(list) > maxKept {
		for _, r := range list[maxKept:] {
			if r.Status == "done" || r.Status == "error" {
				delete(s.items, r.ID)
			}
		}
		list = list[:maxKept]
	}
	b, err := json.Marshal(list)
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, s.path)
	}
}

func clone(r *Review) *Review {
	b, _ := json.Marshal(r)
	var c Review
	_ = json.Unmarshal(b, &c)
	return &c
}

func (s *File) Insert(r *Review) (*Review, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	maxRevision, distinctHeads, previousRevision := 0, map[string]bool{}, 0
	sameHead := false
	for _, it := range s.items {
		o := it.r
		if o.Owner != r.Owner || o.Repo != r.Repo || o.Number != r.Number {
			continue
		}
		if o.HeadSHA != "" {
			distinctHeads[o.HeadSHA] = true
		}
		if o.Revision > maxRevision {
			maxRevision = o.Revision
		}
		if o.HeadSHA == r.HeadSHA {
			sameHead = true
			if o.Revision > previousRevision {
				previousRevision = o.Revision
			}
			if o.Status == "queued" || o.Status == "running" {
				return clone(o), true, nil
			}
		}
	}
	r.Revision = nextRevision(maxRevision, len(distinctHeads), previousRevision, sameHead)
	s.items[r.ID] = &item{r: clone(r)}
	s.save()
	return clone(r), false, nil
}

func (s *File) Update(id string, fn func(*Review)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok {
		return os.ErrNotExist
	}
	fn(it.r)
	s.save()
	return nil
}

func (s *File) Get(id string) (*Review, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok {
		return nil, false
	}
	return clone(it.r), true
}

func (s *File) scoped(scope Scope) []*Review {
	out := make([]*Review, 0, len(s.items))
	for _, it := range s.items {
		if scope.Allows(it.r) {
			out = append(out, it.r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func (s *File) List(limit int, scope Scope) []*Review {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.scoped(scope)
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	out := make([]*Review, len(all))
	for i, r := range all {
		c := clone(r)
		c.LogTail = ""
		out[i] = c
	}
	return out
}

func (s *File) Stats(scope Scope) Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return computeStats(s.scoped(scope))
}

func (s *File) Claim(worker string, lease time.Duration, maxAttempts int) (*Review, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	var pick *item
	for _, it := range s.items {
		runnable := (it.r.Status == "queued" && !it.runAfter.After(now)) ||
			(it.r.Status == "running" && it.leaseUntil.Before(now))
		if !runnable {
			continue
		}
		if it.r.Status == "running" && it.r.Attempts >= maxAttempts { // worker died too many times
			t := now.UTC()
			it.r.Status, it.r.Error, it.r.FinishedAt = "error", "gave up after repeated worker failures", &t
			s.save()
			continue
		}
		if pick == nil || it.r.CreatedAt.Before(pick.r.CreatedAt) {
			pick = it
		}
	}
	if pick == nil {
		return nil, nil
	}
	pick.r.Status, pick.r.Error = "running", ""
	pick.r.Attempts++
	pick.lockedBy, pick.leaseUntil = worker, now.Add(lease)
	s.save()
	return clone(pick.r), nil
}

func (s *File) Heartbeat(id, worker string, lease time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok || it.lockedBy != worker || it.r.Status != "running" {
		return ErrLeaseLost
	}
	it.leaseUntil = time.Now().Add(lease)
	return nil
}

func (s *File) Release(id string, after time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok {
		return os.ErrNotExist
	}
	it.r.Status, it.lockedBy, it.runAfter = "queued", "", time.Now().Add(after)
	s.save()
	return nil
}

func (s *File) Depth() (q, r int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range s.items {
		switch it.r.Status {
		case "queued":
			q++
		case "running":
			r++
		}
	}
	return
}

func (s *File) SeenDelivery(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deliveries[id] {
		return true, nil
	}
	s.deliveries[id] = true
	return false, nil
}

func (s *File) Audit(e AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	s.audit = append(s.audit, e)
	f, err := os.OpenFile(s.auditPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	b, _ := json.Marshal(e)
	_, err = f.Write(append(b, '\n'))
	return err
}

func (s *File) AuditList(limit int) []AuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.audit)
	if limit <= 0 || limit > n {
		limit = n
	}
	out := make([]AuditEntry, 0, limit)
	for i := n - 1; i >= n-limit; i-- {
		out = append(out, s.audit[i])
	}
	return out
}

func (s *File) Ping() error  { return nil }
func (s *File) Close() error { return nil }
