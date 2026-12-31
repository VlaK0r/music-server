package library

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/VlaK0r/music-server/internal/database"
)

func openSetupTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "music.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Migrate(context.Background(), db); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestInitializeCreatesOwnerLibraryAndRoot(t *testing.T) {
	db := openSetupTestDB(t)
	root := t.TempDir()
	result, err := Initialize(context.Background(), db, "owner", "correct horse battery staple 2026", "Music", root)
	if err != nil {
		t.Fatal(err)
	}
	if result.UserID == "" || result.LibraryID == "" || result.RootID == "" {
		t.Fatalf("setup returned empty IDs: %+v", result)
	}

	var userCount, rootCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users WHERE id=? AND role='owner'`, result.UserID).Scan(&userCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM library_roots WHERE id=? AND library_id=?`, result.RootID, result.LibraryID).Scan(&rootCount); err != nil {
		t.Fatal(err)
	}
	if userCount != 1 || rootCount != 1 {
		t.Fatalf("created rows: users=%d roots=%d", userCount, rootCount)
	}
	if _, err := Initialize(context.Background(), db, "other", "correct horse battery staple 2026", "Other", root); err == nil {
		t.Fatal("second owner initialization unexpectedly succeeded")
	}
}

func TestInitializeRejectsSymlinkRoot(t *testing.T) {
	db := openSetupTestDB(t)
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "music-link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	if _, err := Initialize(context.Background(), db, "owner", "correct horse battery staple 2026", "Music", link); err == nil {
		t.Fatal("symlink library root unexpectedly accepted")
	}
}
