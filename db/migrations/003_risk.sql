-- M2: immutable analysis reports and normalized, explainable findings.
CREATE TABLE IF NOT EXISTS risk_reports (
 scan_id TEXT PRIMARY KEY REFERENCES scans(id),
 report JSONB NOT NULL,
 observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE IF NOT EXISTS risk_findings (
 scan_id TEXT NOT NULL REFERENCES scans(id),
 package_name TEXT NOT NULL,
 package_version TEXT NOT NULL,
 dimension TEXT NOT NULL,
 rule_id TEXT NOT NULL,
 evidence JSONB NOT NULL,
 PRIMARY KEY(scan_id,package_name,package_version,dimension,rule_id)
);
