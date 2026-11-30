// Benchmark executes synthetic graph traversal against isolated PostgreSQL
// storage, launching independent copies of itself for each process trial.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	migrations "github.com/thomxsnguyen/mini-distributed-job-api/db"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/fixtures"
	"github.com/thomxsnguyen/mini-distributed-job-api/internal/scan"
)

type childResult struct {
	PeakHeap    uint64 `json:"peak_heap_bytes"`
	CommitNanos int64  `json:"commit_nanoseconds"`
	Commits     int64  `json:"commits"`
}
type Trial struct {
	Processes               int     `json:"processes"`
	WorkersPerProcess       int     `json:"workers_per_process"`
	Trial                   int     `json:"trial"`
	DurationSeconds         float64 `json:"duration_seconds"`
	UniqueVersions          int     `json:"unique_versions"`
	Edges                   int     `json:"edges"`
	VersionsPerSecond       float64 `json:"versions_per_second"`
	MetadataFetches         int     `json:"metadata_fetches"`
	DuplicateFetchesAvoided int     `json:"duplicate_fetches_avoided"`
	PeakHeapSum             uint64  `json:"sum_process_peak_heap_bytes"`
	MeanCommitMilliseconds  float64 `json:"mean_commit_ms"`
}
type Summary struct {
	Processes     int     `json:"processes"`
	Workers       int     `json:"workers_per_process"`
	MedianSeconds float64 `json:"median_seconds"`
	P95Seconds    float64 `json:"p95_seconds"`
}
type Results struct {
	Dataset         string    `json:"dataset"`
	ObservedAt      time.Time `json:"observed_at"`
	GoVersion       string    `json:"go_version"`
	OS              string    `json:"os"`
	Architecture    string    `json:"architecture"`
	CPUs            int       `json:"logical_cpus"`
	DatabaseVersion string    `json:"database_version"`
	FixtureDelayMS  int       `json:"fixture_delay_ms"`
	Trials          []Trial   `json:"trials"`
	Summary         []Summary `json:"summary"`
	RecoverySeconds float64   `json:"killed_worker_recovery_seconds"`
	RecoveryNodes   int       `json:"recovery_nodes"`
	RecoveryEdges   int       `json:"recovery_edges"`
	Notes           []string  `json:"notes"`
}

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func open(ctx context.Context, url, schema string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	return pgxpool.NewWithConfig(ctx, cfg)
}
func run() error {
	samples := flag.Int("samples", 5, "measured trials per configuration, minimum 3")
	delay := flag.Int("delay-ms", 5, "synthetic metadata latency per fetch")
	output := flag.String("output", "benchmark-results.json", "raw JSON result file")
	child := flag.Bool("worker", false, "internal child process mode")
	workers := flag.Int("workers", 1, "workers per child process")
	crash := flag.Bool("crash-worker", false, "internal controlled interruption mode")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgres://postgres:postgres@localhost:5432/jobqueue?sslmode=disable"
	}
	if *child || *crash {
		pool, err := open(ctx, url, os.Getenv("BENCH_SCHEMA"))
		if err != nil {
			return err
		}
		defer pool.Close()
		repo := scan.NewRepository(pool)
		if *crash {
			// Simulate a killed owner after its durable claim, before result commit.
			var id string
			err = pool.QueryRow(ctx, `UPDATE jobs SET status='running',lease_token='killed-benchmark-owner',lease_until=clock_timestamp()+interval '200 milliseconds' WHERE scan_id=$1 AND status='pending' RETURNING id`, os.Getenv("BENCH_SCAN")).Scan(&id)
			if err != nil {
				return err
			}
			fmt.Println("READY")
			select {}
		}
		var peak atomic.Uint64
		done := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()
			for {
				var memory runtime.MemStats
				runtime.ReadMemStats(&memory)
				for old := peak.Load(); memory.HeapAlloc > old; old = peak.Load() {
					if peak.CompareAndSwap(old, memory.HeapAlloc) {
						break
					}
				}
				select {
				case <-done:
					return
				case <-ticker.C:
				}
			}
		}()
		stats := &scan.RunStats{}
		err = repo.Run(ctx, os.Getenv("BENCH_SCAN"), fixtures.Registry{Delay: time.Duration(*delay) * time.Millisecond}, scan.RunOptions{Workers: *workers, PollInterval: time.Millisecond, LeaseDuration: time.Second, Stats: stats})
		close(done)
		wg.Wait()
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(childResult{PeakHeap: peak.Load(), CommitNanos: stats.CommitNanoseconds.Load(), Commits: stats.CommitCount.Load()})
	}
	if *samples < 3 || *delay < 0 {
		return errors.New("samples must be >=3 and delay-ms >=0")
	}
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		return err
	}
	defer admin.Close()
	schema := fmt.Sprintf("benchmark_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = admin.Exec(cleanup, "DROP SCHEMA "+quoted+" CASCADE")
	}()
	pool, err := open(ctx, url, schema)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err = migrations.Apply(ctx, pool); err != nil {
		return err
	}
	repo := scan.NewRepository(pool)
	result := Results{Dataset: fixtures.Dataset, ObservedAt: time.Now().UTC(), GoVersion: runtime.Version(), OS: runtime.GOOS, Architecture: runtime.GOARCH, CPUs: runtime.NumCPU(), FixtureDelayMS: *delay, Trials: []Trial{}, Summary: []Summary{}, Notes: []string{
		"Traversal only; excludes OSV/history evaluation and frontend latency.",
		"Every measured scan has empty application cache; PostgreSQL/OS caches are warm. One unmeasured warmup per configuration.",
		"Duration includes child process startup and drain. Mean commit time includes SQL transaction waits and commit, not network fetches.",
		"Peak heap is sampled at 1ms per process; sum of process maxima is not simultaneous peak RSS.",
		"Same 81 exact versions / 192 edges and 5ms synthetic per-fetch delay unless configured otherwise. No live-registry performance claim.",
		"Recovery is measured from killing a claimed owner until lease expiry and complete fixture traversal; no throughput guarantee is implied.",
	}}
	if err = pool.QueryRow(ctx, `SELECT version()`).Scan(&result.DatabaseVersion); err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	for _, config := range []struct{ processes, workers int }{{1, 1}, {1, 4}, {2, 4}, {4, 4}, {8, 4}} {
		durations := []float64{}
		for trial := 0; trial <= *samples; trial++ {
			id, err := repo.Create(ctx, scan.Request{Name: "fixture-root", Version: "1.0.0"})
			if err != nil {
				return err
			}
			commands := []*exec.Cmd{}
			buffers := []*capture{}
			started := time.Now()
			for process := 0; process < config.processes; process++ {
				command := exec.CommandContext(ctx, executable, "-worker", "-workers", fmt.Sprint(config.workers), "-delay-ms", fmt.Sprint(*delay))
				command.Env = append(os.Environ(), "DATABASE_URL="+url, "BENCH_SCHEMA="+schema, "BENCH_SCAN="+id)
				buffer := &capture{}
				command.Stdout = buffer
				command.Stderr = os.Stderr
				if err = command.Start(); err != nil {
					return err
				}
				commands = append(commands, command)
				buffers = append(buffers, buffer)
			}
			var childStats childResult
			for i, command := range commands {
				if err = command.Wait(); err != nil {
					return err
				}
				var stat childResult
				if err = json.Unmarshal(buffers[i].data, &stat); err != nil {
					return err
				}
				childStats.PeakHeap += stat.PeakHeap
				childStats.CommitNanos += stat.CommitNanos
				childStats.Commits += stat.Commits
			}
			elapsed := time.Since(started).Seconds()
			graph, err := repo.Graph(ctx, id)
			if err != nil {
				return err
			}
			if len(graph.Nodes) != 81 || len(graph.Edges) != 192 {
				return fmt.Errorf("fixture graph mismatch nodes=%d edges=%d", len(graph.Nodes), len(graph.Edges))
			}
			t := Trial{Processes: config.processes, WorkersPerProcess: config.workers, Trial: trial, DurationSeconds: elapsed, UniqueVersions: len(graph.Nodes), Edges: len(graph.Edges), VersionsPerSecond: float64(len(graph.Nodes)) / elapsed, PeakHeapSum: childStats.PeakHeap}
			if childStats.Commits > 0 {
				t.MeanCommitMilliseconds = float64(childStats.CommitNanos) / float64(childStats.Commits) / 1e6
			}
			if err = pool.QueryRow(ctx, `SELECT sum(metadata_fetches),count(*) FILTER(WHERE status='completed' AND metadata_fetches=0) FROM jobs WHERE scan_id=$1`, id).Scan(&t.MetadataFetches, &t.DuplicateFetchesAvoided); err != nil {
				return err
			}
			if trial > 0 {
				result.Trials = append(result.Trials, t)
				durations = append(durations, elapsed)
			}
		}
		sort.Float64s(durations)
		result.Summary = append(result.Summary, Summary{Processes: config.processes, Workers: config.workers, MedianSeconds: durations[len(durations)/2], P95Seconds: durations[int(math.Ceil(.95*float64(len(durations))))-1]})
	}
	// Controlled process kill after a durable claim, followed by lease redelivery.
	id, err := repo.Create(ctx, scan.Request{Name: "fixture-root", Version: "1.0.0"})
	if err != nil {
		return err
	}
	killed := exec.CommandContext(ctx, executable, "-crash-worker")
	killed.Env = append(os.Environ(), "DATABASE_URL="+url, "BENCH_SCHEMA="+schema, "BENCH_SCAN="+id)
	stdout, err := killed.StdoutPipe()
	if err != nil {
		return err
	}
	if err = killed.Start(); err != nil {
		return err
	}
	ready := make([]byte, 6)
	if _, err = io.ReadFull(stdout, ready); err != nil {
		_ = killed.Process.Kill()
		_ = killed.Wait()
		return err
	}
	if string(ready) != "READY\n" {
		_ = killed.Process.Kill()
		_ = killed.Wait()
		return errors.New("crash worker did not claim job")
	}
	started := time.Now()
	if err = killed.Process.Kill(); err != nil {
		return err
	}
	_ = killed.Wait()
	if err = repo.Run(ctx, id, fixtures.Registry{Delay: time.Duration(*delay) * time.Millisecond}, scan.RunOptions{Workers: 4, PollInterval: time.Millisecond}); err != nil {
		return err
	}
	result.RecoverySeconds = time.Since(started).Seconds()
	graph, err := repo.Graph(ctx, id)
	if err != nil {
		return err
	}
	result.RecoveryNodes = len(graph.Nodes)
	result.RecoveryEdges = len(graph.Edges)
	if result.RecoveryNodes != 81 || result.RecoveryEdges != 192 {
		return errors.New("recovery graph differs from pinned fixture")
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(*output, append(data, '\n'), 0644); err != nil {
		return err
	}
	fmt.Printf("Recorded %d measured trials and recovery results in %s\n", len(result.Trials), *output)
	return nil
}

type capture struct{ data []byte }

func (c *capture) Write(p []byte) (int, error) { c.data = append(c.data, p...); return len(p), nil }
