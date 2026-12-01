//go:build integration

package db_test

import (
	"context"
	migrations "github.com/thomxsnguyen/mini-distributed-job-api/db"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/testdb"
	"testing"
)

func TestMigrationsRepeatAndDetectChangedHistory(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := migrations.Apply(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&count); err != nil || count < 4 {
		t.Fatalf("ledger=%d err=%v", count, err)
	}
	if err := migrations.Ready(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE schema_migrations SET checksum='changed' WHERE name='001_jobs.sql'`); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, pool); err == nil {
		t.Fatal("modified applied migration accepted")
	}
}
