package main

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/engine"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/monitor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/risk"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	db, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		slog.Error("database configuration", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	repo := scan.NewRepository(db)
	rs := &risk.Service{DB: db, Repo: repo, Advisories: risk.NewOSV(), Signals: risk.Signals{Source: risk.NewNPMHistory(), Rules: risk.DefaultThresholds()}}
	mon := &monitor.Service{DB: db, Repo: repo, Risk: rs}
	workers := 10
	if value := os.Getenv("WORKERS"); value != "" {
		workers, err = strconv.Atoi(value)
		if err != nil || workers < 1 || workers > 128 {
			slog.Error("WORKERS must be 1–128")
			os.Exit(1)
		}
	}
	e := engine.Engine{DB: db, Repo: repo, Risk: rs, Monitor: mon, Registry: auditor.NewNpmClient(), Options: scan.RunOptions{Workers: workers}}
	e.Run(ctx)
}
