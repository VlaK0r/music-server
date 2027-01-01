package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type adminPageInfo struct {
	Limit   int   `json:"limit"`
	Offset  int   `json:"offset"`
	Total   int64 `json:"total"`
	HasMore bool  `json:"has_more"`
}

type scanRunResponse struct {
	ID           string                `json:"id"`
	RootID       string                `json:"root_id"`
	Status       string                `json:"status"`
	StartedAt    *time.Time            `json:"started_at"`
	FinishedAt   *time.Time            `json:"finished_at"`
	FilesSeen    int64                 `json:"files_seen"`
	FilesAdded   int64                 `json:"files_added"`
	FilesUpdated int64                 `json:"files_updated"`
	FilesSkipped int64                 `json:"files_skipped"`
	FilesMissing int64                 `json:"files_missing"`
	ErrorsCount  int64                 `json:"errors_count"`
	LastError    *string               `json:"last_error"`
	LiveProgress *scanProgressResponse `json:"live_progress"`
}

type scanRunPageResponse struct {
	Items []scanRunResponse `json:"items"`
	Page  adminPageInfo     `json:"page"`
}

type scanStartRequest struct {
	RootID  string `json:"root_id"`
	Force   bool   `json:"force"`
	Workers int    `json:"workers"`
}

type scanErrorResponse struct {
	ID           string  `json:"id"`
	RelativePath *string `json:"relative_path"`
	ErrorCode    string  `json:"error_code"`
	Message      string  `json:"message"`
}

type scanErrorPageResponse struct {
	Items []scanErrorResponse `json:"items"`
	Page  adminPageInfo       `json:"page"`
}

func (h *Handler) handleAdminLibraryScans(w http.ResponseWriter, r *http.Request) {
	libraryID := r.PathValue("libraryId")
	if r.Method == http.MethodPost {
		if _, ok := h.requireOwnerMutation(w, r); !ok {
			return
		}
	} else if _, ok := h.requireOwner(w, r); !ok {
		return
	}
	if !h.adminLibraryExists(w, r, libraryID) {
		return
	}

	switch r.Method {
	case http.MethodGet:
		limit, offset, ok := parseAdminPagination(w, r)
		if !ok {
			return
		}
		var total int64
		if err := h.db.QueryRowContext(r.Context(),
			"SELECT COUNT(*) FROM scan_runs run JOIN library_roots root ON root.id=run.library_root_id WHERE root.library_id=?",
			libraryID).Scan(&total); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "Scan history could not be loaded.")
			return
		}
		rows, err := h.db.QueryContext(r.Context(),
			"SELECT run.id FROM scan_runs run JOIN library_roots root ON root.id=run.library_root_id WHERE root.library_id=? ORDER BY COALESCE(run.started_at,'') DESC,run.id DESC LIMIT ? OFFSET ?",
			libraryID, limit, offset)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "Scan history could not be loaded.")
			return
		}
		defer rows.Close()
		result := scanRunPageResponse{
			Items: make([]scanRunResponse, 0),
			Page:  makeAdminPageInfo(limit, offset, total),
		}
		for rows.Next() {
			var scanID string
			if err := rows.Scan(&scanID); err != nil {
				writeAPIError(w, http.StatusInternalServerError, "internal_error", "Scan history could not be loaded.")
				return
			}
			run, err := h.loadAdminScan(r, scanID)
			if err != nil {
				writeAPIError(w, http.StatusInternalServerError, "internal_error", "Scan history could not be loaded.")
				return
			}
			result.Items = append(result.Items, run)
		}
		if err := rows.Err(); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "Scan history could not be loaded.")
			return
		}
		writeJSON(w, http.StatusOK, result)
	case http.MethodPost:
		var input scanStartRequest
		if !decodeAPIJSON(w, r, 8<<10, &input) {
			return
		}
		if input.RootID == "" || input.Workers < 0 || input.Workers > 8 {
			writeAPIError(w, http.StatusUnprocessableEntity, "validation_error", "A valid root_id and workers value between 0 and 8 are required.")
			return
		}
		scanID, err := h.scanManager.start(libraryID, input.RootID, input.Force, input.Workers)
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "library_root_not_found", "The enabled library root was not found in this library.")
			return
		}
		if errors.Is(err, errScanAlreadyActive) {
			writeAPIError(w, http.StatusConflict, "scan_active", "A scan is already queued or running for this library root.")
			return
		}
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "scan_start_failed", "The library scan could not be started.")
			return
		}
		run, err := h.loadAdminScan(r, scanID)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "scan_start_failed", "The scan was queued but its status could not be loaded.")
			return
		}
		writeJSON(w, http.StatusAccepted, run)
	default:
		methodNotAllowed(w, http.MethodGet+" or "+http.MethodPost)
	}
}

func (h *Handler) handleAdminScan(w http.ResponseWriter, r *http.Request) {
	scanID := r.PathValue("scanId")
	if r.Method == http.MethodDelete {
		if _, ok := h.requireOwnerMutation(w, r); !ok {
			return
		}
	} else if _, ok := h.requireOwner(w, r); !ok {
		return
	}

	switch r.Method {
	case http.MethodGet:
		run, err := h.loadAdminScan(r, scanID)
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "not_found", "The scan was not found.")
			return
		}
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "The scan status could not be loaded.")
			return
		}
		writeJSON(w, http.StatusOK, run)
	case http.MethodDelete:
		err := h.scanManager.cancelScan(scanID)
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "not_found", "The scan was not found.")
			return
		}
		if errors.Is(err, errScanWorkerMissing) {
			writeAPIError(w, http.StatusConflict, "scan_worker_unavailable", "This scan is not running in the current server process and cannot be cancelled through this endpoint.")
			return
		}
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "scan_cancel_failed", "The scan cancellation could not be requested.")
			return
		}
		run, err := h.loadAdminScan(r, scanID)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "scan_cancel_failed", "The cancellation was requested but the scan status could not be loaded.")
			return
		}
		writeJSON(w, http.StatusAccepted, run)
	default:
		methodNotAllowed(w, http.MethodGet+" or "+http.MethodDelete)
	}
}

func (h *Handler) handleAdminScanErrors(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	if _, ok := h.requireOwner(w, r); !ok {
		return
	}
	scanID := r.PathValue("scanId")
	var exists int
	if err := h.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM scan_runs WHERE id=?)", scanID).Scan(&exists); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The scan could not be checked.")
		return
	}
	if exists != 1 {
		writeAPIError(w, http.StatusNotFound, "not_found", "The scan was not found.")
		return
	}
	var configuredRoot string
	if err := h.db.QueryRowContext(r.Context(),
		"SELECT root.configured_path FROM scan_runs run JOIN library_roots root ON root.id=run.library_root_id WHERE run.id=?",
		scanID).Scan(&configuredRoot); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The scan library root could not be loaded.")
		return
	}
	limit, offset, ok := parseAdminPagination(w, r)
	if !ok {
		return
	}
	var total int64
	if err := h.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM scan_errors WHERE scan_run_id=?", scanID).Scan(&total); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Scan errors could not be loaded.")
		return
	}
	rows, err := h.db.QueryContext(r.Context(),
		"SELECT id,relative_path,error_code,message FROM scan_errors WHERE scan_run_id=? ORDER BY rowid LIMIT ? OFFSET ?",
		scanID, limit, offset)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Scan errors could not be loaded.")
		return
	}
	defer rows.Close()
	result := scanErrorPageResponse{
		Items: make([]scanErrorResponse, 0),
		Page:  makeAdminPageInfo(limit, offset, total),
	}
	for rows.Next() {
		var item scanErrorResponse
		var relativePath sql.NullString
		if err := rows.Scan(&item.ID, &relativePath, &item.ErrorCode, &item.Message); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "Scan errors could not be loaded.")
			return
		}
		if relativePath.Valid {
			value := relativePath.String
			item.RelativePath = &value
		}
		item.Message = sanitizeLibraryRootPath(item.Message, configuredRoot)
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Scan errors could not be loaded.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) handleAdminScanEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	if _, ok := h.requireOwner(w, r); !ok {
		return
	}
	scanID := r.PathValue("scanId")
	run, err := h.loadAdminScan(r, scanID)
	if errors.Is(err, sql.ErrNoRows) {
		writeAPIError(w, http.StatusNotFound, "not_found", "The scan was not found.")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The scan could not be loaded.")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeAPIError(w, http.StatusInternalServerError, "stream_unsupported", "This server does not support streaming responses.")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")

	if run.Status != "queued" && run.Status != "running" {
		eventName := "scan.completed"
		if run.Status == "failed" {
			eventName = "scan.failed"
		} else if run.Status == "cancelled" {
			eventName = "scan.cancelled"
		}
		writeSSEEvent(w, eventName, run)
		flusher.Flush()
		return
	}
	events, unsubscribe, subscribed := h.scanManager.subscribe(scanID)
	if !subscribed {
		latest, latestErr := h.loadAdminScan(r, scanID)
		if latestErr != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "The scan status could not be refreshed.")
			return
		}
		if latest.Status == "completed" || latest.Status == "failed" || latest.Status == "cancelled" {
			eventName := "scan.completed"
			if latest.Status == "failed" {
				eventName = "scan.failed"
			} else if latest.Status == "cancelled" {
				eventName = "scan.cancelled"
			}
			writeSSEEvent(w, eventName, latest)
			flusher.Flush()
			return
		}
		writeAPIError(w, http.StatusConflict, "scan_worker_unavailable", "The scan is marked active in the database but is not managed by the current server process.")
		return
	}
	defer unsubscribe()
	flusher.Flush()
	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case event, open := <-events:
			if !open {
				return
			}
			if !writeSSEEvent(w, event.Name, event.Data) {
				return
			}
			flusher.Flush()
		case <-keepAlive.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (h *Handler) loadAdminScan(r *http.Request, scanID string) (scanRunResponse, error) {
	var run scanRunResponse
	var startedAt, finishedAt, lastError sql.NullString
	var configuredRoot string
	err := h.db.QueryRowContext(r.Context(),
		"SELECT run.id,run.library_root_id,run.status,run.started_at,run.finished_at,run.files_seen,run.files_added,run.files_updated,run.files_skipped,run.files_missing,run.errors_count,run.last_error,root.configured_path FROM scan_runs run JOIN library_roots root ON root.id=run.library_root_id WHERE run.id=?",
		scanID).Scan(
		&run.ID, &run.RootID, &run.Status, &startedAt, &finishedAt,
		&run.FilesSeen, &run.FilesAdded, &run.FilesUpdated, &run.FilesSkipped,
		&run.FilesMissing, &run.ErrorsCount, &lastError, &configuredRoot,
	)
	if err != nil {
		return run, err
	}
	if startedAt.Valid {
		value, parseErr := time.Parse(time.RFC3339Nano, startedAt.String)
		if parseErr == nil {
			run.StartedAt = &value
		}
	}
	if finishedAt.Valid {
		value, parseErr := time.Parse(time.RFC3339Nano, finishedAt.String)
		if parseErr == nil {
			run.FinishedAt = &value
		}
	}
	if lastError.Valid {
		value := sanitizeLibraryRootPath(lastError.String, configuredRoot)
		run.LastError = &value
	}
	run.LiveProgress = h.scanManager.progress(scanID)
	return run, nil
}

func parseAdminPagination(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	limit := 50
	offset := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 200 {
			writeAPIError(w, http.StatusBadRequest, "invalid_pagination", "limit must be between 1 and 200.")
			return 0, 0, false
		}
		limit = value
	}
	if raw := r.URL.Query().Get("offset"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid_pagination", "offset must be zero or greater.")
			return 0, 0, false
		}
		offset = value
	}
	return limit, offset, true
}

func makeAdminPageInfo(limit, offset int, total int64) adminPageInfo {
	return adminPageInfo{
		Limit: limit, Offset: offset, Total: total,
		HasMore: int64(offset+limit) < total,
	}
}

func writeSSEEvent(w http.ResponseWriter, name string, payload any) bool {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, encoded); err != nil {
		return false
	}
	return true
}

func sanitizeLibraryRootPath(message, configuredRoot string) string {
	if configuredRoot == "" {
		return message
	}
	message = strings.ReplaceAll(message, configuredRoot, "[library-root]")
	slashPath := filepath.ToSlash(configuredRoot)
	if slashPath != configuredRoot {
		message = strings.ReplaceAll(message, slashPath, "[library-root]")
	}
	return message
}
