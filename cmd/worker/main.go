package main

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/app"
	"log/slog"
	"os"
	"os/signal"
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
	e, err := app.New(db)
	if err != nil {
		slog.Error("worker configuration", "error", err)
		os.Exit(1)
	}
	e.Run(ctx)
}
