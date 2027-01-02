package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/VlaK0r/music-server/internal/database"
)

const (
	maxQueueItems      = 10000
	maxQueueBody       = 2 << 20
	queuePositionStage = maxQueueItems + 1
)

var (
	errQueueNotFound        = errors.New("queue_not_found")
	errQueueConflict        = errors.New("queue_revision_conflict")
	errQueueNameUsed        = errors.New("queue_name_used")
	errQueueActive          = errors.New("queue_is_active")
	errQueueFileUnavailable = errors.New("queue_file_unavailable")
)

type playbackQueueDTO struct {
	ID               string  `json:"id"`
	Kind             string  `json:"kind"`
	Name             *string `json:"name"`
	OriginDeviceID   *string `json:"origin_device_id"`
	OriginDeviceName *string `json:"origin_device_name"`
	Revision         int64   `json:"revision"`
	ItemCount        int     `json:"item_count"`
	CreatedAt        string  `json:"created_at"`
	UpdatedAt        string  `json:"updated_at"`
}

type playbackQueueItemDTO struct {
	ID       string      `json:"id"`
	Position int         `json:"position"`
	File     catalogFile `json:"file"`
	AddedAt  string      `json:"added_at"`
}

type devicePlaybackStateDTO struct {
	QueueID        string  `json:"queue_id"`
	CurrentItemID  *string `json:"current_item_id"`
	PositionMS     int64   `json:"position_ms"`
	PlaybackStatus string  `json:"playback_status"`
	ShuffleEnabled bool    `json:"shuffle_enabled"`
	RepeatMode     string  `json:"repeat_mode"`
	Revision       int64   `json:"revision"`
	UpdatedAt      string  `json:"updated_at"`
}

type currentQueueResponse struct {
	Queue         playbackQueueDTO       `json:"queue"`
	PlaybackState devicePlaybackStateDTO `json:"playback_state"`
}

type queueItemInput struct {
	ItemID   string `json:"item_id,omitempty"`
	FileID   string `json:"file_id"`
	Position *int   `json:"position,omitempty"`
}
type queueCreateRequest struct {
	Items []queueItemInput `json:"items"`
}
type queueSaveRequest struct {
	QueueID string `json:"queue_id"`
	Name    string `json:"name"`
}
type queueRenameRequest struct {
	Name string `json:"name"`
}
type queueItemsReplaceRequest struct {
	Items []queueItemInput `json:"items"`
}
type queueItemCreateRequest struct {
	ItemID   string `json:"item_id"`
	FileID   string `json:"file_id"`
	Position *int   `json:"position"`
}
type queueActivateRequest struct {
	QueueID string `json:"queue_id"`
}
type queueStateUpdateRequest struct {
	QueueID          string  `json:"queue_id"`
	CurrentItemID    *string `json:"current_item_id"`
	PositionMS       int64   `json:"position_ms"`
	PlaybackStatus   string  `json:"playback_status"`
	ShuffleEnabled   bool    `json:"shuffle_enabled"`
	RepeatMode       string  `json:"repeat_mode"`
	ExpectedRevision int64   `json:"expected_revision"`
}
type queueConsumeRequest struct {
	QueueID    string `json:"queue_id"`
	ItemID     string `json:"item_id"`
	NextItemID string `json:"next_item_id"`
}

func (h *Handler) queueReadSession(w http.ResponseWriter, r *http.Request) (authenticatedSession, bool) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return authenticatedSession{}, false
	}
	return h.authenticateRequest(w, r)
}

func (h *Handler) queueWriteSession(w http.ResponseWriter, r *http.Request, method string) (authenticatedSession, bool) {
	if r.Method != method {
		methodNotAllowed(w, method)
		return authenticatedSession{}, false
	}
	session, ok := h.authenticateRequest(w, r)
	if !ok {
		return authenticatedSession{}, false
	}
	if !h.verifyCSRF(w, r, session) {
		return authenticatedSession{}, false
	}
	if !session.DeviceID.Valid || strings.TrimSpace(session.DeviceID.String) == "" {
		writeAPIError(w, http.StatusConflict, "device_required", "This session is not associated with a registered client device. Sign in again from this device.")
		return authenticatedSession{}, false
	}
	return session, true
}

func decodeQueueJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxQueueBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "The queue request body is not valid JSON.")
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "The request body must contain exactly one JSON value.")
		return false
	}
	return true
}

func validateQueueName(value string) (string, bool) {
	value = strings.TrimSpace(value)
	return value, value != "" && utf8.RuneCountInString(value) <= 200
}

func queueExpectedRevision(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := strings.TrimSpace(r.Header.Get("If-Match"))
	if raw == "" {
		writeAPIError(w, http.StatusPreconditionRequired, "if_match_required", "Send the revision from the latest queue response in the If-Match header.")
		return 0, false
	}
	raw = strings.TrimPrefix(raw, "W/")
	raw = strings.Trim(raw, "\"")
	revision, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || revision < 1 {
		writeAPIError(w, http.StatusBadRequest, "invalid_if_match", "If-Match must contain a positive revision.")
		return 0, false
	}
	return revision, true
}

func setQueueETag(w http.ResponseWriter, revision int64) {
	w.Header().Set("ETag", fmt.Sprintf("\"%d\"", revision))
}

func queueItemSelect() string {
	return `
		SELECT qi.id,qi.position,qi.added_at,
		       af.id,af.file_name,af.file_size_bytes,af.container_format,af.audio_codec,
		       af.duration_ms,af.bitrate_bps,af.sample_rate_hz,af.channels,af.bits_per_sample,
		       af.recording_id,af.release_track_id,af.scan_status
		FROM playback_queue_items qi
		JOIN playback_queues q ON q.id=qi.queue_id
		JOIN audio_files af ON af.id=qi.audio_file_id
		JOIN library_roots lr ON lr.id=af.library_root_id
		JOIN libraries l ON l.id=lr.library_id
		WHERE qi.queue_id=? AND q.owner_user_id=?
		  AND (l.owner_user_id=? OR EXISTS (
		    SELECT 1 FROM library_access la
		    WHERE la.library_id=l.id AND la.user_id=?
		  ))
	`
}

func scanQueueItem(row interface{ Scan(...any) error }) (playbackQueueItemDTO, error) {
	var item playbackQueueItemDTO
	var container, codec, recordingID, releaseTrackID sql.NullString
	var duration, bitrate, sampleRate, channels, bits sql.NullInt64
	err := row.Scan(
		&item.ID, &item.Position, &item.AddedAt,
		&item.File.ID, &item.File.FileName, &item.File.FileSize,
		&container, &codec, &duration, &bitrate, &sampleRate, &channels, &bits,
		&recordingID, &releaseTrackID, &item.File.ScanStatus,
	)
	if err != nil {
		return item, err
	}
	item.File.Container = catalogPtrString(container)
	item.File.Codec = catalogPtrString(codec)
	item.File.DurationMS = catalogPtrInt(duration)
	item.File.BitrateBPS = catalogPtrInt(bitrate)
	item.File.SampleRateHz = catalogPtrInt(sampleRate)
	item.File.Channels = catalogPtrInt(channels)
	item.File.BitsPerSample = catalogPtrInt(bits)
	item.File.RecordingID = catalogPtrString(recordingID)
	item.File.ReleaseTrackID = catalogPtrString(releaseTrackID)
	item.File.StreamURL = "/api/v1/files/" + item.File.ID + "/stream"
	return item, nil
}

func (h *Handler) loadPlaybackQueue(ctx context.Context, queueID, userID string) (playbackQueueDTO, error) {
	var item playbackQueueDTO
	var name, originID, originName sql.NullString
	err := h.db.QueryRowContext(ctx, `
		SELECT q.id,q.queue_kind,q.name,q.origin_device_id,d.device_name,q.revision,
		       (SELECT COUNT(*) FROM playback_queue_items qi WHERE qi.queue_id=q.id),
		       q.created_at,q.updated_at
		FROM playback_queues q
		LEFT JOIN client_devices d ON d.id=q.origin_device_id
		WHERE q.id=? AND q.owner_user_id=?
	`, queueID, userID).Scan(
		&item.ID, &item.Kind, &name, &originID, &originName, &item.Revision,
		&item.ItemCount, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		return item, err
	}
	item.Name = catalogPtrString(name)
	item.OriginDeviceID = catalogPtrString(originID)
	item.OriginDeviceName = catalogPtrString(originName)
	return item, nil
}

func (h *Handler) loadQueueItems(ctx context.Context, queueID, userID string, limit, offset int) ([]playbackQueueItemDTO, int64, error) {
	var total int64
	if err := h.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM playback_queue_items qi
		JOIN playback_queues q ON q.id=qi.queue_id
		WHERE qi.queue_id=? AND q.owner_user_id=?
	`, queueID, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	query := queueItemSelect() + " ORDER BY qi.position,qi.id"
	args := []any{queueID, userID, userID, userID}
	if limit > 0 {
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	}
	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]playbackQueueItemDTO, 0)
	for rows.Next() {
		item, scanErr := scanQueueItem(rows)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (h *Handler) loadActiveQueueID(ctx context.Context, deviceID string) (string, error) {
	var queueID string
	err := h.db.QueryRowContext(ctx,
		"SELECT queue_id FROM device_active_queues WHERE client_device_id=?",
		deviceID,
	).Scan(&queueID)
	return queueID, err
}

func (h *Handler) loadPlaybackState(ctx context.Context, deviceID, queueID string) (devicePlaybackStateDTO, error) {
	var state devicePlaybackStateDTO
	var currentItem sql.NullString
	var shuffle int
	err := h.db.QueryRowContext(ctx,
		"SELECT queue_id,current_item_id,position_ms,playback_status,shuffle_enabled,repeat_mode,revision,updated_at "+
			"FROM device_playback_state WHERE client_device_id=? AND queue_id=?",
		deviceID, queueID,
	).Scan(
		&state.QueueID, &currentItem, &state.PositionMS, &state.PlaybackStatus,
		&shuffle, &state.RepeatMode, &state.Revision, &state.UpdatedAt,
	)
	if err != nil {
		return state, err
	}
	state.CurrentItemID = catalogPtrString(currentItem)
	state.ShuffleEnabled = shuffle == 1
	return state, nil
}

// ensureDeviceQueueStateTx preserves a device's last cursor for an existing
// queue. If another device removed that cursor's item while this device was
// away, the queue resumes from its first remaining item.
func ensureDeviceQueueStateTx(ctx context.Context, tx *sql.Tx, deviceID, queueID string) error {
	var exists int
	if err := tx.QueryRowContext(ctx,
		"SELECT EXISTS(SELECT 1 FROM device_playback_state WHERE client_device_id=? AND queue_id=?)",
		deviceID, queueID,
	).Scan(&exists); err != nil {
		return err
	}
	if exists == 1 {
		// Preserve the saved playback cursor even when another device removed
		// its queue occurrence. The player reconciles a missing item on resume.
		return nil
	}
	var firstItem sql.NullString
	err := tx.QueryRowContext(ctx,
		"SELECT id FROM playback_queue_items WHERE queue_id=? ORDER BY position,id LIMIT 1",
		queueID,
	).Scan(&firstItem)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.ExecContext(ctx,
		"INSERT INTO device_playback_state(client_device_id,queue_id,current_item_id,position_ms,playback_status,shuffle_enabled,repeat_mode,revision) "+
			"VALUES(?,?,?,0,'paused',0,'off',1)",
		deviceID, queueID, catalogPtrString(firstItem),
	)
	return err
}

func (h *Handler) ensureCurrentQueue(ctx context.Context, session authenticatedSession) error {
	if !session.DeviceID.Valid || session.DeviceID.String == "" {
		return errors.New("device_required")
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	queueID, err := h.loadActiveQueueIDTx(ctx, tx, session.DeviceID.String)
	if err == nil {
		if err := ensureDeviceQueueStateTx(ctx, tx, session.DeviceID.String, queueID); err != nil {
			return err
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	queueID, err = database.NewID()
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO playback_queues(id,owner_user_id,queue_kind,name,origin_device_id) VALUES(?,?,'automatic',NULL,?)",
		queueID, session.UserID, session.DeviceID.String,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO device_active_queues(client_device_id,queue_id) VALUES(?,?)",
		session.DeviceID.String, queueID,
	); err != nil {
		return err
	}
	if err := ensureDeviceQueueStateTx(ctx, tx, session.DeviceID.String, queueID); err != nil {
		return err
	}
	return tx.Commit()
}

func (h *Handler) loadActiveQueueIDTx(ctx context.Context, tx *sql.Tx, deviceID string) (string, error) {
	var queueID string
	err := tx.QueryRowContext(ctx,
		"SELECT queue_id FROM device_active_queues WHERE client_device_id=?",
		deviceID,
	).Scan(&queueID)
	return queueID, err
}

func queueFileIDs(items []queueItemInput) ([]string, bool) {
	fileIDs := make([]string, len(items))
	for i, item := range items {
		fileID := strings.TrimSpace(item.FileID)
		if fileID == "" {
			return nil, false
		}
		fileIDs[i] = fileID
	}
	return fileIDs, true
}

func validateQueueFiles(ctx context.Context, tx *sql.Tx, fileIDs []string, userID string) error {
	unique := make(map[string]struct{}, len(fileIDs))
	values := make([]any, 0, len(fileIDs)+2)
	placeholders := make([]string, 0, len(fileIDs))
	for _, id := range fileIDs {
		if _, ok := unique[id]; ok {
			continue
		}
		unique[id] = struct{}{}
		placeholders = append(placeholders, "?")
		values = append(values, id)
	}
	if len(unique) == 0 {
		return nil
	}
	values = append(values, userID, userID)
	query := "SELECT COUNT(DISTINCT af.id) FROM audio_files af " +
		"JOIN library_roots lr ON lr.id=af.library_root_id JOIN libraries l ON l.id=lr.library_id " +
		"WHERE af.id IN (" + strings.Join(placeholders, ",") + ") AND af.scan_status='indexed' " +
		"AND (l.owner_user_id=? OR EXISTS (SELECT 1 FROM library_access la WHERE la.library_id=l.id AND la.user_id=?))"
	var count int
	if err := tx.QueryRowContext(ctx, query, values...).Scan(&count); err != nil {
		return err
	}
	if count != len(unique) {
		return errQueueFileUnavailable
	}
	return nil
}

func queueRevisionTx(ctx context.Context, tx *sql.Tx, queueID, userID string, expected int64) (int64, error) {
	var current int64
	err := tx.QueryRowContext(ctx,
		"SELECT revision FROM playback_queues WHERE id=? AND owner_user_id=?",
		queueID, userID).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errQueueNotFound
	}
	if err != nil {
		return 0, err
	}
	if current != expected {
		return current, errQueueConflict
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE playback_queues SET revision=revision+1,updated_at=?
		WHERE id=? AND owner_user_id=? AND revision=?
	`, time.Now().UTC().Format(time.RFC3339Nano), queueID, userID, expected)
	if err != nil {
		return 0, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if affected == 0 {
		return current, errQueueConflict
	}
	return current + 1, nil
}

func writeQueueError(w http.ResponseWriter, err error, fallback string) {
	switch {
	case errors.Is(err, errQueueNotFound), errors.Is(err, sql.ErrNoRows):
		writeAPIError(w, http.StatusNotFound, "not_found", "The queue or queue item was not found.")
	case errors.Is(err, errQueueConflict):
		writeAPIError(w, http.StatusConflict, "revision_conflict", "The queue changed on another device. Reload it before applying this change.")
	case errors.Is(err, errQueueNameUsed):
		writeAPIError(w, http.StatusConflict, "queue_name_taken", "A saved queue with this name already exists.")
	case errors.Is(err, errQueueActive):
		writeAPIError(w, http.StatusConflict, "queue_is_active", "This queue is active on at least one device. Switch those devices to another queue before deleting it.")
	case err != nil && err.Error() == "device_required":
		writeAPIError(w, http.StatusConflict, "device_required", "This session is not associated with a registered device. Sign in again from this device.")
	case errors.Is(err, errQueueFileUnavailable):
		writeAPIError(w, http.StatusNotFound, "file_unavailable", "One or more files are not indexed or are not available to this account.")
	default:
		writeAPIError(w, http.StatusInternalServerError, "internal_error", fallback)
	}
}

func (h *Handler) handleCurrentQueue(w http.ResponseWriter, r *http.Request) {
	session, ok := h.queueReadSession(w, r)
	if !ok {
		return
	}
	if err := h.ensureCurrentQueue(r.Context(), session); err != nil {
		writeQueueError(w, err, "The current queue could not be initialized.")
		return
	}
	queueID, err := h.loadActiveQueueID(r.Context(), session.DeviceID.String)
	if err != nil {
		writeQueueError(w, err, "The active queue could not be loaded.")
		return
	}
	state, err := h.loadPlaybackState(r.Context(), session.DeviceID.String, queueID)
	if err != nil {
		writeQueueError(w, err, "The playback state could not be loaded.")
		return
	}
	queue, err := h.loadPlaybackQueue(r.Context(), state.QueueID, session.UserID)
	if err != nil {
		writeQueueError(w, err, "The current queue could not be loaded.")
		return
	}
	setQueueETag(w, queue.Revision)
	writeJSON(w, http.StatusOK, currentQueueResponse{Queue: queue, PlaybackState: state})
}

func (h *Handler) handlePlaybackQueueState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	session, ok := h.queueReadSession(w, r)
	if !ok {
		return
	}
	queueID := strings.TrimSpace(r.PathValue("queueId"))
	if queueID == "" {
		writeAPIError(w, 422, "validation_error", "queue_id is required.")
		return
	}
	if _, err := h.loadPlaybackQueue(r.Context(), queueID, session.UserID); err != nil {
		writeQueueError(w, err, "The target queue could not be loaded.")
		return
	}

	// State is device-scoped. Initialize a default row when this device has
	// never opened the queue, without changing its active-queue pointer.
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeQueueError(w, err, "Playback state could not be initialized.")
		return
	}
	if err := ensureDeviceQueueStateTx(r.Context(), tx, session.DeviceID.String, queueID); err != nil {
		tx.Rollback()
		writeQueueError(w, err, "Playback state could not be initialized.")
		return
	}
	if err := tx.Commit(); err != nil {
		writeQueueError(w, err, "Playback state could not be initialized.")
		return
	}
	state, err := h.loadPlaybackState(r.Context(), session.DeviceID.String, queueID)
	if err != nil {
		writeQueueError(w, err, "Playback state could not be loaded.")
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (h *Handler) handlePlaybackQueues(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleListPlaybackQueues(w, r)
	case http.MethodPost:
		h.handleCreatePlaybackQueue(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "This HTTP method is not allowed.")
	}
}

func (h *Handler) handleListPlaybackQueues(w http.ResponseWriter, r *http.Request) {
	session, ok := h.queueReadSession(w, r)
	if !ok {
		return
	}
	limit, offset, ok := catalogPageArgs(w, r)
	if !ok {
		return
	}
	var total int64
	if err := h.db.QueryRowContext(r.Context(),
		"SELECT COUNT(*) FROM playback_queues WHERE owner_user_id=?", session.UserID).Scan(&total); err != nil {
		writeAPIError(w, 500, "internal_error", "Queues could not be counted.")
		return
	}
	rows, err := h.db.QueryContext(r.Context(), `
		SELECT q.id,q.queue_kind,q.name,q.origin_device_id,d.device_name,q.revision,
		       (SELECT COUNT(*) FROM playback_queue_items qi WHERE qi.queue_id=q.id),
		       q.created_at,q.updated_at
		FROM playback_queues q
		LEFT JOIN client_devices d ON d.id=q.origin_device_id
		WHERE q.owner_user_id=?
		ORDER BY q.updated_at DESC,q.id LIMIT ? OFFSET ?
	`, session.UserID, limit, offset)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Queues could not be loaded.")
		return
	}
	defer rows.Close()
	items := make([]playbackQueueDTO, 0)
	for rows.Next() {
		var item playbackQueueDTO
		var name, originID, originName sql.NullString
		if err := rows.Scan(&item.ID, &item.Kind, &name, &originID, &originName, &item.Revision,
			&item.ItemCount, &item.CreatedAt, &item.UpdatedAt); err != nil {
			writeAPIError(w, 500, "internal_error", "Queues could not be loaded.")
			return
		}
		item.Name, item.OriginDeviceID, item.OriginDeviceName =
			catalogPtrString(name), catalogPtrString(originID), catalogPtrString(originName)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Queues could not be loaded.")
		return
	}
	writeJSON(w, 200, catalogPage[playbackQueueDTO]{Items: items, Page: catalogPageResult(limit, offset, total)})
}

// Creating another queue activates it on this device but leaves the previous queue intact.
func (h *Handler) handleCreatePlaybackQueue(w http.ResponseWriter, r *http.Request) {
	session, ok := h.queueWriteSession(w, r, http.MethodPost)
	if !ok {
		return
	}
	var input queueCreateRequest
	if !decodeQueueJSON(w, r, &input) {
		return
	}
	if len(input.Items) > maxQueueItems {
		writeAPIError(w, 422, "queue_too_large", "A queue may contain at most 10000 items.")
		return
	}
	fileIDs, valid := queueFileIDs(input.Items)
	if !valid {
		writeAPIError(w, 422, "validation_error", "Every queue item must contain a file_id.")
		return
	}
	queueID, err := database.NewID()
	if err != nil {
		writeAPIError(w, 500, "internal_error", "A queue could not be created.")
		return
	}
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeQueueError(w, err, "A queue could not be created.")
		return
	}
	defer tx.Rollback()
	if err := validateQueueFiles(r.Context(), tx, fileIDs, session.UserID); err != nil {
		writeQueueError(w, err, "The queue files could not be validated.")
		return
	}
	if _, err := tx.ExecContext(r.Context(), `
		INSERT INTO playback_queues(id,owner_user_id,queue_kind,name,origin_device_id)
		VALUES(?,?,'automatic',NULL,?)
	`, queueID, session.UserID, session.DeviceID.String); err != nil {
		writeQueueError(w, err, "A queue could not be created.")
		return
	}
	var firstItemID *string
	for position, fileID := range fileIDs {
		itemID, idErr := database.NewID()
		if idErr != nil {
			writeQueueError(w, idErr, "Queue item IDs could not be generated.")
			return
		}
		if position == 0 {
			firstItemID = &itemID
		}
		if _, err := tx.ExecContext(r.Context(), `
			INSERT INTO playback_queue_items(id,queue_id,audio_file_id,position) VALUES(?,?,?,?)
		`, itemID, queueID, fileID, position); err != nil {
			writeQueueError(w, err, "Queue items could not be created.")
			return
		}
	}
	if _, err := tx.ExecContext(r.Context(),
		"INSERT INTO device_active_queues(client_device_id,queue_id,updated_at) VALUES(?,?,?) "+
			"ON CONFLICT(client_device_id) DO UPDATE SET queue_id=excluded.queue_id,updated_at=excluded.updated_at",
		session.DeviceID.String, queueID, time.Now().UTC().Format(time.RFC3339Nano),
	); err != nil {
		writeQueueError(w, err, "The active queue could not be changed.")
		return
	}
	if _, err := tx.ExecContext(r.Context(),
		"INSERT INTO device_playback_state(client_device_id,queue_id,current_item_id,position_ms,playback_status,shuffle_enabled,repeat_mode,revision) "+
			"VALUES(?,?,?,0,'paused',0,'off',1)",
		session.DeviceID.String, queueID, firstItemID,
	); err != nil {
		writeQueueError(w, err, "The new queue playback state could not be initialized.")
		return
	}
	if err := tx.Commit(); err != nil {
		writeQueueError(w, err, "The queue could not be saved.")
		return
	}
	queue, err := h.loadPlaybackQueue(r.Context(), queueID, session.UserID)
	if err != nil {
		writeQueueError(w, err, "The new queue could not be loaded.")
		return
	}
	setQueueETag(w, queue.Revision)
	writeJSON(w, http.StatusCreated, queue)
}

func (h *Handler) handlePlaybackQueue(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		session, ok := h.queueReadSession(w, r)
		if !ok {
			return
		}
		queue, err := h.loadPlaybackQueue(r.Context(), r.PathValue("queueId"), session.UserID)
		if err != nil {
			writeQueueError(w, err, "The queue could not be loaded.")
			return
		}
		setQueueETag(w, queue.Revision)
		writeJSON(w, 200, queue)
	case http.MethodPatch:
		h.handleRenamePlaybackQueue(w, r)
	case http.MethodDelete:
		h.handleDeletePlaybackQueue(w, r)
	default:
		w.Header().Set("Allow", "GET, PATCH, DELETE")
		writeAPIError(w, 405, "method_not_allowed", "This HTTP method is not allowed.")
	}
}

func (h *Handler) handleRenamePlaybackQueue(w http.ResponseWriter, r *http.Request) {
	session, ok := h.queueWriteSession(w, r, http.MethodPatch)
	if !ok {
		return
	}
	expected, ok := queueExpectedRevision(w, r)
	if !ok {
		return
	}
	var input queueRenameRequest
	if !decodeQueueJSON(w, r, &input) {
		return
	}
	name, valid := validateQueueName(input.Name)
	if !valid {
		writeAPIError(w, 422, "validation_error", "A saved queue name must contain 1 to 200 characters.")
		return
	}
	result, err := h.db.ExecContext(r.Context(), `
		UPDATE playback_queues SET name=?,revision=revision+1,updated_at=?
		WHERE id=? AND owner_user_id=? AND queue_kind='saved' AND revision=?
	`, name, time.Now().UTC().Format(time.RFC3339Nano), r.PathValue("queueId"), session.UserID, expected)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeQueueError(w, errQueueNameUsed, "Queue name is already in use.")
			return
		}
		writeQueueError(w, err, "The queue could not be renamed.")
		return
	}
	affected, err := result.RowsAffected()
	if err != nil {
		writeQueueError(w, err, "The queue could not be renamed.")
		return
	}
	if affected == 0 {
		var kind string
		var revision int64
		err := h.db.QueryRowContext(r.Context(),
			"SELECT queue_kind,revision FROM playback_queues WHERE id=? AND owner_user_id=?",
			r.PathValue("queueId"), session.UserID).Scan(&kind, &revision)
		if errors.Is(err, sql.ErrNoRows) {
			writeQueueError(w, errQueueNotFound, "Queue not found.")
			return
		}
		if err != nil {
			writeQueueError(w, err, "The queue could not be renamed.")
			return
		}
		if kind != "saved" {
			writeAPIError(w, 409, "queue_not_saved", "Save an automatic queue with a name before renaming it.")
			return
		}
		writeQueueError(w, errQueueConflict, "The queue changed on another device.")
		return
	}
	queue, err := h.loadPlaybackQueue(r.Context(), r.PathValue("queueId"), session.UserID)
	if err != nil {
		writeQueueError(w, err, "The renamed queue could not be loaded.")
		return
	}
	setQueueETag(w, queue.Revision)
	writeJSON(w, 200, queue)
}

func (h *Handler) handleDeletePlaybackQueue(w http.ResponseWriter, r *http.Request) {
	session, ok := h.queueWriteSession(w, r, http.MethodDelete)
	if !ok {
		return
	}

	queueID := strings.TrimSpace(r.PathValue("queueId"))
	if queueID == "" {
		writeAPIError(w, http.StatusUnprocessableEntity, "validation_error", "queue_id is required.")
		return
	}

	// Deleting the queue currently selected on this device is safe: move this
	// device to a fresh empty automatic queue in the same transaction. A queue
	// still selected on another device must remain available there.
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeQueueError(w, err, "The queue could not be deleted.")
		return
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRowContext(r.Context(),
		"SELECT EXISTS(SELECT 1 FROM playback_queues WHERE id=? AND owner_user_id=?)",
		queueID, session.UserID,
	).Scan(&exists); err != nil {
		writeQueueError(w, err, "The queue could not be deleted.")
		return
	}
	if exists == 0 {
		writeQueueError(w, errQueueNotFound, "The queue was not found.")
		return
	}

	var activeElsewhere int
	if err := tx.QueryRowContext(r.Context(), `
		SELECT EXISTS(
			SELECT 1 FROM device_active_queues
			WHERE queue_id=? AND client_device_id<>?
		)
	`, queueID, session.DeviceID.String).Scan(&activeElsewhere); err != nil {
		writeQueueError(w, err, "The queue could not be deleted.")
		return
	}
	if activeElsewhere == 1 {
		writeQueueError(w, errQueueActive, "This queue is active on another device. Switch that device to another queue before deleting it.")
		return
	}

	currentQueueID, err := h.loadActiveQueueIDTx(r.Context(), tx, session.DeviceID.String)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeQueueError(w, err, "The current queue could not be loaded.")
		return
	}
	if currentQueueID == queueID {
		newQueueID, idErr := database.NewID()
		if idErr != nil {
			writeQueueError(w, idErr, "A replacement queue could not be created.")
			return
		}
		if _, err := tx.ExecContext(r.Context(), `
			INSERT INTO playback_queues(id,owner_user_id,queue_kind,name,origin_device_id)
			VALUES(?,?,'automatic',NULL,?)
		`, newQueueID, session.UserID, session.DeviceID.String); err != nil {
			writeQueueError(w, err, "A replacement queue could not be created.")
			return
		}
		result, err := tx.ExecContext(r.Context(), `
			UPDATE device_active_queues SET queue_id=?
			WHERE client_device_id=? AND queue_id=?
		`, newQueueID, session.DeviceID.String, queueID)
		if err != nil {
			writeQueueError(w, err, "The current queue could not be switched.")
			return
		}
		if affected, rowsErr := result.RowsAffected(); rowsErr != nil {
			writeQueueError(w, rowsErr, "The current queue could not be switched.")
			return
		} else if affected != 1 {
			writeQueueError(w, errQueueNotFound, "The current queue could not be switched.")
			return
		}
		if err := ensureDeviceQueueStateTx(r.Context(), tx, session.DeviceID.String, newQueueID); err != nil {
			writeQueueError(w, err, "The replacement queue state could not be initialized.")
			return
		}
	}

	result, err := tx.ExecContext(r.Context(),
		"DELETE FROM playback_queues WHERE id=? AND owner_user_id=?",
		queueID, session.UserID,
	)
	if err != nil {
		writeQueueError(w, err, "The queue could not be deleted.")
		return
	}
	affected, err := result.RowsAffected()
	if err != nil {
		writeQueueError(w, err, "The queue could not be deleted.")
		return
	}
	if affected != 1 {
		writeQueueError(w, errQueueNotFound, "The queue was not found.")
		return
	}
	if err := tx.Commit(); err != nil {
		writeQueueError(w, err, "The queue could not be deleted.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handlePlaybackQueueItems(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleListPlaybackQueueItems(w, r)
	case http.MethodPost:
		h.handleAddPlaybackQueueItem(w, r)
	case http.MethodPut:
		h.handleReplacePlaybackQueueItems(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, PUT")
		writeAPIError(w, 405, "method_not_allowed", "This HTTP method is not allowed.")
	}
}

func (h *Handler) handleListPlaybackQueueItems(w http.ResponseWriter, r *http.Request) {
	session, ok := h.queueReadSession(w, r)
	if !ok {
		return
	}
	limit, offset, ok := catalogPageArgs(w, r)
	if !ok {
		return
	}
	queueID := r.PathValue("queueId")
	queue, err := h.loadPlaybackQueue(r.Context(), queueID, session.UserID)
	if err != nil {
		writeQueueError(w, err, "The queue could not be loaded.")
		return
	}
	items, total, err := h.loadQueueItems(r.Context(), queueID, session.UserID, limit, offset)
	if err != nil {
		writeQueueError(w, err, "Queue items could not be loaded.")
		return
	}
	setQueueETag(w, queue.Revision)
	writeJSON(w, 200, catalogPage[playbackQueueItemDTO]{Items: items, Page: catalogPageResult(limit, offset, total)})
}

func readQueueItemIDs(ctx context.Context, tx *sql.Tx, queueID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx,
		"SELECT id FROM playback_queue_items WHERE queue_id=? ORDER BY position,id", queueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func stageQueuePositions(ctx context.Context, tx *sql.Tx, queueID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx,
		"UPDATE playback_queue_items SET position=position+? WHERE queue_id=?", queuePositionStage, queueID); err != nil {
		return err
	}
	for position, id := range ids {
		if _, err := tx.ExecContext(ctx,
			"UPDATE playback_queue_items SET position=? WHERE id=? AND queue_id=?", position, id, queueID); err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) handleAddPlaybackQueueItem(w http.ResponseWriter, r *http.Request) {
	session, ok := h.queueWriteSession(w, r, http.MethodPost)
	if !ok {
		return
	}
	expected, ok := queueExpectedRevision(w, r)
	if !ok {
		return
	}
	var input queueItemCreateRequest
	if !decodeQueueJSON(w, r, &input) {
		return
	}
	input.ItemID = strings.TrimSpace(input.ItemID)
	input.FileID = strings.TrimSpace(input.FileID)
	if input.ItemID == "" || len(input.ItemID) > 128 {
		writeAPIError(w, 422, "validation_error", "item_id must be a client-generated stable identifier of at most 128 characters.")
		return
	}
	if input.FileID == "" {
		writeAPIError(w, 422, "validation_error", "file_id is required.")
		return
	}
	requestedPosition := -1
	if input.Position != nil {
		requestedPosition = *input.Position
	}
	queueID := r.PathValue("queueId")
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeQueueError(w, err, "The queue item could not be added.")
		return
	}
	defer tx.Rollback()

	// Check queue ownership before looking up the idempotency receipt. A receipt
	// survives item removal, but must never disclose another owner's operation.
	var currentRevision int64
	if err := tx.QueryRowContext(r.Context(),
		"SELECT revision FROM playback_queues WHERE id=? AND owner_user_id=?",
		queueID, session.UserID,
	).Scan(&currentRevision); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeQueueError(w, errQueueNotFound, "The playback queue was not found.")
		} else {
			writeQueueError(w, err, "The playback queue could not be loaded.")
		}
		return
	}

	// The receipt is retained even after the queue occurrence is consumed or
	// removed. Retrying an accepted offline operation therefore cannot resurrect
	// the item or create a duplicate.
	var priorQueueID, priorFileID string
	var priorPosition int
	err = tx.QueryRowContext(r.Context(), `
		SELECT queue_id,audio_file_id,requested_position
		FROM playback_queue_item_mutations WHERE item_id=?
	`, input.ItemID).Scan(&priorQueueID, &priorFileID, &priorPosition)
	if err == nil {
		if priorQueueID != queueID || priorFileID != input.FileID || priorPosition != requestedPosition {
			writeAPIError(w, http.StatusConflict, "idempotency_key_reused", "item_id was already used for a different queue-add operation.")
			return
		}
		_ = tx.Rollback()
		queue, loadErr := h.loadPlaybackQueue(r.Context(), queueID, session.UserID)
		if loadErr != nil {
			writeQueueError(w, loadErr, "The queue could not be loaded after the repeated add.")
			return
		}
		setQueueETag(w, queue.Revision)
		item, loadErr := h.loadQueueItem(r.Context(), queueID, input.ItemID, session.UserID)
		if errors.Is(loadErr, sql.ErrNoRows) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if loadErr != nil {
			writeQueueError(w, loadErr, "The previously added queue item could not be loaded.")
			return
		}
		writeJSON(w, http.StatusOK, item)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		writeQueueError(w, err, "The queue-add operation could not be checked.")
		return
	}

	newRevision, err := queueRevisionTx(r.Context(), tx, queueID, session.UserID, expected)
	if err != nil {
		writeQueueError(w, err, "The queue changed before the item could be added.")
		return
	}
	if err := validateQueueFiles(r.Context(), tx, []string{input.FileID}, session.UserID); err != nil {
		writeQueueError(w, err, "The selected file is not available.")
		return
	}
	var count int
	if err := tx.QueryRowContext(r.Context(),
		"SELECT COUNT(*) FROM playback_queue_items WHERE queue_id=?", queueID).Scan(&count); err != nil {
		writeQueueError(w, err, "The queue could not be updated.")
		return
	}
	if count >= maxQueueItems {
		writeAPIError(w, 422, "queue_too_large", "A queue may contain at most 10000 items.")
		return
	}
	position := count
	if input.Position != nil {
		position = *input.Position
	}
	if position < 0 || position > count {
		writeAPIError(w, 422, "invalid_position", "position must be between zero and the current item count.")
		return
	}
	ids, err := readQueueItemIDs(r.Context(), tx, queueID)
	if err != nil {
		writeQueueError(w, err, "The queue could not be reordered.")
		return
	}
	var occupied int
	if err := tx.QueryRowContext(r.Context(),
		"SELECT EXISTS(SELECT 1 FROM playback_queue_items WHERE id=?)", input.ItemID).Scan(&occupied); err != nil {
		writeQueueError(w, err, "The queue-item identifier could not be checked.")
		return
	}
	if occupied != 0 {
		writeAPIError(w, http.StatusConflict, "item_id_conflict", "item_id already identifies a different queue occurrence.")
		return
	}
	if _, err := tx.ExecContext(r.Context(), `
		INSERT INTO playback_queue_item_mutations(item_id,owner_user_id,queue_id,audio_file_id,requested_position)
		VALUES(?,?,?,?,?)
	`, input.ItemID, session.UserID, queueID, input.FileID, requestedPosition); err != nil {
		writeQueueError(w, err, "The queue-add operation could not be recorded.")
		return
	}
	if len(ids) > 0 {
		if _, err := tx.ExecContext(r.Context(),
			"UPDATE playback_queue_items SET position=position+? WHERE queue_id=?", queuePositionStage, queueID); err != nil {
			writeQueueError(w, err, "The queue could not be reordered.")
			return
		}
	}
	for oldIndex, id := range ids {
		newPosition := oldIndex
		if oldIndex >= position {
			newPosition++
		}
		if _, err := tx.ExecContext(r.Context(),
			"UPDATE playback_queue_items SET position=? WHERE id=? AND queue_id=?", newPosition, id, queueID); err != nil {
			writeQueueError(w, err, "The queue could not be reordered.")
			return
		}
	}
	if _, err := tx.ExecContext(r.Context(), `
		INSERT INTO playback_queue_items(id,queue_id,audio_file_id,position) VALUES(?,?,?,?)
	`, input.ItemID, queueID, input.FileID, position); err != nil {
		writeQueueError(w, err, "The queue item could not be added.")
		return
	}
	if err := tx.Commit(); err != nil {
		writeQueueError(w, err, "The queue item could not be saved.")
		return
	}
	item, err := h.loadQueueItem(r.Context(), queueID, input.ItemID, session.UserID)
	if err != nil {
		writeQueueError(w, err, "The queue item could not be loaded.")
		return
	}
	setQueueETag(w, newRevision)
	writeJSON(w, http.StatusCreated, item)
}

func (h *Handler) loadQueueItem(ctx context.Context, queueID, itemID, userID string) (playbackQueueItemDTO, error) {
	row := h.db.QueryRowContext(ctx, queueItemSelect()+" AND qi.id=?", queueID, userID, userID, userID, itemID)
	return scanQueueItem(row)
}

func (h *Handler) handleReplacePlaybackQueueItems(w http.ResponseWriter, r *http.Request) {
	session, ok := h.queueWriteSession(w, r, http.MethodPut)
	if !ok {
		return
	}
	expected, ok := queueExpectedRevision(w, r)
	if !ok {
		return
	}
	var input queueItemsReplaceRequest
	if !decodeQueueJSON(w, r, &input) {
		return
	}
	if len(input.Items) > maxQueueItems {
		writeAPIError(w, 422, "queue_too_large", "A queue may contain at most 10000 items.")
		return
	}
	fileIDs, valid := queueFileIDs(input.Items)
	if !valid {
		writeAPIError(w, 422, "validation_error", "Every queue item must contain a file_id.")
		return
	}
	queueID := r.PathValue("queueId")
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeQueueError(w, err, "The queue could not be replaced.")
		return
	}
	defer tx.Rollback()
	newRevision, err := queueRevisionTx(r.Context(), tx, queueID, session.UserID, expected)
	if err != nil {
		writeQueueError(w, err, "The queue changed before it could be replaced.")
		return
	}
	if err := validateQueueFiles(r.Context(), tx, fileIDs, session.UserID); err != nil {
		writeQueueError(w, err, "One or more queue files are unavailable.")
		return
	}
	type existingItem struct{ fileID string }
	existing := make(map[string]existingItem)
	rows, err := tx.QueryContext(r.Context(),
		"SELECT id,audio_file_id FROM playback_queue_items WHERE queue_id=?", queueID)
	if err != nil {
		writeQueueError(w, err, "The current queue could not be read.")
		return
	}
	for rows.Next() {
		var id, fileID string
		if err := rows.Scan(&id, &fileID); err != nil {
			rows.Close()
			writeQueueError(w, err, "The current queue could not be read.")
			return
		}
		existing[id] = existingItem{fileID: fileID}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		writeQueueError(w, err, "The current queue could not be read.")
		return
	}
	rows.Close()
	kept := make(map[string]struct{}, len(input.Items))
	for i, item := range input.Items {
		input.Items[i].ItemID = strings.TrimSpace(item.ItemID)
		item.ItemID = input.Items[i].ItemID
		if item.ItemID == "" {
			writeAPIError(w, 422, "item_id_required", "New queue occurrences must be added with POST using a client-generated item_id. PUT only reorders or retains existing occurrences.")
			return
		}
		item.ItemID = strings.TrimSpace(item.ItemID)
		old, found := existing[item.ItemID]
		if !found || old.fileID != item.FileID {
			writeAPIError(w, 422, "invalid_item_id", "item_id must identify an existing occurrence of the same file in this queue.")
			return
		}
		if _, duplicate := kept[item.ItemID]; duplicate {
			writeAPIError(w, 422, "duplicate_item_id", "An item_id may appear only once. Duplicate files use separate queue-item IDs.")
			return
		}
		kept[item.ItemID] = struct{}{}
	}
	if len(existing) > 0 {
		if _, err := tx.ExecContext(r.Context(),
			"UPDATE playback_queue_items SET position=position+? WHERE queue_id=?", queuePositionStage, queueID); err != nil {
			writeQueueError(w, err, "The queue could not be reordered.")
			return
		}
	}
	for id := range existing {
		if _, keep := kept[id]; !keep {
			if _, err := tx.ExecContext(r.Context(),
				"DELETE FROM playback_queue_items WHERE id=? AND queue_id=?", id, queueID); err != nil {
				writeQueueError(w, err, "Removed queue items could not be deleted.")
				return
			}
		}
	}
	for position, item := range input.Items {
		if _, err := tx.ExecContext(r.Context(),
			"UPDATE playback_queue_items SET position=? WHERE id=? AND queue_id=?", position, item.ItemID, queueID); err != nil {
			writeQueueError(w, err, "The replacement queue order could not be saved.")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeQueueError(w, err, "The replacement queue could not be saved.")
		return
	}
	queue, err := h.loadPlaybackQueue(r.Context(), queueID, session.UserID)
	if err != nil {
		writeQueueError(w, err, "The updated queue could not be loaded.")
		return
	}
	setQueueETag(w, newRevision)
	writeJSON(w, 200, queue)
}

func (h *Handler) handlePlaybackQueueItem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		methodNotAllowed(w, http.MethodDelete)
		return
	}
	session, ok := h.queueWriteSession(w, r, http.MethodDelete)
	if !ok {
		return
	}
	expected, ok := queueExpectedRevision(w, r)
	if !ok {
		return
	}
	queueID, itemID := r.PathValue("queueId"), r.PathValue("itemId")
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeQueueError(w, err, "The queue item could not be removed.")
		return
	}
	defer tx.Rollback()

	// DELETE is idempotent. If the occurrence is already gone, acknowledge
	// the desired state before checking the caller's now-stale queue revision.
	var queueExists, itemExists int
	if err := tx.QueryRowContext(r.Context(), `
		SELECT EXISTS(SELECT 1 FROM playback_queues WHERE id=? AND owner_user_id=?),
		       EXISTS(SELECT 1 FROM playback_queue_items WHERE id=? AND queue_id=?)
	`, queueID, session.UserID, itemID, queueID).Scan(&queueExists, &itemExists); err != nil {
		writeQueueError(w, err, "The queue item could not be checked.")
		return
	}
	if queueExists == 0 {
		writeQueueError(w, errQueueNotFound, "The queue was not found.")
		return
	}
	if itemExists == 0 {
		tx.Rollback()
		w.WriteHeader(http.StatusNoContent)
		return
	}

	newRevision, err := queueRevisionTx(r.Context(), tx, queueID, session.UserID, expected)
	if err != nil {
		writeQueueError(w, err, "The queue changed before the item could be removed.")
		return
	}
	result, err := tx.ExecContext(r.Context(),
		"DELETE FROM playback_queue_items WHERE id=? AND queue_id=?", itemID, queueID)
	if err != nil {
		writeQueueError(w, err, "The queue item could not be removed.")
		return
	}
	affected, err := result.RowsAffected()
	if err != nil {
		writeQueueError(w, err, "The queue item could not be removed.")
		return
	}
	if affected == 0 {
		writeQueueError(w, errQueueConflict, "The queue item changed while it was being removed.")
		return
	}
	if err := tx.Commit(); err != nil {
		writeQueueError(w, err, "The queue item removal could not be saved.")
		return
	}
	setQueueETag(w, newRevision)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handleSaveCurrentQueue(w http.ResponseWriter, r *http.Request) {
	session, ok := h.queueWriteSession(w, r, http.MethodPost)
	if !ok {
		return
	}
	expected, ok := queueExpectedRevision(w, r)
	if !ok {
		return
	}
	var input queueSaveRequest
	if !decodeQueueJSON(w, r, &input) {
		return
	}
	input.QueueID = strings.TrimSpace(input.QueueID)
	name, valid := validateQueueName(input.Name)
	if input.QueueID == "" || !valid {
		writeAPIError(w, 422, "validation_error", "queue_id is required and a saved queue name must contain 1 to 200 characters.")
		return
	}

	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeQueueError(w, err, "The queue could not be saved.")
		return
	}
	defer tx.Rollback()

	var currentKind string
	var currentName sql.NullString
	if err := tx.QueryRowContext(r.Context(),
		"SELECT queue_kind,name FROM playback_queues WHERE id=? AND owner_user_id=?",
		input.QueueID, session.UserID,
	).Scan(&currentKind, &currentName); err != nil {
		writeQueueError(w, err, "The queue could not be loaded.")
		return
	}

	// Saving the same queue under the same name is a safe replay, including
	// after a lost response and after this device has activated another queue.
	if currentKind == "saved" && currentName.Valid && currentName.String == name {
		tx.Rollback()
		queue, loadErr := h.loadPlaybackQueue(r.Context(), input.QueueID, session.UserID)
		if loadErr != nil {
			writeQueueError(w, loadErr, "The saved queue could not be loaded.")
			return
		}
		setQueueETag(w, queue.Revision)
		writeJSON(w, http.StatusOK, queue)
		return
	}

	newRevision, err := queueRevisionTx(r.Context(), tx, input.QueueID, session.UserID, expected)
	if err != nil {
		writeQueueError(w, err, "The queue changed before it could be saved.")
		return
	}
	result, err := tx.ExecContext(r.Context(), `
		UPDATE playback_queues SET queue_kind='saved',name=?,updated_at=?
		WHERE id=? AND owner_user_id=?
	`, name, time.Now().UTC().Format(time.RFC3339Nano), input.QueueID, session.UserID)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeQueueError(w, errQueueNameUsed, "A saved queue with this name already exists.")
			return
		}
		writeQueueError(w, err, "The queue could not be saved.")
		return
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		writeQueueError(w, errQueueConflict, "The queue changed before it could be saved.")
		return
	}
	if err := tx.Commit(); err != nil {
		writeQueueError(w, err, "The queue save could not be committed.")
		return
	}
	queue, err := h.loadPlaybackQueue(r.Context(), input.QueueID, session.UserID)
	if err != nil {
		writeQueueError(w, err, "The saved queue could not be loaded.")
		return
	}
	setQueueETag(w, newRevision)
	writeJSON(w, http.StatusOK, queue)
}

func activateQueueTx(ctx context.Context, tx *sql.Tx, deviceID, userID, queueID string) error {
	var owned int
	if err := tx.QueryRowContext(ctx,
		"SELECT EXISTS(SELECT 1 FROM playback_queues WHERE id=? AND owner_user_id=?)",
		queueID, userID,
	).Scan(&owned); err != nil {
		return err
	}
	if owned != 1 {
		return errQueueNotFound
	}
	currentQueueID, err := (func() (string, error) {
		var current string
		err := tx.QueryRowContext(ctx,
			"SELECT queue_id FROM device_active_queues WHERE client_device_id=?",
			deviceID,
		).Scan(&current)
		return current, err
	})()
	if err == nil && currentQueueID == queueID {
		return ensureDeviceQueueStateTx(ctx, tx, deviceID, queueID)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err := ensureDeviceQueueStateTx(ctx, tx, deviceID, queueID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		"INSERT INTO device_active_queues(client_device_id,queue_id,updated_at) VALUES(?,?,?) "+
			"ON CONFLICT(client_device_id) DO UPDATE SET queue_id=excluded.queue_id,updated_at=excluded.updated_at",
		deviceID, queueID, time.Now().UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (h *Handler) handleActivatePlaybackQueue(w http.ResponseWriter, r *http.Request) {
	session, ok := h.queueWriteSession(w, r, http.MethodPut)
	if !ok {
		return
	}
	var input queueActivateRequest
	if !decodeQueueJSON(w, r, &input) {
		return
	}
	input.QueueID = strings.TrimSpace(input.QueueID)
	if input.QueueID == "" {
		writeAPIError(w, 422, "validation_error", "queue_id is required.")
		return
	}
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeQueueError(w, err, "The queue could not be activated.")
		return
	}
	defer tx.Rollback()
	if err := activateQueueTx(r.Context(), tx, session.DeviceID.String, session.UserID, input.QueueID); err != nil {
		writeQueueError(w, err, "The queue could not be activated.")
		return
	}
	if err := tx.Commit(); err != nil {
		writeQueueError(w, err, "The queue activation could not be saved.")
		return
	}
	state, err := h.loadPlaybackState(r.Context(), session.DeviceID.String, input.QueueID)
	if err != nil {
		writeQueueError(w, err, "Playback state could not be loaded.")
		return
	}
	queue, err := h.loadPlaybackQueue(r.Context(), state.QueueID, session.UserID)
	if err != nil {
		writeQueueError(w, err, "The active queue could not be loaded.")
		return
	}
	setQueueETag(w, queue.Revision)
	writeJSON(w, 200, currentQueueResponse{Queue: queue, PlaybackState: state})
}

func (h *Handler) handleUpdateDevicePlaybackState(w http.ResponseWriter, r *http.Request) {
	session, ok := h.queueWriteSession(w, r, http.MethodPut)
	if !ok {
		return
	}
	var input queueStateUpdateRequest
	if !decodeQueueJSON(w, r, &input) {
		return
	}
	if input.PositionMS < 0 || input.ExpectedRevision < 1 {
		writeAPIError(w, 422, "validation_error", "position_ms must be non-negative and expected_revision must be positive.")
		return
	}
	switch input.PlaybackStatus {
	case "playing", "paused", "stopped":
	default:
		writeAPIError(w, 422, "validation_error", "playback_status must be playing, paused, or stopped.")
		return
	}
	switch input.RepeatMode {
	case "off", "one", "all":
	default:
		writeAPIError(w, 422, "validation_error", "repeat_mode must be off, one, or all.")
		return
	}
	input.QueueID = strings.TrimSpace(input.QueueID)
	if input.QueueID == "" {
		writeAPIError(w, 422, "validation_error", "queue_id is required.")
		return
	}
	if _, err := h.loadPlaybackQueue(r.Context(), input.QueueID, session.UserID); err != nil {
		writeQueueError(w, err, "The target queue could not be loaded.")
		return
	}
	stateTx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeQueueError(w, err, "Playback state could not be initialized.")
		return
	}
	if err := ensureDeviceQueueStateTx(r.Context(), stateTx, session.DeviceID.String, input.QueueID); err != nil {
		stateTx.Rollback()
		writeQueueError(w, err, "Playback state could not be initialized.")
		return
	}
	if err := stateTx.Commit(); err != nil {
		writeQueueError(w, err, "Playback state could not be initialized.")
		return
	}
	queueID := input.QueueID
	state, err := h.loadPlaybackState(r.Context(), session.DeviceID.String, queueID)
	if err != nil {
		writeQueueError(w, err, "Playback state could not be loaded.")
		return
	}
	if state.Revision != input.ExpectedRevision {
		writeQueueError(w, errQueueConflict, "Playback state changed on this device.")
		return
	}
	if input.CurrentItemID != nil {
		var exists int
		if err := h.db.QueryRowContext(r.Context(),
			"SELECT EXISTS(SELECT 1 FROM playback_queue_items WHERE id=? AND queue_id=?)",
			*input.CurrentItemID, state.QueueID,
		).Scan(&exists); err != nil {
			writeQueueError(w, err, "The current queue item could not be validated.")
			return
		}
		if exists != 1 {
			writeAPIError(w, 422, "invalid_current_item", "current_item_id must identify an item in the specified queue.")
			return
		}
	}
	result, err := h.db.ExecContext(r.Context(),
		"UPDATE device_playback_state SET current_item_id=?,position_ms=?,playback_status=?,shuffle_enabled=?,repeat_mode=?,revision=revision+1,updated_at=? "+
			"WHERE client_device_id=? AND queue_id=? AND revision=?",
		input.CurrentItemID, input.PositionMS, input.PlaybackStatus, boolToInt(input.ShuffleEnabled),
		input.RepeatMode, time.Now().UTC().Format(time.RFC3339Nano),
		session.DeviceID.String, queueID, input.ExpectedRevision,
	)
	if err != nil {
		writeQueueError(w, err, "Playback state could not be updated.")
		return
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		writeQueueError(w, errQueueConflict, "Playback state changed on this device.")
		return
	}
	state, err = h.loadPlaybackState(r.Context(), session.DeviceID.String, queueID)
	if err != nil {
		writeQueueError(w, err, "Updated playback state could not be loaded.")
		return
	}
	setQueueETag(w, state.Revision)
	writeJSON(w, 200, state)
}

// Consume removes a completed occurrence from the shared queue. Duplicate files
// remain independent because each occurrence has its own queue-item ID.
func (h *Handler) handleConsumePlaybackQueueItem(w http.ResponseWriter, r *http.Request) {
	session, ok := h.queueWriteSession(w, r, http.MethodPost)
	if !ok {
		return
	}
	expected, ok := queueExpectedRevision(w, r)
	if !ok {
		return
	}
	var input queueConsumeRequest
	if !decodeQueueJSON(w, r, &input) {
		return
	}
	input.QueueID = strings.TrimSpace(input.QueueID)
	input.ItemID = strings.TrimSpace(input.ItemID)
	input.NextItemID = strings.TrimSpace(input.NextItemID)
	if input.QueueID == "" || input.ItemID == "" {
		writeAPIError(w, 422, "validation_error", "queue_id and item_id are required.")
		return
	}
	if _, err := h.loadPlaybackQueue(r.Context(), input.QueueID, session.UserID); err != nil {
		writeQueueError(w, err, "The target queue could not be loaded.")
		return
	}
	stateTx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeQueueError(w, err, "Playback state could not be initialized.")
		return
	}
	if err := ensureDeviceQueueStateTx(r.Context(), stateTx, session.DeviceID.String, input.QueueID); err != nil {
		stateTx.Rollback()
		writeQueueError(w, err, "Playback state could not be initialized.")
		return
	}
	if err := stateTx.Commit(); err != nil {
		writeQueueError(w, err, "Playback state could not be initialized.")
		return
	}
	state, err := h.loadPlaybackState(r.Context(), session.DeviceID.String, input.QueueID)
	if err != nil {
		writeQueueError(w, err, "Playback state could not be loaded.")
		return
	}
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeQueueError(w, err, "The completed item could not be consumed.")
		return
	}
	defer tx.Rollback()
	// A consume retry may arrive after the queue changed or this device opened
	// another queue. Check the durable receipt before applying the old ETag.
	var receiptOwnerID, receiptQueueID, requestedNextItemID string
	receiptErr := tx.QueryRowContext(r.Context(),
		"SELECT owner_user_id,queue_id,requested_next_item_id FROM playback_queue_item_consumptions WHERE item_id=?",
		input.ItemID,
	).Scan(&receiptOwnerID, &receiptQueueID, &requestedNextItemID)
	if receiptErr == nil {
		if receiptOwnerID != session.UserID || receiptQueueID != state.QueueID {
			writeAPIError(w, http.StatusConflict, "consume_id_reused", "This queue occurrence ID was already used by a different consume operation.")
			return
		}
		if requestedNextItemID != input.NextItemID {
			writeAPIError(w, http.StatusConflict, "consume_id_reused", "This queue occurrence was already consumed with a different next_item_id.")
			return
		}
		// The original transaction committed. Return the latest state for the
		// specified queue without switching this device's active queue.
		tx.Rollback()
		queue, loadErr := h.loadPlaybackQueue(r.Context(), state.QueueID, session.UserID)
		if loadErr != nil {
			writeQueueError(w, loadErr, "The consumed queue could not be loaded.")
			return
		}
		state, loadErr = h.loadPlaybackState(r.Context(), session.DeviceID.String, state.QueueID)
		if loadErr != nil {
			writeQueueError(w, loadErr, "The consumed playback state could not be loaded.")
			return
		}
		setQueueETag(w, queue.Revision)
		writeJSON(w, http.StatusOK, currentQueueResponse{Queue: queue, PlaybackState: state})
		return
	}
	if !errors.Is(receiptErr, sql.ErrNoRows) {
		writeQueueError(w, receiptErr, "The consume receipt could not be checked.")
		return
	}
	_, err = queueRevisionTx(r.Context(), tx, state.QueueID, session.UserID, expected)
	if err != nil {
		writeQueueError(w, err, "The queue changed before the completed item could be removed.")
		return
	}
	ids, err := readQueueItemIDs(r.Context(), tx, state.QueueID)
	if err != nil {
		writeQueueError(w, err, "The queue could not be read.")
		return
	}
	index := -1
	for i, id := range ids {
		if id == input.ItemID {
			index = i
			break
		}
	}
	if index < 0 {
		writeQueueError(w, errQueueNotFound, "The queue item is no longer present.")
		return
	}
	if state.ShuffleEnabled && input.NextItemID == "" && len(ids) > 1 {
		writeAPIError(w, 422, "next_item_required", "When shuffle is enabled and another occurrence remains, next_item_id must identify the next occurrence selected by this device.")
		return
	}
	nextItemID := ""
	if input.NextItemID != "" {
		found := false
		for _, id := range ids {
			if id == input.NextItemID && id != input.ItemID {
				found = true
				break
			}
		}
		if !found {
			writeAPIError(w, 422, "invalid_next_item", "next_item_id must identify another occurrence that is still in the specified queue.")
			return
		}
		nextItemID = input.NextItemID
	} else if index+1 < len(ids) {
		nextItemID = ids[index+1]
	}
	if _, err := tx.ExecContext(r.Context(),
		"INSERT INTO playback_queue_item_consumptions(item_id,owner_user_id,queue_id,requested_next_item_id) VALUES(?,?,?,?)",
		input.ItemID, session.UserID, state.QueueID, input.NextItemID,
	); err != nil {
		writeQueueError(w, err, "The consume receipt could not be saved.")
		return
	}
	if _, err := tx.ExecContext(r.Context(),
		"DELETE FROM playback_queue_items WHERE id=? AND queue_id=?", input.ItemID, state.QueueID,
	); err != nil {
		writeQueueError(w, err, "The completed item could not be removed.")
		return
	}
	remaining, err := readQueueItemIDs(r.Context(), tx, state.QueueID)
	if err != nil {
		writeQueueError(w, err, "The queue could not be reordered.")
		return
	}
	if err := stageQueuePositions(r.Context(), tx, state.QueueID, remaining); err != nil {
		writeQueueError(w, err, "The queue could not be reordered.")
		return
	}
	var nextValue any
	if nextItemID != "" {
		nextValue = nextItemID
	}
	status := state.PlaybackStatus
	if nextItemID == "" {
		status = "paused"
	}
	if _, err := tx.ExecContext(r.Context(),
		"UPDATE device_playback_state SET current_item_id=?,position_ms=0,playback_status=?,revision=revision+1,updated_at=? "+
			"WHERE client_device_id=? AND queue_id=? AND current_item_id=?",
		nextValue, status, time.Now().UTC().Format(time.RFC3339Nano),
		session.DeviceID.String, state.QueueID, input.ItemID,
	); err != nil {
		writeQueueError(w, err, "Playback cursor could not be advanced.")
		return
	}
	if err := tx.Commit(); err != nil {
		writeQueueError(w, err, "The completed item could not be saved.")
		return
	}
	queue, err := h.loadPlaybackQueue(r.Context(), state.QueueID, session.UserID)
	if err != nil {
		writeQueueError(w, err, "The updated queue could not be loaded.")
		return
	}
	state, err = h.loadPlaybackState(r.Context(), session.DeviceID.String, state.QueueID)
	if err != nil {
		writeQueueError(w, err, "Updated playback state could not be loaded.")
		return
	}
	setQueueETag(w, queue.Revision)
	writeJSON(w, 200, currentQueueResponse{Queue: queue, PlaybackState: state})
}
