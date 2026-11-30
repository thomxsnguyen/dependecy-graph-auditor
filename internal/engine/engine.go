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
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/risk"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
)

type Engine struct {
	DB       *pgxpool.Pool
	Repo     *scan.Repository
	Risk     *risk.Service
	Registry auditor.RegistryClient
	Options  scan.RunOptions
}

func (e *Engine) Step(ctx context.Context) (bool, error) {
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
