package risk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
)

type Service struct {
	DB         *pgxpool.Pool
	Repo       *scan.Repository
	Advisories AdvisorySource
	Signals    Evaluator
	Dataset    string
}

func (s *Service) Load(ctx context.Context, id string) (Report, error) {
	var report Report
	var data []byte
	err := s.DB.QueryRow(ctx, `SELECT report FROM risk_reports WHERE scan_id=$1`, id).Scan(&data)
	if err != nil {
		return report, err
	}
	err = json.Unmarshal(data, &report)
	return report, err
}
func (s *Service) Analyze(ctx context.Context, id string) (Report, error) {
	if r, err := s.Load(ctx, id); err == nil {
		return r, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Report{}, err
	}
	status, err := s.Repo.Status(ctx, id)
	if err != nil {
		return Report{}, err
	}
	if status.Pending+status.Running > 0 || status.State == "queued" {
		return Report{}, fmt.Errorf("scan traversal is pending")
	}
	g, err := s.Repo.Graph(ctx, id)
	if err != nil {
		return Report{}, err
	}
	now := time.Now().UTC()
	r := Report{Package: status.RootName, Version: status.RequestedVersion, ScanID: id, Status: status.State, ObservedAt: now, ScoringVersion: RuleVersion, Findings: []Finding{}, Coverage: map[string]Coverage{}, Sources: map[string]json.RawMessage{}, DirectScores: map[string]float64{}, ExposureScores: map[string]float64{}}
	m, paths := GraphMetrics(g, status)
	r.Complexity = m
	r.Dataset = "live-observations"
	if s.Dataset != "" {
		r.Dataset = s.Dataset
	}
	for _, n := range g.Nodes {
		if n.Metadata.Dataset != "" {
			r.Dataset = n.Metadata.Dataset
		}
	}

	cov := Coverage{State: "complete", Errors: []string{}}
	for _, n := range g.Nodes {
		if n.Ecosystem != "npm" {
			continue
		}
		cov.Expected++
		var advisories []Advisory
		var err error
		if s.Advisories == nil {
			err = errors.New("advisory source not configured")
		} else {
			advisories, err = s.Advisories.Query(ctx, n.Name, n.Version)
		}
		if err != nil {
			cov.Errors = append(cov.Errors, key(n.Name, n.Version)+": "+err.Error())
			continue
		}
		cov.Observed++
		data, _ := json.Marshal(advisories)
		r.Sources["osv:"+key(n.Name, n.Version)] = data
		for _, a := range advisories {
			path := paths[key(n.Name, n.Version)]
			if len(path) > 64 {
				path = append(append([]string{}, path[:63]...), "… path truncated")
			}
			severity := strings.ToLower(a.DatabaseSpecific.Severity)
			if severity == "" {
				severity = "unknown"
			}
			r.Findings = append(r.Findings, Finding{Package: n.Name, Version: n.Version, Dimension: "vulnerabilities", RuleID: a.ID, RuleVersion: RuleVersion, Severity: severity, Explanation: a.Summary, Source: "https://api.osv.dev/v1/query", ObservedAt: now, Evidence: a, Path: path, Direct: (status.LocalRoot && len(paths[key(n.Name, n.Version)]) == 2) || (!status.LocalRoot && n.Name == status.RootName && n.Version == status.RequestedVersion)})
		}
	}
	if cov.Observed != cov.Expected || len(g.Unresolved) > 0 {
		cov.State = "unknown"
	}
	r.Coverage["vulnerabilities"] = cov
	r.Coverage["complexity"] = Coverage{Expected: 1, Observed: 1, State: "complete", Errors: []string{}}
	if len(g.Unresolved) > 0 {
		r.Coverage["complexity"] = Coverage{Expected: 1, Observed: 0, State: "unknown", Errors: []string{"unresolved dependencies make graph metrics lower bounds"}}
	}
	if cov.State != "complete" && r.Status == "completed" {
		r.Status = "partial"
	}
	for _, dim := range []string{"maintenance", "release_anomalies"} {
		r.Coverage[dim] = Coverage{State: "complete", Errors: []string{}}
	}
	for _, n := range g.Nodes {
		if n.Ecosystem != "npm" {
			continue
		}
		for _, dim := range []string{"maintenance", "release_anomalies"} {
			c := r.Coverage[dim]
			c.Expected++
			r.Coverage[dim] = c
		}
		var evaluation Evaluation
		var sourceErr error
		if s.Signals == nil {
			sourceErr = errors.New("npm history evaluator not configured")
		} else {
			evaluation, sourceErr = s.Signals.Evaluate(ctx, n, now)
		}
		for _, dim := range []string{"maintenance", "release_anomalies"} {
			c := r.Coverage[dim]
			if sourceErr != nil {
				c.Errors = append(c.Errors, key(n.Name, n.Version)+": "+sourceErr.Error())
			} else if evaluation.Coverage[dim].State == "complete" {
				c.Observed++
			} else {
				c.Errors = append(c.Errors, key(n.Name, n.Version)+": incomplete history")
				c.Errors = append(c.Errors, evaluation.Coverage[dim].Errors...)
			}
			r.Coverage[dim] = c
		}
		if sourceErr != nil {
			continue
		}
		data, _ := json.Marshal(evaluation.Observation)
		r.Sources["npm:"+key(n.Name, n.Version)] = data
		for _, f := range evaluation.Findings {
			f.Path = paths[key(n.Name, n.Version)]
			if len(f.Path) > 64 {
				f.Path = append(append([]string{}, f.Path[:63]...), "… path truncated")
			}
			f.Direct = (status.LocalRoot && len(paths[key(n.Name, n.Version)]) == 2) || (!status.LocalRoot && n.Name == status.RootName && n.Version == status.RequestedVersion)
			r.Findings = append(r.Findings, f)
		}
	}
	for _, dim := range []string{"maintenance", "release_anomalies"} {
		c := r.Coverage[dim]
		if c.Expected != c.Observed || len(g.Unresolved) > 0 {
			c.State = "unknown"
		}
		r.Coverage[dim] = c
	}
	rootKey := key(status.RootName, status.RequestedVersion)
	if status.LocalRoot {
		rootKey = key(status.RootName, "")
	}
	children := map[string]bool{}
	for _, edge := range g.Edges {
		if key(edge.FromName, edge.FromVersion) == rootKey {
			children[key(edge.ToName, edge.ToVersion)] = true
		}
	}
	r.DirectDependencyCount = len(children)
	ranks := map[string]int{"critical": 0, "high": 1, "moderate": 2, "medium": 2, "unknown": 3, "low": 4}
	sort.SliceStable(r.Findings, func(i, j int) bool {
		a, b := r.Findings[i], r.Findings[j]
		ra, ok := ranks[a.Severity]
		if !ok {
			ra = 3
		}
		rb, ok := ranks[b.Severity]
		if !ok {
			rb = 3
		}
		if ra != rb {
			return ra < rb
		}
		return a.Package+"@"+a.Version+":"+a.RuleID < b.Package+"@"+b.Version+":"+b.RuleID
	})
	ProvisionalScores(&r)
	r.FinishedAt = time.Now().UTC()
	if err = s.save(ctx, r); err != nil {
		return Report{}, err
	}
	return s.Load(ctx, id)
}
func (s *Service) save(ctx context.Context, r Report) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO risk_reports(scan_id,report,observed_at) VALUES($1,$2::jsonb,$3) ON CONFLICT DO NOTHING`, r.ScanID, string(data), r.ObservedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	for _, f := range r.Findings {
		data, err = json.Marshal(f)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO risk_findings(scan_id,package_name,package_version,dimension,rule_id,evidence) VALUES($1,$2,$3,$4,$5,$6::jsonb) ON CONFLICT DO NOTHING`, r.ScanID, f.Package, f.Version, f.Dimension, f.RuleID, string(data))
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
