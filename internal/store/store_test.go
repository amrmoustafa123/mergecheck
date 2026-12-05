package store

import (
	"database/sql"
	"os"
	"testing"
	"time"
)

func review(id string, num int, inst int64) *Review {
	return &Review{ID: id, Owner: "o", Repo: "r", Number: num, HeadSHA: "sha" + id, InstallationID: inst,
		Status: "queued", CreatedAt: time.Now().UTC(), Stages: []Stage{}, Findings: []Finding{}, AIComments: []AIComment{}}
}

// suite is the contract every Repo implementation must satisfy.
func suite(t *testing.T, s Repo) {
	t.Helper()
	a := review("a"+NewID(), 1, 10)
	if _, dup, err := s.Insert(a); err != nil || dup {
		t.Fatalf("insert: %v dup=%v", err, dup)
	}
	again := review("b"+NewID(), 1, 10)
	again.HeadSHA = a.HeadSHA
	if ex, dup, _ := s.Insert(again); !dup || ex.ID != a.ID {
		t.Fatalf("same commit must dedupe, got dup=%v", dup)
	}
	b := review("c"+NewID(), 2, 20)
	b.CreatedAt = b.CreatedAt.Add(time.Second)
	s.Insert(b)

	// scope
	if got := s.List(10, Scope{Installations: []int64{20}}); len(got) != 1 || got[0].ID != b.ID {
		t.Fatalf("scope filter failed: %+v", got)
	}
	if got := s.List(10, Scope{All: true}); len(got) < 2 {
		t.Fatal("All scope should see everything")
	}

	// queue: oldest first, exclusive
	c1, err := s.Claim("w1", time.Minute, 3)
	if err != nil || c1 == nil || c1.ID != a.ID || c1.Attempts != 1 || c1.Status != "running" {
		t.Fatalf("claim 1: %+v %v", c1, err)
	}
	c2, _ := s.Claim("w2", time.Minute, 3)
	if c2 == nil || c2.ID != b.ID {
		t.Fatalf("claim 2 should get the other review: %+v", c2)
	}
	if c3, _ := s.Claim("w3", time.Minute, 3); c3 != nil {
		t.Fatalf("nothing left to claim, got %+v", c3)
	}
	if q, r := s.Depth(); q != 0 || r != 2 {
		t.Fatalf("depth q=%d r=%d", q, r)
	}
	if err := s.Heartbeat(a.ID, "w1", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := s.Heartbeat(a.ID, "intruder", time.Minute); err != ErrLeaseLost {
		t.Fatalf("heartbeat from non-owner: %v", err)
	}

	// release with delay, then runnable
	s.Release(a.ID, 150*time.Millisecond)
	if c, _ := s.Claim("w1", time.Minute, 3); c != nil && c.ID == a.ID {
		t.Fatal("released review must wait for its retry delay")
	}
	time.Sleep(250 * time.Millisecond)
	if c, _ := s.Claim("w1", 50*time.Millisecond, 3); c == nil || c.ID != a.ID || c.Attempts != 2 {
		t.Fatalf("retry claim: %+v", c)
	}

	// lease expiry: another worker takes over, until attempts run out
	time.Sleep(120 * time.Millisecond)
	c, _ := s.Claim("w2", 50*time.Millisecond, 3)
	if c == nil || c.ID != a.ID || c.Attempts != 3 {
		t.Fatalf("expired lease should be reclaimed: %+v", c)
	}
	time.Sleep(120 * time.Millisecond)
	if c, _ := s.Claim("w3", time.Minute, 3); c != nil && c.ID == a.ID {
		t.Fatal("review past max attempts must not run again")
	}
	if got, _ := s.Get(a.ID); got.Status != "error" {
		t.Fatalf("exhausted review should be failed, got %s", got.Status)
	}

	// update + stats
	s.Update(b.ID, func(r *Review) {
		r.Status, r.Verdict = "done", "BLOCK"
		r.Metrics = Metrics{TotalMS: 4000, TestsStatus: "failed"}
		r.Findings = []Finding{{Severity: "high"}}
	})
	st := s.Stats(Scope{Installations: []int64{20}})
	if st.Blocked != 1 || st.HighFindings != 1 || st.MedianMS != 4000 || st.TestsFailed != 1 {
		t.Fatalf("stats: %+v", st)
	}

	// webhook idempotency and audit
	d := "delivery-" + NewID()
	if seen, _ := s.SeenDelivery(d); seen {
		t.Fatal("first delivery must not be seen")
	}
	if seen, _ := s.SeenDelivery(d); !seen {
		t.Fatal("redelivery must be seen")
	}
	s.Audit(AuditEntry{Actor: "alice", Action: "review.submit", Target: "o/r#1"})
	if l := s.AuditList(5); len(l) == 0 || l[0].Actor != "alice" {
		t.Fatalf("audit: %+v", l)
	}
	if err := s.Ping(); err != nil {
		t.Fatal(err)
	}

	first := review("rev1-"+NewID(), 3, 10)
	first.HeadSHA = "first-head"
	if got, duplicate, err := s.Insert(first); err != nil || duplicate || got.Revision != 1 {
		t.Fatalf("first PR revision: %+v duplicate=%v err=%v", got, duplicate, err)
	}
	if err := s.Update(first.ID, func(r *Review) { r.Status = "done" }); err != nil {
		t.Fatal(err)
	}
	second := review("rev2-"+NewID(), 3, 10)
	second.HeadSHA = "second-head"
	if got, duplicate, err := s.Insert(second); err != nil || duplicate || got.Revision != 2 {
		t.Fatalf("second PR revision: %+v duplicate=%v err=%v", got, duplicate, err)
	}
	if err := s.Update(second.ID, func(r *Review) { r.Status = "done" }); err != nil {
		t.Fatal(err)
	}
	recheck := review("rev3-"+NewID(), 3, 10)
	recheck.HeadSHA = first.HeadSHA
	if got, duplicate, err := s.Insert(recheck); err != nil || duplicate || got.Revision != 1 {
		t.Fatalf("rechecking the same commit must preserve its revision: %+v duplicate=%v err=%v", got, duplicate, err)
	}
}

func TestFileStore(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	suite(t, s)
}

func TestFileStoreRestartRequeues(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	r := review("x", 5, 0)
	s.Insert(r)
	s.Claim("w", time.Minute, 3)
	s2, _ := Open(dir)
	if got, _ := s2.Get("x"); got.Status != "queued" {
		t.Fatalf("interrupted review should be queued again, got %s", got.Status)
	}
}

func TestPostgres(t *testing.T) {
	dsn := os.Getenv("PG_TEST_DSN")
	if dsn == "" {
		t.Skip("set PG_TEST_DSN to run the Postgres suite")
	}
	db, _ := sql.Open("postgres", dsn)
	db.Exec(`DROP TABLE IF EXISTS reviews, webhook_deliveries, audit_log, schema_migrations`)
	db.Close()
	s, err := OpenPG(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	suite(t, s)
	if s2, err := OpenPG(dsn); err != nil { // migrating twice must be a no-op
		t.Fatal(err)
	} else {
		s2.Close()
	}
}
