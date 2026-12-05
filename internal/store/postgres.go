package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lib/pq"
)

// PG stores reviews as JSONB documents next to the columns the queue needs.
// The reviews table is the work queue: workers claim rows with
// FOR UPDATE SKIP LOCKED, so any number of MergeCheck instances can share it.
type PG struct{ db *sql.DB }

var migrations = []string{
	`CREATE TABLE reviews (
		id              text PRIMARY KEY,
		owner           text NOT NULL,
		repo            text NOT NULL,
		number          int  NOT NULL,
		head_sha        text NOT NULL,
		installation_id bigint NOT NULL DEFAULT 0,
		status          text NOT NULL,
		created_at      timestamptz NOT NULL,
		run_after       timestamptz NOT NULL DEFAULT now(),
		lease_until     timestamptz,
		locked_by       text,
		attempts        int NOT NULL DEFAULT 0,
		data            jsonb NOT NULL
	);
	CREATE INDEX reviews_queue ON reviews (status, run_after, created_at);
	CREATE INDEX reviews_tenant ON reviews (installation_id, created_at DESC);
	CREATE UNIQUE INDEX reviews_active_commit ON reviews (owner, repo, number, head_sha) WHERE status IN ('queued','running');
	CREATE TABLE webhook_deliveries (id text PRIMARY KEY, received_at timestamptz NOT NULL DEFAULT now());
	CREATE TABLE audit_log (id bigserial PRIMARY KEY, at timestamptz NOT NULL, actor text NOT NULL, action text NOT NULL, target text, detail text);`,
	`ALTER TABLE reviews ADD COLUMN revision int NOT NULL DEFAULT 0;
	WITH first_heads AS (
		SELECT owner, repo, number, head_sha, MIN(created_at) AS first_seen
		FROM reviews GROUP BY owner, repo, number, head_sha
	), numbered_heads AS (
		SELECT owner, repo, number, head_sha,
			ROW_NUMBER() OVER (PARTITION BY owner, repo, number ORDER BY first_seen, head_sha)::int AS revision
		FROM first_heads
	)
	UPDATE reviews AS r SET revision=n.revision,
		data=jsonb_set(r.data, '{revision}', to_jsonb(n.revision), true)
	FROM numbered_heads AS n
	WHERE r.owner=n.owner AND r.repo=n.repo AND r.number=n.number AND r.head_sha=n.head_sha;`,
}

func OpenPG(dsn string) (*PG, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(20)
	db.SetConnMaxLifetime(30 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("postgres: %w", err)
	}
	p := &PG{db: db}
	return p, p.migrate()
}

func (p *PG) migrate() error {
	if _, err := p.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version int PRIMARY KEY)`); err != nil {
		return err
	}
	for i, m := range migrations {
		v := i + 1
		tx, err := p.db.Begin()
		if err != nil {
			return err
		}
		// advisory lock so two instances starting together don't race
		if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(727274)`); err != nil {
			tx.Rollback()
			return err
		}
		var n int
		_ = tx.QueryRow(`SELECT count(*) FROM schema_migrations WHERE version=$1`, v).Scan(&n)
		if n == 0 {
			if _, err := tx.Exec(m); err != nil {
				tx.Rollback()
				return fmt.Errorf("migration %d: %w", v, err)
			}
			if _, err := tx.Exec(`INSERT INTO schema_migrations (version) VALUES ($1)`, v); err != nil {
				tx.Rollback()
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func decode(data []byte) *Review {
	var r Review
	if json.Unmarshal(data, &r) != nil {
		return nil
	}
	return &r
}

func (p *PG) Insert(r *Review) (*Review, bool, error) {
	tx, err := p.db.Begin()
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext($1), hashtext($2))`,
		r.Owner, fmt.Sprintf("%s/%d", r.Repo, r.Number)); err != nil {
		return nil, false, err
	}
	var data []byte
	err = tx.QueryRow(`SELECT data FROM reviews WHERE owner=$1 AND repo=$2 AND number=$3 AND head_sha=$4
		AND status IN ('queued','running') LIMIT 1`, r.Owner, r.Repo, r.Number, r.HeadSHA).Scan(&data)
	if err == nil {
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		return decode(data), true, nil
	}
	if err != sql.ErrNoRows {
		return nil, false, err
	}
	var maxRevision, distinctHeads, previousRevision, sameHeadRows int
	err = tx.QueryRow(`SELECT COALESCE(MAX(revision), 0), COUNT(DISTINCT head_sha),
		COALESCE(MAX(revision) FILTER (WHERE head_sha=$4), 0),
		COUNT(*) FILTER (WHERE head_sha=$4)
		FROM reviews WHERE owner=$1 AND repo=$2 AND number=$3`,
		r.Owner, r.Repo, r.Number, r.HeadSHA).Scan(&maxRevision, &distinctHeads, &previousRevision, &sameHeadRows)
	if err != nil {
		return nil, false, err
	}
	r.Revision = nextRevision(maxRevision, distinctHeads, previousRevision, sameHeadRows > 0)
	b, err := json.Marshal(r)
	if err != nil {
		return nil, false, err
	}
	_, err = tx.Exec(`INSERT INTO reviews (id, owner, repo, number, head_sha, installation_id, status, created_at, revision, data)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		r.ID, r.Owner, r.Repo, r.Number, r.HeadSHA, r.InstallationID, r.Status, r.CreatedAt, r.Revision, b)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return clone(r), false, nil
}

func (p *PG) Update(id string, fn func(*Review)) error {
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var data []byte
	if err := tx.QueryRow(`SELECT data FROM reviews WHERE id=$1 FOR UPDATE`, id).Scan(&data); err != nil {
		return err
	}
	r := decode(data)
	if r == nil {
		return fmt.Errorf("corrupt review %s", id)
	}
	fn(r)
	b, _ := json.Marshal(r)
	if _, err := tx.Exec(`UPDATE reviews SET data=$2, status=$3 WHERE id=$1`, id, b, r.Status); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *PG) Get(id string) (*Review, bool) {
	var data []byte
	if p.db.QueryRow(`SELECT data FROM reviews WHERE id=$1`, id).Scan(&data) != nil {
		return nil, false
	}
	r := decode(data)
	return r, r != nil
}

func (p *PG) query(limit int, scope Scope) []*Review {
	q, args := `SELECT data FROM reviews`, []any{}
	if !scope.All {
		q += ` WHERE installation_id = ANY($1)`
		args = append(args, pq.Array(scope.Installations))
	}
	q += fmt.Sprintf(` ORDER BY created_at DESC LIMIT %d`, limit)
	rows, err := p.db.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*Review
	for rows.Next() {
		var data []byte
		if rows.Scan(&data) == nil {
			if r := decode(data); r != nil {
				out = append(out, r)
			}
		}
	}
	return out
}

func (p *PG) List(limit int, scope Scope) []*Review {
	out := p.query(limit, scope)
	for _, r := range out {
		r.LogTail = ""
	}
	return out
}

func (p *PG) Stats(scope Scope) Stats { return computeStats(p.query(5000, scope)) }

func (p *PG) Claim(worker string, lease time.Duration, maxAttempts int) (*Review, error) {
	for {
		tx, err := p.db.Begin()
		if err != nil {
			return nil, err
		}
		var id, status string
		var data []byte
		err = tx.QueryRow(`SELECT id, status, data FROM reviews
			WHERE (status='queued' AND run_after <= now()) OR (status='running' AND lease_until < now())
			ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id, &status, &data)
		if err == sql.ErrNoRows {
			tx.Rollback()
			return nil, nil
		}
		if err != nil {
			tx.Rollback()
			return nil, err
		}
		r := decode(data)
		if r == nil {
			tx.Rollback()
			return nil, fmt.Errorf("corrupt review %s", id)
		}
		if status == "running" && r.Attempts >= maxAttempts {
			t := time.Now().UTC()
			r.Status, r.Error, r.FinishedAt = "error", "gave up after repeated worker failures", &t
			b, _ := json.Marshal(r)
			if _, err := tx.Exec(`UPDATE reviews SET status='error', data=$2, locked_by=NULL WHERE id=$1`, id, b); err != nil {
				tx.Rollback()
				return nil, err
			}
			if err := tx.Commit(); err != nil {
				return nil, err
			}
			continue
		}
		r.Status, r.Error = "running", ""
		r.Attempts++
		b, _ := json.Marshal(r)
		if _, err := tx.Exec(`UPDATE reviews SET status='running', attempts=$2, locked_by=$3, data=$4,
			lease_until = now() + ($5::float8 * interval '1 second') WHERE id=$1`, id, r.Attempts, worker, b, lease.Seconds()); err != nil {
			tx.Rollback()
			return nil, err
		}
		return r, tx.Commit()
	}
}

func (p *PG) Heartbeat(id, worker string, lease time.Duration) error {
	res, err := p.db.Exec(`UPDATE reviews SET lease_until = now() + ($3::float8 * interval '1 second')
		WHERE id=$1 AND locked_by=$2 AND status='running'`, id, worker, lease.Seconds())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (p *PG) Release(id string, after time.Duration) error {
	_, err := p.db.Exec(`UPDATE reviews SET status='queued', locked_by=NULL, lease_until=NULL,
		run_after = now() + ($2::float8 * interval '1 second'), data = jsonb_set(data,'{status}','"queued"') WHERE id=$1`, id, after.Seconds())
	return err
}

func (p *PG) Depth() (q, r int) {
	_ = p.db.QueryRow(`SELECT count(*) FILTER (WHERE status='queued'), count(*) FILTER (WHERE status='running') FROM reviews`).Scan(&q, &r)
	return
}

func (p *PG) SeenDelivery(id string) (bool, error) {
	res, err := p.db.Exec(`INSERT INTO webhook_deliveries (id) VALUES ($1) ON CONFLICT DO NOTHING`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 0, nil
}

func (p *PG) Audit(e AuditEntry) error {
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	_, err := p.db.Exec(`INSERT INTO audit_log (at, actor, action, target, detail) VALUES ($1,$2,$3,$4,$5)`,
		e.Time, e.Actor, e.Action, e.Target, e.Detail)
	return err
}

func (p *PG) AuditList(limit int) []AuditEntry {
	if limit <= 0 {
		limit = 200
	}
	rows, err := p.db.Query(`SELECT at, actor, action, coalesce(target,''), coalesce(detail,'') FROM audit_log ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if rows.Scan(&e.Time, &e.Actor, &e.Action, &e.Target, &e.Detail) == nil {
			out = append(out, e)
		}
	}
	return out
}

func (p *PG) Ping() error  { return p.db.Ping() }
func (p *PG) Close() error { return p.db.Close() }
