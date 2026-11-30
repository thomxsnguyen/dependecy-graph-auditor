# Architecture

The application remains modular Go with PostgreSQL as the durable queue and
source of historical evidence. There is no external broker or microservice split.

## Submission and traversal

`cmd/server` serves the React build and REST API. `POST /scans` validates an npm
name and exact version and creates the scan/root work transactionally. The retained
CLI can also submit local manifests, represented by an explicit local root.

`internal/engine` resumes persisted scans lacking reports. It connects
`internal/scan` traversal, `internal/risk` analysis and `internal/monitor` scheduling
and history. The server embeds an engine unless `API_ONLY=true`; independent
`cmd/worker` processes use the same construction/configuration in `internal/app`.

A free crawl worker claims one due or expired row with `FOR UPDATE SKIP LOCKED`.
It fetches metadata outside transactions, then commits these changes together:

1. A scan-specific exact package observation, if not already committed.
2. The incoming exact edge, retaining declared range and dependency kind.
3. Unique child work, only when this exact node is first expanded.
4. Parent completion, fenced by its current unexpired ownership token.

All writes roll back on failure. Cycles terminate through node deduplication;
diamonds preserve distinct incoming edges. Exact observations can satisfy later
incoming jobs within the same scan without another metadata fetch. Concurrent
first fetches may still repeat; execution is at least once, with duplicate-safe
committed results, not exactly-once HTTP.

## Leases and shutdown

Every claim rotates a token and sets a 30-second expiry. Heartbeats renew only
unexpired, currently owned running work. Expired/null leases are reclaimable;
startup never resets healthy work. Graph completion, heartbeat, retry and failure
paths reject a stale token. Final completion/terminal writes check real database
clock time; no network calls occur inside their transactions.

SIGINT/SIGTERM stops new claims and drains active handlers within the configured
crawl timeout. Discovered children remain durable. Context cancellation stops
source calls after the deadline. A killed process stops heartbeating, allowing
lease redelivery. PostgreSQL integration tests cover slow healthy work, concurrent
startup, expired claims, stale commits/failures and actual process termination.

The generic `queue.Queue`/`worker.Pool` and original in-memory auditor remain for
compatibility/reference tests. The generic Postgres claimant/reclaimer excludes
`scan_package` jobs. Current scans use the transactional executor instead of
recursive blocking channel sends.

## Evidence and reports

After traversal, the risk service evaluates persisted graph observations:

- OSV exact-version queries, pagination, advisory identity and severity evidence.
- BFS depth/reachability, unique version counts, fan-out, shared nodes and cycles.
- npm history, deprecation, inactivity and configurable release rules.

Each source has timeouts. Failure or insufficient history produces unknown
coverage. Dimension scores and the aggregate are gated on required evidence;
critical advisories sort first regardless of the aggregate. Source observations,
rule/scoring versions and dataset provenance are retained. Reports/findings commit
atomically and are immutable per scan. Duplicate analysis may perform repeated
source reads, but the first committed report wins without duplicate finding rows.

The API derives final status/coverage from the persisted report while graph-only
CLI status retains traversal meaning. A completed traversal can still be awaiting
analysis or produce a partial risk report. Poll `analysis`, not only job counts.

## Scheduling and history

Schedulers lock due watch rows with `SKIP LOCKED`, protect package/version
scheduling with a transaction advisory lock, and create scan/root work plus the
unique `(watch_id, scheduled_at)` occurrence in one transaction. An unfinished
same-identity scan prevents scheduled overlap. Missed intervals coalesce into one
scan, and a disabled watch retains history.

Reports compare against the preceding report for the same root/version. Added,
removed and changed findings form durable events; incomplete current coverage
never asserts resolved findings. Missing events are repaired after a crash between
report and event commits. The dashboard polls watchlists, history, comparison and
operational metrics. Notifications are dashboard events only.

## Limits

Transitive traversal currently covers npm production dependencies, not npm's full
installation algorithm or lockfiles. GitHub activity, external notifications,
public authentication and cloud deployment are not included. Shared graph commit
locking and PostgreSQL contention limit scaling; the benchmark demonstrates why
more processes are not automatically faster. Synthetic demo evidence is labeled
and kept separate from live observations.
