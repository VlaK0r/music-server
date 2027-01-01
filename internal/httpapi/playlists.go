package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/VlaK0r/music-server/internal/database"
)

const (
	maxPlaylistItems = 10000
	maxPlaylistBody  = 2 << 20
)

type playlistDTO struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	ItemCount   int     `json:"item_count"`
}
type playlistItemDTO struct {
	ID       string      `json:"id"`
	Position int         `json:"position"`
	File     catalogFile `json:"file"`
	AddedAt  string      `json:"added_at"`
}
type playlistDetailDTO struct {
	playlistDTO
	Items []playlistItemDTO `json:"items"`
}
type playlistCreateRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}
type playlistUpdateRequest struct {
	Name        json.RawMessage `json:"name"`
	Description json.RawMessage `json:"description"`
}
type playlistItemCreateRequest struct {
	FileID   string `json:"file_id"`
	Position *int   `json:"position"`
}
type playlistItemsReplaceRequest struct {
	Items []struct {
		FileID string `json:"file_id"`
	} `json:"items"`
}

func decodePlaylistJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxPlaylistBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "The request body is not valid JSON.")
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "The request body must contain exactly one JSON value.")
		return false
	}
	return true
}
func (h *Handler) playlistReadSession(w http.ResponseWriter, r *http.Request) (authenticatedSession, bool) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return authenticatedSession{}, false
	}
	return h.authenticateRequest(w, r)
}
func (h *Handler) playlistWriteSession(w http.ResponseWriter, r *http.Request, method string) (authenticatedSession, bool) {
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
	return session, true
}
func validatePlaylistName(value string) (string, bool) {
	value = strings.TrimSpace(value)
	return value, value != "" && utf8.RuneCountInString(value) <= 200
}
func validatePlaylistDescription(value *string) bool {
	return value == nil || utf8.RuneCountInString(*value) <= 2000
}

func (h *Handler) loadPlaylist(r *http.Request, playlistID, userID string) (playlistDTO, error) {
	var item playlistDTO
	var description sql.NullString
	err := h.db.QueryRowContext(r.Context(), `
		SELECT p.id,p.name,p.description,
		       (SELECT COUNT(*) FROM playlist_items pi
		        JOIN audio_files af ON af.id=pi.audio_file_id
		        JOIN library_roots lr ON lr.id=af.library_root_id
		        JOIN libraries l ON l.id=lr.library_id
		        WHERE pi.playlist_id=p.id AND
		        (l.owner_user_id=? OR EXISTS (
		          SELECT 1 FROM library_access la
		          WHERE la.library_id=l.id AND la.user_id=?
		        )))
		FROM playlists p WHERE p.id=? AND p.owner_user_id=?
	`, userID, userID, playlistID, userID).Scan(&item.ID, &item.Name, &description, &item.ItemCount)
	if err != nil {
		return item, err
	}
	item.Description = catalogPtrString(description)
	return item, nil
}

func playlistItemSelect() string {
	return `
		SELECT pi.id,pi.position,pi.added_at,
		       af.id,af.file_name,af.file_size_bytes,af.container_format,af.audio_codec,
		       af.duration_ms,af.bitrate_bps,af.sample_rate_hz,af.channels,af.bits_per_sample,
		       af.recording_id,af.release_track_id,af.scan_status
		FROM playlist_items pi
		JOIN playlists p ON p.id=pi.playlist_id
		JOIN audio_files af ON af.id=pi.audio_file_id
		JOIN library_roots lr ON lr.id=af.library_root_id
		JOIN libraries l ON l.id=lr.library_id
		WHERE pi.playlist_id=? AND p.owner_user_id=?
		  AND (l.owner_user_id=? OR EXISTS (
		    SELECT 1 FROM library_access la
		    WHERE la.library_id=l.id AND la.user_id=?
		  ))
	`
}
func scanPlaylistItem(row interface{ Scan(...any) error }) (playlistItemDTO, error) {
	var item playlistItemDTO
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
func (h *Handler) loadPlaylistItems(r *http.Request, playlistID, userID string, limit, offset int) ([]playlistItemDTO, int64, error) {
	var total int64
	if err := h.db.QueryRowContext(r.Context(), `
		SELECT COUNT(*) FROM playlist_items pi
		JOIN playlists p ON p.id=pi.playlist_id
		JOIN audio_files af ON af.id=pi.audio_file_id
		JOIN library_roots lr ON lr.id=af.library_root_id
		JOIN libraries l ON l.id=lr.library_id
		WHERE pi.playlist_id=? AND p.owner_user_id=?
		  AND (l.owner_user_id=? OR EXISTS (
		    SELECT 1 FROM library_access la
		    WHERE la.library_id=l.id AND la.user_id=?
		  ))
	`, playlistID, userID, userID, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	query := playlistItemSelect() + " ORDER BY pi.position,pi.id"
	args := []any{playlistID, userID, userID, userID}
	if limit > 0 {
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	}
	rows, err := h.db.QueryContext(r.Context(), query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]playlistItemDTO, 0)
	for rows.Next() {
		item, scanErr := scanPlaylistItem(rows)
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

func (h *Handler) handlePlaylists(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleListPlaylists(w, r)
	case http.MethodPost:
		h.handleCreatePlaylist(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, statusResponse{Status: "method_not_allowed"})
	}
}
func (h *Handler) handleListPlaylists(w http.ResponseWriter, r *http.Request) {
	session, ok := h.playlistReadSession(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parseCatalogPage(w, r)
	if !ok {
		return
	}
	var total int64
	if err := h.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM playlists WHERE owner_user_id=?", session.UserID).Scan(&total); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlists could not be counted.")
		return
	}
	rows, err := h.db.QueryContext(r.Context(), `
		SELECT p.id,p.name,p.description,
		       (SELECT COUNT(*) FROM playlist_items pi
		        JOIN audio_files af ON af.id=pi.audio_file_id
		        JOIN library_roots lr ON lr.id=af.library_root_id
		        JOIN libraries l ON l.id=lr.library_id
		        WHERE pi.playlist_id=p.id AND
		        (l.owner_user_id=? OR EXISTS (
		          SELECT 1 FROM library_access la
		          WHERE la.library_id=l.id AND la.user_id=?
		        )))
		FROM playlists p WHERE p.owner_user_id=?
		ORDER BY p.name COLLATE NOCASE,p.id LIMIT ? OFFSET ?
	`, session.UserID, session.UserID, session.UserID, limit, offset)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlists could not be loaded.")
		return
	}
	defer rows.Close()
	items := make([]playlistDTO, 0)
	for rows.Next() {
		var item playlistDTO
		var description sql.NullString
		if err := rows.Scan(&item.ID, &item.Name, &description, &item.ItemCount); err != nil {
			writeAPIError(w, 500, "internal_error", "Playlists could not be loaded.")
			return
		}
		item.Description = catalogPtrString(description)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlists could not be loaded.")
		return
	}
	writeJSON(w, 200, catalogPage[playlistDTO]{Items: items, Page: catalogPageResult(limit, offset, total)})
}
func (h *Handler) handleCreatePlaylist(w http.ResponseWriter, r *http.Request) {
	session, ok := h.playlistWriteSession(w, r, http.MethodPost)
	if !ok {
		return
	}
	var input playlistCreateRequest
	if !decodePlaylistJSON(w, r, &input) {
		return
	}
	name, valid := validatePlaylistName(input.Name)
	if !valid || !validatePlaylistDescription(input.Description) {
		writeAPIError(w, 422, "validation_error", "Playlist name or description is invalid.")
		return
	}
	id, err := database.NewID()
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be created.")
		return
	}
	if _, err := h.db.ExecContext(r.Context(), "INSERT INTO playlists(id,owner_user_id,name,description) VALUES(?,?,?,?)", id, session.UserID, name, input.Description); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be created.")
		return
	}
	writeJSON(w, 201, playlistDTO{ID: id, Name: name, Description: input.Description, ItemCount: 0})
}

func (h *Handler) handlePlaylist(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleGetPlaylist(w, r)
	case http.MethodPatch:
		h.handleUpdatePlaylist(w, r)
	case http.MethodDelete:
		h.handleDeletePlaylist(w, r)
	default:
		w.Header().Set("Allow", "GET, PATCH, DELETE")
		writeJSON(w, 405, statusResponse{Status: "method_not_allowed"})
	}
}
func (h *Handler) handleGetPlaylist(w http.ResponseWriter, r *http.Request) {
	session, ok := h.playlistReadSession(w, r)
	if !ok {
		return
	}
	id := r.PathValue("playlistId")
	item, err := h.loadPlaylist(r, id, session.UserID)
	if errors.Is(err, sql.ErrNoRows) {
		writeAPIError(w, 404, "not_found", "Playlist was not found.")
		return
	}
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be loaded.")
		return
	}
	items, _, err := h.loadPlaylistItems(r, id, session.UserID, 0, 0)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist items could not be loaded.")
		return
	}
	writeJSON(w, 200, playlistDetailDTO{playlistDTO: item, Items: items})
}
func (h *Handler) handleUpdatePlaylist(w http.ResponseWriter, r *http.Request) {
	session, ok := h.playlistWriteSession(w, r, http.MethodPatch)
	if !ok {
		return
	}
	var input playlistUpdateRequest
	if !decodePlaylistJSON(w, r, &input) {
		return
	}
	if len(input.Name) == 0 && len(input.Description) == 0 {
		writeAPIError(w, 422, "validation_error", "At least one playlist field must be provided.")
		return
	}
	sets := make([]string, 0, 2)
	args := make([]any, 0, 4)
	if len(input.Name) > 0 {
		var raw any
		var name string
		if err := json.Unmarshal(input.Name, &name); err != nil {
			writeAPIError(w, 422, "validation_error", "Playlist name is invalid.")
			return
		}
		name, valid := validatePlaylistName(name)
		if !valid {
			writeAPIError(w, 422, "validation_error", "Playlist name is invalid.")
			return
		}
		raw = name
		sets = append(sets, "name=?")
		args = append(args, raw)
	}
	if len(input.Description) > 0 {
		var value any
		if strings.TrimSpace(string(input.Description)) != "null" {
			var description string
			if err := json.Unmarshal(input.Description, &description); err != nil || utf8.RuneCountInString(description) > 2000 {
				writeAPIError(w, 422, "validation_error", "Playlist description is invalid.")
				return
			}
			value = description
		}
		sets = append(sets, "description=?")
		args = append(args, value)
	}
	args = append(args, r.PathValue("playlistId"), session.UserID)
	result, err := h.db.ExecContext(r.Context(), "UPDATE playlists SET "+strings.Join(sets, ",")+" WHERE id=? AND owner_user_id=?", args...)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be updated.")
		return
	}
	affected, err := result.RowsAffected()
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be updated.")
		return
	}
	if affected == 0 {
		writeAPIError(w, 404, "not_found", "Playlist was not found.")
		return
	}
	item, err := h.loadPlaylist(r, r.PathValue("playlistId"), session.UserID)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Updated playlist could not be loaded.")
		return
	}
	writeJSON(w, 200, item)
}
func (h *Handler) handleDeletePlaylist(w http.ResponseWriter, r *http.Request) {
	session, ok := h.playlistWriteSession(w, r, http.MethodDelete)
	if !ok {
		return
	}
	result, err := h.db.ExecContext(r.Context(), "DELETE FROM playlists WHERE id=? AND owner_user_id=?", r.PathValue("playlistId"), session.UserID)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be deleted.")
		return
	}
	affected, err := result.RowsAffected()
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be deleted.")
		return
	}
	if affected == 0 {
		writeAPIError(w, 404, "not_found", "Playlist was not found.")
		return
	}
	w.WriteHeader(204)
}

func (h *Handler) handlePlaylistItems(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleListPlaylistItems(w, r)
	case http.MethodPost:
		h.handleAddPlaylistItem(w, r)
	case http.MethodPut:
		h.handleReplacePlaylistItems(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, PUT")
		writeJSON(w, 405, statusResponse{Status: "method_not_allowed"})
	}
}
func (h *Handler) handleListPlaylistItems(w http.ResponseWriter, r *http.Request) {
	session, ok := h.playlistReadSession(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parseCatalogPage(w, r)
	if !ok {
		return
	}
	playlistID := r.PathValue("playlistId")
	if _, err := h.loadPlaylist(r, playlistID, session.UserID); errors.Is(err, sql.ErrNoRows) {
		writeAPIError(w, 404, "not_found", "Playlist was not found.")
		return
	} else if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be loaded.")
		return
	}
	items, total, err := h.loadPlaylistItems(r, playlistID, session.UserID, limit, offset)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist items could not be loaded.")
		return
	}
	writeJSON(w, 200, catalogPage[playlistItemDTO]{Items: items, Page: catalogPageResult(limit, offset, total)})
}

func playlistFileExists(ctx context.Context, tx *sql.Tx, fileID, userID string) (bool, error) {
	var exists int
	err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM audio_files af
		  JOIN library_roots lr ON lr.id=af.library_root_id
		  JOIN libraries l ON l.id=lr.library_id
		  WHERE af.id=? AND af.scan_status='indexed'
		    AND (l.owner_user_id=? OR EXISTS (
		      SELECT 1 FROM library_access la
		      WHERE la.library_id=l.id AND la.user_id=?
		    )))
	`, fileID, userID, userID).Scan(&exists)
	return exists == 1, err
}
func validatePlaylistFiles(ctx context.Context, tx *sql.Tx, fileIDs []string, userID string) error {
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
		return errors.New("unavailable_files")
	}
	return nil
}
func stagePlaylistPositions(ctx context.Context, tx *sql.Tx, playlistID string) ([]string, int64, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,position FROM playlist_items WHERE playlist_id=? ORDER BY position,id", playlistID)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]string, 0)
	var maxPosition int64
	for rows.Next() {
		var id string
		var position int64
		if err := rows.Scan(&id, &position); err != nil {
			rows.Close()
			return nil, 0, err
		}
		ids = append(ids, id)
		if position > maxPosition {
			maxPosition = position
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, err
	}
	rows.Close()
	offset := maxPosition + int64(len(ids)) + 1
	if offset <= 0 || maxPosition > math.MaxInt64-offset {
		return nil, 0, errors.New("playlist positions exceed supported range")
	}
	if len(ids) > 0 {
		if _, err := tx.ExecContext(ctx, "UPDATE playlist_items SET position=position+? WHERE playlist_id=?", offset, playlistID); err != nil {
			return nil, 0, err
		}
	}
	return ids, maxPosition + offset, nil
}
func normalizePlaylistPositions(ctx context.Context, tx *sql.Tx, ids []string) error {
	for position, id := range ids {
		if _, err := tx.ExecContext(ctx, "UPDATE playlist_items SET position=? WHERE id=?", position, id); err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) handleAddPlaylistItem(w http.ResponseWriter, r *http.Request) {
	session, ok := h.playlistWriteSession(w, r, http.MethodPost)
	if !ok {
		return
	}
	var input playlistItemCreateRequest
	if !decodePlaylistJSON(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.FileID) == "" || (input.Position != nil && *input.Position < 0) {
		writeAPIError(w, 422, "validation_error", "Playlist file ID or position is invalid.")
		return
	}
	playlistID := r.PathValue("playlistId")
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist item could not be added.")
		return
	}
	defer func() { _ = tx.Rollback() }()
	var exists int
	if err := tx.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM playlists WHERE id=? AND owner_user_id=?)", playlistID, session.UserID).Scan(&exists); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be loaded.")
		return
	}
	if exists == 0 {
		writeAPIError(w, 404, "not_found", "Playlist was not found.")
		return
	}
	available, err := playlistFileExists(r.Context(), tx, input.FileID, session.UserID)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Audio file could not be checked.")
		return
	}
	if !available {
		writeAPIError(w, 404, "not_found", "Audio file was not found.")
		return
	}
	ids, highestStaged, err := stagePlaylistPositions(r.Context(), tx, playlistID)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist order could not be updated.")
		return
	}
	if len(ids) >= maxPlaylistItems {
		writeAPIError(w, 422, "validation_error", "A playlist cannot contain more than 10000 items.")
		return
	}
	position := len(ids)
	if input.Position != nil {
		position = *input.Position
	}
	if position > len(ids) {
		writeAPIError(w, 422, "validation_error", "Playlist position is outside the current item range.")
		return
	}
	itemID, err := database.NewID()
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist item could not be created.")
		return
	}
	addedAt := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(r.Context(), "INSERT INTO playlist_items(id,playlist_id,audio_file_id,position,added_at) VALUES(?,?,?,?,?)", itemID, playlistID, input.FileID, highestStaged+1, addedAt); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist item could not be created.")
		return
	}
	ids = append(ids, "")
	copy(ids[position+1:], ids[position:])
	ids[position] = itemID
	if err := normalizePlaylistPositions(r.Context(), tx, ids); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist order could not be saved.")
		return
	}
	if err := tx.Commit(); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist item could not be added.")
		return
	}
	items, _, err := h.loadPlaylistItems(r, playlistID, session.UserID, 1, position)
	if err != nil || len(items) != 1 {
		writeAPIError(w, 500, "internal_error", "Playlist item could not be loaded.")
		return
	}
	writeJSON(w, 201, items[0])
}

func (h *Handler) handleReplacePlaylistItems(w http.ResponseWriter, r *http.Request) {
	session, ok := h.playlistWriteSession(w, r, http.MethodPut)
	if !ok {
		return
	}
	var input playlistItemsReplaceRequest
	if !decodePlaylistJSON(w, r, &input) {
		return
	}
	if len(input.Items) > maxPlaylistItems {
		writeAPIError(w, 422, "validation_error", "A playlist cannot contain more than 10000 items.")
		return
	}
	fileIDs := make([]string, len(input.Items))
	for index, item := range input.Items {
		if strings.TrimSpace(item.FileID) == "" {
			writeAPIError(w, 422, "validation_error", "Every playlist item must contain a file ID.")
			return
		}
		fileIDs[index] = item.FileID
	}
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be replaced.")
		return
	}
	defer func() { _ = tx.Rollback() }()
	var exists int
	if err := tx.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM playlists WHERE id=? AND owner_user_id=?)", r.PathValue("playlistId"), session.UserID).Scan(&exists); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be loaded.")
		return
	}
	if exists == 0 {
		writeAPIError(w, 404, "not_found", "Playlist was not found.")
		return
	}
	if err := validatePlaylistFiles(r.Context(), tx, fileIDs, session.UserID); err != nil {
		if err.Error() == "unavailable_files" {
			writeAPIError(w, 404, "not_found", "One or more audio files were not found.")
		} else {
			writeAPIError(w, 500, "internal_error", "Audio files could not be checked.")
		}
		return
	}
	playlistID := r.PathValue("playlistId")
	if _, err := tx.ExecContext(r.Context(), "DELETE FROM playlist_items WHERE playlist_id=?", playlistID); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist items could not be replaced.")
		return
	}
	addedAt := time.Now().UTC().Format(time.RFC3339Nano)
	for position, fileID := range fileIDs {
		itemID, err := database.NewID()
		if err != nil {
			writeAPIError(w, 500, "internal_error", "Playlist items could not be created.")
			return
		}
		if _, err := tx.ExecContext(r.Context(), "INSERT INTO playlist_items(id,playlist_id,audio_file_id,position,added_at) VALUES(?,?,?,?,?)", itemID, playlistID, fileID, position, addedAt); err != nil {
			writeAPIError(w, 500, "internal_error", "Playlist items could not be created.")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be replaced.")
		return
	}
	items, _, err := h.loadPlaylistItems(r, playlistID, session.UserID, 0, 0)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Updated playlist items could not be loaded.")
		return
	}
	writeJSON(w, 200, struct {
		Items []playlistItemDTO `json:"items"`
	}{Items: items})
}

func (h *Handler) handleRemovePlaylistItem(w http.ResponseWriter, r *http.Request) {
	session, ok := h.playlistWriteSession(w, r, http.MethodDelete)
	if !ok {
		return
	}
	playlistID, itemID := r.PathValue("playlistId"), r.PathValue("itemId")
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist item could not be removed.")
		return
	}
	defer func() { _ = tx.Rollback() }()
	var exists int
	if err := tx.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM playlists WHERE id=? AND owner_user_id=?)", playlistID, session.UserID).Scan(&exists); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist could not be loaded.")
		return
	}
	if exists == 0 {
		writeAPIError(w, 404, "not_found", "Playlist was not found.")
		return
	}
	var position int
	err = tx.QueryRowContext(r.Context(), "SELECT position FROM playlist_items WHERE id=? AND playlist_id=?", itemID, playlistID).Scan(&position)
	if errors.Is(err, sql.ErrNoRows) {
		writeAPIError(w, 404, "not_found", "Playlist item was not found.")
		return
	}
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist item could not be loaded.")
		return
	}
	if _, err := tx.ExecContext(r.Context(), "DELETE FROM playlist_items WHERE id=? AND playlist_id=?", itemID, playlistID); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist item could not be removed.")
		return
	}
	rows, err := tx.QueryContext(r.Context(), "SELECT id FROM playlist_items WHERE playlist_id=? ORDER BY position,id", playlistID)
	if err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist order could not be loaded.")
		return
	}
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			writeAPIError(w, 500, "internal_error", "Playlist order could not be loaded.")
			return
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		writeAPIError(w, 500, "internal_error", "Playlist order could not be loaded.")
		return
	}
	rows.Close()
	if err := normalizePlaylistPositions(r.Context(), tx, ids); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist order could not be saved.")
		return
	}
	if err := tx.Commit(); err != nil {
		writeAPIError(w, 500, "internal_error", "Playlist item could not be removed.")
		return
	}
	w.WriteHeader(204)
}
