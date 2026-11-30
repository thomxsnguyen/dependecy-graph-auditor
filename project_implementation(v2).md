# Open Source Package Risk Engine — Agent Implementation Guide

## 1. Mission and source of truth

Evolve the existing Go Dependency Graph Auditor (`mini-distributed-job-api`) into an npm software supply-chain risk engine. Preserve working infrastructure and implement in small, testable increments. This document supersedes the earlier proposal wherever it differs, particularly the choice of queue and milestone order.

Baseline: user-supplied repository review and the original `open-source-package-risk-engine.md` proposal. The review reports that `go test -race ./...` passed, PostgreSQL integration tests (build tag `integration`) were not run, and no tracked files were modified. These results are not independently verified here. Inspect the actual repository before editing; do not assume this snapshot remains current.

## 2. Product scope

A developer submits an npm package and exact version, obtains a dependency graph and explainable risk report, compares alternatives, and eventually monitors packages for changing risk. The four dimensions are known vulnerabilities, maintenance inactivity, release anomalies, and dependency complexity. License compliance remains an optional separate finding.

The product is a decision-support tool, not a guarantee of package safety or a malware detector. Never execute downloaded package code. Registry-derived dependency resolution approximates an installed tree; exact installed-tree analysis via `package-lock.json` is a later enhancement.

### MVP

- On-demand npm package/version scans with persistent scan-specific graphs.
- OSV advisory matching against exact resolved versions, complexity metrics, maintenance and basic release anomaly signals.
- Structured evidence, dependency paths, coverage and partial-scan reporting.
- Four REST endpoints and a minimal React/TypeScript dashboard for scan submission, progress, findings and graph exploration.

### After MVP

- Watchlists, recurring scans, historical comparisons and change notifications.
- Package comparison, multi-process execution, lease recovery and observability.
- Repeatable performance and failure benchmarks.

### Non-goals for now

No rewrite, RabbitMQ, Kubernetes, Redis, microservice decomposition, multiple package ecosystems, ML-based risk scoring, complex auth or elaborate cloud deployment. Introduce them only for a justified requirement. Keep a modular Go application and PostgreSQL as the durable job queue.

## 3. Current implementation (reported baseline)

| Component | Status |
|---|---|
| CLI | Reads local `package.json`; retain compatibility |
| npm crawler | Fetches metadata and resolves semver ranges |
| Workers | Bounded goroutine pool, dynamically discovered jobs |
| Job persistence | PostgreSQL-backed jobs, retry/backoff and DLQ |
| Dependency graph | In memory; not restart-safe |
| Analysis | License allowlist only |
| Reporting | Text summary and dependency-path logic |
| API | Not established in review |
| Frontend | Untracked `web/` dependencies, no application manifest or working dashboard established |
| Scheduling | Delayed retries only; recurring scans not implemented |
| Tests | Race-enabled Go suite reportedly passed; tagged database tests unverified |

Keep `RegistryClient`, `job.Handler`, existing module layout, semver handling, manifest parsing, worker abstractions and graceful shutdown concepts. Do not describe planned vulnerabilities, distributed recovery or frontend capabilities as implemented.

## 4. Existing defects and priorities

| Location (verify paths) | Finding | Required correction |
|---|---|---|
| `internal/auditor/handler.go` | Edges target declared ranges while nodes use resolved versions | Store declared range and exact target identity; connect root edges |
| `internal/auditor/store.go` | Graph in memory | Persist scan membership, edges and metadata |
| `internal/worker/pool.go` | Parent completion precedes child submission | Atomic completion, child work and graph writes |
| `internal/store/postgres/postgres.go` | Startup resets all running jobs | Expiring leases and ownership fencing before concurrent processes |
| Worker channel | Workers synchronously submit children into their own bounded queue; seeding can block | Persist children; dispatch according to free capacity |
| Reporting | License-passing package labeled clean | Separate compliance and security; expose unknown coverage |

Passing unit tests do not establish that these failure modes are covered.

## 5. Target architecture

```mermaid
flowchart TD
  CLI[Existing CLI] --> S[Scan service]
  UI[React dashboard] --> API[Go HTTP API]
  API --> S
  Scheduler[Later: scheduler] --> S
  S --> DB[(PostgreSQL: scans, jobs, graphs, evidence)]
  DB --> D[Capacity-aware dispatcher]
  D --> W[Bounded Go worker pool]
  W --> N[npm registry]
  W --> O[OSV]
  W --> G[Optional GitHub metadata]
  W --> DB
  DB --> R[Risk and report service]
  R --> API
```

Use the existing module boundaries. Suggested additions: scan service, graph persistence repository, risk evaluators, source adapters, report service and HTTP handlers. Names and file locations are proposals; adapt to existing conventions after inspection.

### Scan pipeline

1. Validate root npm name and exact version (or existing local manifest mode).
2. Create scan and root work transactionally; record observation time and resolver configuration.
3. Fetch metadata with bounded concurrency, timeouts and rate-limit handling.
4. Resolve declared ranges to exact versions; record edges and schedule unique child work.
5. Persist graph changes and job completion atomically; retry transient failures.
6. Determine scan completion from durable job state, including exhausted and unresolved work.
7. Evaluate risk dimensions from persisted evidence; retain coverage and errors.
8. Publish report and terminal status; compare historical snapshots later.

Do network calls outside database transactions. Keep transactions short. A scan with failed sources or unresolved dependencies must not be represented as fully covered.

## 6. Data model (proposed, adapt to existing migrations)

| Entity | Required fields / invariants |
|---|---|
| `scans` | id, root identity, requested version, status, configuration, created/started/finished timestamps, coverage |
| `packages` / `package_versions` | ecosystem, canonical name, exact version; unique identity |
| `scan_packages` | scan_id, package_version_id, metadata observation reference; unique pair |
| `dependency_edges` | scan_id, source identity, exact target identity, declared range, dependency kind; unique logical edge |
| `unresolved_dependencies` | scan, source, declared dependency/range, error and reason; no fabricated target |
| `jobs` | existing fields plus scan_id, deduplication key, attempt, available_at, status; later lease owner/token/expiry |
| `risk_findings` | scan, affected version, dimension, rule/advisory ID, severity, evidence, source, observed_at |
| `risk_snapshots` | scan, scoring version, dimension scores, aggregate if available, evidence coverage |
| `watchlist` | later: package/version policy, interval, next run, enabled |
| `scan_events` | optional progress and failure audit trail |

Represent a local manifest root explicitly even if it is not published. Exact package identity includes ecosystem, name and resolved version. Deduplicate nodes by scan and version, but preserve distinct incoming edges (diamond graphs). Do not overwrite historical metadata observations when rescanning. Use foreign keys, uniqueness constraints, transactional upserts and indexes for job claims, scan status and graph lookups. Use existing migrations tooling; avoid destructive migrations without explicit approval.

### State semantics

Proposed scan states: queued, running, completed, partial, failed. Completed means the required scan stages have terminated successfully with expected coverage; it does not mean safe. Partial means useful results exist but required evidence or traversal is incomplete. Failed means a usable report cannot be produced. Terminal status must derive from durable state, not in-process counters.

## 7. Processing correctness and reliability

For each completed crawl job, commit the following in one PostgreSQL transaction where practical:

- Persist package metadata and resolved edges for the scan.
- Insert deduplicated child jobs and record unresolved edges as appropriate.
- Mark parent complete only if the current worker is authorized to complete it.

Roll back the entire unit if any write fails. Retried processing must not duplicate graph rows. Use a durable dispatcher rather than recursive blocking sends into the worker channel. Preserve exponential backoff with jitter, retry budgets, DLQ and graceful shutdown; honor `Retry-After` where applicable.

Before enabling multiple independent worker processes, add lease expiration and ownership tokens, conditional heartbeat/completion, and expired-lease recovery. Do not reset healthy running jobs on startup. A stale worker must not be allowed to commit after another worker reclaims its job. Until this is implemented and tested, explicitly support only the verified execution mode. At-least-once processing is a target guarantee, not exactly-once execution. Idempotent commits provide duplicate-safe results.

## 8. Risk engine design

Each evaluator returns findings and coverage, not just a number. Findings contain source, observation timestamp, affected package version, rule version, human-readable explanation and evidence. A source failure produces unknown coverage, never a zero-risk score.

| Dimension | Proposed signals |
|---|---|
| Vulnerabilities | OSV advisories matching exact npm versions; severity when supplied; direct/transitive affected paths |
| Maintenance | npm deprecation, release inactivity, optional repository archival/activity metadata |
| Release anomalies | Publishing cadence deviations and sudden dependency additions/removals relative to earlier versions |
| Complexity | Unique reachable package-version pairs, graph depth, fan-out, shared dependencies, cycles |

Use cycle-safe graph algorithms; define depth explicitly (e.g. maximum shortest-path distance from root) rather than an unbounded longest path through cycles. Preserve advisory identities and avoid counting shared dependencies repeatedly. Provide representative affected paths with explicit output limits for large graphs.

### Provisional scoring

```text
risk = 0.40 * vulnerabilities + 0.20 * maintenance
     + 0.25 * release_anomalies + 0.15 * complexity
```

Each dimension ranges from 0 to 100. Proposed categories: 0–24 low, 25–49 moderate, 50–74 elevated, 75–100 high. These are unvalidated heuristics, not calibrated probabilities. Build and test findings before enabling aggregate scoring. Store scoring version; suppress definitive aggregate categories when required evidence is missing. Surface critical advisories independently of aggregate score. Inactivity does not prove abandonment; unusual releases do not prove compromise; complexity is not inherently malicious. Keep direct-package scores separate from transitive exposure.

External sources: `https://registry.npmjs.org/`, `https://osv.dev/`, optional `https://docs.github.com/en/rest`. Verify API contracts, quotas and failure handling during integration. Do not scrape arbitrary repository URLs; validate and constrain external requests, protect tokens and avoid logging secrets.

## 9. HTTP API and dashboard

| Method | Route | Behavior |
|---|---|---|
| POST | `/scans` | Validate package/version; return 202 and scan ID |
| GET | `/scans/{id}` | Durable status, counts, timestamps, coverage |
| GET | `/scans/{id}/report` | Findings, evidence, scores if available, report status |
| GET | `/scans/{id}/graph` | Exact nodes, edges and unresolved relationships; bounded output |

Proposed submission body: `{"package":"example-package","version":"1.2.3"}`. Use consistent structured errors, request size limits and validation. Define behavior for pending, partial and unknown scans; use pagination or bounded subgraphs for large results. Keep API contracts documented and tested. Initial UI polls status; WebSockets/SSE are optional later.

Dashboard: package/version input, progress, risk breakdown with evidence coverage, dependency explorer highlighting affected paths, and findings table. Later add side-by-side comparison, watchlist, historical risk trends and engineering metrics. Do not display invented live measurements or portray unknown risk as safe.

## 10. Implementation milestones and acceptance criteria

### M1 — Correct, persistent graphs (START HERE)

- [ ] Inspect existing schema, tests, graph identities, CLI and worker lifecycle; report current deviations before implementation.
- [ ] Add scan identity and schema migrations; retain existing CLI behavior.
- [ ] Correct declared-range/exact-version mapping and root edges.
- [ ] Persist scan packages, metadata, edges and unresolved work.
- [ ] Make child insertion, graph persistence and parent completion atomic.
- [ ] Eliminate bounded-channel producer/consumer deadlock in durable mode.
- [ ] Derive scan state from persisted jobs; retain historical graphs.
- [ ] Test pinned fixtures, cycles, diamond graphs, version multiplicity, queue saturation, transactional rollback and restart recovery.

**Exit:** a pinned fixture yields a connected graph with exact versions; restart preserves all committed results; interrupted completion cannot lose children; two scans remain isolated. Database integration tests must run against PostgreSQL before claiming these guarantees. If leases are not yet implemented, recovery tests must use the documented single-process mode and must not imply safe concurrent startup.

### M2 — Structured vulnerability and complexity findings

- [ ] Add source/evaluator interfaces and OSV adapter with fixtures.
- [ ] Implement exact-version advisory matches and affected paths.
- [ ] Calculate documented cycle-safe complexity metrics.
- [ ] Persist findings, timestamps, coverage and errors.

**Exit:** known positive/negative advisory fixtures and graph fixtures yield expected evidence; unavailable advisory data is unknown.

### M3 — On-demand scan API

- [ ] Implement four endpoints from section 9 and package/version validation.
- [ ] Add HTTP contract tests for valid, invalid, pending, partial and unknown scans.

**Exit:** API submits a scan, reports durable progress and retrieves the persisted report and graph after restart.

### M4 — Maintenance and release signals

- [ ] Ingest publication history, deprecation and optional repository metadata.
- [ ] Implement deterministic, documented anomaly rules with configurable thresholds.
- [ ] Store observations and scoring version; introduce provisional scoring only after evidence coverage is implemented.

**Exit:** timestamped fixture evidence, synthetic anomaly cases and missing-data cases pass; explanations match actual rules.

### M5 — Dashboard

- [ ] Establish frontend manifest and minimal React/TypeScript application.
- [ ] Implement submission, polling, findings and dependency path visualization.

**Exit:** a user can complete an end-to-end scan and inspect evidence without the CLI.

### M6 — Monitoring and multi-process execution

- [ ] Implement leases, ownership checks and safe expiry recovery before enabling multiple processes.
- [ ] Add scheduled scans with durable claims and unique schedule occurrence keys.
- [ ] Prevent unintended overlapping scans; compare snapshots and record changed findings.
- [ ] Add structured logs and metrics (queue depth, retries, processing latency, throughput, source errors).

**Exit:** recurring scans execute without duplicate scheduled work; controlled worker termination recovers work with no missing or duplicated committed graph results; stale owners cannot commit.

### M7 — Benchmarks and portfolio demo

- [ ] Measure sequential versus bounded-concurrent processing and, only after M6, multiple worker processes.
- [ ] Record throughput, median/P95 scan latency, peak memory, database write time, duplicate requests avoided and failure recovery time.
- [ ] Document workload, machine, cache state, sample count and configuration; separate fixture and live-registry results.

**Exit:** repeatable benchmark commands, raw results and accurate resume claims; no invented metrics.

## 11. Test and engineering workflow

Run `go test ./...`, `go test -race ./...`, and inspect the repository's documented PostgreSQL integration command (typically `go test -tags=integration ./...`, with required database environment configured). Run formatting and vet for changed Go code. Use recorded/synthetic fixtures for deterministic tests; avoid depending on live registry responses in unit tests.

Required failure tests: rollback after graph writes, interruption before parent completion, retry exhaustion, malformed responses, source timeout/rate limit, duplicate job processing, graph cycles, multiple exact versions, restart with committed results, queue saturation, and stale-lease ownership once multi-process support exists. Report skipped tests and reasons. Never infer a guarantee solely from race-detector success.

## 12. Demo and recruiter value

Demo title: **Would you trust this dependency?** Compare pinned versions of two npm libraries, inspect a real timestamped advisory and its transitive path, show maintenance and complexity evidence, and demonstrate a historical change using a clearly labeled synthetic anomaly fixture. After multi-process recovery is implemented, terminate a worker during a controlled scan and show recovery plus duplicate-free persistence. Finish with reproducible benchmark results. Do not accuse real packages of malicious behavior based on heuristics.

The strongest portfolio signals are graph correctness, transactional job processing, data ingestion, explainable risk evaluation, scheduling, failure recovery and measured performance. Resume statements must reflect completed and tested features only.

## 13. Repository hygiene and agent operating rules

The review reports untracked `bin/`, `output/`, `tmp/`, `web/` and a tracked root `auditor` executable. Inspect before changing `.gitignore`; do not delete user files or discard existing changes. Reconcile README prerequisites with `go.mod`; update `docs/testing.md` to document actual implementation and tagged tests. Keep implemented versus planned features explicit. Update architectural notes alongside migrations and API changes.

For every task:

1. Inspect repository status, relevant files, migrations and existing tests.
2. Choose the earliest incomplete milestone; do not jump ahead without user direction.
3. Explain a focused implementation plan and acceptance criteria; then implement the requested scope.
4. Prefer small changes preserving existing interfaces. Avoid unrelated refactors and speculative dependencies.
5. Add regression tests, run applicable verification and inspect the diff.
6. Report changed files, behavior, tests passed/failed/skipped, remaining risks and next milestone. Do not claim untested behavior or fabricate metrics.

### Immediate instruction to the coding agent

Begin M1 only. Inspect `internal/auditor/handler.go`, `internal/auditor/store.go`, `internal/worker/pool.go`, `internal/store/postgres/postgres.go`, CLI entry point, migrations and tests. Establish a minimal scan-specific persistent graph model and fix exact-version/root-edge correctness. Sequence atomic child submission and queue dispatch changes as reviewable increments within M1. Do not build risk scoring, a dashboard or introduce a new broker until M1 acceptance criteria are satisfied. If repository inspection contradicts this document, report the discrepancy and adapt the implementation rather than blindly following assumptions.
