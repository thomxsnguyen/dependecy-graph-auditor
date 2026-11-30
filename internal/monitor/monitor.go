// Package monitor implements durable watch occurrences and historical changes.
package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/job"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/risk"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
)

type Service struct {
	DB   *pgxpool.Pool
	Repo *scan.Repository
	Risk *risk.Service
}
type Watch struct {
	ID              string    `json:"id"`
	Package         string    `json:"package"`
	Version         string    `json:"version"`
	IntervalSeconds int       `json:"interval_seconds"`
	NextScanAt      time.Time `json:"next_scan_at"`
	Enabled         bool      `json:"enabled"`
	LatestScan      string    `json:"latest_scan"`
}

func (s *Service) Add(ctx context.Context, name, version string, seconds int) (string, error) {
	if err := scan.Validate(scan.Request{Name: name, Version: version}); err != nil {
		return "", err
	}
	if seconds < 60 || seconds > 31536000 {
		return "", errors.New("interval_seconds must be between 60 and 31536000")
	}
	id := job.NewJobID()
	_, err := s.DB.Exec(ctx, `INSERT INTO watchlist(id,package_name,package_version,interval_seconds) VALUES($1,$2,$3,$4)`, id, name, version, seconds)
	return id, err
}
func (s *Service) List(ctx context.Context) ([]Watch, error) {
	rows, err := s.DB.Query(ctx, `SELECT w.id,package_name,package_version,interval_seconds,next_scan_at,enabled,COALESCE((SELECT scan_id FROM schedule_occurrences WHERE watch_id=w.id ORDER BY scheduled_at DESC LIMIT 1),'') FROM watchlist w ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Watch{}
	for rows.Next() {
		var w Watch
		if err = rows.Scan(&w.ID, &w.Package, &w.Version, &w.IntervalSeconds, &w.NextScanAt, &w.Enabled, &w.LatestScan); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
func (s *Service) Remove(ctx context.Context, id string) error {
	tag, err := s.DB.Exec(ctx, `UPDATE watchlist SET enabled=false WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// Tick locks the due occurrence, creates root work and records its unique key
// in one transaction. Slow scans block the next scheduled occurrence, not workers.
// Missed intervals coalesce into one observation rather than a catch-up storm.
func (s *Service) Tick(ctx context.Context) (bool, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var w Watch
	err = tx.QueryRow(ctx, `SELECT id,package_name,package_version,interval_seconds,next_scan_at FROM watchlist
 WHERE enabled AND next_scan_at<=clock_timestamp()
 AND NOT EXISTS(SELECT 1 FROM scans s WHERE s.root_name=watchlist.package_name AND s.requested_version=watchlist.package_version AND NOT EXISTS(SELECT 1 FROM risk_reports WHERE scan_id=s.id))
 ORDER BY next_scan_at FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&w.ID, &w.Package, &w.Version, &w.IntervalSeconds, &w.NextScanAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var locked bool
	if err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext($1),hashtext($2))`, w.Package, w.Version).Scan(&locked); err != nil {
		return false, err
	}
	if !locked {
		return false, nil
	}
	var active bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM scans s WHERE root_name=$1 AND requested_version=$2 AND NOT EXISTS(SELECT 1 FROM risk_reports WHERE scan_id=s.id))`, w.Package, w.Version).Scan(&active)
	if err != nil {
		return false, err
	}
	if active {
		return false, nil
	}
	id, err := s.Repo.CreateTx(ctx, tx, scan.Request{Name: w.Package, Version: w.Version})
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO schedule_occurrences(watch_id,scheduled_at,scan_id) VALUES($1,$2,$3)`, w.ID, w.NextScanAt, id)
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, `UPDATE watchlist SET next_scan_at=clock_timestamp()+make_interval(secs=>interval_seconds) WHERE id=$1`, w.ID)
	if err != nil {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

type HistoryEntry struct {
	ScanID     string      `json:"scan_id"`
	ObservedAt time.Time   `json:"observed_at"`
	Report     risk.Report `json:"report"`
}

func (s *Service) History(ctx context.Context, name, version string) ([]HistoryEntry, error) {
	rows, err := s.DB.Query(ctx, `SELECT r.scan_id,r.observed_at,r.report FROM risk_reports r JOIN scans s ON s.id=r.scan_id WHERE s.root_name=$1 AND ($2='' OR s.requested_version=$2) ORDER BY r.observed_at DESC LIMIT 100`, name, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryEntry{}
	for rows.Next() {
		var h HistoryEntry
		var data []byte
		if err = rows.Scan(&h.ScanID, &h.ObservedAt, &data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(data, &h.Report); err != nil {
			return nil, err
		}
		h.Report.Sources = nil
		h.Report.Findings = nil
		out = append(out, h)
	}
	return out, rows.Err()
}

type Changes struct {
	PreviousScan string         `json:"previous_scan"`
	Added        []risk.Finding `json:"added"`
	Removed      []risk.Finding `json:"removed"`
	Changed      []risk.Finding `json:"changed"`
}

func identity(f risk.Finding) string {
	return f.Dimension + ":" + f.Package + "@" + f.Version + ":" + f.RuleID
}
func Compare(before, after risk.Report) Changes {
	c := Changes{PreviousScan: before.ScanID, Added: []risk.Finding{}, Removed: []risk.Finding{}, Changed: []risk.Finding{}}
	old, next := map[string]risk.Finding{}, map[string]risk.Finding{}
	for _, f := range before.Findings {
		old[identity(f)] = f
	}
	for _, f := range after.Findings {
		next[identity(f)] = f
		prior, ok := old[identity(f)]
		if !ok {
			c.Added = append(c.Added, f)
		} else {
			a, _ := json.Marshal(prior.Evidence)
			b, _ := json.Marshal(f.Evidence)
			if prior.Severity != f.Severity || string(a) != string(b) {
				c.Changed = append(c.Changed, f)
			}
		}
	}
	for _, f := range before.Findings {
		if _, ok := next[identity(f)]; !ok {
			c.Removed = append(c.Removed, f)
		}
	}
	return c
}

// RecordChanges is idempotent and replays after a process interruption. Reports
// with incomplete coverage never imply that a missing advisory was resolved.
func (s *Service) RecordChanges(ctx context.Context, id string) error {
	current, err := s.Risk.Load(ctx, id)
	if err != nil {
		return err
	}
	var priorID string
	err = s.DB.QueryRow(ctx, `SELECT prev.scan_id FROM risk_reports prev JOIN scans p ON p.id=prev.scan_id JOIN scans c ON c.id=$1
 JOIN risk_reports current ON current.scan_id=c.id
 WHERE p.root_name=c.root_name AND p.requested_version=c.requested_version AND (prev.observed_at,prev.scan_id)<(current.observed_at,current.scan_id)
 ORDER BY prev.observed_at DESC,prev.scan_id DESC LIMIT 1`, id).Scan(&priorID)
	c := Changes{Added: []risk.Finding{}, Removed: []risk.Finding{}, Changed: []risk.Finding{}}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if priorID != "" {
		prior, err := s.Risk.Load(ctx, priorID)
		if err != nil {
			return err
		}
		c = Compare(prior, current)
		if current.Status != "completed" {
			c.Removed = nil
		}
	}
	data, _ := json.Marshal(c)
	_, err = s.DB.Exec(ctx, `INSERT INTO scan_events(scan_id,kind,evidence) VALUES($1,'risk_changes',$2::jsonb) ON CONFLICT DO NOTHING`, id, string(data))
	return err
}
func (s *Service) Changes(ctx context.Context, id string) (Changes, error) {
	var c Changes
	var data []byte
	err := s.DB.QueryRow(ctx, `SELECT evidence FROM scan_events WHERE scan_id=$1 AND kind='risk_changes'`, id).Scan(&data)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(data, &c)
	return c, err
}

type Metrics struct {
	MetadataFetches         int     `json:"metadata_fetches"`
	DuplicateFetchesAvoided int     `json:"duplicate_fetches_avoided"`
	MeanJobSeconds          float64 `json:"mean_job_seconds"`
	QueueDepth              int     `json:"queue_depth"`
	Running                 int     `json:"running"`
	Retries                 int     `json:"retries"`
	Completed               int     `json:"completed"`
	Exhausted               int     `json:"exhausted"`
	ExpiredLeases           int     `json:"expired_leases"`
	Reports                 int     `json:"reports"`
	SourceErrors            int     `json:"source_errors"`
	MeanScanSeconds         float64 `json:"mean_scan_seconds"`
	CompletedPerSecond      float64 `json:"completed_per_second"`
}

func (s *Service) Metrics(ctx context.Context) (Metrics, error) {
	var m Metrics
	err := s.DB.QueryRow(ctx, `SELECT count(*) FILTER(WHERE status='pending'),count(*) FILTER(WHERE status='running'),COALESCE(sum(attempts),0),count(*) FILTER(WHERE status='completed'),count(*) FILTER(WHERE status='dead_lettered'),count(*) FILTER(WHERE status='running' AND lease_until<=clock_timestamp()) FROM jobs WHERE scan_id IS NOT NULL`).Scan(&m.QueueDepth, &m.Running, &m.Retries, &m.Completed, &m.Exhausted, &m.ExpiredLeases)
	if err != nil {
		return m, err
	}
	err = s.DB.QueryRow(ctx, `SELECT count(*),COALESCE(avg(extract(epoch from (COALESCE((r.report->>'finished_at')::timestamptz,r.observed_at)-s.created_at))),0),COALESCE(sum((SELECT COALESCE(sum(jsonb_array_length(value->'errors')),0) FROM jsonb_each(r.report->'coverage'))),0) FROM risk_reports r JOIN scans s ON s.id=r.scan_id`).Scan(&m.Reports, &m.MeanScanSeconds, &m.SourceErrors)
	if err != nil {
		return m, err
	}
	var elapsed float64
	err = s.DB.QueryRow(ctx, `SELECT COALESCE(extract(epoch FROM (clock_timestamp()-min(created_at))),1) FROM scans`).Scan(&elapsed)
	if elapsed > 0 {
		m.CompletedPerSecond = float64(m.Completed) / elapsed
	}
	if err != nil {
		return m, err
	}
	err = s.DB.QueryRow(ctx, `SELECT COALESCE(sum(metadata_fetches),0),count(*) FILTER(WHERE status='completed' AND metadata_fetches=0),COALESCE(avg(extract(epoch FROM (finished_at-started_at))) FILTER(WHERE finished_at IS NOT NULL),0) FROM jobs WHERE scan_id IS NOT NULL`).Scan(&m.MetadataFetches, &m.DuplicateFetchesAvoided, &m.MeanJobSeconds)
	return m, err
}
