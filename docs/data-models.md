# Data models

`001_jobs.sql` retains the generic jobs and DLQ schema. `002_scans.sql` adds M1
scan storage without deleting or rewriting existing rows. Apply migrations in
filename order; Compose's init directory only runs on a fresh volume.

| Table | M1 purpose and invariants |
|---|---|
| `scans` | UUID text ID, root name/requested version, local-root flag, resolver configuration, status, coverage, created/started/finished timestamps |
| `jobs` | Existing job fields plus nullable scan foreign key and deduplication key; unique `(scan_id, dedup_key)` for scan work |
| `scan_packages` | Immutable per-scan observation: ecosystem, name, exact version, parsed registry metadata JSON and database observation timestamp; primary key `(scan_id, name, version)` |
| `dependency_edges` | Scan, source/target name and exact version, declared range and kind; both ends reference observed scan nodes; all relationship fields form the unique key |
| `unresolved_dependencies` | Scan/job, source, requested name/range/kind, terminal error and timestamp; no fabricated target version; unique per scan/job |
| `dlq` | Existing terminal job snapshot and error, inserted in the same transaction as unresolved scan work |

Only npm package nodes are supported; local manifest roots use ecosystem `local`
with version `''`. Ecosystem is therefore implicit for resolved nodes in M1's
composite identities. Global package catalogs and normalized shared metadata
observations can be introduced when needed; separate scans already retain
independent, timestamped metadata.

Scan job type is `scan_package`. The JSON payload preserves `Name`, `Version`
(the requested range or exact version), `FromName`, `FromVersion` and `Kind`.
Its serialized relationship is the deduplication key. Source fields are empty for
a published root, whose job has kind `root`. Manifest root edges preserve
`production` or `development`; discovered registry dependencies are `production`.

A successful transaction inserts a target node, its incoming edge, and (only for
a newly inserted target node) child jobs, then marks the parent completed. Scan
row locking serializes commits within one scan while HTTP calls remain concurrent.
Repeated committed delivery is a no-op; uniqueness constraints prevent duplicate
observations, edges and child work. Failed transactions roll back expansion and
completion together.

Pending/running jobs determine whether traversal is active. Exhausted jobs and
resolved npm observations determine partial/failed status. There are no risk
findings, scores, watchlists or leases in this migration. Status transitions are
documented in [architecture](architecture.md).
