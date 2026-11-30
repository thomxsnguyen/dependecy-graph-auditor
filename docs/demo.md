# Demo — Would you trust this dependency?

## Reproducible synthetic mode

Use a separate development database or schema. Never present these findings as
real advisories. The report's `dataset` field and dashboard banner explicitly label
`synthetic-fixture-v1`.

```sh
# DATABASE_URL points to your isolated demo database/schema.
go run ./cmd/migrate
npm --prefix web ci
npm --prefix web run build
DATA_MODE=fixture go run ./cmd/server
```

Open port 8080 and submit **fixture-root@1.0.0**. The fixture produces 81 exact
versions and 192 edges, a synthetic advisory on a shared dependency, and a release
dependency-change flag. Inspect the advisory evidence and follow its affected
path. Submit **fixture-alternative@1.0.0** and compare the two scan IDs. The smaller
graph does not imply that a real-world alternative is safe.

Add a package to the watchlist. The first scheduled occurrence is immediately due;
subsequent occurrences use the selected hour/day/week interval. Open historical
observations and inspect the metrics panel. No numbers are invented by the UI.

To simulate changing evidence, stop the server and restart with:

```sh
DATA_MODE=fixture FIXTURE_REVISION=1 go run ./cmd/server
```

Resubmit fixture-root@1.0.0. Its new report adds a synthetic publisher deprecation
and changes the synthetic advisory severity from high to critical. Compare it with
the earlier scan or call `/scans/{id}/changes`. The earlier report remains unchanged.
Existing reports are not retroactively reevaluated when the fixture revision changes.

For independent workers, use `API_ONLY=true DATA_MODE=fixture` on the server and
`DATA_MODE=fixture WORKERS=4` on each `cmd/worker` process, all with the same database
and revision. The benchmark below provides the controlled kill/recovery demo:

```sh
go build -o bin/benchmark ./cmd/benchmark
bin/benchmark -samples 5 -output benchmarks/my-results.json
```

The harness starts actual worker processes, kills a process after a durable claim,
waits for lease redelivery, and verifies the recovered graph. Database tests also
kill a worker after its root graph is committed and reject stale ownership writes.

## Live mode

Unset `DATA_MODE` and use a separate live database/schema. Submit pinned versions
of two npm packages relevant to your comparison, then inspect the returned source
timestamps and coverage. The fixture data must not be combined with live findings.
Source errors produce unknown coverage and may make the report partial; do not
promise a specific live advisory or anomaly in advance.

No demo video or visual browser verification was generated in this environment.
The runnable workflow, HTTP end-to-end check, UI interaction tests and benchmark
raw data are available for recording a demonstration locally.

## Accurate portfolio wording

- Built an npm risk-analysis service with timestamped advisory, maintenance,
  release and complexity evidence, persistent graphs and affected dependency paths.
- Implemented transactional graph expansion, renewable fenced job leases,
  duplicate-safe scheduled occurrences, historical changes and a React dashboard.
- Measured a synthetic 81-version/192-edge traversal across sequential, concurrent
  and independent-process configurations; cite the actual results and workload
  from [benchmarks](benchmarks.md), rather than implying live-registry throughput.
