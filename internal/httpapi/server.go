package httpapi

import (
	"database/sql"
	"encoding/json"
	"net/http"

	"github.com/VlaK0r/music-server/internal/auth"
)

type handler struct {
	db                *sql.DB
	serverID          string
	version           string
	dummyPasswordHash string
	loginLimiter      *loginRateLimiter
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

// NewHandler builds the operational and authentication HTTP surface. Protected
// catalogue, media, and administrative resources are added in later API phases.
func NewHandler(db *sql.DB, serverID, version string) http.Handler {
	dummyHash, err := auth.HashPassword("not-a-real-music-server-account-password")
	if err != nil {
		dummyHash = ""
	}
	h := &handler{
		db: db, serverID: serverID, version: version,
		dummyPasswordHash: dummyHash, loginLimiter: newLoginRateLimiter(),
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
			Capabilities: []string{"auth.sessions", "devices.sessions"},
		})
	}))

	mux.HandleFunc("/api/v1/auth/login", h.handleLogin)
	mux.HandleFunc("/api/v1/auth/logout", h.handleLogout)
	mux.HandleFunc("/api/v1/auth/session", h.handleCurrentSession)
	mux.HandleFunc("/api/v1/auth/password", h.handleChangePassword)
	mux.HandleFunc("/api/v1/devices", h.handleListDevices)
	mux.HandleFunc("/api/v1/devices/{deviceId}/sessions/{sessionId}", h.handleRevokeOwnDeviceSession)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})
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
