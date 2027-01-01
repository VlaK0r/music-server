package scanner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/VlaK0r/music-server/internal/metadata"
)

type Scanner struct {
	db *sql.DB
}

type Options struct {
	// RunID is an optional pre-created queued scan run ID used by the HTTP scan manager.
	RunID string
	// Force rereads tags even when size and modification time did not change.
	Force bool
	// Workers is the maximum number of concurrent metadata readers. Zero selects a CPU-aware default.
	Workers int
	// ArtworkDir stores content-addressed embedded artwork outside the music tree.
	ArtworkDir string
	// OnProgress receives committed progress snapshots from the scan writer.
	// The callback runs on the writer goroutine and should return promptly.
	OnProgress func(Stats)
}

type Stats struct {
	RunID           string
	RootID          string
	Status          string
	FilesSeen       int64
	FilesDiscovered int64
	FilesAdded      int64
	FilesUpdated    int64
	FilesSkipped    int64
	FilesMissing    int64
	Errors          int64
	CurrentPath     string
}

func New(db *sql.DB) *Scanner { return &Scanner{db: db} }

var supportedExtensions = map[string]struct{}{
	".mp3": {}, ".flac": {}, ".m4a": {}, ".m4b": {}, ".mp4": {},
	".ogg": {}, ".oga": {}, ".opus": {}, ".wav": {}, ".wave": {},
	".ape": {}, ".wv": {}, ".mpc": {}, ".aac": {}, ".wma": {}, ".asf": {},
	".aif": {}, ".aiff": {}, ".aifc": {}, ".dsf": {},
}

const (
	scanWriteBatchSize = 48
	maxMetadataWorkers = 8
	defaultWorkerLimit = 4
)

type scanJob struct {
	path         string
	relativePath string
	info         os.FileInfo
}

type scanResult struct {
	job          scanJob
	seen         bool
	ignore       bool
	found        bool
	existing     existingFile
	skipped      bool
	file         metadata.File
	metadataErr  error
	fatalErr     error
	errorCode    string
	errorMessage string
}

type scanWriterResult struct {
	stats Stats
	err   error
}

func metadataWorkerCount(requested int) int {
	if requested > 0 {
		if requested > maxMetadataWorkers {
			return maxMetadataWorkers
		}
		return requested
	}
	workers := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = 1
	}
	if workers > defaultWorkerLimit {
		workers = defaultWorkerLimit
	}
	return workers
}

// ScanRoot performs an incremental scan using bounded metadata readers and a
// single batched SQLite writer. It never follows symbolic links and never
// opens an audio file for writing.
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

	runID := options.RunID
	if runID == "" {
		runID, err = newID()
		if err != nil {
			return stats, err
		}
	}
	stats.RunID = runID
	var discovered atomic.Int64
	startedAt := time.Now().UTC()
	startedText := startedAt.Format(time.RFC3339Nano)
	if options.RunID == "" {
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO scan_runs(id,library_root_id,status,started_at,updated_at)
			VALUES(?,?,'running',?,?)
		`, runID, rootID, startedText, startedText); err != nil {
			return stats, fmt.Errorf("create scan run: %w", err)
		}
	} else {
		result, err := s.db.ExecContext(ctx, `
			UPDATE scan_runs
			SET status='running',started_at=?,updated_at=?
			WHERE id=? AND library_root_id=? AND status='queued'
		`, startedText, startedText, runID, rootID)
		if err != nil {
			return stats, fmt.Errorf("activate queued scan run: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return stats, fmt.Errorf("check queued scan activation: %w", err)
		}
		if affected != 1 {
			return stats, fmt.Errorf("queued scan run %q is no longer available", runID)
		}
	}

	fail := func(cause error) (Stats, error) {
		stats.Status = "failed"
		stats.FilesDiscovered = discovered.Load()
		_ = s.finishRun(context.Background(), stats, cause.Error())
		if options.OnProgress != nil {
			options.OnProgress(stats)
		}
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
	workerCount := metadataWorkerCount(options.Workers)
	pipelineCtx, cancelPipeline := context.WithCancel(ctx)
	defer cancelPipeline()

	jobs := make(chan scanJob, workerCount*2)
	results := make(chan scanResult, workerCount*2)

	var workers sync.WaitGroup
	for range workerCount {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for job := range jobs {
				result := s.prepareScanJob(pipelineCtx, rootID, options, job)
				select {
				case results <- result:
				case <-pipelineCtx.Done():
					return
				}
				if result.fatalErr != nil {
					cancelPipeline()
					return
				}
			}
		}()
	}

	writerDone := make(chan scanWriterResult, 1)
	go func() {
		writerDone <- s.writeScanResults(
			pipelineCtx, cancelPipeline, results, rootID, runID, now, options, &discovered,
		)
	}()

	sendResult := func(result scanResult) error {
		select {
		case results <- result:
			return nil
		case <-pipelineCtx.Done():
			return pipelineCtx.Err()
		}
	}

	walkIncomplete := false
	var fatalErr error
	walkErr := filepath.WalkDir(root, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if pipelineCtx.Err() != nil {
			return pipelineCtx.Err()
		}
		if walkErr != nil {
			walkIncomplete = true
			relative, _ := filepath.Rel(root, filePath)
			if err := sendResult(scanResult{
				errorCode:    "walk_error",
				errorMessage: walkErr.Error(),
				job:          scanJob{relativePath: filepath.ToSlash(relative)},
			}); err != nil {
				return err
			}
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
		discovered.Add(1)

		fileInfo, err := entry.Info()
		if err != nil {
			relative, _ := filepath.Rel(root, filePath)
			walkIncomplete = true
			return sendResult(scanResult{
				seen:         true,
				errorCode:    "stat_error",
				errorMessage: err.Error(),
				job:          scanJob{relativePath: filepath.ToSlash(relative)},
			})
		}
		if !fileInfo.Mode().IsRegular() {
			return sendResult(scanResult{seen: true, ignore: true})
		}

		relativePath, err := safeRelativePath(root, filePath)
		if err != nil {
			fatalErr = err
			cancelPipeline()
			return err
		}
		job := scanJob{path: filePath, relativePath: relativePath, info: fileInfo}
		select {
		case jobs <- job:
			return nil
		case <-pipelineCtx.Done():
			return pipelineCtx.Err()
		}
	})

	close(jobs)
	workers.Wait()
	close(results)
	writer := <-writerDone
	stats = writer.stats
	stats.RootID = rootID
	stats.RunID = runID
	stats.FilesDiscovered = discovered.Load()
	cancelPipeline()

	if writer.err != nil && !errors.Is(writer.err, context.Canceled) &&
		!errors.Is(writer.err, context.DeadlineExceeded) {
		return fail(writer.err)
	}
	if fatalErr != nil {
		return fail(fatalErr)
	}
	if ctx.Err() != nil {
		stats.Status = "cancelled"
		_ = s.finishRun(context.Background(), stats, ctx.Err().Error())
		if options.OnProgress != nil {
			options.OnProgress(stats)
		}
		return stats, ctx.Err()
	}
	if writer.err != nil {
		return fail(writer.err)
	}

	if walkErr != nil && !errors.Is(walkErr, context.Canceled) && !errors.Is(walkErr, context.DeadlineExceeded) {
		walkIncomplete = true
		if err := s.recordError(ctx, runID, "", "walk_error", walkErr.Error()); err != nil {
			return fail(err)
		}
		stats.Errors++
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
	if options.OnProgress != nil {
		options.OnProgress(stats)
	}
	return stats, nil
}

func (s *Scanner) prepareScanJob(
	ctx context.Context,
	rootID string,
	options Options,
	job scanJob,
) scanResult {
	result := scanResult{job: job, seen: true}
	existing, found, err := s.existingFile(ctx, rootID, job.relativePath)
	if err != nil {
		result.fatalErr = err
		return result
	}
	result.existing = existing
	result.found = found

	modifiedAtNS := job.info.ModTime().UnixNano()
	if found && !options.Force && existing.Status == "indexed" &&
		existing.Size == job.info.Size() && existing.ModifiedAtNS.Valid &&
		existing.ModifiedAtNS.Int64 == modifiedAtNS {
		result.skipped = true
		return result
	}

	result.file, result.metadataErr = readMetadata(job.path)
	return result
}

func (s *Scanner) writeScanResults(
	ctx context.Context,
	cancel context.CancelFunc,
	results <-chan scanResult,
	rootID, runID, scannedAt string,
	options Options,
	discovered *atomic.Int64,
) scanWriterResult {
	out := scanWriterResult{stats: Stats{RootID: rootID, RunID: runID, Status: "running"}}
	batch := make([]scanResult, 0, scanWriteBatchSize)
	artworkProcessed := make(map[string]bool)

	flush := func() {
		if out.err != nil || len(batch) == 0 {
			return
		}
		delta, err := s.persistScanBatch(ctx, rootID, runID, scannedAt, options, batch, artworkProcessed)
		if err != nil {
			out.err = err
			cancel()
			batch = batch[:0]
			return
		}
		out.stats.FilesSeen += delta.FilesSeen
		out.stats.FilesAdded += delta.FilesAdded
		out.stats.FilesUpdated += delta.FilesUpdated
		out.stats.FilesSkipped += delta.FilesSkipped
		out.stats.Errors += delta.Errors
		out.stats.FilesDiscovered = discovered.Load()
		for i := len(batch) - 1; i >= 0; i-- {
			if batch[i].job.relativePath != "" {
				out.stats.CurrentPath = batch[i].job.relativePath
				break
			}
		}
		if err := s.updateRunProgress(ctx, out.stats); err != nil {
			out.err = fmt.Errorf("persist scan progress: %w", err)
			cancel()
			batch = batch[:0]
			return
		}
		if options.OnProgress != nil {
			options.OnProgress(out.stats)
		}
		batch = batch[:0]
	}

	for result := range results {
		if out.err != nil {
			continue
		}
		if result.fatalErr != nil {
			out.err = result.fatalErr
			cancel()
			continue
		}
		batch = append(batch, result)
		if len(batch) >= scanWriteBatchSize {
			flush()
		}
	}
	flush()
	return out
}

func (s *Scanner) persistScanBatch(
	ctx context.Context,
	rootID, runID, scannedAt string,
	options Options,
	batch []scanResult,
	artworkProcessed map[string]bool,
) (Stats, error) {
	delta := Stats{}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return delta, fmt.Errorf("begin scanner batch transaction: %w", err)
	}
	defer tx.Rollback()

	for _, result := range batch {
		if result.seen {
			delta.FilesSeen++
		}
		if result.errorCode != "" {
			if err := recordErrorTx(ctx, tx, runID, result.job.relativePath, result.errorCode, result.errorMessage); err != nil {
				return Stats{}, err
			}
			delta.Errors++
			continue
		}
		if result.ignore {
			continue
		}
		if result.skipped {
			if err := markObservedTx(ctx, tx, result.existing.ID, runID, scannedAt); err != nil {
				return Stats{}, err
			}
			delta.FilesSkipped++
			continue
		}
		if result.metadataErr != nil {
			if err := persistUnreadableTx(ctx, tx, rootID, result.job.relativePath, result.job.info, runID, scannedAt); err != nil {
				return Stats{}, err
			}
			if err := recordErrorTx(ctx, tx, runID, result.job.relativePath, "metadata_error", result.metadataErr.Error()); err != nil {
				return Stats{}, err
			}
			delta.Errors++
			if result.found {
				delta.FilesUpdated++
			} else {
				delta.FilesAdded++
			}
			continue
		}

		if err := persistFileTx(
			ctx, tx, result.job.path, rootID, result.job.relativePath, result.job.info,
			runID, scannedAt, options.ArtworkDir, result.file, artworkProcessed,
		); err != nil {
			return Stats{}, fmt.Errorf("persist %s: %w", result.job.relativePath, err)
		}
		if result.found {
			delta.FilesUpdated++
		} else {
			delta.FilesAdded++
		}
	}

	if err := tx.Commit(); err != nil {
		return Stats{}, fmt.Errorf("commit scanner batch: %w", err)
	}
	return delta, nil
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

func markObservedTx(ctx context.Context, tx *sql.Tx, fileID, runID, scannedAt string) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE audio_files
		SET last_scan_run_id=?,last_scanned_at=?,scan_status='indexed'
		WHERE id=?
	`, runID, scannedAt, fileID)
	if err != nil {
		return fmt.Errorf("mark file observed in scan: %w", err)
	}
	return nil
}

func recordErrorTx(ctx context.Context, tx *sql.Tx, runID, relativePath, code, message string) error {
	id, err := newID()
	if err != nil {
		return err
	}
	if len(message) > 4000 {
		message = message[:4000]
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO scan_errors(id,scan_run_id,relative_path,error_code,message)
		VALUES(?,?,?,?,?)
	`, id, runID, nullable(relativePath), code, message)
	if err != nil {
		return fmt.Errorf("record scan error: %w", err)
	}
	return nil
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
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
		UPDATE scan_runs
		SET status=?,finished_at=?,updated_at=?,files_seen=?,files_added=?,files_updated=?,
			files_skipped=?,files_missing=?,errors_count=?,files_discovered=?,
			current_relative_path=?,last_error=?
		WHERE id=?
	`, stats.Status, now, now,
		stats.FilesSeen, stats.FilesAdded, stats.FilesUpdated, stats.FilesSkipped,
		stats.FilesMissing, stats.Errors, stats.FilesDiscovered,
		nullableScanValue(stats.CurrentPath), nullableScanValue(lastError), stats.RunID)
	if err != nil {
		return fmt.Errorf("finish scan run: %w", err)
	}
	return nil
}

func (s *Scanner) updateRunProgress(ctx context.Context, stats Stats) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
		UPDATE scan_runs
		SET files_seen=?,files_added=?,files_updated=?,files_skipped=?,errors_count=?,
			files_discovered=?,current_relative_path=?,updated_at=?
		WHERE id=? AND status='running'
	`, stats.FilesSeen, stats.FilesAdded, stats.FilesUpdated, stats.FilesSkipped,
		stats.Errors, stats.FilesDiscovered, nullableScanValue(stats.CurrentPath), now, stats.RunID)
	if err != nil {
		return fmt.Errorf("update scan run progress: %w", err)
	}
	return nil
}

func nullableScanValue(value string) any {
	if value == "" {
		return nil
	}
	return value
}
