import { useEffect, useState } from "react";
import { get, Report, Finding } from "./types";
type Comparison = {
  left: Report;
  right: Report;
  changes: { added: Finding[]; removed: Finding[] | null; changed: Finding[] };
};

export function CompareReports({
  scanID,
  initialRight = "",
}: {
  scanID: string;
  initialRight?: string;
}) {
  const [right, setRight] = useState(initialRight),
    [comparison, setComparison] = useState<Comparison | null>(null),
    [error, setError] = useState("");
  useEffect(() => setRight(initialRight), [initialRight]);
  const compare = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      setComparison(
        await get<Comparison>(
          `/compare?left=${encodeURIComponent(scanID)}&right=${encodeURIComponent(right)}`,
        ),
      );
      setError("");
    } catch (e) {
      setError((e as Error).message);
    }
  };
  return (
    <>
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      {scanID && (
        <section className="panel">
          <div className="section-title">
            <div>
              <span className="eyebrow">05 / COMPARE EVIDENCE</span>
              <h2>Compare two reports</h2>
            </div>
            <span>Current scan is the left report</span>
          </div>
          <form className="compare-form" onSubmit={compare}>
            <input
              aria-label="Comparison scan ID"
              required
              placeholder="Another completed scan ID"
              value={right}
              onChange={(e) => setRight(e.target.value)}
            />
            <button className="quiet">Compare reports ↗</button>
          </form>
          {comparison && (
            <>
              <div className="comparison">
                {[comparison.left, comparison.right].map((r, i) => (
                  <article key={i}>
                    <span>{i === 0 ? "CURRENT" : "COMPARISON"}</span>
                    <h3>
                      {r.package ? `${r.package}@${r.version}` : r.scan_id}
                    </h3>
                    <strong>
                      {r.aggregate == null
                        ? "Unknown"
                        : `${r.aggregate.toFixed(1)} / 100`}
                    </strong>
                    <small>
                      {r.status} · {new Date(r.observed_at).toLocaleString()}
                    </small>
                    <p>
                      {r.complexity.unique_packages} unique package versions
                    </p>
                    <details>
                      <summary>Direct versus transitive scores</summary>
                      <pre>
                        {JSON.stringify(
                          {
                            direct: r.direct_scores,
                            exposure: r.exposure_scores,
                          },
                          null,
                          2,
                        )}
                      </pre>
                    </details>
                  </article>
                ))}
              </div>
              <p>
                {comparison.changes.added.length} added ·{" "}
                {comparison.changes.changed.length} changed ·{" "}
                {comparison.changes.removed === null
                  ? "Removal assessment unavailable"
                  : `${comparison.changes.removed.length} removed`}{" "}
                findings
              </p>
              <details>
                <summary>Finding changes</summary>
                <pre>{JSON.stringify(comparison.changes, null, 2)}</pre>
              </details>
            </>
          )}
        </section>
      )}
    </>
  );
}
