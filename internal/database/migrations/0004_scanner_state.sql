-- Record the most recent complete scan that observed each indexed path.
ALTER TABLE audio_files
  ADD COLUMN last_scan_run_id TEXT REFERENCES scan_runs(id) ON DELETE SET NULL;

ALTER TABLE scan_runs
  ADD COLUMN files_skipped INTEGER NOT NULL DEFAULT 0 CHECK(files_skipped >= 0);

CREATE INDEX ix_audio_files_last_scan_run
  ON audio_files(library_root_id,last_scan_run_id);
