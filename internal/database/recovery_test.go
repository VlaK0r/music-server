package database

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestRecoverInterruptedScans(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}

	ownerID, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	libraryID, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO users(id,username,password_hash,role) VALUES(?,?,?,'owner')`,
		ownerID, "owner", "test-hash"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO libraries(id,owner_user_id,name) VALUES(?,?,?)`,
		libraryID, ownerID, "Music"); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	apiID, staleCLIID, activeCLIID := "api-interrupted", "cli-stale", "cli-active"
	rootIDs := make(map[string]string)
	for _, scanID := range []string{apiID, staleCLIID, activeCLIID} {
		rootID, err := NewID()
		if err != nil {
			t.Fatal(err)
		}
		rootIDs[scanID] = rootID
		if _, err := db.ExecContext(ctx,
			`INSERT INTO library_roots(id,library_id,configured_path,display_name) VALUES(?,?,?,?)`,
			rootID, libraryID, t.TempDir(), scanID); err != nil {
			t.Fatal(err)
		}
	}
	stale := now.Add(-2 * time.Hour).Format(time.RFC3339Nano)
	recent := now.Add(-2 * time.Minute).Format(time.RFC3339Nano)
	for _, item := range []struct {
		id, status, requestedVia, startedAt, updatedAt string
	}{
		{apiID, "running", "api", stale, recent},
		{staleCLIID, "running", "cli", stale, stale},
		{activeCLIID, "running", "cli", stale, recent},
	} {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO scan_runs(id,library_root_id,status,started_at,updated_at,requested_via)
			VALUES(?,?,?,?,?,?)
		`, item.id, rootIDs[item.id], item.status, item.startedAt, item.updatedAt, item.requestedVia); err != nil {
			t.Fatal(err)
		}
	}

	recovered, err := RecoverInterruptedScans(ctx, db, now)
	if err != nil {
		t.Fatalf("RecoverInterruptedScans(): %v", err)
	}
	if recovered != 2 {
		t.Fatalf("recovered=%d, want 2", recovered)
	}

	for id, want := range map[string]string{
		apiID: "failed", staleCLIID: "failed", activeCLIID: "running",
	} {
		var status string
		var message sql.NullString
		if err := db.QueryRowContext(ctx,
			"SELECT status,last_error FROM scan_runs WHERE id=?", id).Scan(&status, &message); err != nil {
			t.Fatal(err)
		}
		if status != want {
			t.Errorf("scan %s status=%q, want %q", id, status, want)
		}
		if want == "failed" && (!message.Valid || message.String == "") {
			t.Errorf("recovered scan %s has no explanation", id)
		}
		if want == "running" && message.Valid {
			t.Errorf("recent scan %s unexpectedly received an error: %q", id, message.String)
		}
	}
	var finishedAt string
	if err := db.QueryRowContext(ctx,
		"SELECT finished_at FROM scan_runs WHERE id=?", staleCLIID).Scan(&finishedAt); err != nil {
		t.Fatal(err)
	}
	if finishedAt != now.Format(time.RFC3339Nano) {
		t.Fatalf("finished_at=%q, want %q", finishedAt, now.Format(time.RFC3339Nano))
	}
}
