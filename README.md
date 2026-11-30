# Dependency Graph Auditor

A Go/npm dependency auditor evolving toward an open-source package risk engine.
M1 implements persistent, scan-specific graphs using PostgreSQL as the durable
job queue. The CLI accepts a local `package.json` or a published package with an
exact version, and can resume an interrupted scan.

## Implemented

- Exact resolved package-version nodes and edges retaining declared ranges.
- Explicit local manifest roots; production and development root dependencies.
- Bounded concurrent registry requests with persistent retries, jitter, rate-limit
  timing and dead-letter records.
- Atomic metadata, incoming edge, child-job insertion and parent completion.
- Historical graph isolation, unresolved relationships, durable traversal status
  and bounded graceful draining.
- License allowlist reporting and representative dependency paths. License
  compliance is separate from security; **security is not evaluated in M1**.

Vulnerability findings, risk scores, maintenance/release analysis, REST endpoints,
a dashboard, schedules and multi-process workers are later milestones. This is
not yet a distributed risk-analysis service.

## Run

Requires Go **1.26.6+**, Docker Compose and PostgreSQL. Never execute package code;
the auditor only fetches registry metadata.

```sh
docker compose up -d postgres
export DATABASE_URL='postgres://postgres:postgres@localhost:5432/jobqueue?sslmode=disable'
go build -o bin/auditor ./cmd/auditor
bin/auditor path/to/package.json
bin/auditor --package express --version 4.18.2
bin/auditor --resume <printed-scan-id>
```

Compose applies migrations automatically **only when initializing a new database
volume**. For an existing database with `001_jobs.sql` already installed, apply
the additive M1 migration before running the CLI:

```sh
docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U postgres -d jobqueue < db/migrations/002_scans.sql
```

The CLI prints the scan ID before processing. Repeating a submission creates a
new historical scan; `--resume` continues the original scan. Resuming a terminal
scan reads its existing results without fetching again. Partial or failed scans
print unresolved dependencies and return a nonzero exit code. A signal stops new
claims and drains active jobs; `SHUTDOWN_TIMEOUT` defaults to `30s`. Pending work
remains available to `--resume`.

**Execution mode:** one M1 scan executor per database schema. A session advisory
lock rejects concurrent executors before recovery. Leases, ownership fencing and
multi-process support are deferred. Do not run legacy channel workers alongside
the scan CLI. Existing pre-M1 jobs have no scan identity and are not migrated into
historical graphs; their in-memory results cannot be recovered retroactively.

Registry-derived resolution approximates a dependency tree. Transitive traversal
currently uses `dependencies`; peer/optional resolution and lockfile ingestion
are not implemented. Unresolvable specifications are retained as unresolved
work, rather than fabricated package versions.

## Verify

```sh
go test ./...
go test -race ./...
go test -race -tags=integration ./...
go vet ./...
```

Tagged tests require PostgreSQL at `DATABASE_URL` (defaulting to the local Compose
URL). They create and drop isolated schemas, apply migrations, and use deterministic
fixtures rather than the live registry. See [testing](docs/testing.md).

## Structure

- `cmd/auditor`: CLI, signals, persisted report rendering.
- `internal/scan`: scan repository, transactional traversal and bounded executor.
- `internal/auditor`: npm adapter, license policy, in-memory report helpers and
  the retained legacy reference handler.
- `internal/job`, `internal/worker`: shared job contract and backoff; legacy pool.
- `internal/queue`, `internal/store`, `internal/dlq`: retained generic queue engine.
- `internal/depfile`, `internal/semver`: manifest parsing and range resolution.
- `db/migrations`: ordered, additive PostgreSQL schema migrations.

See [architecture](docs/architecture.md), [data models](docs/data-models.md), and
[M1 implementation and acceptance](docs/implementation/m1.md). The original
`docs/implementation/mvp/phase*.md` guides describe the earlier generic queue
implementation rather than the current scan execution path.
