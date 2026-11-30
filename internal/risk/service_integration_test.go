//go:build integration

package risk

import (
	"context"
	"errors"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/testdb"
	"testing"
)

type registry struct{}

func (registry) FetchPackage(_ context.Context, n, v string) (*auditor.PackageMetadata, error) {
	m := &auditor.PackageMetadata{Name: n, Version: v}
	if n == "root" {
		m.Dependencies = map[string]string{"child": "1.0.0"}
	}
	return m, nil
}

type advisoryFixture struct{ fail bool }

func (f advisoryFixture) Query(_ context.Context, n, v string) ([]Advisory, error) {
	if f.fail {
		return nil, errors.New("fixture source unavailable")
	}
	if n == "child" {
		return []Advisory{{ID: "FIXTURE-ADVISORY", Summary: "synthetic positive"}}, nil
	}
	return []Advisory{}, nil
}
func TestPersistedEvidenceAndUnknownCoverage(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	repo := scan.NewRepository(db)
	for _, fail := range []bool{false, true} {
		id, err := repo.Create(ctx, scan.Request{Name: "root", Version: "1.0.0"})
		if err != nil {
			t.Fatal(err)
		}
		if err = repo.Run(ctx, id, registry{}, scan.RunOptions{}); err != nil {
			t.Fatal(err)
		}
		service := Service{DB: db, Repo: repo, Advisories: advisoryFixture{fail: fail}}
		report, err := service.Analyze(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if fail {
			if report.Status != "partial" || report.Coverage["vulnerabilities"].State != "unknown" || report.Aggregate != nil {
				t.Fatal(report)
			}
		} else {
			if len(report.Findings) != 1 || len(report.Findings[0].Path) != 2 || report.Findings[0].ObservedAt.IsZero() || report.Findings[0].RuleID != "FIXTURE-ADVISORY" {
				t.Fatal(report)
			}
		}
		restored := Service{DB: db, Repo: scan.NewRepository(db), Advisories: advisoryFixture{fail: !fail}}
		saved, err := restored.Analyze(ctx, id)
		if err != nil || !saved.ObservedAt.Equal(report.ObservedAt) || len(saved.Findings) != len(report.Findings) {
			t.Fatalf("report changed on restart: %v", err)
		}
	}
}
