package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/VlaK0r/music-server/internal/database"
)

type adminOverviewResponse struct {
	Server        serverInfoResponse     `json:"server"`
	UptimeSeconds int64                  `json:"uptime_seconds"`
	Database      adminOverviewDatabase  `json:"database"`
	Libraries     adminOverviewLibraries `json:"libraries"`
	ActiveScans   int64                  `json:"active_scans"`
}

type adminOverviewDatabase struct {
	Ready         bool `json:"ready"`
	SchemaVersion int  `json:"schema_version"`
}

type adminOverviewLibraries struct {
	Count        int64 `json:"count"`
	IndexedFiles int64 `json:"indexed_files"`
}

type adminLibrary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	RootCount int    `json:"root_count"`
}

type adminLibraryList struct {
	Items []adminLibrary `json:"items"`
}

type libraryRootResponse struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	IsEnabled   bool   `json:"is_enabled"`
}

type libraryRootList struct {
	Items []libraryRootResponse `json:"items"`
}

type createLibraryRootRequest struct {
	Path        string `json:"path"`
	DisplayName string `json:"display_name"`
}

type updateLibraryRootRequest struct {
	DisplayName *string `json:"display_name"`
	IsEnabled   *bool   `json:"is_enabled"`
}

type migrationStatusResponse struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	Applied bool   `json:"applied"`
}

type databaseStatusResponse struct {
	SchemaVersion           int                       `json:"schema_version"`
	Migrations              []migrationStatusResponse `json:"migrations"`
	IntegrityCheckAvailable bool                      `json:"integrity_check_available"`
	LastIntegrityCheckAt    *time.Time                `json:"last_integrity_check_at"`
}

type databaseCheckResponse struct {
	Status    string    `json:"status"`
	CheckedAt time.Time `json:"checked_at"`
	Messages  []string  `json:"messages"`
}

func (h *Handler) requireOwner(w http.ResponseWriter, r *http.Request) (authenticatedSession, bool) {
	session, ok := h.authenticateRequest(w, r)
	if !ok {
		return authenticatedSession{}, false
	}
	if session.Role != "owner" {
		writeAPIError(w, http.StatusForbidden, "forbidden", "Owner permission is required for this operation.")
		return authenticatedSession{}, false
	}
	return session, true
}

func (h *Handler) requireOwnerMutation(w http.ResponseWriter, r *http.Request) (authenticatedSession, bool) {
	session, ok := h.requireOwner(w, r)
	if !ok {
		return authenticatedSession{}, false
	}
	if !h.verifyCSRF(w, r, session) {
		return authenticatedSession{}, false
	}
	return session, true
}

func (h *Handler) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	if _, ok := h.requireOwner(w, r); !ok {
		return
	}
	if err := h.db.PingContext(r.Context()); err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, "database_unavailable", "The database is not ready.")
		return
	}
	migrations, err := database.Status(r.Context(), h.db)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "database_status_failed", "Database migration status could not be read.")
		return
	}
	schemaVersion := 0
	for _, migration := range migrations {
		if migration.Applied && migration.Version > schemaVersion {
			schemaVersion = migration.Version
		}
	}
	var libraryCount, indexedFiles, activeScans int64
	if err := h.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM libraries").Scan(&libraryCount); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Library statistics could not be read.")
		return
	}
	if err := h.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM audio_files WHERE scan_status='indexed'").Scan(&indexedFiles); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Catalogue statistics could not be read.")
		return
	}
	if err := h.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM scan_runs WHERE status IN ('queued','running')").Scan(&activeScans); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Scan statistics could not be read.")
		return
	}
	writeJSON(w, http.StatusOK, adminOverviewResponse{
		Server: serverInfoResponse{
			ServerID: h.serverID, ApplicationVersion: h.version, APIVersion: "v1",
			Capabilities: []string{"auth.sessions", "devices.sessions", "admin.library_scans", "admin.database_integrity_check"},
		},
		UptimeSeconds: int64(time.Since(h.startedAt).Seconds()),
		Database:      adminOverviewDatabase{Ready: true, SchemaVersion: schemaVersion},
		Libraries:     adminOverviewLibraries{Count: libraryCount, IndexedFiles: indexedFiles},
		ActiveScans:   activeScans,
	})
}

func (h *Handler) handleAdminLibraries(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireOwner(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	rows, err := h.db.QueryContext(r.Context(), "SELECT l.id,l.name,COUNT(root.id) FROM libraries l LEFT JOIN library_roots root ON root.library_id=l.id GROUP BY l.id,l.name ORDER BY l.name COLLATE NOCASE,l.id")
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Libraries could not be loaded.")
		return
	}
	defer rows.Close()
	result := adminLibraryList{Items: make([]adminLibrary, 0)}
	for rows.Next() {
		var item adminLibrary
		if err := rows.Scan(&item.ID, &item.Name, &item.RootCount); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "Libraries could not be loaded.")
			return
		}
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Libraries could not be loaded.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) handleAdminLibraryRoots(w http.ResponseWriter, r *http.Request) {
	libraryID := r.PathValue("libraryId")
	if r.Method == http.MethodPost {
		if _, ok := h.requireOwnerMutation(w, r); !ok {
			return
		}
	} else if _, ok := h.requireOwner(w, r); !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		if !h.adminLibraryExists(w, r, libraryID) {
			return
		}
		rows, err := h.db.QueryContext(r.Context(), "SELECT id,display_name,is_enabled FROM library_roots WHERE library_id=? ORDER BY display_name COLLATE NOCASE,id", libraryID)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "Library roots could not be loaded.")
			return
		}
		defer rows.Close()
		result := libraryRootList{Items: make([]libraryRootResponse, 0)}
		for rows.Next() {
			var item libraryRootResponse
			var enabled int
			if err := rows.Scan(&item.ID, &item.DisplayName, &enabled); err != nil {
				writeAPIError(w, http.StatusInternalServerError, "internal_error", "Library roots could not be loaded.")
				return
			}
			item.IsEnabled = enabled == 1
			result.Items = append(result.Items, item)
		}
		if err := rows.Err(); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "Library roots could not be loaded.")
			return
		}
		writeJSON(w, http.StatusOK, result)
	case http.MethodPost:
		if !h.adminLibraryExists(w, r, libraryID) {
			return
		}
		var input createLibraryRootRequest
		if !decodeAPIJSON(w, r, 16<<10, &input) {
			return
		}
		input.Path = filepath.Clean(strings.TrimSpace(input.Path))
		input.DisplayName = strings.TrimSpace(input.DisplayName)
		if !filepath.IsAbs(input.Path) || input.DisplayName == "" || len(input.DisplayName) > 120 {
			writeAPIError(w, http.StatusUnprocessableEntity, "validation_error", "A valid absolute root path and display name are required.")
			return
		}
		info, err := os.Lstat(input.Path)
		if err != nil {
			writeAPIError(w, http.StatusUnprocessableEntity, "invalid_library_root", "The root path cannot be accessed.")
			return
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			writeAPIError(w, http.StatusUnprocessableEntity, "invalid_library_root", "The root must be an existing directory and must not be a symbolic link.")
			return
		}
		id, err := database.NewID()
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "A library root could not be created.")
			return
		}
		_, err = h.db.ExecContext(r.Context(), "INSERT INTO library_roots(id,library_id,configured_path,display_name) VALUES(?,?,?,?)", id, libraryID, input.Path, input.DisplayName)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed") {
				writeAPIError(w, http.StatusConflict, "root_already_exists", "This path is already registered in the library.")
				return
			}
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "A library root could not be created.")
			return
		}
		writeJSON(w, http.StatusCreated, libraryRootResponse{ID: id, DisplayName: input.DisplayName, IsEnabled: true})
	default:
		methodNotAllowedMethods(w, http.MethodGet, http.MethodPost)
	}
}

func (h *Handler) handleAdminLibraryRoot(w http.ResponseWriter, r *http.Request) {
	libraryID := r.PathValue("libraryId")
	rootID := r.PathValue("rootId")
	if r.Method == http.MethodPatch || r.Method == http.MethodDelete {
		if _, ok := h.requireOwnerMutation(w, r); !ok {
			return
		}
	} else if _, ok := h.requireOwner(w, r); !ok {
		return
	}
	if !h.adminLibraryExists(w, r, libraryID) || !h.adminLibraryRootExists(w, r, libraryID, rootID) {
		return
	}
	switch r.Method {
	case http.MethodPatch:
		var input updateLibraryRootRequest
		if !decodeAPIJSON(w, r, 8<<10, &input) {
			return
		}
		if input.DisplayName == nil && input.IsEnabled == nil {
			writeAPIError(w, http.StatusUnprocessableEntity, "validation_error", "At least one root field must be provided.")
			return
		}
		if input.DisplayName != nil {
			*input.DisplayName = strings.TrimSpace(*input.DisplayName)
			if *input.DisplayName == "" || len(*input.DisplayName) > 120 {
				writeAPIError(w, http.StatusUnprocessableEntity, "validation_error", "The display name must contain 1 to 120 characters.")
				return
			}
		}
		var result sql.Result
		var err error
		switch {
		case input.DisplayName != nil && input.IsEnabled != nil:
			result, err = h.db.ExecContext(r.Context(),
				"UPDATE library_roots SET display_name=?,is_enabled=? WHERE id=? AND library_id=? AND (?=1 OR NOT EXISTS (SELECT 1 FROM scan_runs WHERE library_root_id=? AND status IN ('queued','running')))",
				*input.DisplayName, boolToInt(*input.IsEnabled), rootID, libraryID, boolToInt(*input.IsEnabled), rootID)
		case input.DisplayName != nil:
			result, err = h.db.ExecContext(r.Context(),
				"UPDATE library_roots SET display_name=? WHERE id=? AND library_id=?",
				*input.DisplayName, rootID, libraryID)
		default:
			result, err = h.db.ExecContext(r.Context(),
				"UPDATE library_roots SET is_enabled=? WHERE id=? AND library_id=? AND (?=1 OR NOT EXISTS (SELECT 1 FROM scan_runs WHERE library_root_id=? AND status IN ('queued','running')))",
				boolToInt(*input.IsEnabled), rootID, libraryID, boolToInt(*input.IsEnabled), rootID)
		}
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "The library root could not be updated.")
			return
		}
		affected, err := result.RowsAffected()
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "The library root update could not be verified.")
			return
		}
		if affected == 0 {
			if h.rootHasActiveScan(r.Context(), rootID) {
				writeAPIError(w, http.StatusConflict, "scan_active", "A library root cannot be disabled while a scan is active.")
			} else {
				writeAPIError(w, http.StatusNotFound, "not_found", "The library root was not found.")
			}
			return
		}
		h.writeLibraryRoot(w, r, rootID)
	case http.MethodDelete:
		if r.Header.Get("X-Confirm-Action") != "remove-library-root" {
			writeAPIError(w, http.StatusBadRequest, "confirmation_required", "Confirm root removal with X-Confirm-Action: remove-library-root.")
			return
		}
		result, err := h.db.ExecContext(r.Context(),
			"DELETE FROM library_roots WHERE id=? AND library_id=? AND NOT EXISTS (SELECT 1 FROM scan_runs WHERE library_root_id=? AND status IN ('queued','running'))",
			rootID, libraryID, rootID)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "The library root could not be removed.")
			return
		}
		affected, err := result.RowsAffected()
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "The library root removal could not be verified.")
			return
		}
		if affected == 0 {
			if h.rootHasActiveScan(r.Context(), rootID) {
				writeAPIError(w, http.StatusConflict, "scan_active", "A library root cannot be removed while a scan is active.")
			} else {
				writeAPIError(w, http.StatusNotFound, "not_found", "The library root was not found.")
			}
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		methodNotAllowedMethods(w, http.MethodPatch, http.MethodDelete)
	}
}

func (h *Handler) handleAdminDevices(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireOwner(w, r); !ok {
		return
	}
	h.handleListDevices(w, r)
}

func (h *Handler) handleAdminRevokeDeviceSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		methodNotAllowed(w, http.MethodDelete)
		return
	}
	if _, ok := h.requireOwnerMutation(w, r); !ok {
		return
	}
	result, err := h.db.ExecContext(r.Context(), "UPDATE auth_sessions SET revoked_at=? WHERE id=? AND client_device_id=? AND revoked_at IS NULL", time.Now().UTC().Format(time.RFC3339Nano), r.PathValue("sessionId"), r.PathValue("deviceId"))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The device session could not be revoked.")
		return
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		writeAPIError(w, http.StatusNotFound, "not_found", "The device session was not found.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handleAdminDatabaseStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	if _, ok := h.requireOwner(w, r); !ok {
		return
	}
	migrations, err := database.Status(r.Context(), h.db)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "database_status_failed", "Database migration status could not be read.")
		return
	}
	result := databaseStatusResponse{
		Migrations:              make([]migrationStatusResponse, 0, len(migrations)),
		IntegrityCheckAvailable: true,
	}
	for _, migration := range migrations {
		if migration.Applied && migration.Version > result.SchemaVersion {
			result.SchemaVersion = migration.Version
		}
		result.Migrations = append(result.Migrations, migrationStatusResponse{
			Version: migration.Version, Name: migration.Name, Applied: migration.Applied,
		})
	}
	if h.databaseCheckManager != nil {
		lastSuccessfulAt, err := h.databaseCheckManager.lastSuccessfulAt(r.Context())
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "database_check_status_failed", "The last database integrity check could not be loaded.")
			return
		}
		result.LastIntegrityCheckAt = lastSuccessfulAt
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) handleAdminDatabaseCheck(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if _, ok := h.requireOwner(w, r); !ok {
			return
		}
		result, err := h.databaseCheckManager.status(r.Context())
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "database_check_status_failed", "Database integrity check status could not be loaded.")
			return
		}
		writeJSON(w, http.StatusOK, result)
	case http.MethodPost:
		if _, ok := h.requireOwnerMutation(w, r); !ok {
			return
		}
		startedAt, err := h.databaseCheckManager.start()
		if errors.Is(err, errDatabaseCheckRunning) {
			writeAPIError(w, http.StatusConflict, "database_check_running", "A database integrity check is already running.")
			return
		}
		if err != nil {
			writeAPIError(w, http.StatusServiceUnavailable, "database_check_unavailable", "A database integrity check could not be started.")
			return
		}
		writeJSON(w, http.StatusAccepted, databaseCheckStatusResponse{
			Running: true, StartedAt: &startedAt,
		})
	default:
		methodNotAllowedMethods(w, http.MethodGet, http.MethodPost)
	}
}

func (h *Handler) adminLibraryExists(w http.ResponseWriter, r *http.Request, libraryID string) bool {
	var exists int
	if err := h.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM libraries WHERE id=?)", libraryID).Scan(&exists); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The library could not be checked.")
		return false
	}
	if exists != 1 {
		writeAPIError(w, http.StatusNotFound, "not_found", "The library was not found.")
		return false
	}
	return true
}

func (h *Handler) adminLibraryRootExists(w http.ResponseWriter, r *http.Request, libraryID, rootID string) bool {
	var exists int
	if err := h.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM library_roots WHERE id=? AND library_id=?)", rootID, libraryID).Scan(&exists); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The library root could not be checked.")
		return false
	}
	if exists != 1 {
		writeAPIError(w, http.StatusNotFound, "not_found", "The library root was not found.")
		return false
	}
	return true
}

func (h *Handler) rootHasActiveScan(ctx context.Context, rootID string) bool {
	var active int
	if err := h.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM scan_runs WHERE library_root_id=? AND status IN ('queued','running'))", rootID).Scan(&active); err != nil {
		return true
	}
	return active == 1
}

func (h *Handler) writeLibraryRoot(w http.ResponseWriter, r *http.Request, rootID string) {
	var result libraryRootResponse
	var enabled int
	if err := h.db.QueryRowContext(r.Context(), "SELECT id,display_name,is_enabled FROM library_roots WHERE id=?", rootID).Scan(&result.ID, &result.DisplayName, &enabled); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The updated library root could not be loaded.")
		return
	}
	result.IsEnabled = enabled == 1
	writeJSON(w, http.StatusOK, result)
}

func decodeAPIJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "The request body is not valid JSON.")
		return false
	}
	if err := ensureJSONEOF(decoder); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "The request body must contain exactly one JSON object.")
		return false
	}
	return true
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func methodNotAllowedMethods(w http.ResponseWriter, methods ...string) {
	w.Header().Set("Allow", strings.Join(methods, ", "))
	writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "This HTTP method is not allowed.")
}
