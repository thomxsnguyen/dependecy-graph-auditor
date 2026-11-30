//go:build integration

package monitor

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/thomxsnguyen/mini-distributed-job-api/internal/risk"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/testdb"
)

func TestConcurrentSchedulesNoOverlapAndHistoricalChanges(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	repo := scan.NewRepository(db)
	rs := &risk.Service{DB: db, Repo: repo}
	mon := Service{DB: db, Repo: repo, Risk: rs}
	watch, err := mon.Add(ctx, "p", "1.0.0", 60)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := mon.Tick(ctx); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM schedule_occurrences`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("occurrences=%d %v", count, err)
	}
	if _, err = db.Exec(ctx, `UPDATE watchlist SET next_scan_at=clock_timestamp()-interval '1 second' WHERE id=$1`, watch); err != nil {
		t.Fatal(err)
	}
	if created, err := mon.Tick(ctx); err != nil || created {
		t.Fatalf("overlapping scheduled scan: %v %v", created, err)
	}
	var first string
	if err = db.QueryRow(ctx, `SELECT scan_id FROM schedule_occurrences`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	old := risk.Report{ScanID: first, Status: "completed", ObservedAt: time.Now().Add(-time.Hour), Findings: []risk.Finding{{Package: "p", Version: "1.0.0", Dimension: "vulnerabilities", RuleID: "FIXTURE", Severity: "high", Evidence: map[string]any{"fixture": true}}}, Coverage: map[string]risk.Coverage{}}
	data, _ := json.Marshal(old)
	if _, err = db.Exec(ctx, `INSERT INTO risk_reports(scan_id,report,observed_at) VALUES($1,$2::jsonb,$3)`, first, string(data), old.ObservedAt); err != nil {
		t.Fatal(err)
	}
	if created, err := mon.Tick(ctx); err != nil || !created {
		t.Fatalf("next occurrence: %v %v", created, err)
	}
	var second string
	if err = db.QueryRow(ctx, `SELECT scan_id FROM schedule_occurrences WHERE scan_id<>$1`, first).Scan(&second); err != nil {
		t.Fatal(err)
	}
	next := old
	next.ScanID = second
	next.ObservedAt = time.Now()
	next.Findings = []risk.Finding{}
	data, _ = json.Marshal(next)
	if _, err = db.Exec(ctx, `INSERT INTO risk_reports(scan_id,report,observed_at) VALUES($1,$2::jsonb,$3)`, second, string(data), next.ObservedAt); err != nil {
		t.Fatal(err)
	}
	if err = mon.RecordChanges(ctx, second); err != nil {
		t.Fatal(err)
	}
	if err = mon.RecordChanges(ctx, second); err != nil {
		t.Fatal(err)
	}
	changes, err := mon.Changes(ctx, second)
	if err != nil || len(changes.Removed) != 1 || changes.PreviousScan != first {
		t.Fatalf("%+v %v", changes, err)
	}
	history, err := mon.History(ctx, "p", "1.0.0")
	if err != nil || len(history) != 2 {
		t.Fatalf("history=%d %v", len(history), err)
	}
	if _, err = mon.Metrics(ctx); err != nil {
		t.Fatal(err)
	}
	if err = mon.Remove(ctx, watch); err != nil {
		t.Fatal(err)
	}
	list, err := mon.List(ctx)
	if err != nil || list[0].Enabled {
		t.Fatalf("%+v %v", list, err)
	}
}
func TestScheduleRollbackAndUnknownEvidenceDoesNotResolve(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	repo := scan.NewRepository(db)
	mon := Service{DB: db, Repo: repo}
	if _, err := mon.Add(ctx, "p", "1.0.0", 10); err == nil {
		t.Fatal("invalid interval accepted")
	}
	if _, err := mon.Add(ctx, "p", "1.0.0", 60); err != nil {
		t.Fatal(err)
	}
	_, err := db.Exec(ctx, `CREATE FUNCTION fail_occurrence() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture failure'; END $$; CREATE TRIGGER fail_occurrence BEFORE INSERT ON schedule_occurrences FOR EACH ROW EXECUTE FUNCTION fail_occurrence()`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mon.Tick(ctx); err == nil {
		t.Fatal("expected occurrence failure")
	}
	var count int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM scans`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("orphan scan=%d err=%v", count, err)
	}
}
