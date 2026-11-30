-- M6: fenced work leases, recurring scan occurrences and change events.
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS lease_token TEXT;
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS lease_until TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_scan_jobs_expired_leases ON jobs(lease_until) WHERE status='running' AND scan_id IS NOT NULL;
CREATE TABLE IF NOT EXISTS watchlist (
 id TEXT PRIMARY KEY,
 package_name TEXT NOT NULL,
 package_version TEXT NOT NULL,
 interval_seconds INT NOT NULL CHECK(interval_seconds>=60),
 next_scan_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 enabled BOOLEAN NOT NULL DEFAULT TRUE,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_watchlist_due ON watchlist(next_scan_at) WHERE enabled;
CREATE TABLE IF NOT EXISTS schedule_occurrences (
 watch_id TEXT NOT NULL REFERENCES watchlist(id),
 scheduled_at TIMESTAMPTZ NOT NULL,
 scan_id TEXT NOT NULL UNIQUE REFERENCES scans(id),
 PRIMARY KEY(watch_id,scheduled_at)
);
CREATE TABLE IF NOT EXISTS scan_events (
 id BIGSERIAL PRIMARY KEY,
 scan_id TEXT NOT NULL REFERENCES scans(id),
 kind TEXT NOT NULL,
 evidence JSONB NOT NULL,
 observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 UNIQUE(scan_id,kind)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_watchlist_identity ON watchlist(package_name,package_version) WHERE enabled;
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS started_at TIMESTAMPTZ;
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS finished_at TIMESTAMPTZ;
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS last_error TEXT;
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS metadata_fetches INT NOT NULL DEFAULT 0;
