# Testing

Requires the Go version in `go.mod` (1.26.6+) and PostgreSQL for tagged tests.

```sh
go test ./...
go test -race ./...
go vet ./...
docker compose up -d postgres
export DATABASE_URL='postgres://postgres:postgres@localhost:5432/jobqueue?sslmode=disable'
go test -race -tags=integration ./...
```

Without the `integration` tag, PostgreSQL tests are excluded. A successful
`go test ./...` alone does not verify persistence or recovery. Tagged tests fail
if PostgreSQL is unavailable; they do not silently skip database verification.
Each database test creates an isolated schema and drops it afterward. The test
role therefore needs schema creation privileges; use a local development database.
No tests require live npm or advisory data.

## M1 regression coverage

`internal/scan/repository_integration_test.go` applies all migrations and covers:

- Pinned exact nodes/edges, declared ranges, cycles, diamonds, multiple versions,
  historical observations and isolation between scans.
- Local root connections and 130 initial dependencies/260 edges, beyond the
  legacy channel capacity; child scheduling cannot block a channel consumer.
- An injected database failure during child insertion, after the observation
  write: no observation or completed parent survives rollback; restart succeeds.
- Duplicate completion without duplicated graph rows or child expansion.
- Exhaustion, durable DLQ/unresolved records, and partial versus failed coverage.
- Concurrent startup rejection before reclaiming healthy work.
- A subprocess killed while processing a child, then resumed with the already
  committed root preserved and its child completed.
- Graceful stop preserving the next frontier and future retries surviving resume.

`internal/scan/runner_test.go` verifies malformed or mismatched registry identities
and invalid root submissions fail before database writes.
`internal/auditor/registry_test.go` uses `httptest` for range resolution, pinned
versions, malformed JSON, source timeout, HTTP failures and rate-limit evidence.
CLI tests cover argument modes and a persistent empty-manifest scan/resume.
Manifest tests verify production/development dependency kinds are retained.

The existing queue, worker, backoff, DLQ, semver, policy, report and manifest tests
remain. Legacy tagged tests exercise the original generic queue's process recovery
and signal draining, rather than the new scan transaction path.

## Verification limits

M1 tests establish the documented single-executor mode with local PostgreSQL and
recorded/synthetic registry data. They do not establish multi-process lease safety,
full npm installation parity, live-registry performance or security accuracy.
Lease expiry/stale-owner tests, advisory matching, risk evaluation, API contracts,
frontend flows and benchmarks belong to their later milestones.
