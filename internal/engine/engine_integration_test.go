//go:build integration

package engine_test

import (
	"context"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/engine"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/fixtures"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/monitor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/risk"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/testdb"
	"testing"
)

func TestSyntheticDemoAndHistoricalChange(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	repo := scan.NewRepository(db)
	rs := &risk.Service{DB: db, Repo: repo, Advisories: fixtures.Advisories{}, Signals: risk.Signals{Source: fixtures.History{}, Rules: risk.DefaultThresholds()}}
	mon := &monitor.Service{DB: db, Repo: repo, Risk: rs}
	e := engine.Engine{DB: db, Repo: repo, Risk: rs, Monitor: mon, Registry: fixtures.Registry{}}
	first, err := repo.Create(ctx, scan.Request{Name: "fixture-root", Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.Step(ctx); err != nil {
		t.Fatal(err)
	}
	report, err := rs.Load(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if report.Dataset != fixtures.Dataset || report.Aggregate == nil || report.Complexity.UniquePackages != 81 {
		t.Fatalf("unexpected fixture report: %+v", report)
	}
	rs.Advisories = fixtures.Advisories{Revision: 1}
	rs.Signals = risk.Signals{Source: fixtures.History{Revision: 1}, Rules: risk.DefaultThresholds()}
	next, err := repo.Create(ctx, scan.Request{Name: "fixture-root", Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.Step(ctx); err != nil {
		t.Fatal(err)
	}
	changes, err := mon.Changes(ctx, next)
	if err != nil || len(changes.Added) != 1 || len(changes.Changed) != 1 {
		t.Fatalf("%+v %v", changes, err)
	}
	saved, _ := rs.Load(ctx, first)
	if len(saved.Findings) != len(report.Findings) {
		t.Fatal("historical report overwritten")
	}
}
