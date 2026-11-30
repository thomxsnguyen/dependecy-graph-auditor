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
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/app"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/httpapi"
	storepg "github.com/thomxsnguyen/mini-distributed-job-api/internal/store/postgres"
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
	e, err := app.New(db)
	if err != nil {
		return err
	}
	handlers := &api.API{Repo: e.Repo, Risk: e.Risk, Monitor: e.Monitor}
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		if os.Getenv("API_ONLY") != "true" {
			e.Run(ctx)
		}
	}()
	mux := http.NewServeMux()
	jobAPI := httpapi.NewJobAPI(storepg.New(db), db.Ping).Routes()
	mux.Handle("/api/", jobAPI)
	mux.Handle("/health", jobAPI)
	mux.Handle("/ready", jobAPI)
	handler := handlers.Handler()
	for _, path := range []string{"/scans", "/scans/", "/watchlist", "/watchlist/", "/history", "/compare", "/metrics"} {
		mux.Handle(path, handler)
	}
	mux.HandleFunc("GET /operations", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "web/dist/index.html") })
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
