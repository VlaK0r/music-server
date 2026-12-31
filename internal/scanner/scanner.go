package scanner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Scanner struct {
	db *sql.DB
}

type Options struct {
	// Force rereads tags even when size and modification time did not change.
	Force bool
	// ArtworkDir stores content-addressed embedded artwork outside the music tree.
	ArtworkDir string
}

type Stats struct {
	RunID        string
	RootID       string
	Status       string
	FilesSeen    int64
	FilesAdded   int64
	FilesUpdated int64
	FilesSkipped int64
	FilesMissing int64
	Errors       int64
}

func New(db *sql.DB) *Scanner { return &Scanner{db: db} }

var supportedExtensions = map[string]struct{}{
	".mp3": {}, ".flac": {}, ".m4a": {}, ".m4b": {}, ".mp4": {},
	".ogg": {}, ".oga": {}, ".opus": {}, ".wav": {}, ".wave": {},
	".ape": {}, ".wv": {}, ".mpc": {}, ".aac": {}, ".wma": {}, ".asf": {},
	".aif": {}, ".aiff": {}, ".aifc": {}, ".dsf": {},
}

// ScanRoot performs an incremental scan of one configured library root.
// It never follows symbolic links and never opens an audio file for writing.
func (s *Scanner) ScanRoot(ctx context.Context, rootID string, options Options) (Stats, error) {
	stats := Stats{RootID: rootID, Status: "running"}
	if s.db == nil {
		return stats, fmt.Errorf("scanner database is nil")
	}
	if options.ArtworkDir == "" {
		options.ArtworkDir = filepath.Join("data", "artwork")
	}

	configuredPath, err := s.libraryRootPath(ctx, rootID)
	if err != nil {
		return stats, err
	}

	runID, err := newID()
	if err != nil {
		return stats, err
	}
	stats.RunID = runID
	startedAt := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO scan_runs(id,library_root_id,status,started_at)
		VALUES(?,?,'running',?)
	`, runID, rootID, startedAt.Format(time.RFC3339Nano)); err != nil {
		return stats, fmt.Errorf("create scan run: %w", err)
	}

	fail := func(cause error) (Stats, error) {
		stats.Status = "failed"
		_ = s.finishRun(context.Background(), stats, cause.Error())
		return stats, cause
	}

	info, err := os.Lstat(configuredPath)
	if err != nil {
		return fail(fmt.Errorf("inspect library root %q: %w", configuredPath, err))
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fail(fmt.Errorf("library root must not itself be a symbolic link"))
	}
	if !info.IsDir() {
		return fail(fmt.Errorf("library root %q is not a directory", configuredPath))
	}
	root, err := filepath.EvalSymlinks(configuredPath)
	if err != nil {
		return fail(fmt.Errorf("resolve library root: %w", err))
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return fail(fmt.Errorf("make library root absolute: %w", err))
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	walkIncomplete := false
	var fatalErr error

	walkErr := filepath.WalkDir(root, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			walkIncomplete = true
			relative, _ := filepath.Rel(root, filePath)
			if err := s.recordError(ctx, runID, relative, "walk_error", walkErr.Error()); err != nil {
				fatalErr = err
				return err
			}
			stats.Errors++
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if filePath == root {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			return nil
		}

		extension := strings.ToLower(filepath.Ext(entry.Name()))
		if _, supported := supportedExtensions[extension]; !supported {
			return nil
		}
		stats.FilesSeen++

		fileInfo, err := entry.Info()
		if err != nil {
			relative, _ := filepath.Rel(root, filePath)
			if recordErr := s.recordError(ctx, runID, relative, "stat_error", err.Error()); recordErr != nil {
				fatalErr = recordErr
				return recordErr
			}
			stats.Errors++
			walkIncomplete = true
			return nil
		}
		if !fileInfo.Mode().IsRegular() {
			return nil
		}

		relativePath, err := safeRelativePath(root, filePath)
		if err != nil {
			fatalErr = err
			return err
		}
		existing, found, err := s.existingFile(ctx, rootID, relativePath)
		if err != nil {
			fatalErr = err
			return err
		}
		modifiedAtNS := fileInfo.ModTime().UnixNano()
		if found && !options.Force && existing.Status == "indexed" &&
			existing.Size == fileInfo.Size() && existing.ModifiedAtNS.Valid &&
			existing.ModifiedAtNS.Int64 == modifiedAtNS {
			if err := s.markObserved(ctx, existing.ID, runID, now); err != nil {
				fatalErr = err
				return err
			}
			stats.FilesSkipped++
			return nil
		}

		parsed, err := readMetadata(filePath)
		if err != nil {
			if persistErr := s.persistUnreadable(ctx, rootID, relativePath, fileInfo, runID, now); persistErr != nil {
				fatalErr = persistErr
				return persistErr
			}
			if recordErr := s.recordError(ctx, runID, relativePath, "metadata_error", err.Error()); recordErr != nil {
				fatalErr = recordErr
				return recordErr
			}
			stats.Errors++
			if found {
				stats.FilesUpdated++
			} else {
				stats.FilesAdded++
			}
			return nil
		}

		hash, err := hashFile(ctx, filePath)
		if err != nil {
			if recordErr := s.recordError(ctx, runID, relativePath, "hash_error", err.Error()); recordErr != nil {
				fatalErr = recordErr
				return recordErr
			}
			stats.Errors++
			walkIncomplete = true
			return nil
		}
		added, err := s.persistFile(ctx, rootID, relativePath, fileInfo, hash, runID, now, options.ArtworkDir, parsed)
		if err != nil {
			fatalErr = fmt.Errorf("persist %s: %w", relativePath, err)
			return fatalErr
		}
		if added {
			stats.FilesAdded++
		} else {
			stats.FilesUpdated++
		}
		return nil
	})

	if fatalErr != nil {
		return fail(fatalErr)
	}
	if walkErr != nil && !errors.Is(walkErr, context.Canceled) && !errors.Is(walkErr, context.DeadlineExceeded) {
		walkIncomplete = true
		if err := s.recordError(ctx, runID, "", "walk_error", walkErr.Error()); err != nil {
			return fail(err)
		}
		stats.Errors++
	}

	if ctx.Err() != nil {
		stats.Status = "cancelled"
		_ = s.finishRun(context.Background(), stats, ctx.Err().Error())
		return stats, ctx.Err()
	}

	// Do not mark anything missing after a partial traversal: inaccessible
	// directories must never turn into a mass-missing library state.
	if !walkIncomplete {
		result, err := s.db.ExecContext(ctx, `
			UPDATE audio_files
			SET scan_status='missing'
			WHERE library_root_id=? AND COALESCE(last_scan_run_id,'')<>?
			  AND scan_status<>'missing'
		`, rootID, runID)
		if err != nil {
			return fail(fmt.Errorf("mark missing library files: %w", err))
		}
		missing, err := result.RowsAffected()
		if err != nil {
			return fail(fmt.Errorf("count missing files: %w", err))
		}
		stats.FilesMissing = missing
	}

	stats.Status = "completed"
	if err := s.finishRun(ctx, stats, ""); err != nil {
		return stats, err
	}
	return stats, nil
}

type existingFile struct {
	ID           string
	Size         int64
	ModifiedAtNS sql.NullInt64
	Status       string
}

func (s *Scanner) existingFile(ctx context.Context, rootID, relativePath string) (existingFile, bool, error) {
	var file existingFile
	err := s.db.QueryRowContext(ctx, `
		SELECT id,file_size_bytes,modified_at_ns,scan_status
		FROM audio_files WHERE library_root_id=? AND relative_path=?
	`, rootID, relativePath).Scan(&file.ID, &file.Size, &file.ModifiedAtNS, &file.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return existingFile{}, false, nil
	}
	if err != nil {
		return existingFile{}, false, fmt.Errorf("look up indexed file: %w", err)
	}
	return file, true, nil
}

func (s *Scanner) libraryRootPath(ctx context.Context, rootID string) (string, error) {
	var configuredPath string
	var enabled int
	if err := s.db.QueryRowContext(ctx,
		`SELECT configured_path,is_enabled FROM library_roots WHERE id=?`, rootID,
	).Scan(&configuredPath, &enabled); err != nil {
		return "", fmt.Errorf("read library root %q: %w", rootID, err)
	}
	if enabled != 1 {
		return "", fmt.Errorf("library root %q is disabled", rootID)
	}
	if !filepath.IsAbs(configuredPath) {
		return "", fmt.Errorf("configured library root must be an absolute path")
	}
	return filepath.Clean(configuredPath), nil
}

func safeRelativePath(root, filePath string) (string, error) {
	relative, err := filepath.Rel(root, filePath)
	if err != nil {
		return "", fmt.Errorf("calculate relative audio path: %w", err)
	}
	if relative == "." || filepath.IsAbs(relative) || relative == ".." ||
		strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("audio path escapes the configured library root")
	}
	return filepath.ToSlash(relative), nil
}

func (s *Scanner) markObserved(ctx context.Context, fileID, runID, scannedAt string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE audio_files
		SET last_scan_run_id=?,last_scanned_at=?,scan_status='indexed'
		WHERE id=?
	`, runID, scannedAt, fileID)
	if err != nil {
		return fmt.Errorf("mark file observed in scan: %w", err)
	}
	return nil
}

func (s *Scanner) recordError(ctx context.Context, runID, relativePath, code, message string) error {
	id, err := newID()
	if err != nil {
		return err
	}
	if len(message) > 4000 {
		message = message[:4000]
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO scan_errors(id,scan_run_id,relative_path,error_code,message)
		VALUES(?,?,?,?,?)
	`, id, runID, nullable(relativePath), code, message)
	if err != nil {
		return fmt.Errorf("record scan error: %w", err)
	}
	return nil
}

func (s *Scanner) finishRun(ctx context.Context, stats Stats, lastError string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE scan_runs
		SET status=?,finished_at=?,files_seen=?,files_added=?,files_updated=?,
			files_skipped=?,files_missing=?,errors_count=?,last_error=?
		WHERE id=?
	`, stats.Status, time.Now().UTC().Format(time.RFC3339Nano),
		stats.FilesSeen, stats.FilesAdded, stats.FilesUpdated, stats.FilesSkipped,
		stats.FilesMissing, stats.Errors, nullableScanValue(lastError), stats.RunID)
	if err != nil {
		return fmt.Errorf("finish scan run: %w", err)
	}
	return nil
}

func nullableScanValue(value string) any {
	if value == "" {
		return nil
	}
	return value
}
