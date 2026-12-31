package library

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/VlaK0r/music-server/internal/auth"
	"github.com/VlaK0r/music-server/internal/database"
)

type SetupResult struct {
	UserID    string
	LibraryID string
	RootID    string
}

// Initialize creates the single owner account, a library, and its first root.
// The target root must already exist and is never modified.
func Initialize(ctx context.Context, db *sql.DB, username, password, libraryName, rootPath string) (SetupResult, error) {
	if strings.TrimSpace(username) == "" {
		return SetupResult{}, fmt.Errorf("owner username is required")
	}
	if strings.TrimSpace(libraryName) == "" {
		return SetupResult{}, fmt.Errorf("library name is required")
	}
	if !filepath.IsAbs(rootPath) {
		return SetupResult{}, fmt.Errorf("library root must be an absolute path")
	}
	rootPath = filepath.Clean(rootPath)
	info, err := os.Lstat(rootPath)
	if err != nil {
		return SetupResult{}, fmt.Errorf("inspect library root: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return SetupResult{}, fmt.Errorf("library root must be an existing directory and not a symbolic link")
	}
	passwordHash, err := auth.HashPassword(password)
	if err != nil {
		return SetupResult{}, err
	}

	result := SetupResult{}
	result.UserID, err = database.NewID()
	if err != nil {
		return SetupResult{}, err
	}
	result.LibraryID, err = database.NewID()
	if err != nil {
		return SetupResult{}, err
	}
	result.RootID, err = database.NewID()
	if err != nil {
		return SetupResult{}, err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return SetupResult{}, fmt.Errorf("begin initial library setup: %w", err)
	}
	defer tx.Rollback()

	var owners int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role='owner'`).Scan(&owners); err != nil {
		return SetupResult{}, fmt.Errorf("check existing owner account: %w", err)
	}
	if owners != 0 {
		return SetupResult{}, fmt.Errorf("an owner account already exists; initial setup is only allowed once")
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO users(id,username,password_hash,role) VALUES(?,?,?,'owner')`,
		result.UserID, strings.TrimSpace(username), passwordHash); err != nil {
		return SetupResult{}, fmt.Errorf("create owner account: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO libraries(id,owner_user_id,name) VALUES(?,?,?)`,
		result.LibraryID, result.UserID, strings.TrimSpace(libraryName)); err != nil {
		return SetupResult{}, fmt.Errorf("create library: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO library_roots(id,library_id,configured_path,display_name) VALUES(?,?,?,?)`,
		result.RootID, result.LibraryID, rootPath, filepath.Base(rootPath)); err != nil {
		return SetupResult{}, fmt.Errorf("create library root: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return SetupResult{}, fmt.Errorf("commit initial library setup: %w", err)
	}
	return result, nil
}
