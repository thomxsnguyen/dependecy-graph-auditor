package main

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/thomxsnguyen/mini-distributed-job-api/db"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/runtimeconfig"
	"log"
	"time"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	connection, err := runtimeconfig.DatabaseURL()
	if err != nil {
		log.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, connection)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	if err = db.Apply(ctx, pool); err != nil {
		log.Fatal(err)
	}
	log.Print("migrations applied")
}
