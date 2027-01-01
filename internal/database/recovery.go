package database

import (
	"context"
	"database/sql"
	"time"
)

// cliScanStaleAfter is deliberately longer than normal scan batch intervals.
// The scanner refreshes scan_runs.updated_at after every committed batch. A CLI
// scan with no heartbeat for this long is no longer making observable progress.
const cliScanStaleAfter = 30 * time.Minute

// RecoverInterruptedScans marks process-local API scans as interrupted and CLI
// scans as interrupted only when their persisted progress heartbeat is stale.
// This must run once before the HTTP server begins accepting new scan requests.
func RecoverInterruptedScans(ctx context.Context, db *sql.DB, now time.Time) (int64, error) {
	now = now.UTC()
	nowText := now.Format(time.RFC3339Nano)
	staleBefore := now.Add(-cliScanStaleAfter).Format(time.RFC3339Nano)

	result, err := db.ExecContext(ctx, `
		UPDATE scan_runs
		SET status='failed',
		    finished_at=?,
		    updated_at=?,
		    last_error=CASE
		        WHEN requested_via='api' THEN
		            'API scan interrupted by a previous server process; start a new scan to retry.'
		        ELSE
		            'CLI scan had no progress update for more than 30 minutes; it was marked failed during server startup.'
		    END
		WHERE status IN ('queued','running')
		  AND (
		      requested_via='api'
		      OR (
		          requested_via='cli'
		          AND COALESCE(updated_at,started_at) IS NOT NULL
		          AND COALESCE(updated_at,started_at) < ?
		      )
		  )
	`, nowText, nowText, staleBefore)
	if err != nil {
		return 0, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	return affected, nil
}
