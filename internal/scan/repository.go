package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	ms "github.com/Masterminds/semver/v3"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/job"
)

const jobType = "scan_package"

var npmName = regexp.MustCompile(`^(?:@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)

type Repository struct{ pool *pgxpool.Pool }

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

func (r *Repository) Create(ctx context.Context, req Request) (string, error) {
	if err := Validate(req); err != nil {
		return "", err
	}
	id := job.NewJobID()
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	config := `{"resolver":"npm-registry-v1","installed_tree":false,"single_process":true}`
	_, err = tx.Exec(ctx, `INSERT INTO scans(id,root_name,requested_version,local_root,configuration) VALUES($1,$2,$3,$4,$5::jsonb)`, id, req.Name, req.Version, req.Local, config)
	if err != nil {
		return "", err
	}
	if req.Local {
		if req.Version != "" {
			return "", errors.New("local root version must be empty")
		}
		_, err = tx.Exec(ctx, `INSERT INTO scan_packages(scan_id,ecosystem,name,version,metadata,observed_at) VALUES($1,'local',$2,'','{}',NOW())`, id, req.Name)
		if err != nil {
			return "", err
		}
		for _, dep := range req.Dependencies {
			if err = insertWork(ctx, tx, id, Payload{Name: dep.Name, Version: dep.Range, FromName: req.Name, Kind: dep.Kind}); err != nil {
				return "", err
			}
		}
	} else {
		if err = insertWork(ctx, tx, id, Payload{Name: req.Name, Version: req.Version, Kind: "root"}); err != nil {
			return "", err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	return id, nil
}

func insertWork(ctx context.Context, tx pgx.Tx, scanID string, p Payload) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO jobs(id,type,payload,scan_id,dedup_key,max_attempts) VALUES($1,$2,$3::jsonb,$4,$5,$6) ON CONFLICT DO NOTHING`, job.NewJobID(), jobType, string(data), scanID, string(data), job.DefaultMaxAttempts)
	return err
}

// claim is called only by an available worker. No startup prefetch or recursive
// channel sends can consume dispatch capacity.
func (r *Repository) claim(ctx context.Context, scanID string) (job.Job, bool, error) {
	var j job.Job
	err := r.pool.QueryRow(ctx, `WITH next AS (
 SELECT id FROM jobs WHERE scan_id=$1 AND type=$2 AND status='pending' AND scheduled_at<=NOW()
 ORDER BY scheduled_at,created_at FOR UPDATE SKIP LOCKED LIMIT 1)
 UPDATE jobs j SET status='running' FROM next WHERE j.id=next.id
 RETURNING j.id,j.type,j.payload,j.attempts,j.max_attempts,j.scheduled_at`, scanID, jobType).Scan(&j.ID, &j.Type, &j.Payload, &j.Attempts, &j.MaxAttempts, &j.ScheduledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return j, false, nil
	}
	j.Status = job.StatusRunning
	return j, err == nil, err
}

// commit records the incoming exact edge even for an existing node (diamonds,
// cycles). Expansion happens once per unique version inside this transaction.
func (r *Repository) commit(ctx context.Context, scanID string, j job.Job, p Payload, meta *auditor.PackageMetadata) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Serialize graph expansion for this scan, not external network requests.
	var locked string
	if err = tx.QueryRow(ctx, `SELECT id FROM scans WHERE id=$1 FOR UPDATE`, scanID).Scan(&locked); err != nil {
		return err
	}
	var state string
	if err = tx.QueryRow(ctx, `SELECT status FROM jobs WHERE id=$1 AND scan_id=$2 FOR UPDATE`, j.ID, scanID).Scan(&state); err != nil {
		return err
	}
	if state == "completed" {
		return nil
	} // duplicate delivery: previous transaction won
	if state != "running" {
		return fmt.Errorf("job %s is not running", j.ID)
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO scan_packages(scan_id,name,version,metadata,observed_at) VALUES($1,$2,$3,$4::jsonb,NOW()) ON CONFLICT DO NOTHING`, scanID, meta.Name, meta.Version, string(data))
	if err != nil {
		return err
	}
	if p.FromName != "" {
		_, err = tx.Exec(ctx, `INSERT INTO dependency_edges(scan_id,from_name,from_version,to_name,to_version,declared_range,kind) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, scanID, p.FromName, p.FromVersion, meta.Name, meta.Version, p.Version, p.Kind)
		if err != nil {
			return err
		}
	}
	if tag.RowsAffected() > 0 {
		for name, version := range meta.Dependencies {
			err = insertWork(ctx, tx, scanID, Payload{Name: name, Version: version, FromName: meta.Name, FromVersion: meta.Version, Kind: "production"})
			if err != nil {
				return err
			}
		}
	}
	_, err = tx.Exec(ctx, `UPDATE jobs SET status='completed' WHERE id=$1 AND scan_id=$2`, j.ID, scanID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *Repository) fail(ctx context.Context, scanID string, j job.Job, p Payload, cause error, delay time.Duration) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var state string
	if err = tx.QueryRow(ctx, `SELECT status FROM jobs WHERE id=$1 AND scan_id=$2 FOR UPDATE`, j.ID, scanID).Scan(&state); err != nil {
		return err
	}
	// An already committed or rescheduled delivery cannot create a second
	// terminal record. M1 has a single executor; leases remain a later concern.
	if state != "running" {
		return nil
	}
	j.Attempts++
	if j.Attempts < j.MaxAttempts {
		_, err = tx.Exec(ctx, `UPDATE jobs SET status='pending',attempts=$2,scheduled_at=NOW()+$3::interval WHERE id=$1 AND scan_id=$4 AND status='running'`, j.ID, j.Attempts, fmt.Sprintf("%f seconds", delay.Seconds()), scanID)
	} else {
		_, err = tx.Exec(ctx, `UPDATE jobs SET status='dead_lettered',attempts=$2 WHERE id=$1 AND scan_id=$3 AND status='running'`, j.ID, j.Attempts, scanID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO dlq(job_id,job_type,payload,attempts,error) VALUES($1,$2,$3::jsonb,$4,$5)`, j.ID, j.Type, string(j.Payload), j.Attempts, cause.Error())
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO unresolved_dependencies(scan_id,job_id,from_name,from_version,name,declared_range,kind,reason) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`, scanID, j.ID, p.FromName, p.FromVersion, p.Name, p.Version, p.Kind, cause.Error())
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Refresh derives traversal status from durable work, including future retries.
// M1 does not evaluate security; a completed traversal is never a safety claim.
func (r *Repository) Refresh(ctx context.Context, id string) (Status, error) {
	_, err := r.pool.Exec(ctx, `WITH counts AS (
 SELECT count(*) FILTER(WHERE status IN ('pending','running')) active,
 count(*) FILTER(WHERE status='dead_lettered') dead FROM jobs WHERE scan_id=$1),
 result AS (SELECT CASE WHEN active>0 THEN 'running'
 WHEN dead>0 AND EXISTS(SELECT 1 FROM scan_packages WHERE scan_id=$1 AND ecosystem='npm') THEN 'partial'
 WHEN dead>0 THEN 'failed' ELSE 'completed' END state FROM counts)
 UPDATE scans SET status=result.state,
 started_at=COALESCE(started_at,NOW()),
 finished_at=CASE WHEN result.state='running' THEN NULL ELSE COALESCE(finished_at,NOW()) END,
 coverage=jsonb_build_object('traversal',CASE WHEN result.state='completed' THEN 'complete' WHEN result.state='running' THEN 'unknown' ELSE 'incomplete' END,'security','not_evaluated')
 FROM result WHERE id=$1`, id)
	if err != nil {
		return Status{}, err
	}
	return r.Status(ctx, id)
}
func (r *Repository) Status(ctx context.Context, id string) (Status, error) {
	var s Status
	err := r.pool.QueryRow(ctx, `SELECT s.id,s.root_name,s.requested_version,s.local_root,s.status,s.coverage,s.created_at,s.started_at,s.finished_at,
 (SELECT count(*) FROM jobs WHERE scan_id=s.id AND status='pending'),
 (SELECT count(*) FROM jobs WHERE scan_id=s.id AND status='running'),
 (SELECT count(*) FROM jobs WHERE scan_id=s.id AND status='completed'),
 (SELECT count(*) FROM jobs WHERE scan_id=s.id AND status='dead_lettered')
 FROM scans s WHERE s.id=$1`, id).Scan(&s.ID, &s.RootName, &s.RequestedVersion, &s.LocalRoot, &s.State, &s.Coverage, &s.CreatedAt, &s.StartedAt, &s.FinishedAt, &s.Pending, &s.Running, &s.Completed, &s.DeadLettered)
	return s, err
}

func (r *Repository) Graph(ctx context.Context, id string) (Graph, error) {
	g := Graph{Nodes: []Node{}, Edges: []Edge{}, Unresolved: []Unresolved{}}
	if _, err := r.Status(ctx, id); err != nil {
		return g, err
	}
	rows, err := r.pool.Query(ctx, `SELECT ecosystem,name,version,metadata,observed_at FROM scan_packages WHERE scan_id=$1 ORDER BY name,version`, id)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var n Node
		var data []byte
		if err = rows.Scan(&n.Ecosystem, &n.Name, &n.Version, &data, &n.ObservedAt); err != nil {
			rows.Close()
			return g, err
		}
		if err = json.Unmarshal(data, &n.Metadata); err != nil {
			rows.Close()
			return g, err
		}
		g.Nodes = append(g.Nodes, n)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return g, err
	}
	rows, err = r.pool.Query(ctx, `SELECT from_name,from_version,to_name,to_version,declared_range,kind FROM dependency_edges WHERE scan_id=$1 ORDER BY from_name,from_version,to_name,to_version`, id)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var e Edge
		if err = rows.Scan(&e.FromName, &e.FromVersion, &e.ToName, &e.ToVersion, &e.DeclaredRange, &e.Kind); err != nil {
			rows.Close()
			return g, err
		}
		g.Edges = append(g.Edges, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return g, err
	}
	rows, err = r.pool.Query(ctx, `SELECT from_name,from_version,name,declared_range,kind,reason FROM unresolved_dependencies WHERE scan_id=$1 ORDER BY job_id`, id)
	if err != nil {
		return g, err
	}
	defer rows.Close()
	for rows.Next() {
		var u Unresolved
		if err = rows.Scan(&u.FromName, &u.FromVersion, &u.Name, &u.DeclaredRange, &u.Kind, &u.Reason); err != nil {
			return g, err
		}
		g.Unresolved = append(g.Unresolved, u)
	}
	return g, rows.Err()
}

// Validate checks submission input without opening a database transaction.
func Validate(req Request) error {
	if req.Name == "" {
		return errors.New("scan root name is required")
	}
	if !req.Local {
		if len(req.Name) > 214 || !npmName.MatchString(req.Name) {
			return errors.New("invalid npm package name")
		}
		if _, err := ms.StrictNewVersion(req.Version); err != nil {
			return fmt.Errorf("root requires an exact version: %w", err)
		}
	}
	if req.Local && req.Version != "" {
		return errors.New("local root version must be empty")
	}
	return nil
}
