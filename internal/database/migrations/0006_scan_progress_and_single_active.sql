ALTER TABLE scan_runs
  ADD COLUMN files_discovered INTEGER NOT NULL DEFAULT 0 CHECK(files_discovered >= 0);

ALTER TABLE scan_runs
  ADD COLUMN current_relative_path TEXT;

ALTER TABLE scan_runs
  ADD COLUMN updated_at TEXT;

UPDATE scan_runs
SET updated_at=COALESCE(finished_at,started_at);

CREATE INDEX ix_scan_runs_status_updated
  ON scan_runs(status,updated_at);

CREATE UNIQUE INDEX ux_scan_runs_single_active_root
  ON scan_runs(library_root_id)
  WHERE status IN ('queued','running');

ALTER TABLE scan_runs
  ADD COLUMN requested_via TEXT NOT NULL DEFAULT 'cli'
  CHECK(requested_via IN ('cli','api'));
