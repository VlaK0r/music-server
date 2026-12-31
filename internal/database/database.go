package database

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Open opens a SQLite database stored on a local filesystem. The driver applies
// foreign-key enforcement, a bounded lock wait, and NORMAL synchronous mode to
// every physical connection. WAL is enabled once and then persists in the DB.
func Open(ctx context.Context, databasePath string) (*sql.DB, error) {
	if databasePath == "" {
		return nil, fmt.Errorf("database path must not be empty")
	}
	if databasePath == ":memory:" {
		return nil, fmt.Errorf(":memory: is not supported with the pooled connection setup; use a temporary file")
	}

	absPath, err := filepath.Abs(databasePath)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o750); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}

	u := url.URL{Scheme: "file", Path: filepath.ToSlash(absPath)}
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Set("_busy_timeout", "5000")
	u.RawQuery = q.Encode()

	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite database: %w", err)
	}

	// Use one connection while switching the persistent journal mode. Other
	// connections will inherit WAL mode and receive connection-scoped PRAGMAs
	// from the DSN above.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping SQLite database: %w", err)
	}

	var journalMode string
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode = WAL`).Scan(&journalMode); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("enable SQLite WAL mode: %w", err)
	}
	if journalMode != "wal" {
		_ = db.Close()
		return nil, fmt.Errorf("SQLite refused WAL mode; current journal mode is %q", journalMode)
	}

	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	return db, nil
}
