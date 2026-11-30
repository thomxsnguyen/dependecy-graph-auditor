import {
  render,
  screen,
  fireEvent,
  waitFor,
  cleanup,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import App from "./App";
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  history.replaceState(null, "", "/");
});
it("submits a scan and exposes persisted evidence and affected paths", async () => {
  const coverage = Object.fromEntries(
    ["vulnerabilities", "maintenance", "release_anomalies", "complexity"].map(
      (k) => [k, { state: "complete", expected: 1, observed: 1, errors: [] }],
    ),
  );
  const report = {
    scan_id: "scan-1",
    status: "completed",
    observed_at: "2026-11-30T00:00:00Z",
    scoring_version: "fixture-v1",
    coverage,
    aggregate: 40,
    category: "moderate",
    exposure_scores: { vulnerabilities: 100 },
    direct_scores: {},
    complexity: { unique_packages: 1 },
    findings: [
      {
        package: "fixture-package",
        version: "1.0.0",
        dimension: "vulnerabilities",
        rule_id: "FIXTURE-CRITICAL",
        severity: "critical",
        explanation: "Synthetic advisory",
        source: "https://osv.dev",
        observed_at: "2026-11-30T00:00:00Z",
        evidence: { synthetic: true },
        path: ["fixture-package@1.0.0"],
        direct: true,
      },
    ],
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, init?: RequestInit) => ({
      ok: true,
      json: async () =>
        init?.method === "POST"
          ? { id: "scan-1" }
          : path === "/watchlist" || path.startsWith("/history")
            ? []
            : path === "/metrics"
              ? {
                  queue_depth: 0,
                  running: 0,
                  retries: 0,
                  reports: 1,
                  source_errors: 0,
                  expired_leases: 0,
                  mean_job_seconds: 0,
                  completed_per_second: 0,
                  duplicate_fetches_avoided: 0,
                }
              : path.endsWith("/report")
                ? report
                : path.includes("/graph")
                  ? {
                      nodes: [{ name: "fixture-package", version: "1.0.0" }],
                      edges: [],
                      unresolved: [],
                      total_nodes: 1,
                      total_edges: 0,
                      truncated: false,
                    }
                  : {
                      id: "scan-1",
                      package: "fixture-package",
                      version: "1.0.0",
                      status: "completed",
                      analysis: "completed",
                      pending: 0,
                      running: 0,
                      completed: 1,
                      dead_lettered: 0,
                    },
    })),
  );
  render(<App />);
  fireEvent.change(screen.getByLabelText("npm package"), {
    target: { value: "fixture-package" },
  });
  fireEvent.change(screen.getByLabelText("Exact version"), {
    target: { value: "1.0.0" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Analyze package ↗" }));
  await screen.findByText("FIXTURE-CRITICAL");
  fireEvent.click(screen.getByRole("button", { name: "Inspect path ↗" }));
  await screen.findByText("Synthetic advisory");
  expect(screen.getByRole("img", { name: "Dependency graph" })).toBeTruthy();
  expect(location.search).toBe("?scan=scan-1");
  fireEvent.click(screen.getByRole("button", { name: "Add to watchlist ↗" }));
  await screen.findByText(
    "Monitoring enabled. The first scan is scheduled immediately.",
  );
});
it("shows server validation errors without inventing a report", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) =>
      path === "/watchlist"
        ? { ok: true, json: async () => [] }
        : path === "/metrics"
          ? {
              ok: true,
              json: async () => ({
                queue_depth: 0,
                running: 0,
                retries: 0,
                reports: 0,
                source_errors: 0,
                expired_leases: 0,
                mean_job_seconds: 0,
                completed_per_second: 0,
                duplicate_fetches_avoided: 0,
              }),
            }
          : {
              ok: false,
              json: async () => ({
                error: { message: "exact version required" },
              }),
            },
    ),
  );
  render(<App />);
  fireEvent.change(screen.getByLabelText("npm package"), {
    target: { value: "p" },
  });
  fireEvent.change(screen.getByLabelText("Exact version"), {
    target: { value: "^1" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Analyze package ↗" }));
  await waitFor(() =>
    expect(screen.getByRole("alert").textContent).toContain(
      "exact version required",
    ),
  );
});
