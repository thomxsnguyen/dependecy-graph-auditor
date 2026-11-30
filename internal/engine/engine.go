// Package engine connects durable submission, traversal and persisted analysis.
package engine

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/monitor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/risk"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
)

type Engine struct {
	DB       *pgxpool.Pool
	Repo     *scan.Repository
	Risk     *risk.Service
	Registry auditor.RegistryClient
	Options  scan.RunOptions
	Monitor  *monitor.Service
}

func (e *Engine) Step(ctx context.Context) (bool, error) {
	if e.Monitor != nil {
		if _, err := e.Monitor.Tick(ctx); err != nil {
			return false, err
		}
		// Repair change events if a previous process died after report commit.
		var missing string
		err := e.DB.QueryRow(ctx, `SELECT r.scan_id FROM risk_reports r WHERE NOT EXISTS(SELECT 1 FROM scan_events WHERE scan_id=r.scan_id AND kind='risk_changes') ORDER BY r.observed_at LIMIT 1`).Scan(&missing)
		if err == nil {
			return true, e.Monitor.RecordChanges(ctx, missing)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
	}
	var id string
	err := e.DB.QueryRow(ctx, `SELECT s.id FROM scans s LEFT JOIN risk_reports r ON r.scan_id=s.id WHERE r.scan_id IS NULL ORDER BY s.created_at LIMIT 1`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err = e.Repo.Run(ctx, id, e.Registry, e.Options); err != nil {
		return true, err
	}
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	_, err = e.Risk.Analyze(ctx, id)
	if err == nil && e.Monitor != nil {
		err = e.Monitor.RecordChanges(ctx, id)
	}
	return true, err
}
func (e *Engine) Run(ctx context.Context) {
	for ctx.Err() == nil {
		found, err := e.Step(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("scan processing failed", "error", err)
		}
		if !found || err != nil {
			timer := time.NewTimer(time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
}
