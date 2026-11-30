# Testing

Requires Go 1.26.6+, Node 26+ and PostgreSQL for tagged tests.

```sh
go test ./...
go test -race ./...
go vet ./...
docker compose up -d postgres
export DATABASE_URL='postgres://postgres:postgres@localhost:5432/jobqueue?sslmode=disable'
go test -race -tags=integration ./...
npm --prefix web ci
npm --prefix web run build
npm --prefix web test
npm --prefix web audit
```

Without `integration`, PostgreSQL tests are excluded. Tagged tests fail if the
server is unavailable; they create/drop isolated schemas and apply migrations.
The test role requires schema creation privileges. Tests use synthetic/recorded
registry and advisory responses, not live service state.

## Regression coverage

| Area | Verification |
|---|---|
| Persistent graph | Exact/range mapping, local roots, cycles, diamonds, multiple versions, historical scan isolation |
| Atomic completion | Injected child insert failure rolls back observation/children/completion; duplicate commit does not expand twice |
| Bounded work | 130 manifest roots/260 edges exceed legacy channel capacity without blocked producer/consumer recursion |
| Ownership/recovery | Healthy concurrent startup, renewable slow work, expired claims, stale heartbeat/commit/failure rejection, killed child process retaining committed root |
| Retry/coverage | Future retry survives restart; exhaustion commits unresolved/DLQ; failures remain partial/unknown |
| Source adapters | OSV positive/negative pages, duplicate/withdrawn advisories, malformed data, rate limits; npm range/exact resolution, malformed data and timeout |
| Risk rules | Cycle-safe metrics/paths, timestamped synthetic cadence/dependency/deprecation findings, inactivity, missing data and score suppression |
| Persistence/API | Immutable report reload, four endpoint contracts, invalid/oversized/pending/partial/unknown requests, graph bounds |
| Monitoring | Concurrent schedulers yield one occurrence; no unfinished overlap; failed occurrence insert creates no orphan scan; history/change idempotency and metrics |
| Full synthetic pipeline | 81-version/192-edge scan produces labeled report; revision adds one finding and changes severity while preserving history |
| Frontend | Submit/poll persisted results, inspect evidence/path, add monitoring, and display server validation errors |

The existing generic queue/pool, backoff, DLQ, semver, policy, reporting, manifest
and signal-handling suites remain. Their process helpers test legacy job behavior;
new scan/engine tests establish the current transactional path.

## Executed verification

During implementation, the race-enabled tagged Go suite and vet passed against
local PostgreSQL. TypeScript/Vite production build and Vitest interactions passed;
`npm audit` reported zero known vulnerabilities after updating affected dev tools.
An actual local fixture-mode server was exercised over HTTP through submission,
report/graph, comparison, watch creation/removal, history, metrics and a restart
with changed fixture evidence. Its temporary schema was removed afterward.

The available browser connection returned no browser instances. Consequently no
visual browser QA or video recording is claimed; frontend build, DOM interactions
and HTTP integration were verified. The synthetic benchmark separately launches
real worker processes and records controlled recovery; it is not a live-registry
load test. See [benchmarks](benchmarks.md) for raw measurements and limitations.
