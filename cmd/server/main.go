package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/api"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/auditor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/engine"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/monitor"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/risk"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
func run() error {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	if err = db.Ping(ctx); err != nil {
		return err
	}
	repo := scan.NewRepository(db)
	rs := &risk.Service{DB: db, Repo: repo, Advisories: risk.NewOSV(), Signals: risk.Signals{Source: risk.NewNPMHistory(), Rules: risk.DefaultThresholds()}}
	mon := &monitor.Service{DB: db, Repo: repo, Risk: rs}
	app := &api.API{Repo: repo, Risk: rs, Monitor: mon}
	e := &engine.Engine{DB: db, Repo: repo, Risk: rs, Registry: auditor.NewNpmClient(), Monitor: mon}
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); e.Run(ctx) }()
	mux := http.NewServeMux()
	handler := app.Handler()
	for _, path := range []string{"/scans", "/scans/", "/watchlist", "/watchlist/", "/history", "/compare", "/metrics"} {
		mux.Handle(path, handler)
	}
	mux.Handle("/", http.FileServer(http.Dir("web/dist")))
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	server := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	stopped := make(chan error, 1)
	go func() { stopped <- server.ListenAndServe() }()
	slog.Info("server listening", "address", addr)
	select {
	case <-ctx.Done():
	case err = <-stopped:
		stop()
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
	select {
	case <-workerDone:
	case <-shutdown.Done():
		return shutdown.Err()
	}
	return err
}
