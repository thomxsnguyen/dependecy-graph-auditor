# Data models

Apply additive migrations in filename order with `go run ./cmd/migrate`. Compose's
init directory runs them only for a fresh database volume. Stop application
processes before migrating an existing database.

| Table | Purpose and invariants |
|---|---|
| `scans` | Root/requested version, local-root flag, resolver configuration, traversal state/coverage and timestamps |
| `jobs` | Generic job fields; optional scan foreign key; unique scan/dedup key; renewable ownership token/expiry, latest claim/completion times, last failure and metadata-fetch count |
| `scan_packages` | Immutable per-scan parsed registry observation with ecosystem, exact name/version, metadata JSON and observation timestamp; primary key `(scan_id,name,version)` |
| `dependency_edges` | Scan, source/target exact identities, declared range and kind; both endpoints reference observed nodes; unique logical relationship |
| `unresolved_dependencies` | Scan/job, source, requested name/range/kind, terminal error and observation time; no invented exact target |
| `dlq` | Terminal job payload/attempt/error snapshot, committed with exhausted scan work |
| `risk_reports` | Unique scan report JSON, evidence coverage, dimension/direct/exposure scores, collection/completion timestamps, scoring version and dataset provenance |
| `risk_findings` | Unique `(scan,package,version,dimension,rule_id)` and full JSON evidence including source, severity, rule version, affected path and timestamp |
| `watchlist` | Pinned identity, interval, next due time and enabled flag; one enabled watch per identity |
| `schedule_occurrences` | Unique `(watch_id,scheduled_at)` and unique scan reference; atomic with scan creation |
| `scan_events` | Unique scan/event-kind evidence, including historical risk changes |

Migrations: `001_jobs.sql` generic work; `002_scans.sql` scan graphs;
`003_risk.sql` reports/findings; `004_monitoring.sql` leases, scheduling, events
and processing observations. `db.Apply` embeds those same SQL files for the CLI
migration and benchmark harness; it does not remove existing records.

Local roots use ecosystem `local` and empty version. All resolved package nodes
are npm, so ecosystem is implicit in current composite identities; supporting
other ecosystems would require a deliberate migration. Separate scans retain
independent observations, rather than overwriting a global package catalog.

Scan job payloads preserve `Name`, `Version` (requested exact version/range),
`FromName`, `FromVersion` and `Kind`; their serialized relationship is the work
deduplication key. Registry children are production dependencies; manifest root
edges retain production/development kind.

The scan row lock serializes graph expansion, while job-row locking and
`lease_token`/`lease_until` fence ownership. Source reads happen outside transactions.
An immutable report is the persisted analysis snapshot; normalized findings and
report commit together. Scheduling occurrence/scan/root-job writes also share a
transaction. Historical metadata, reports and disabled watch occurrences are not
deleted by application workflows.
