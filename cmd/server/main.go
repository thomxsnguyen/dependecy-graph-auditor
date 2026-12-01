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
	migrations "github.com/thomxsnguyen/mini-distributed-job-api/db"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/api"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/app"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/httpapi"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/publicdemo"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/runtimeconfig"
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
	connection, err := runtimeconfig.DatabaseURL()
	if err != nil {
		return err
	}
	db, err := pgxpool.New(ctx, connection)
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
	jobHandlers := httpapi.NewJobAPI(storepg.New(db), db.Ping)
	jobHandlers.PublicDemo = os.Getenv("PUBLIC_DEMO") == "true"
	jobAPI := jobHandlers.Routes()
	mux.Handle("/api/", jobAPI)
	mux.Handle("/health", jobAPI)
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		check, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		err := migrations.Ready(check, db)
		if err == nil && os.Getenv("REQUIRE_WORKERS") == "true" {
			var count int
			err = db.QueryRow(check, `SELECT count(*) FROM workers WHERE heartbeat_at>clock_timestamp()-interval '30 seconds'`).Scan(&count)
			if err == nil && count == 0 {
				err = errors.New("no healthy workers")
			}
		}
		if err != nil {
			api.Error(w, 503, "not_ready", "The service is starting or recovering. Please retry shortly.")
			return
		}
		api.JSON(w, 200, map[string]string{"status": "ready"})
	})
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
	var handlerWithPolicy http.Handler = mux
	if os.Getenv("PUBLIC_DEMO") == "true" {
		perMinute, err := runtimeconfig.PositiveInt("SUBMISSIONS_PER_MINUTE", 5)
		if err != nil {
			return err
		}
		active, err := runtimeconfig.PositiveInt("MAX_ACTIVE_ANALYSES", 20)
		if err != nil {
			return err
		}
		policy := publicdemo.New(db, perMinute, active, os.Getenv("TRUST_PROXY_HEADERS") == "true")
		policy.RequireWorkers = os.Getenv("REQUIRE_WORKERS") == "true"
		handlerWithPolicy = policy.Wrap(mux)
	}
	server := &http.Server{Addr: addr, Handler: handlerWithPolicy, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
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
