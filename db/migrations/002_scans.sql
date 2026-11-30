-- M1: additive scan-scoped graph storage. Apply after 001_jobs.sql.
CREATE TABLE IF NOT EXISTS scans (
    id TEXT PRIMARY KEY,
    root_name TEXT NOT NULL,
    requested_version TEXT NOT NULL,
    local_root BOOLEAN NOT NULL DEFAULT FALSE,
    status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','completed','partial','failed')),
    configuration JSONB NOT NULL,
    coverage JSONB NOT NULL DEFAULT '{"traversal":"unknown","security":"not_evaluated"}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_scans_status ON scans(status);
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS scan_id TEXT REFERENCES scans(id);
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS dedup_key TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS idx_jobs_scan_dedup ON jobs(scan_id, dedup_key) WHERE scan_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_jobs_scan_status ON jobs(scan_id, status, scheduled_at);

-- A metadata observation belongs to a scan; later scans never overwrite it.
-- Local manifest roots have ecosystem=local, version='', and no registry metadata.
CREATE TABLE IF NOT EXISTS scan_packages (
    scan_id TEXT NOT NULL REFERENCES scans(id),
    ecosystem TEXT NOT NULL DEFAULT 'npm',
    name TEXT NOT NULL,
    version TEXT NOT NULL,
    metadata JSONB NOT NULL,
    observed_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (scan_id, name, version)
);
CREATE TABLE IF NOT EXISTS dependency_edges (
    scan_id TEXT NOT NULL REFERENCES scans(id),
    from_name TEXT NOT NULL,
    from_version TEXT NOT NULL,
    to_name TEXT NOT NULL,
    to_version TEXT NOT NULL,
    declared_range TEXT NOT NULL,
    kind TEXT NOT NULL,
    PRIMARY KEY (scan_id, from_name, from_version, to_name, to_version, declared_range, kind),
    FOREIGN KEY (scan_id, from_name, from_version) REFERENCES scan_packages(scan_id, name, version),
    FOREIGN KEY (scan_id, to_name, to_version) REFERENCES scan_packages(scan_id, name, version)
);
CREATE TABLE IF NOT EXISTS unresolved_dependencies (
    scan_id TEXT NOT NULL REFERENCES scans(id),
    job_id TEXT NOT NULL REFERENCES jobs(id),
    from_name TEXT NOT NULL,
    from_version TEXT NOT NULL,
    name TEXT NOT NULL,
    declared_range TEXT NOT NULL,
    kind TEXT NOT NULL,
    reason TEXT NOT NULL,
    observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (scan_id, job_id)
);
