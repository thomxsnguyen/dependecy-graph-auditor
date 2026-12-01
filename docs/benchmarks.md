# Reproducible traversal benchmarks

These are measured **synthetic traversal** results, not live npm/OSV throughput.

```sh
export DATABASE_URL='postgres://postgres:postgres@localhost:5432/jobqueue?sslmode=disable'
go build -o bin/benchmark ./cmd/benchmark
bin/benchmark -samples 5 -delay-ms 5 -output benchmarks/my-results.json
```

The command creates a uniquely named benchmark schema, applies migrations, launches
independent copies of the compiled executable, then removes its own schema. It
does not modify existing scans. The database role needs schema creation privileges.

These measurements describe the M7 implementation before the public deployment
limits/retries were added. Rerun the harness for current-version performance;
the historical figures are not a current public-service throughput promise.

## Recorded run

Timestamp: `2026-11-30T19:31:37.540721Z`. Go `go1.26.6`, darwin/arm64,
10 logical CPUs; PostgreSQL version and all trial data are in
[fixture-results.json](../benchmarks/fixture-results.json). PostgreSQL ran locally
in Docker alongside other development containers; the machine was not an isolated
benchmark host.

| Processes | Workers per process | Median seconds | P95 seconds | Median versions/second |
|---:|---:|---:|---:|---:|
| 1 | 1 | 0.8041 | 0.8255 | 100.7 |
| 1 | 4 | 0.2506 | 0.2571 | 323.3 |
| 2 | 4 | 0.2096 | 0.2180 | 386.5 |
| 4 | 4 | 0.2374 | 0.2544 | 341.2 |
| 8 | 4 | 0.3163 | 0.3245 | 256.1 |

The one-process/four-worker median was 68.8% lower than the sequential
median in this workload. Two processes improved further, but four/eight processes
were slower than two. Serialized graph commits and database contention limit this
small workload; the run does not support a claim of linear scaling.

Controlled owner termination recovered the complete 81-node/192-edge graph
in 0.4279 seconds, measured from kill through lease expiry and traversal.
This recovery scenario uses a 200ms expired owner claim; the application default
lease is 30 seconds, so this is not a 30-second-production-lease recovery promise.

## Measurement definitions

- Identical fixture: one root, 64 branches and 16 shared nodes; 81 unique versions, 192 edges; 5ms artificial delay per uncached metadata fetch.
- Five measured samples after one unmeasured warmup per configuration. P95 uses nearest rank, so with five samples it is the maximum.
- Each scan starts with an empty application cache. PostgreSQL/OS caches are warm; previous trial rows remain in the temporary schema.
- Duration includes process startup and drain. It excludes advisory/history analysis, scheduler delay and browser work.
- Raw JSON records unique-version throughput, metadata fetches, avoided duplicate fetches, transaction time, and sampled Go heap memory per trial.
- Mean commit time includes transaction/lock/commit waits and graph/child writes, excluding source latency. No before/after database optimization claim is made.
- Heap is sampled every 1ms per worker process; the sum of process maxima is not simultaneous peak memory or OS RSS.
- Concurrent first fetches can repeat. Cache savings count completed incoming jobs satisfied without a metadata fetch, not an assumption of exactly-once requests.
- Live registry measurements are intentionally absent; external quotas/network/cache conditions would require a separate workload and report.

Use the raw result when making portfolio claims, and rerun after relevant traversal
changes rather than copying these numbers to different hardware or workloads.
