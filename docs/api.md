# HTTP API

The local server binds to `127.0.0.1:8080` by default. JSON responses use snake_case;
errors on documented handlers use `{"error":{"code":"...","message":"..."}}`.
Storage errors are logged, with generic public messages. Submission bodies are
limited to 4096 bytes and reject unknown fields or trailing JSON.

## Scan endpoints

| Method / route | Contract |
|---|---|
| `POST /scans` | `{"package":"example","version":"1.2.3"}`; exact semver and npm name required; 202 `{id,status:"queued"}` and `Location` header |
| `GET /scans/{id}` | 200 persisted job counts, timestamps, coverage, status and analysis stage |
| `GET /scans/{id}/report` | 202 `{status:"pending"}` until a persisted report exists; 200 thereafter, including partial/failed results |
| `GET /scans/{id}/graph?limit=200` | 200 exact nodes/edges, unresolved work, total counts and truncation flag; limit 1–1000 |

Unknown scans return 404; invalid submissions/limits return 400; oversized initial
body decoding returns 413. Repeating a submission creates a separate historical
scan. Both scoped names (`@scope/package`) and ordinary names are accepted.
A negative advisory response means no matching advisories in that observation,
not proof of safety.

Scan status is traversal-derived until a report exists. A traversal-complete scan
still reports `running` through the API while analysis is pending. Once persisted,
the report supplies final coverage and status: completed, partial or failed.
Always inspect `analysis`; a failed traversal may still await its failure report.
Graph-only CLI status retains its traversal meaning.

The report includes dimension coverage, errors, timestamped findings, representative
affected paths (maximum 64 entries), direct and exposure scores, complexity,
scoring version and dataset provenance. Aggregate/category are absent or null when
required evidence is unknown. Critical findings sort first. Findings output is
bounded to 1000 with total/truncation metadata; raw source documents remain stored
in PostgreSQL and are omitted from HTTP responses. A bounded graph includes only
edges whose endpoints are in its selected node set, and may omit parts of paths.

## Monitoring endpoints

| Method / route | Contract |
|---|---|
| `POST /watchlist` | `{package,version,interval_seconds}`; 60–31536000 seconds; 201 `{id}`; duplicate enabled identity 409 |
| `GET /watchlist` | Up to 100 watches, newest first, with enabled flag, next due time and latest scan ID |
| `DELETE /watchlist/{id}` | Disable monitoring, retaining historical occurrences; 204; unknown ID 404 |
| `GET /history?package=...&version=...` | Up to 100 newest summaries; version optional; URL-encode scoped names |
| `GET /scans/{id}/changes` | Persisted added/removed/changed findings against the preceding same-root/version report; 404 until event exists |
| `GET /compare?left=...&right=...` | Two persisted report summaries and finding changes; IDs may refer to different packages; 404 if reports are unavailable |
| `GET /metrics` | Persisted queue/running/exhausted counts, retries, expired leases, metadata fetches/cache savings, source errors, reports, mean latency and lifetime throughput |

A change event is idempotent and repaired after restart if report commit preceded
process failure. Missing findings in an incomplete current report do not count as
resolved: `removed` is null. Changed evidence ignores collection timestamps but
compares severity and rule evidence. These are dashboard findings, not email or
push notifications.

Metrics are observations, not benchmark claims: throughput is completed scan jobs
divided by time since the first scan; job latency is from the latest claim to its
terminal completion, and mean scan latency includes analysis completion. They do
not measure external registry capacity or a sliding time window.
