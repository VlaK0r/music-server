package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

type Migration struct {
	Version   int
	Name      string
	Checksum  string
	AppliedAt time.Time
	Applied   bool
}

type migrationFile struct {
	Migration
	SQL string
}

func readMigrations() ([]migrationFile, error) {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("read embedded migrations: %w", err)
	}
	files := make([]migrationFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		parts := strings.SplitN(entry.Name(), "_", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("migration filename %q must start with a numeric version and underscore", entry.Name())
		}
		version, err := strconv.Atoi(parts[0])
		if err != nil || version < 1 {
			return nil, fmt.Errorf("invalid migration version in filename %q", entry.Name())
		}
		data, err := migrationFS.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", entry.Name(), err)
		}
		sum := sha256.Sum256(data)
		files = append(files, migrationFile{
			Migration: Migration{
				Version:  version,
				Name:     entry.Name(),
				Checksum: hex.EncodeToString(sum[:]),
			},
			SQL: string(data),
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Version < files[j].Version })
	if len(files) == 0 || files[0].Version != 1 {
		return nil, fmt.Errorf("first migration must have version 1")
	}
	for i := 1; i < len(files); i++ {
		if files[i].Version != files[i-1].Version+1 {
			return nil, fmt.Errorf("migration version gap between %d and %d", files[i-1].Version, files[i].Version)
		}
	}
	return files, nil
}

func ensureMigrationTable(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY NOT NULL,
			name TEXT NOT NULL,
			checksum TEXT NOT NULL,
			applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
		)`)
	if err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	return nil
}

// Status reports embedded migrations and verifies that applied checksums match.
func Status(ctx context.Context, db *sql.DB) ([]Migration, error) {
	files, err := readMigrations()
	if err != nil {
		return nil, err
	}
	if err := ensureMigrationTable(ctx, db); err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT version,name,checksum,applied_at FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, fmt.Errorf("query migration history: %w", err)
	}
	defer rows.Close()

	applied := make(map[int]Migration)
	for rows.Next() {
		var m Migration
		var appliedAt string
		if err := rows.Scan(&m.Version, &m.Name, &m.Checksum, &appliedAt); err != nil {
			return nil, fmt.Errorf("scan migration history: %w", err)
		}
		m.Applied = true
		if parsed, parseErr := time.Parse(time.RFC3339Nano, appliedAt); parseErr == nil {
			m.AppliedAt = parsed
		}
		applied[m.Version] = m
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate migration history: %w", err)
	}

	known := make(map[int]bool, len(files))
	for _, f := range files {
		known[f.Version] = true
	}
	for version := range applied {
		if !known[version] {
			return nil, fmt.Errorf("database contains migration version %d not present in this binary", version)
		}
	}

	result := make([]Migration, 0, len(files))
	for _, f := range files {
		if existing, ok := applied[f.Version]; ok {
			if existing.Name != f.Name || existing.Checksum != f.Checksum {
				return nil, fmt.Errorf("applied migration %d does not match embedded file %q", f.Version, f.Name)
			}
			f.Migration.Applied = true
			f.Migration.AppliedAt = existing.AppliedAt
		}
		result = append(result, f.Migration)
	}
	for version := 1; version <= len(applied); version++ {
		if _, ok := applied[version]; !ok {
			return nil, fmt.Errorf("database migration history has a gap at version %d", version)
		}
	}
	return result, nil
}

// Migrate applies all pending embedded SQL migrations in version order.
// Each migration and its checksum record are committed in the same transaction.
func Migrate(ctx context.Context, db *sql.DB) ([]Migration, error) {
	files, err := readMigrations()
	if err != nil {
		return nil, err
	}
	if err := ensureMigrationTable(ctx, db); err != nil {
		return nil, err
	}
	status, err := Status(ctx, db)
	if err != nil {
		return nil, err
	}
	applied := make(map[int]bool, len(status))
	for _, m := range status {
		applied[m.Version] = m.Applied
	}
	for _, f := range files {
		if applied[f.Version] {
			continue
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return nil, fmt.Errorf("begin migration %s: %w", f.Name, err)
		}
		if _, err := tx.ExecContext(ctx, f.SQL); err != nil {
			_ = tx.Rollback()
			return nil, fmt.Errorf("apply migration %s: %w", f.Name, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations(version,name,checksum) VALUES(?,?,?)`,
			f.Version, f.Name, f.Checksum,
		); err != nil {
			_ = tx.Rollback()
			return nil, fmt.Errorf("record migration %s: %w", f.Name, err)
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit migration %s: %w", f.Name, err)
		}
	}
	return Status(ctx, db)
}

// CheckIntegrity runs SQLite's structural and foreign-key consistency checks.
// It consumes every result row so multiple structural or foreign-key violations
// are reported instead of silently stopping at the first one.
func CheckIntegrity(ctx context.Context, db *sql.DB) error {
	const maxReportedIssues = 100
	issues := make([]string, 0)
	totalIssues := 0

	integrityRows, err := db.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return fmt.Errorf("run SQLite integrity_check: %w", err)
	}
	for integrityRows.Next() {
		var message string
		if err := integrityRows.Scan(&message); err != nil {
			_ = integrityRows.Close()
			return fmt.Errorf("read SQLite integrity_check result: %w", err)
		}
		if message == "ok" {
			continue
		}
		totalIssues++
		if len(issues) < maxReportedIssues {
			issues = append(issues, "SQLite integrity_check: "+message)
		}
	}
	if err := integrityRows.Err(); err != nil {
		_ = integrityRows.Close()
		return fmt.Errorf("read SQLite integrity_check results: %w", err)
	}
	if err := integrityRows.Close(); err != nil {
		return fmt.Errorf("close SQLite integrity_check results: %w", err)
	}
	if totalIssues == 0 && len(issues) == 0 {
		// SQLite returns exactly one "ok" row when the database is structurally sound.
	} else if totalIssues == 0 {
		issues = append(issues, "SQLite integrity_check returned no result rows")
	}

	foreignKeyRows, err := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("run SQLite foreign_key_check: %w", err)
	}
	for foreignKeyRows.Next() {
		var table string
		var rowID sql.NullInt64
		var parent string
		var foreignKeyID int64
		if err := foreignKeyRows.Scan(&table, &rowID, &parent, &foreignKeyID); err != nil {
			_ = foreignKeyRows.Close()
			return fmt.Errorf("read SQLite foreign_key_check result: %w", err)
		}
		totalIssues++
		if len(issues) < maxReportedIssues {
			rowIDText := "NULL"
			if rowID.Valid {
				rowIDText = strconv.FormatInt(rowID.Int64, 10)
			}
			issues = append(issues, fmt.Sprintf(
				"foreign-key violation: table=%s rowid=%s parent=%s fk=%d",
				table, rowIDText, parent, foreignKeyID,
			))
		}
	}
	if err := foreignKeyRows.Err(); err != nil {
		_ = foreignKeyRows.Close()
		return fmt.Errorf("read SQLite foreign_key_check results: %w", err)
	}
	if err := foreignKeyRows.Close(); err != nil {
		return fmt.Errorf("close SQLite foreign_key_check results: %w", err)
	}

	if totalIssues > len(issues) {
		issues = append(issues, fmt.Sprintf("%d additional issue(s) omitted", totalIssues-len(issues)))
	}
	if len(issues) > 0 {
		return fmt.Errorf("%s", strings.Join(issues, "; "))
	}
	return nil
}
