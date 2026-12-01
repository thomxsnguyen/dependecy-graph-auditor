import { useEffect, useState } from "react";
import { get, Report } from "./types";
import { CompareReports } from "./CompareReports";
type Watch = {
  id: string;
  package: string;
  version: string;
  interval_seconds: number;
  next_scan_at: string;
  enabled: boolean;
  latest_scan: string;
};
type Entry = { scan_id: string; observed_at: string; report: Report };
type Metrics = {
  queue_depth: number;
  running: number;
  retries: number;
  reports: number;
  source_errors: number;
  expired_leases: number;
  mean_job_seconds: number;
  completed_per_second: number;
  duplicate_fetches_avoided: number;
};
export function Monitoring({
  name,
  version,
  scanID,
  onOpen,
}: {
  name: string;
  version: string;
  scanID: string;
  onOpen: (id: string) => void;
}) {
  const [watches, setWatches] = useState<Watch[]>([]),
    [entries, setEntries] = useState<Entry[]>([]),
    [metrics, setMetrics] = useState<Metrics | null>(null),
    [error, setError] = useState(""),
    [interval, setIntervalValue] = useState("86400"),
    [right, setRight] = useState(""),
    [message, setMessage] = useState("");
  const refresh = async () => {
    const [w, m, h] = await Promise.all([
      get<Watch[]>("/watchlist"),
      get<Metrics>("/metrics"),
      name
        ? get<Entry[]>(
            `/history?package=${encodeURIComponent(name)}&version=${encodeURIComponent(version)}`,
          )
        : Promise.resolve([]),
    ]);
    setWatches(w);
    setMetrics(m);
    setEntries(h);
  };
  useEffect(() => {
    let alive = true;
    const load = async () => {
      try {
        const [w, m, h] = await Promise.all([
          get<Watch[]>("/watchlist"),
          get<Metrics>("/metrics"),
          name
            ? get<Entry[]>(
                `/history?package=${encodeURIComponent(name)}&version=${encodeURIComponent(version)}`,
              )
            : Promise.resolve([]),
        ]);
        if (alive) {
          setWatches(w);
          setMetrics(m);
          setEntries(h);
          setError("");
        }
      } catch (e) {
        if (alive) setError((e as Error).message);
      }
    };
    void load();
    const timer = setInterval(load, 10000);
    return () => {
      alive = false;
      clearInterval(timer);
    };
  }, [name, version, scanID]);
  const watch = async () => {
    setError("");
    try {
      await get("/watchlist", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          package: name,
          version,
          interval_seconds: Number(interval),
        }),
      });
      setMessage(
        "Monitoring enabled. The first scan is scheduled immediately.",
      );
      await refresh();
    } catch (e) {
      setError((e as Error).message);
    }
  };
  const stop = async (id: string) => {
    try {
      await get(`/watchlist/${id}`, { method: "DELETE" });
      await refresh();
    } catch (e) {
      setError((e as Error).message);
    }
  };
  return (
    <>
      <section id="monitoring" className="panel">
        <div className="section-title">
          <div>
            <span className="eyebrow">04 / KEEP WATCH</span>
            <h2>Monitoring & history</h2>
          </div>
          <span>Recurring scans use pinned versions</span>
        </div>
        {error && (
          <p role="alert" className="error">
            {error}
          </p>
        )}
        {message && <p role="status">{message}</p>}
        {name && (
          <div className="monitor-controls">
            <span>
              {name}@{version}
            </span>
            <label>
              Scan every{" "}
              <select
                aria-label="Scan interval"
                value={interval}
                onChange={(e) => setIntervalValue(e.target.value)}
              >
                <option value="3600">hour</option>
                <option value="86400">day</option>
                <option value="604800">week</option>
              </select>
            </label>
            <button className="quiet" onClick={watch}>
              Add to watchlist ↗
            </button>
          </div>
        )}
        {watches.filter((w) => w.enabled).length === 0 ? (
          <p>No packages are currently watched.</p>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Package</th>
                  <th>Next scan</th>
                  <th>Latest result</th>
                  <th>Monitoring</th>
                </tr>
              </thead>
              <tbody>
                {watches
                  .filter((w) => w.enabled)
                  .map((w) => (
                    <tr key={w.id}>
                      <td>
                        {w.package}@{w.version}
                      </td>
                      <td>{new Date(w.next_scan_at).toLocaleString()}</td>
                      <td>
                        {w.latest_scan ? (
                          <button
                            className="quiet"
                            onClick={() => onOpen(w.latest_scan)}
                          >
                            Open scan ↗
                          </button>
                        ) : (
                          "Awaiting first scan"
                        )}
                      </td>
                      <td>
                        <button className="quiet" onClick={() => stop(w.id)}>
                          Stop monitoring
                        </button>
                      </td>
                    </tr>
                  ))}
              </tbody>
            </table>
          </div>
        )}
        {entries.length > 0 && (
          <div className="timeline">
            <h3>Recorded observations</h3>
            {entries.map((h) => (
              <div key={h.scan_id}>
                <button className="quiet" onClick={() => onOpen(h.scan_id)}>
                  {new Date(h.observed_at).toLocaleString()} ↗
                </button>
                <span>
                  {h.report.aggregate == null
                    ? "Unknown"
                    : `${h.report.aggregate.toFixed(1)} / 100`}{" "}
                  · {h.report.status}
                </span>
                <button className="quiet" onClick={() => setRight(h.scan_id)}>
                  Compare with this
                </button>
              </div>
            ))}
          </div>
        )}
      </section>
      <CompareReports scanID={scanID} initialRight={right} />
      <section className="panel">
        <div className="section-title">
          <div>
            <span className="eyebrow">ENGINEERING VIEW</span>
            <h2>Processing health</h2>
          </div>
          <span>Persisted observations · lifetime rates</span>
        </div>
        {metrics ? (
          <div className="health">
            {Object.entries({
              Queued: metrics.queue_depth,
              Running: metrics.running,
              Retries: metrics.retries,
              "Expired leases": metrics.expired_leases,
              Reports: metrics.reports,
              "Source errors": metrics.source_errors,
              "Metadata fetches avoided": metrics.duplicate_fetches_avoided,
              "Mean job seconds": metrics.mean_job_seconds.toFixed(3),
              "Jobs / second": metrics.completed_per_second.toFixed(3),
            }).map(([label, value]) => (
              <div key={label}>
                <strong>{value}</strong>
                <span>{label}</span>
              </div>
            ))}
          </div>
        ) : (
          <p>Operational metrics are loading.</p>
        )}
      </section>
    </>
  );
}
