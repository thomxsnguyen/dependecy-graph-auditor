# Risk evidence and provisional rules

The service queries OSV's [exact version query endpoint](https://google.github.io/osv.dev/post-v1-query/)
using npm name and resolved version, follows pagination, deduplicates advisory IDs
per package version and ignores withdrawn records. Failed/malformed pages produce
unknown coverage, never an empty successful result. Available severity information
is retained in evidence; database severity labels are used when present, otherwise
the label is unknown. The implementation does not calculate CVSS vector scores.

npm publication times, deprecation and dependency metadata come from the full
[registry package document](https://github.com/npm/registry/blob/main/docs/REGISTRY-API.md).
Only fixed registry/OSV origins are configured by the application. Repository URLs
in package metadata are never fetched; GitHub activity is optional and not enabled.

## Deterministic signals

| Rule | Default trigger / evidence |
|---|---|
| `npm-deprecated` | Publisher marks the selected exact version deprecated; retain message |
| `release-inactivity` | Latest observed package release is at least 730 days old; retain time and elapsed days |
| `dependency-change` | At least 5 additions and dependency count at least twice the predecessor's (minimum baseline 1), OR at least 5 removals affecting half the predecessor's dependency names |
| `publishing-cadence` | Current gap is less than one tenth of the median of 3 preceding positive publication intervals |

The predecessor is determined by publication time (version string breaks ties),
not the highest semver. Insufficient cadence baseline or missing/invalid/future
publication times make anomaly coverage unknown. Missing target publication data
makes both history-based dimensions unknown. Rule input observations and configured
thresholds are stored even when no rule fires. To bound public-worker memory,
retained history evidence includes the relevant publication window, latest release,
deprecation and dependency/delta counts rather than every historical manifest. Changes to dependency ranges without
added/removed names are not currently anomaly triggers.

Example override (unspecified fields retain defaults):

```sh
export RISK_RULES_JSON='{"inactive_days":1095,"dependency_delta":8,"growth_factor":3,"cadence_factor":12,"baseline_intervals":4}'
```

Inactivity does not prove abandonment, and unusual publishing does not establish
compromise. The fixtures include explicitly synthetic anomalies for reproducibility.

## Graph metrics

Unique reachable npm package-version pairs include the published root; local
manifest roots are excluded. Depth is maximum shortest-path distance from the
root, computed by BFS. Fan-out counts unique adjacent targets; shared dependencies
have multiple distinct incoming neighbors. Kahn's algorithm detects cycles safely.
Unresolved relationships make metrics lower bounds and complexity coverage unknown.
One deterministic shortest affected path is retained, rather than enumerating
exponentially many diamond paths.

## Scoring version `heuristic-v1`

For each finding, provisional severity values are critical 100, high 75,
moderate/medium 50, low 25, unknown 60. A dimension uses the maximum observed finding
value, not a sum over paths. Complexity exposure is:

```text
min(100, unique_package_versions / 5 + depth * 3 + max_fan_out)
```

Direct scores include only the published root's own findings (local manifests use
their direct dependencies). Direct complexity is the bounded number of unique
root dependencies. Exposure includes unique findings throughout the graph.
No direct aggregate is conflated with transitive exposure.

The exposure aggregate is `0.40*vulnerabilities + 0.20*maintenance +
0.25*release_anomalies + 0.15*complexity`. Categories are low below 25, moderate
below 50, elevated below 75, high otherwise. All are unvalidated heuristics,
not probabilities. Any required unknown coverage suppresses the aggregate/category
and the affected dimension scores. Reports still show known critical advisories
independently and record incomplete source coverage/errors.

Reports and metadata observations are immutable per scan. New rules or a repaired
source require a new scan; old results retain their scoring version and evidence.
