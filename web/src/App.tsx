import { useEffect, useState } from "react";
import { Finding, Graph, Report, Status, get } from "./types";
import { GraphView } from "./GraphView";
import { publicDemo } from "./config";
import { CompareReports } from "./CompareReports";
import { Monitoring } from "./Monitoring";
import "./style.css";
const labels: Record<string, string> = {
  vulnerabilities: "Known vulnerabilities",
  maintenance: "Maintenance",
  release_anomalies: "Release anomalies",
  complexity: "Dependency complexity",
};
export default function App() {
  const [name, setName] = useState(""),
    [version, setVersion] = useState(""),
    [scanID, setScanID] = useState(
      () => new URLSearchParams(location.search).get("scan") || "",
    );
  const [status, setStatus] = useState<Status | null>(null),
    [report, setReport] = useState<Report | null>(null),
    [graph, setGraph] = useState<Graph | null>(null);
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [selected, setSelected] = useState<Finding | null>(null),
    [node, setNode] = useState("");
  useEffect(() => {
    if (!scanID) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    setStatus(null);
    setReport(null);
    setGraph(null);
    setSelected(null);
    setNode("");
    const poll = async () => {
      try {
        const s = await get<Status>(`/scans/${scanID}`);
        if (stopped) return;
        setStatus(s);
        const g = await get<Graph>(`/scans/${scanID}/graph?limit=200`);
        if (stopped) return;
        setGraph(g);
        if (s.analysis === "completed") {
          const r = await get<Report>(`/scans/${scanID}/report`);
          if (!stopped) {
            setReport(r);
            setError("");
          }
        } else {
          timer = setTimeout(poll, 1500);
        }
      } catch (e) {
        if (!stopped) {
          setError((e as Error).message);
          timer = setTimeout(poll, 5000);
        }
      }
    };
    void poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [scanID]);
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    setBusy(true);
    try {
      const result = await get<{ id: string }>("/scans", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ package: name.trim(), version: version.trim() }),
      });
      setScanID(result.id);
      history.replaceState(null, "", `?scan=${result.id}`);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const findings =
    report?.findings.filter(
      (f) => !node || `${f.package}@${f.version}` === node,
    ) || [];
  return (
    <div className="shell">
      <aside>
        <a className="brand" href="/">
          ◈{" "}
          <span>
            PACKAGE
            <br />
            RISK ENGINE
          </span>
        </a>
        <div className="nav-label">WORKSPACE</div>
        <a className="nav active" href="#analysis">
          ↗ Package analysis
        </a>
        <a className="nav" href="#findings">
          ≡ Evidence & findings
        </a>
        <a className="nav" href="#graph">
          ⌘ Dependency graph
        </a>
        {!publicDemo() && (
          <a className="nav" href="#monitoring">
            ◷ Monitoring & history
          </a>
        )}
        <a className="nav" href="/operations">
          Job operations ↗
        </a>
        <div className="aside-note">
          <span className="dot" /> npm ecosystem
          <br />
          <small>Evidence, before assumptions.</small>
        </div>
      </aside>
      <main id="analysis">
        <header>
          <div>
            <span className="eyebrow">SUPPLY CHAIN / PACKAGE INTELLIGENCE</span>
            <h1>
              Would you trust
              <br />
              this dependency?
            </h1>
            <p>
              Inspect known advisories, release signals and the dependencies
              beneath them.
            </p>
          </div>
          <span className="badge">OBSERVABLE RISK · EXPLAINED</span>
        </header>
        <form onSubmit={submit} className="scan-form">
          <label>
            npm package
            <input
              aria-label="npm package"
              required
              placeholder="@scope/package or package"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </label>
          <label>
            Exact version
            <input
              aria-label="Exact version"
              required
              placeholder="1.2.3"
              value={version}
              onChange={(e) => setVersion(e.target.value)}
            />
          </label>
          <button disabled={busy}>
            {busy ? "Submitting…" : "Analyze package ↗"}
          </button>
        </form>
        <p className="notice">
          Try a real package:{" "}
          <button
            type="button"
            className="quiet"
            onClick={() => {
              setName("express");
              setVersion("4.18.2");
            }}
          >
            Use express@4.18.2
          </button>{" "}
          Then select Analyze package.
        </p>
        {publicDemo() && (
          <p className="notice">
            Public demo: run on-demand analyses and compare reports. Results are
            shared; recurring monitoring and queue controls are reserved for the
            operator.
          </p>
        )}
        {error && (
          <p role="alert" className="error">
            {error}
          </p>
        )}
        {!scanID ? (
          <section className="empty">
            <span>01 — START WITH A QUESTION</span>
            <h2>What does your next dependency bring with it?</h2>
            <p>
              Submit a pinned npm version to trace its graph and inspect
              timestamped evidence. Reports support your investigation; they do
              not certify safety.
            </p>
            <div className="pill-row">
              <span>Known advisories</span>
              <span>Release history</span>
              <span>Transitive exposure</span>
            </div>
          </section>
        ) : (
          <>
            <section className="scan-heading">
              <div>
                <span className="eyebrow">CURRENT ANALYSIS</span>
                <h2>
                  {status
                    ? `${status.package}@${status.version}`
                    : "Loading scan…"}
                </h2>
                <small>Scan {scanID}</small>
              </div>
              <span className="status">
                {status?.status || "loading"}{" "}
                {status && status.analysis !== "completed"
                  ? "· analysis pending"
                  : ""}
              </span>
            </section>
            <div className="stats">
              <div>
                <span>OBSERVED RISK</span>
                <strong>
                  {report?.aggregate != null
                    ? `${report.aggregate.toFixed(1)} / 100`
                    : "Unknown"}
                </strong>
                <small>
                  {report?.category || "Evidence incomplete or pending"}
                </small>
              </div>
              <div>
                <span>UNIQUE PACKAGE VERSIONS</span>
                <strong>
                  {report?.complexity.unique_packages ??
                    graph?.total_nodes ??
                    "—"}
                </strong>
                <small>Shared dependencies counted once</small>
              </div>
              <div>
                <span>CRAWL PROGRESS</span>
                <strong>
                  {status?.completed ?? 0}
                  <em> complete</em>
                </strong>
                <small>
                  {status?.running ?? 0} running · {status?.pending ?? 0}{" "}
                  pending · {status?.dead_lettered ?? 0} exhausted
                </small>
              </div>
              <div>
                <span>LAST OBSERVED</span>
                <strong className="date">
                  {report
                    ? new Date(report.observed_at).toLocaleString()
                    : "In progress"}
                </strong>
                <small>
                  {report?.scoring_version || "Awaiting persisted evidence"}
                </small>
              </div>
            </div>
            {report && (
              <>
                {report.dataset?.startsWith("synthetic") && (
                  <p className="fixture-banner">
                    SYNTHETIC FIXTURE — {report.dataset}. This report does not
                    describe real packages or live advisories.
                  </p>
                )}
                <p className="notice">
                  Scores are provisional heuristics, not calibrated
                  probabilities. Critical advisories remain visible regardless
                  of aggregate score.
                </p>
                {report.findings.some(
                  (f) =>
                    f.dimension === "vulnerabilities" &&
                    f.severity === "critical",
                ) && (
                  <p className="error">
                    Critical known advisories are present. Review the evidence
                    independently of the aggregate score.
                  </p>
                )}
                <section className="dimensions">
                  {Object.entries(labels).map(([d, label]) => {
                    const coverage = report.coverage[d];
                    return (
                      <article key={d}>
                        <h3>{label}</h3>
                        <div className="dimension-score">
                          {coverage?.state === "complete"
                            ? (report.exposure_scores[d] ?? "—")
                            : "Unknown"}
                          <small>
                            {coverage?.state === "complete" ? "/ 100" : ""}
                          </small>
                        </div>
                        <div className="meter">
                          <i
                            style={{
                              width: `${report.exposure_scores[d] ?? 0}%`,
                            }}
                          />
                        </div>
                        <p>
                          {coverage?.observed ?? 0}/{coverage?.expected ?? 0}{" "}
                          observations · {coverage?.state || "unknown"}
                        </p>
                        {!!coverage?.errors.length && (
                          <details>
                            <summary>
                              {coverage.errors.length} coverage notes
                            </summary>
                            <ul>
                              {coverage.errors.slice(0, 50).map((error, i) => (
                                <li key={i}>
                                  <small>{error}</small>
                                </li>
                              ))}
                            </ul>
                            {coverage.errors.length > 50 && (
                              <small>
                                Additional notes are retained in the report.
                              </small>
                            )}
                          </details>
                        )}
                      </article>
                    );
                  })}
                </section>
              </>
            )}
            <section id="findings" className="panel">
              <div className="section-title">
                <div>
                  <span className="eyebrow">02 / INVESTIGATE</span>
                  <h2>Evidence & findings</h2>
                </div>
                <span>{findings.length} findings</span>
              </div>
              {node && (
                <button className="quiet" onClick={() => setNode("")}>
                  Clear package filter: {node} ×
                </button>
              )}
              {!report ? (
                <p>
                  Analysis is pending. Progress comes from durable job state.
                </p>
              ) : findings.length === 0 ? (
                <p>
                  No findings in the observed evidence
                  {node ? " for this package" : ""}. Check coverage before
                  drawing a conclusion.
                </p>
              ) : (
                <div className="table-wrap">
                  <table>
                    <thead>
                      <tr>
                        <th>Severity</th>
                        <th>Package / rule</th>
                        <th>Dimension</th>
                        <th>Evidence</th>
                      </tr>
                    </thead>
                    <tbody>
                      {findings.map((f, i) => (
                        <tr key={`${f.package}-${f.rule_id}-${i}`}>
                          <td>
                            <span className={`severity ${f.severity}`}>
                              {f.severity}
                            </span>
                          </td>
                          <td>
                            <b>
                              {f.package}@{f.version}
                            </b>
                            <small>{f.rule_id}</small>
                          </td>
                          <td>{labels[f.dimension]}</td>
                          <td>
                            <button
                              className="quiet"
                              onClick={() => {
                                setSelected(f);
                                setNode("");
                              }}
                            >
                              Inspect path ↗
                            </button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
              {report?.truncated && (
                <p className="notice">
                  Finding output is bounded. Additional findings remain in the
                  persisted report.
                </p>
              )}
              {selected && (
                <div className="evidence">
                  <button
                    className="close quiet"
                    aria-label="Close evidence"
                    onClick={() => setSelected(null)}
                  >
                    ×
                  </button>
                  <h3>{selected.rule_id}</h3>
                  <p>{selected.explanation}</p>
                  <div className="path">
                    {selected.path.join(" → ") || "No resolved path available"}
                  </div>
                  <p>
                    <a href={selected.source} target="_blank" rel="noreferrer">
                      Evidence source ↗
                    </a>{" "}
                    · {new Date(selected.observed_at).toLocaleString()}
                  </p>
                  <details>
                    <summary>Recorded evidence</summary>
                    <pre>{JSON.stringify(selected.evidence, null, 2)}</pre>
                  </details>
                </div>
              )}
            </section>
            <section id="graph" className="panel">
              <div className="section-title">
                <div>
                  <span className="eyebrow">03 / FOLLOW THE CONNECTIONS</span>
                  <h2>Dependency explorer</h2>
                </div>
                <span>Click a package to filter findings</span>
              </div>
              {graph && status ? (
                <GraphView
                  graph={graph}
                  root={`${status.package}@${status.version}`}
                  path={selected?.path || []}
                  onSelect={setNode}
                />
              ) : (
                <p>Waiting for observed nodes.</p>
              )}
              {graph?.unresolved.map((u, i) => (
                <p key={i} className="error">
                  Unresolved: {u.name}@{u.declared_range} — {u.reason}
                </p>
              ))}
            </section>
          </>
        )}
        {publicDemo() ? (
          <CompareReports scanID={report ? scanID : ""} />
        ) : (
          <>
            <Monitoring
              name={status?.package || ""}
              version={status?.version || ""}
              scanID={report ? scanID : ""}
              onOpen={(id) => {
                setScanID(id);
                history.replaceState(null, "", `?scan=${id}`);
                window.scrollTo(0, 0);
              }}
            />
          </>
        )}
        <footer>
          Registry-derived graphs approximate installed trees. Unknown evidence
          is never zero risk.
        </footer>
      </main>
    </div>
  );
}
