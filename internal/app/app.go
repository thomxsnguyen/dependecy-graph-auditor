// Package app assembles the same sources and execution settings for all processes.
package app

import (
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/engine"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/fixtures"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/monitor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/risk"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/runtimeconfig"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
	"os"
	"strconv"
	"time"
)

func New(db *pgxpool.Pool) (*engine.Engine, error) {
	workers := 10
	var err error
	if value := os.Getenv("WORKERS"); value != "" {
		workers, err = strconv.Atoi(value)
		if err != nil || workers < 1 || workers > 128 {
			return nil, errors.New("WORKERS must be between 1 and 128")
		}
	}
	rules := risk.DefaultThresholds()
	if value := os.Getenv("RISK_RULES_JSON"); value != "" {
		if err = json.Unmarshal([]byte(value), &rules); err != nil {
			return nil, err
		}
	}
	if rules.InactiveDays <= 0 || rules.DependencyDelta <= 0 || rules.GrowthFactor <= 1 || rules.CadenceFactor <= 1 || rules.BaselineIntervals < 2 {
		return nil, errors.New("invalid risk rule thresholds")
	}
	repo := scan.NewRepository(db)
	if os.Getenv("PUBLIC_DEMO") == "true" {
		limit, err := runtimeconfig.PositiveInt("MAX_JOBS_PER_SCAN", 1000)
		if err != nil {
			return nil, err
		}
		repo.MaxJobs = limit
	}
	rs := &risk.Service{DB: db, Repo: repo, Advisories: risk.NewOSV(), Signals: risk.Signals{Source: risk.NewNPMHistory(), Rules: rules}}
	var registry auditor.RegistryClient = auditor.NewNpmClient()
	if os.Getenv("DATA_MODE") == "fixture" {
		revision := 0
		if value := os.Getenv("FIXTURE_REVISION"); value != "" {
			revision, err = strconv.Atoi(value)
			if err != nil {
				return nil, err
			}
		}
		rs.Dataset = fixtures.Dataset
		registry = fixtures.Registry{Delay: 5 * time.Millisecond}
		rs.Advisories = fixtures.Advisories{Revision: revision}
		rs.Signals = risk.Signals{Source: fixtures.History{Revision: revision}, Rules: rules}
	}
	mon := &monitor.Service{DB: db, Repo: repo, Risk: rs}
	return &engine.Engine{DB: db, Repo: repo, Risk: rs, Monitor: mon, Registry: registry, Options: scan.RunOptions{Workers: workers, MaxDuration: 5 * time.Minute}}, nil
}
