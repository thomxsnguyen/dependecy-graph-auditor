# Architecture

## Current M1 execution path

The CLI uses `internal/scan.Repository` for creation, processing, status and graph
retrieval. PostgreSQL stores both pending work and historical scan observations.
The application remains modular Go; it has no HTTP server or external broker.

1. Create a scan and root work in one transaction. A local manifest instead
   creates an explicit local root node and one job per declared dependency/kind.
2. Acquire a session advisory lock for the database schema. Reject a second
   executor; only then return this scan's interrupted running jobs to pending.
3. Start a fixed number of goroutines. Each claims one eligible job when free,
   using `FOR UPDATE SKIP LOCKED`; there is no dispatch buffer to saturate.
4. Fetch and resolve metadata through the existing `RegistryClient`, outside a
   transaction. Verify package identity and exact version before writing.
5. In one short transaction, lock the scan and job, insert the observation if
   new, persist the exact incoming edge, insert unique child work for a newly
   observed node, and complete the parent. Roll back everything on failure.
6. Schedule failed work using the existing jittered backoff and `Retry-After`
   where supplied. Exhaustion commits job status, DLQ and unresolved evidence
   together. A source failure does not create an exact target node.
7. Derive traversal status from durable pending/running/exhausted jobs, including
   future retries. Render the report from persisted graph observations.

The crawl handler retains the `job.Handler` contract. Its graph transaction owns
completion; it returns no child jobs to a channel. The old `worker.Pool` and
`queue.Queue` remain available for their original generic workload/tests, but the
scan CLI bypasses that path because it cannot atomically commit graph expansion.
Do not combine those executors against the same database.

## Graph correctness

Nodes are unique per scan and exact version. A dependency job carries its source,
declared target range and kind until the registry resolves the target. Completion
then creates the exact incoming edge. Distinct parents preserve diamond edges;
a previously observed target does not expand again. This terminates cycles while
preserving multiple versions of the same package. Local roots use ecosystem
`local` and an empty version, and are excluded from package license counts.

Network requests may repeat for shared incoming dependencies or after interruption;
M1 promises duplicate-safe committed rows, not exactly-once network execution.
The first successful observation of a version within a scan is retained. Separate
scans never overwrite historical observations. Registry resolution is an
approximation of installation, not npm's full peer/optional/lockfile algorithm.

## Recovery and shutdown

Only one executor is supported per schema. The session lock is held on a dedicated
connection for the run; recovery affects only the selected scan. A killed process
releases its lock, and `--resume` retries interrupted work while retaining all
committed observations and child work. Work interrupted before transaction commit
can be retried without leaving partially persisted graph changes.

SIGINT/SIGTERM stops claims, allows current handlers to commit discovered children,
and cancels their work context after the configured drain deadline. Those children
stay pending for resume. Registry calls and database calls accept cancellation.
Leases, stale-owner fencing, automatic scheduling and independent workers belong
to later milestones; the session lock is not a substitute for those guarantees.

## Status and reporting

- `queued`: created, execution not started.
- `running`: pending or running work remains, including delayed retries.
- `completed`: traversal terminated without exhausted work.
- `partial`: exhausted work exists, but at least one published package resolved.
- `failed`: exhausted work exists and no published package resolved.

A local root alone does not count as a successful package resolution. Empty local
manifests complete with zero registry work. Traversal coverage is complete,
incomplete or unknown; security coverage is always `not_evaluated` in M1.
License allowlist results must not be presented as security assurance.
