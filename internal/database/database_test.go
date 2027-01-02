package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "music.db"))
	if err != nil {
		t.Fatalf("Open(): %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestMigrationsAreIdempotentAndEnableWAL(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	first, err := Migrate(ctx, db)
	if err != nil {
		t.Fatalf("Migrate(): %v", err)
	}
	if len(first) != 10 {
		t.Fatalf("migration count=%d, want 11", len(first))
	}
	for _, m := range first {
		if !m.Applied || m.Checksum == "" {
			t.Errorf("migration not applied: %+v", m)
		}
	}
	second, err := Migrate(ctx, db)
	if err != nil {
		t.Fatalf("second Migrate(): %v", err)
	}
	if len(second) != len(first) {
		t.Fatalf("migration count changed: %d != %d", len(second), len(first))
	}
	for _, m := range second {
		if !m.Applied {
			t.Errorf("migration %s not applied on second run", m.Name)
		}
	}
	var mode string
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode=%q, want wal", mode)
	}
	if err := CheckIntegrity(ctx, db); err != nil {
		t.Fatalf("CheckIntegrity(): %v", err)
	}
}

func TestForeignKeysAreEnabledOnEveryConnection(t *testing.T) {
	db := openTestDB(t)
	if _, err := Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	conns := make([]*sql.Conn, 0, 4)
	for i := 0; i < 4; i++ {
		conn, err := db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, conn)
	}
	defer func() {
		for _, conn := range conns {
			_ = conn.Close()
		}
	}()
	for i, conn := range conns {
		var enabled int
		if err := conn.QueryRowContext(context.Background(), `PRAGMA foreign_keys`).Scan(&enabled); err != nil {
			t.Fatal(err)
		}
		if enabled != 1 {
			t.Errorf("connection %d foreign_keys=%d, want 1", i, enabled)
		}
	}
}

func TestServerIDIsStable(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	first, err := EnsureServerID(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	second, err := EnsureServerID(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if first == "" || first != second || len(first) != 36 {
		t.Fatalf("server ID is empty, unstable, or malformed: %q / %q", first, second)
	}
}
