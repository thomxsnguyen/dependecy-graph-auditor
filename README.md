# Open Source Package Risk Engine

A modular Go/PostgreSQL service for investigating npm dependencies. Submit an exact
package version, inspect its persistent dependency graph and explainable risk
report, compare reports, and monitor pinned packages over time. The React/TypeScript
dashboard uses the same REST API as other clients.

Implemented milestones M1–M7 include atomic graph expansion, OSV advisory queries,
cycle-safe complexity metrics, maintenance and release signals, coverage-gated
heuristic scoring, fenced worker leases, scheduled scans, historical changes,
operational metrics, and reproducible fixture benchmarks.

**A report is evidence for investigation, not a certificate of safety.** Unknown
source coverage suppresses aggregate scores/categories. Critical advisories are
shown independently. Registry-derived graphs approximate installed trees; only
npm `dependencies` are traversed transitively. Peer/optional resolution and
`package-lock.json` ingestion remain out of scope. No package code is executed.

## Deploy publicly without a password

If you do not have a host/domain yet, follow [first cloud setup](docs/hosting-setup.md).
Use the isolated production stack and your public hostname:

```sh
./deploy/setup.sh demo.yourdomain.com
./deploy/manage.sh up
```

This configures the HTTPS gateway, private database/API networking, generated
credentials, automatic migrations, worker health checks, restart policies and
anonymous-use limits. Visitors can run analyses without accounts; operator-only
queue/watch controls are unavailable publicly. See the [deployment guide](docs/deployment.md)
for DNS, updates, backups and a local production-stack check. A real host/domain
is required to put it online; repository preparation alone does not publish it.

## Local setup

Requires Go **1.26.6+**, PostgreSQL 16+, Docker Compose, and Node **26+** with npm
for the frontend (development was verified with Node 26). No external broker,
Redis, Kubernetes or cloud deployment is needed.

```sh
docker compose up -d postgres
export DATABASE_URL='postgres://postgres:postgres@localhost:5432/jobqueue?sslmode=disable'
go run ./cmd/migrate
npm --prefix web ci
npm --prefix web run build
go run ./cmd/server
```

Open **http://127.0.0.1:8080**. The server serves `web/dist` and runs a bounded worker
pool. `LISTEN_ADDR` overrides the loopback address; this local application has no
authentication and is not a public deployment configuration.

Compose initializes migrations only on a new volume. `cmd/migrate` applies the
ordered, additive migrations to an existing database; stop application processes
while migrating. Existing pre-M1 generic jobs are retained, but their old
in-memory graphs cannot be reconstructed retroactively.

For frontend development, keep the backend running and use:

```sh
npm --prefix web run dev
```

Vite serves port 5173 and proxies API routes to port 8080. Production requires the
frontend build; there is no hosted Site or deployment.

## Workers and configuration

By default the server also processes scans. Separate it from independent workers:

```sh
API_ONLY=true go run ./cmd/server
WORKERS=4 go run ./cmd/worker
# Additional terminals may run more worker processes against the same database.
```

| Setting | Default / behavior |
|---|---|
| `DATABASE_URL` | PostgreSQL connection string; set explicitly |
| `LISTEN_ADDR` | Server: `127.0.0.1:8080` |
| `API_ONLY` | `true` disables the server's embedded worker |
| `WORKERS` | 10 goroutines per server/worker process; valid range 1–128 |
| `RISK_RULES_JSON` | JSON overrides for [documented thresholds](docs/risk-rules.md) |
| `DATA_MODE=fixture` | Explicit synthetic registry/advisory/history sources; use a separate database/schema |
| `FIXTURE_REVISION` | Fixture-only revision; 1 adds a synthetic maintenance flag and changes advisory severity |

Jobs have 30-second leases renewed every third of the lease interval. Expiry
allows redelivery; stale ownership cannot commit graph changes or terminal
failures. SIGINT/SIGTERM stops claims and drains active crawl work for up to 30s.
Reports and change events survive restart; scheduled occurrences and their scans
commit together. Missed schedule intervals coalesce, and unfinished scans prevent
scheduled overlap for the same pinned identity.

The old channel queue remains for its generic reference tests. It excludes new
`scan_package` work; run the current server/worker for risk scans.

## CLI compatibility

```sh
go build -o bin/auditor ./cmd/auditor
bin/auditor path/to/package.json
bin/auditor --package express --version 4.18.2
bin/auditor --resume <scan-id>
```

The original CLI provides persistent graph traversal and a license allowlist
summary, explicitly labeled as not evaluating security. The server/worker adds
full risk analysis to persisted scans. CLI local manifests preserve development
and production root edges. `SHUTDOWN_TIMEOUT` controls the CLI drain deadline.

## API

```sh
curl -X POST http://127.0.0.1:8080/scans \
  -H 'Content-Type: application/json' \
  -d '{"package":"express","version":"4.18.2"}'
```

The response is `202` with an ID. Poll `/scans/{id}` until `analysis` is
`completed`, then retrieve `/scans/{id}/report` and `/scans/{id}/graph`.
[API contracts](docs/api.md) cover pending/partial reports, graph bounds, watchlists,
history, comparison, change events and metrics.

## Verify and demonstrate

```sh
go test ./...
go test -race ./...
go test -race -tags=integration ./...
go vet ./...
npm --prefix web run build
npm --prefix web test
npm --prefix web audit
```

Tagged tests require PostgreSQL and create/drop isolated schemas. They use recorded
or synthetic responses rather than live registry data. See [testing](docs/testing.md).

- [Synthetic and live demo instructions](docs/demo.md)
- [Benchmark commands, limits and measured results](docs/benchmarks.md)
- [Architecture](docs/architecture.md) and [data models](docs/data-models.md)
- [M2–M7 acceptance record](docs/implementation/m2-m7.md)

Optional GitHub activity ingestion, ML scoring, multiple ecosystems, external
notifications and elaborate cloud infrastructure are not implemented.

## Repository audit and job operations service

The merged job-service workflow also supports repository dependency audits and
update reports for npm, Python and Go. Its operations dashboard is available at
`/operations`; package risk analysis remains at `/`. The shared server exposes
job operations under `/api/` as well as the risk scan routes.

```sh
docker compose up --build
```

Compose starts PostgreSQL, ordered migrations, the combined API, two worker
processes and the dashboard at http://localhost:3000. Both workers process risk
scans and generic job-service work, with separate claim/recovery rules. For local
development, `go run ./cmd/server` serves both APIs; `go run ./cmd/api` remains
available as the standalone job-only API. Run `go run ./cmd/worker` in another
terminal to process operations jobs; the server's embedded processor handles risk scans.

See [job-service architecture](docs/mvp/architecture.md),
[reliability](docs/mvp/reliability.md), and [demo](docs/mvp/demo.md).
