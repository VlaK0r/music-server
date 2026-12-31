package scanner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPartialDirectoryWalkDoesNotMarkPreviouslyIndexedFilesMissing(t *testing.T) {
	db, rootID := openScannerTestDB(t)
	ctx := context.Background()
	var root string
	if err := db.QueryRowContext(ctx,
		`SELECT configured_path FROM library_roots WHERE id=?`, rootID).Scan(&root); err != nil {
		t.Fatal(err)
	}

	protectedDir := filepath.Join(root, "temporarily-unavailable")
	audioPath := filepath.Join(protectedDir, "previously-indexed.flac")
	makeTaggedFlac(t, audioPath)

	service := New(db)
	initial, err := service.ScanRoot(ctx, rootID, Options{})
	if err != nil {
		t.Fatalf("initial scan: %v", err)
	}
	if initial.FilesAdded != 1 || initial.FilesMissing != 0 {
		t.Fatalf("unexpected initial scan stats: %+v", initial)
	}

	if err := os.Chmod(protectedDir, 0); err != nil {
		t.Skipf("cannot change directory permissions: %v", err)
	}
	defer func() { _ = os.Chmod(protectedDir, 0o700) }()

	partial, err := service.ScanRoot(ctx, rootID, Options{})
	if err != nil {
		t.Fatalf("partial scan should finish with recorded traversal errors: %v", err)
	}
	if partial.Status != "completed" || partial.Errors == 0 || partial.FilesMissing != 0 {
		t.Fatalf("partial walk incorrectly treated files as missing: %+v", partial)
	}

	var status string
	if err := db.QueryRowContext(ctx,
		`SELECT scan_status FROM audio_files WHERE library_root_id=? AND relative_path=?`,
		rootID, "temporarily-unavailable/previously-indexed.flac").Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "indexed" {
		t.Fatalf("previously indexed file was marked %q after partial walk; want indexed", status)
	}
}
