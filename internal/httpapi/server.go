package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/VlaK0r/music-server/internal/auth"
)

type Handler struct {
	db                   *sql.DB
	artworkDir           string
	serverID             string
	version              string
	dummyPasswordHash    string
	loginLimiter         *loginRateLimiter
	scanManager          *scanManager
	databaseCheckManager *databaseCheckManager
	startedAt            time.Time
	mux                  http.Handler
}

type statusResponse struct {
	Status string `json:"status"`
}

type legacyServerInfoResponse struct {
	ServerID   string `json:"server_id"`
	Version    string `json:"version"`
	APIVersion string `json:"api_version"`
}

type serverInfoResponse struct {
	ServerID           string   `json:"server_id"`
	ApplicationVersion string   `json:"application_version"`
	APIVersion         string   `json:"api_version"`
	Capabilities       []string `json:"capabilities"`
}

// NewHandler builds a handler with a background lifetime. Long-running scans
// started through the API should use NewHandlerWithContext in the server process.
func NewHandler(db *sql.DB, serverID, version string) *Handler {
	artworkDir := os.Getenv("MUSIC_ARTWORK_PATH")
	if artworkDir == "" {
		artworkDir = "./data/artwork"
	}
	return NewHandlerWithContext(context.Background(), db, serverID, version, artworkDir)
}

// NewHandlerWithContext binds background administrative jobs to the HTTP
// server lifetime so scans are cancelled and awaited during graceful shutdown.
func NewHandlerWithContext(ctx context.Context, db *sql.DB, serverID, version, artworkDir string) *Handler {
	if ctx == nil {
		ctx = context.Background()
	}
	dummyHash, err := auth.HashPassword("not-a-real-music-server-account-password")
	if err != nil {
		dummyHash = ""
	}
	h := &Handler{
		db: db, serverID: serverID, version: version, artworkDir: artworkDir,
		dummyPasswordHash: dummyHash, loginLimiter: newLoginRateLimiter(),
		scanManager:          newScanManager(ctx, db, artworkDir),
		databaseCheckManager: newDatabaseCheckManager(ctx, db),
		startedAt:            time.Now(),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", getOnly(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, statusResponse{Status: "ok"})
	}))
	mux.HandleFunc("/readyz", getOnly(func(w http.ResponseWriter, r *http.Request) {
		if err := db.PingContext(r.Context()); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, statusResponse{Status: "not_ready"})
			return
		}
		writeJSON(w, http.StatusOK, statusResponse{Status: "ready"})
	}))

	// Keep the original route as a compatibility alias for existing clients.
	mux.HandleFunc("/v1/server", getOnly(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, legacyServerInfoResponse{
			ServerID: serverID, Version: version, APIVersion: "v1",
		})
	}))
	mux.HandleFunc("/api/v1/server", getOnly(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, serverInfoResponse{
			ServerID: serverID, ApplicationVersion: version, APIVersion: "v1",
			Capabilities: []string{"auth.sessions", "devices.sessions", "catalog.read", "catalog.search", "catalog.random", "media.audio_stream", "media.artwork", "playback.queues", "playback.queue_sync", "playback.device_state", "admin.library_scans", "admin.database_integrity_check"},
		})
	}))

	mux.HandleFunc("/api/v1/auth/login", h.handleLogin)
	mux.HandleFunc("/api/v1/auth/logout", h.handleLogout)
	mux.HandleFunc("/api/v1/auth/session", h.handleCurrentSession)
	mux.HandleFunc("/api/v1/auth/password", h.handleChangePassword)
	mux.HandleFunc("/api/v1/devices", h.handleListDevices)
	mux.HandleFunc("/api/v1/devices/{deviceId}/sessions/{sessionId}", h.handleRevokeOwnDeviceSession)

	// Authenticated catalogue APIs. Every query is restricted to libraries
	// owned by or shared with the current user.
	mux.HandleFunc("/api/v1/libraries", h.handleCatalogLibraries)
	mux.HandleFunc("/api/v1/artists", h.handleCatalogArtists)
	mux.HandleFunc("/api/v1/artists/{artistId}", h.handleCatalogArtist)
	mux.HandleFunc("/api/v1/album-groups", h.handleCatalogAlbumGroups)
	mux.HandleFunc("/api/v1/album-groups/{albumGroupId}", h.handleCatalogAlbumGroup)
	mux.HandleFunc("/api/v1/releases", h.handleCatalogReleases)
	mux.HandleFunc("/api/v1/releases/{releaseId}", h.handleCatalogRelease)
	mux.HandleFunc("/api/v1/tracks", h.handleCatalogTracks)
	mux.HandleFunc("/api/v1/tracks/{trackId}", h.handleCatalogTrack)
	mux.HandleFunc("/api/v1/tracks/{trackId}/files", h.handleCatalogTrackFiles)
	mux.HandleFunc("/api/v1/files", h.handleCatalogFiles)
	mux.HandleFunc("/api/v1/files/{fileId}", h.handleCatalogFile)
	mux.HandleFunc("/api/v1/files/{fileId}/tags", h.handleCatalogFileTags)
	mux.HandleFunc("/api/v1/genres", h.handleCatalogGenres)
	mux.HandleFunc("/api/v1/search", h.handleCatalogSearch)
	mux.HandleFunc("/api/v1/random/tracks", h.handleCatalogRandomTracks)

	// Authenticated media delivery. File IDs are resolved server-side and
	// paths are confined to the configured library/artwork roots.
	mux.HandleFunc("/api/v1/files/{fileId}/stream", h.handleMediaStream)
	mux.HandleFunc("/api/v1/releases/{releaseId}/artwork", h.handleMediaReleaseArtwork)
	mux.HandleFunc("/api/v1/album-groups/{albumGroupId}/artwork", h.handleMediaAlbumGroupArtwork)
	mux.HandleFunc("/api/v1/artwork/{artworkId}", h.handleMediaArtwork)

	// Shared mutable playback queues. Queue contents are user-wide; playback state is device-scoped.
	mux.HandleFunc("/api/v1/queue", h.handleCurrentQueue)
	mux.HandleFunc("/api/v1/queues", h.handlePlaybackQueues)
	mux.HandleFunc("/api/v1/queues/{queueId}", h.handlePlaybackQueue)
	mux.HandleFunc("/api/v1/queues/{queueId}/items", h.handlePlaybackQueueItems)
	mux.HandleFunc("/api/v1/queues/{queueId}/items/{itemId}", h.handlePlaybackQueueItem)
	mux.HandleFunc("/api/v1/queues/{queueId}/state", h.handlePlaybackQueueState)
	mux.HandleFunc("/api/v1/queue/save", h.handleSaveCurrentQueue)
	mux.HandleFunc("/api/v1/queue/activate", h.handleActivatePlaybackQueue)
	mux.HandleFunc("/api/v1/queue/state", h.handleUpdateDevicePlaybackState)
	mux.HandleFunc("/api/v1/queue/consume", h.handleConsumePlaybackQueueItem)

	// Owner-only Admin APIs.
	mux.HandleFunc("/api/v1/admin/overview", h.handleAdminOverview)
	mux.HandleFunc("/api/v1/admin/libraries", h.handleAdminLibraries)
	mux.HandleFunc("/api/v1/admin/libraries/{libraryId}/roots", h.handleAdminLibraryRoots)
	mux.HandleFunc("/api/v1/admin/libraries/{libraryId}/roots/{rootId}", h.handleAdminLibraryRoot)
	mux.HandleFunc("/api/v1/admin/libraries/{libraryId}/scans", h.handleAdminLibraryScans)
	mux.HandleFunc("/api/v1/admin/scans/{scanId}", h.handleAdminScan)
	mux.HandleFunc("/api/v1/admin/scans/{scanId}/errors", h.handleAdminScanErrors)
	mux.HandleFunc("/api/v1/admin/scans/{scanId}/events", h.handleAdminScanEvents)
	mux.HandleFunc("/api/v1/admin/devices", h.handleAdminDevices)
	mux.HandleFunc("/api/v1/admin/devices/{deviceId}/sessions/{sessionId}", h.handleAdminRevokeDeviceSession)
	mux.HandleFunc("/api/v1/admin/database/status", h.handleAdminDatabaseStatus)
	mux.HandleFunc("/api/v1/admin/database/check", h.handleAdminDatabaseCheck)

	h.mux = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

// Shutdown cancels active scans and waits for their SQLite finalization.
func (h *Handler) Shutdown(ctx context.Context) error {
	var shutdownErrors []error
	if h.scanManager != nil {
		if err := h.scanManager.stopAll(ctx); err != nil {
			shutdownErrors = append(shutdownErrors, err)
		}
	}
	if h.databaseCheckManager != nil {
		if err := h.databaseCheckManager.stop(ctx); err != nil {
			shutdownErrors = append(shutdownErrors, err)
		}
	}
	return errors.Join(shutdownErrors...)
}

func getOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeJSON(w, http.StatusMethodNotAllowed, statusResponse{Status: "method_not_allowed"})
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
