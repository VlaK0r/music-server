package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/VlaK0r/music-server/internal/database"
)

const (
	databaseIntegrityCheckTimeout = 15 * time.Minute
	databaseCheckSaveTimeout      = 10 * time.Second
)

var errDatabaseCheckRunning = errors.New("a database integrity check is already running")

type databaseCheckResultResponse struct {
	Status        string     `json:"status"`
	CheckedAt     time.Time  `json:"checked_at"`
	DurationMS    int64      `json:"duration_ms"`
	Messages      []string   `json:"messages"`
	LastSuccessAt *time.Time `json:"last_success_at"`
}

type databaseCheckStatusResponse struct {
	Running    bool                         `json:"running"`
	StartedAt  *time.Time                   `json:"started_at"`
	LastResult *databaseCheckResultResponse `json:"last_result"`
}

type databaseCheckManager struct {
	db  *sql.DB
	ctx context.Context

	mu        sync.Mutex
	running   bool
	startedAt *time.Time
	last      *databaseCheckResultResponse
	cancel    context.CancelFunc
	wg        sync.WaitGroup
}

func newDatabaseCheckManager(ctx context.Context, db *sql.DB) *databaseCheckManager {
	if ctx == nil {
		ctx = context.Background()
	}
	return &databaseCheckManager{db: db, ctx: ctx}
}

func (m *databaseCheckManager) start() (time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return time.Time{}, errDatabaseCheckRunning
	}
	if m.ctx.Err() != nil {
		return time.Time{}, errors.New("server is shutting down")
	}

	startedAt := time.Now().UTC()
	ctx, cancel := context.WithTimeout(m.ctx, databaseIntegrityCheckTimeout)
	m.running = true
	m.startedAt = &startedAt
	m.cancel = cancel
	m.wg.Add(1)
	go m.run(ctx, cancel, startedAt)
	return startedAt, nil
}

func (m *databaseCheckManager) run(ctx context.Context, cancel context.CancelFunc, startedAt time.Time) {
	defer m.wg.Done()
	defer cancel()
	err := database.CheckIntegrity(ctx, m.db)
	checkedAt := time.Now().UTC()
	result := &databaseCheckResultResponse{
		Status: "ok", CheckedAt: checkedAt,
		DurationMS: time.Since(startedAt).Milliseconds(),
		Messages:   []string{"SQLite integrity_check and foreign_key_check passed."},
	}
	if err != nil {
		result.Status = "failed"
		result.Messages = []string{err.Error()}
	}

	if persistErr := m.persistResult(result); persistErr != nil {
		log.Printf("could not persist database integrity check result: %v", persistErr)
		result.Messages = append(result.Messages, "The check result could not be saved to the database: "+persistErr.Error())
	}

	m.mu.Lock()
	m.last = result
	m.running = false
	m.startedAt = nil
	m.cancel = nil
	m.mu.Unlock()
}

func (m *databaseCheckManager) persistResult(result *databaseCheckResultResponse) error {
	messages, err := json.Marshal(result.Messages)
	if err != nil {
		return fmt.Errorf("encode database check messages: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), databaseCheckSaveTimeout)
	defer cancel()

	_, err = m.db.ExecContext(ctx, `
		INSERT INTO admin_database_check_state(
			id,status,checked_at,duration_ms,messages_json,last_success_at
		) VALUES(1,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			status=excluded.status,
			checked_at=excluded.checked_at,
			duration_ms=excluded.duration_ms,
			messages_json=excluded.messages_json,
			last_success_at=CASE
				WHEN excluded.status='ok' THEN excluded.checked_at
				ELSE admin_database_check_state.last_success_at
			END
	`, result.Status, result.CheckedAt.Format(time.RFC3339Nano),
		result.DurationMS, string(messages),
		func() any {
			if result.Status == "ok" {
				return result.CheckedAt.Format(time.RFC3339Nano)
			}
			return nil
		}())
	if err != nil {
		return fmt.Errorf("write database check result: %w", err)
	}

	loaded, err := m.loadLastResult(ctx)
	if err != nil {
		return err
	}
	if loaded != nil {
		result.LastSuccessAt = loaded.LastSuccessAt
	}
	return nil
}

func (m *databaseCheckManager) loadLastResult(ctx context.Context) (*databaseCheckResultResponse, error) {
	var result databaseCheckResultResponse
	var checkedAt string
	var messages string
	var lastSuccessAt sql.NullString
	err := m.db.QueryRowContext(ctx, `
		SELECT status,checked_at,duration_ms,messages_json,last_success_at
		FROM admin_database_check_state WHERE id=1
	`).Scan(&result.Status, &checkedAt, &result.DurationMS, &messages, &lastSuccessAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load previous database check result: %w", err)
	}
	result.CheckedAt, err = time.Parse(time.RFC3339Nano, checkedAt)
	if err != nil {
		return nil, fmt.Errorf("parse database check timestamp: %w", err)
	}
	if err := json.Unmarshal([]byte(messages), &result.Messages); err != nil {
		return nil, fmt.Errorf("decode database check messages: %w", err)
	}
	if lastSuccessAt.Valid {
		value, err := time.Parse(time.RFC3339Nano, lastSuccessAt.String)
		if err != nil {
			return nil, fmt.Errorf("parse last successful database check timestamp: %w", err)
		}
		result.LastSuccessAt = &value
	}
	return &result, nil
}

func (m *databaseCheckManager) status(ctx context.Context) (databaseCheckStatusResponse, error) {
	m.mu.Lock()
	response := databaseCheckStatusResponse{
		Running: m.running, StartedAt: m.startedAt, LastResult: m.last,
	}
	m.mu.Unlock()

	persisted, err := m.loadLastResult(ctx)
	if err != nil {
		if response.LastResult != nil {
			return response, nil
		}
		return response, err
	}
	if persisted != nil && (response.LastResult == nil ||
		persisted.CheckedAt.After(response.LastResult.CheckedAt)) {
		response.LastResult = persisted
	}
	return response, nil
}

func (m *databaseCheckManager) lastSuccessfulAt(ctx context.Context) (*time.Time, error) {
	status, err := m.status(ctx)
	if err != nil {
		return nil, err
	}
	if status.LastResult == nil {
		return nil, nil
	}
	return status.LastResult.LastSuccessAt, nil
}

func (m *databaseCheckManager) stop(ctx context.Context) error {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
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
