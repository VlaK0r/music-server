package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/VlaK0r/music-server/internal/database"
	"github.com/VlaK0r/music-server/internal/scanner"
)

var (
	errScanAlreadyActive = errors.New("a scan is already active for this library root")
	errScanWorkerMissing = errors.New("the scan is not managed by this server process")
)

type scanProgressResponse struct {
	ScanID              string  `json:"scan_id"`
	FilesSeen           int64   `json:"files_seen"`
	FilesDiscovered     int64   `json:"files_discovered"`
	FilesAdded          int64   `json:"files_added"`
	FilesUpdated        int64   `json:"files_updated"`
	FilesSkipped        int64   `json:"files_skipped"`
	ErrorsCount         int64   `json:"errors_count"`
	ElapsedSeconds      float64 `json:"elapsed_seconds"`
	RateFilesPerSecond  float64 `json:"rate_files_per_second"`
	CurrentRelativePath *string `json:"current_relative_path"`
}

type scanEvent struct {
	Name string
	Data any
}

type managedScan struct {
	id        string
	rootID    string
	cancel    context.CancelFunc
	startedAt time.Time
	progress  scanProgressResponse
}

type scanManager struct {
	db           *sql.DB
	artworkDir   string
	ctx          context.Context
	mu           sync.Mutex
	activeByID   map[string]*managedScan
	activeByRoot map[string]string
	subscribers  map[string]map[chan scanEvent]struct{}
	wg           sync.WaitGroup
}

func newScanManager(ctx context.Context, db *sql.DB, artworkDir string) *scanManager {
	if ctx == nil {
		ctx = context.Background()
	}
	return &scanManager{
		db: db, artworkDir: artworkDir, ctx: ctx,
		activeByID:   make(map[string]*managedScan),
		activeByRoot: make(map[string]string),
		subscribers:  make(map[string]map[chan scanEvent]struct{}),
	}
}

func (m *scanManager) start(libraryID, rootID string, force bool, workers int) (string, error) {
	if workers < 0 || workers > 8 {
		return "", fmt.Errorf("workers must be between 0 and 8")
	}
	if m.ctx.Err() != nil {
		return "", errors.New("server is shutting down")
	}

	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	nowText := now.Format(time.RFC3339Nano)

	m.mu.Lock()
	if _, ok := m.activeByRoot[rootID]; ok {
		m.mu.Unlock()
		return "", errScanAlreadyActive
	}
	ctx, cancel := context.WithCancel(m.ctx)
	result, err := m.db.ExecContext(ctx, `
		INSERT INTO scan_runs(id,library_root_id,status,updated_at,requested_via)
		SELECT ?,?,'queued',?,'api'
		WHERE EXISTS(
			SELECT 1 FROM library_roots
			WHERE id=? AND library_id=? AND is_enabled=1
		)
	`, id, rootID, nowText, rootID, libraryID)
	if err != nil {
		cancel()
		m.mu.Unlock()
		if isUniqueConstraintError(err) {
			return "", errScanAlreadyActive
		}
		return "", fmt.Errorf("queue library scan: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		cancel()
		m.mu.Unlock()
		return "", fmt.Errorf("check queued scan insertion: %w", err)
	}
	if affected != 1 {
		cancel()
		m.mu.Unlock()
		return "", sql.ErrNoRows
	}
	job := &managedScan{
		id: id, rootID: rootID, cancel: cancel, startedAt: now,
		progress: scanProgressResponse{ScanID: id},
	}
	m.activeByID[id] = job
	m.activeByRoot[rootID] = id
	m.wg.Add(1)
	m.broadcastLocked(id, scanEvent{Name: "scan.progress", Data: job.progress})
	m.mu.Unlock()

	go m.run(ctx, job, force, workers)
	return id, nil
}

func (m *scanManager) run(ctx context.Context, job *managedScan, force bool, workers int) {
	defer m.wg.Done()
	stats, scanErr := scanner.New(m.db).ScanRoot(ctx, job.rootID, scanner.Options{
		RunID: job.id, Force: force, Workers: workers, ArtworkDir: m.artworkDir,
		OnProgress: func(snapshot scanner.Stats) {
			m.update(job, snapshot)
		},
	})
	if stats.RunID == "" {
		status := "failed"
		lastError := "scan worker did not start"
		if ctx.Err() != nil {
			status = "cancelled"
			lastError = ctx.Err().Error()
		} else if scanErr != nil {
			lastError = scanErr.Error()
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		_, _ = m.db.ExecContext(context.Background(), `
			UPDATE scan_runs SET status=?,finished_at=?,updated_at=?,last_error=?
			WHERE id=? AND status='queued'
		`, status, now, now, lastError, job.id)
		stats = scanner.Stats{RunID: job.id, RootID: job.rootID, Status: status}
	} else if scanErr != nil && (stats.Status == "" || stats.Status == "running") {
		status := "failed"
		lastError := scanErr.Error()
		if ctx.Err() != nil {
			status = "cancelled"
			lastError = ctx.Err().Error()
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		_, _ = m.db.ExecContext(context.Background(), `
			UPDATE scan_runs SET status=?,finished_at=?,updated_at=?,last_error=?
			WHERE id=? AND status IN ('queued','running')
		`, status, now, now, lastError, job.id)
		stats.Status = status
	}
	m.update(job, stats)

	eventName := "scan.completed"
	switch stats.Status {
	case "cancelled":
		eventName = "scan.cancelled"
	case "failed":
		eventName = "scan.failed"
	}

	m.mu.Lock()
	m.broadcastLocked(job.id, scanEvent{Name: eventName, Data: job.progress})
	delete(m.activeByID, job.id)
	if m.activeByRoot[job.rootID] == job.id {
		delete(m.activeByRoot, job.rootID)
	}
	for subscriber := range m.subscribers[job.id] {
		close(subscriber)
	}
	delete(m.subscribers, job.id)
	m.mu.Unlock()
	job.cancel()
}

func (m *scanManager) update(job *managedScan, stats scanner.Stats) {
	elapsed := time.Since(job.startedAt).Seconds()
	if elapsed < 0 {
		elapsed = 0
	}
	rate := float64(0)
	if elapsed > 0 {
		rate = float64(stats.FilesSeen) / elapsed
	}
	progress := scanProgressResponse{
		ScanID:             job.id,
		FilesSeen:          stats.FilesSeen,
		FilesDiscovered:    stats.FilesDiscovered,
		FilesAdded:         stats.FilesAdded,
		FilesUpdated:       stats.FilesUpdated,
		FilesSkipped:       stats.FilesSkipped,
		ErrorsCount:        stats.Errors,
		ElapsedSeconds:     elapsed,
		RateFilesPerSecond: rate,
	}
	if stats.CurrentPath != "" {
		path := stats.CurrentPath
		progress.CurrentRelativePath = &path
	}
	m.mu.Lock()
	if current, ok := m.activeByID[job.id]; ok {
		current.progress = progress
		m.broadcastLocked(job.id, scanEvent{Name: "scan.progress", Data: progress})
	}
	m.mu.Unlock()
}

func (m *scanManager) progress(scanID string) *scanProgressResponse {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.activeByID[scanID]
	if !ok {
		return nil
	}
	value := job.progress
	elapsed := time.Since(job.startedAt).Seconds()
	if elapsed > value.ElapsedSeconds {
		value.ElapsedSeconds = elapsed
	}
	if elapsed > 0 {
		value.RateFilesPerSecond = float64(value.FilesSeen) / elapsed
	}
	return &value
}

func (m *scanManager) cancelScan(scanID string) error {
	m.mu.Lock()
	job, ok := m.activeByID[scanID]
	m.mu.Unlock()
	if !ok {
		var status string
		err := m.db.QueryRow(`SELECT status FROM scan_runs WHERE id=?`, scanID).Scan(&status)
		if errors.Is(err, sql.ErrNoRows) {
			return sql.ErrNoRows
		}
		if err != nil {
			return err
		}
		return errScanWorkerMissing
	}
	job.cancel()
	return nil
}

func (m *scanManager) subscribe(scanID string) (<-chan scanEvent, func(), bool) {
	channel := make(chan scanEvent, 16)
	m.mu.Lock()
	job, ok := m.activeByID[scanID]
	if !ok {
		m.mu.Unlock()
		return nil, nil, false
	}
	if m.subscribers[scanID] == nil {
		m.subscribers[scanID] = make(map[chan scanEvent]struct{})
	}
	m.subscribers[scanID][channel] = struct{}{}
	channel <- scanEvent{Name: "scan.progress", Data: job.progress}
	m.mu.Unlock()

	unsubscribe := func() {
		m.mu.Lock()
		if subscribers, ok := m.subscribers[scanID]; ok {
			if _, exists := subscribers[channel]; exists {
				delete(subscribers, channel)
				close(channel)
			}
			if len(subscribers) == 0 {
				delete(m.subscribers, scanID)
			}
		}
		m.mu.Unlock()
	}
	return channel, unsubscribe, true
}

func (m *scanManager) broadcastLocked(scanID string, event scanEvent) {
	for subscriber := range m.subscribers[scanID] {
		select {
		case subscriber <- event:
		default:
			select {
			case <-subscriber:
			default:
			}
			select {
			case subscriber <- event:
			default:
			}
		}
	}
}

func (m *scanManager) stopAll(ctx context.Context) error {
	m.mu.Lock()
	for _, job := range m.activeByID {
		job.cancel()
	}
	m.mu.Unlock()

	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func isUniqueConstraintError(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "UNIQUE constraint failed") ||
		strings.Contains(err.Error(), "ux_scan_runs_single_active_root"))
}
