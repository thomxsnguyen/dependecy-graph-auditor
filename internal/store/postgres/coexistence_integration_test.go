//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/thomxsnguyen/mini-distributed-job-api/internal/job"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
	storepg "github.com/thomxsnguyen/mini-distributed-job-api/internal/store/postgres"
)

// Both merged workflows share jobs without claiming or recovering each other's
// work. This also exercises the job-service root_job_id constraint for scan jobs.
func TestRiskAndServiceQueuesCoexist(t *testing.T) {
	db := setupIntegrationDB(t)
	ctx := context.Background()
	repo := scan.NewRepository(db.pool)
	store := storepg.New(db.pool)
	scanID, err := repo.Create(ctx, scan.Request{Name: "coexist", Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Claim(ctx, "job-worker", time.Minute); err != nil || found {
		t.Fatalf("service claimed scan: %v %v", found, err)
	}
	if _, found, err := store.AcquireJob(ctx); err != nil || found {
		t.Fatalf("legacy queue claimed scan: %v %v", found, err)
	}
	page, err := store.List(ctx, job.ListFilter{})
	if err != nil || len(page.Jobs) != 0 {
		t.Fatalf("scan leaked into job list: %+v %v", page, err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE jobs SET status='running',lease_token='scan-owner',lease_until=NOW()+interval '1 minute',locked_until=NOW()-interval '1 minute' WHERE scan_id=$1`, scanID); err != nil {
		t.Fatal(err)
	}
	if count, err := store.ReclaimExpired(ctx); err != nil || count != 0 {
		t.Fatalf("service reclaimed scan lease: %d %v", count, err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE jobs SET status='pending',locked_until=NULL WHERE scan_id=$1`, scanID); err != nil {
		t.Fatal(err)
	}
	value, created, err := store.Submit(ctx, job.Submission{Type: "demo", Payload: []byte(`{"durationMs":0}`)})
	if err != nil || !created {
		t.Fatal(err)
	}
	claimed, found, err := store.Claim(ctx, "job-worker", time.Minute)
	if err != nil || !found || claimed.ID != value.ID {
		t.Fatalf("service work not claimed: %+v %v", claimed, err)
	}
	if err = store.Complete(ctx, claimed, job.HandlerResult{}); err != nil {
		t.Fatal(err)
	}
	page, err = store.List(ctx, job.ListFilter{})
	if err != nil || len(page.Jobs) != 1 || page.Jobs[0].ID != value.ID {
		t.Fatalf("mixed job listing: %+v %v", page, err)
	}
}

func TestRepositoryJobBudgetRollsBackExpansion(t *testing.T) {
	db := setupIntegrationDB(t)
	ctx := context.Background()
	store := storepg.New(db.pool)
	store.MaxRootJobs = 1
	_, _, err := store.Submit(ctx, job.Submission{Type: "dependency_audit", Payload: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	claimed, found, err := store.Claim(ctx, "budget-worker", time.Minute)
	if err != nil || !found {
		t.Fatal(err)
	}
	err = store.Complete(ctx, claimed, job.HandlerResult{Children: []job.Submission{{Type: "audit_npm_package", Payload: []byte(`{"name":"child","version":"1.0.0"}`)}}})
	if !errors.Is(err, job.ErrWorkLimit) {
		t.Fatalf("expansion budget: %v", err)
	}
	detail, err := store.Get(ctx, claimed.ID)
	if err != nil || detail.Job.Status != job.StatusRunning {
		t.Fatalf("partial completion leaked: %+v %v", detail, err)
	}
	var count int
	if err = db.pool.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("children persisted: %d %v", count, err)
	}
}
