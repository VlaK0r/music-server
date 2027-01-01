package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/VlaK0r/music-server/internal/auth"
	"github.com/VlaK0r/music-server/internal/database"
)

const (
	sessionCookieName = "music_session"
	nativeSessionTTL  = 30 * 24 * time.Hour
	browserSessionTTL = 7 * 24 * time.Hour
	maxLoginBodyBytes = 8 << 10
)

type apiErrorResponse struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	Status    int    `json:"status"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

type loginRequest struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	ClientType string `json:"client_type"`
	Platform   string `json:"platform"`
	DeviceName string `json:"device_name"`
	DeviceID   string `json:"device_id,omitempty"`
}

type apiUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

type apiSession struct {
	ID        string  `json:"id"`
	DeviceID  *string `json:"device_id"`
	ExpiresAt string  `json:"expires_at"`
	Current   bool    `json:"current"`
}

type loginResponse struct {
	User        apiUser    `json:"user"`
	Session     apiSession `json:"session"`
	AccessToken string     `json:"access_token,omitempty"`
	TokenType   string     `json:"token_type,omitempty"`
	CSRFToken   string     `json:"csrf_token,omitempty"`
}

type currentSessionResponse struct {
	User      apiUser    `json:"user"`
	Session   apiSession `json:"session"`
	CSRFToken string     `json:"csrf_token,omitempty"`
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type authenticatedSession struct {
	SessionID string
	UserID    string
	Username  string
	Role      string
	DeviceID  sql.NullString
	ExpiresAt time.Time
	Token     string
	Browser   bool
}

type loginRateLimiter struct {
	mu       sync.Mutex
	attempts map[string]loginRateWindow
}

type loginRateWindow struct {
	started time.Time
	count   int
}

func newLoginRateLimiter() *loginRateLimiter {
	return &loginRateLimiter{attempts: make(map[string]loginRateWindow)}
}

func (l *loginRateLimiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	window := l.attempts[key]
	if window.started.IsZero() || now.Sub(window.started) >= 15*time.Minute {
		window = loginRateWindow{started: now}
	}
	window.count++
	l.attempts[key] = window
	return window.count <= 20
}

func (l *loginRateLimiter) reset(key string) {
	l.mu.Lock()
	delete(l.attempts, key)
	l.mu.Unlock()
}

func (h *Handler) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	now := time.Now().UTC()
	rateKey := loginRateKey(r)
	if !h.loginLimiter.allow(rateKey, now) {
		w.Header().Set("Retry-After", "900")
		writeAPIError(w, http.StatusTooManyRequests, "rate_limited", "Too many login attempts. Try again later.")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input loginRequest
	if err := decoder.Decode(&input); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "The login request is not valid JSON.")
		return
	}
	if err := ensureJSONEOF(decoder); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "The login request must contain exactly one JSON object.")
		return
	}
	input.Username = strings.TrimSpace(input.Username)
	input.DeviceName = strings.TrimSpace(input.DeviceName)
	if input.Username == "" || input.Password == "" || len(input.Username) > 128 ||
		len(input.DeviceName) == 0 || len(input.DeviceName) > 120 ||
		(input.ClientType != "native" && input.ClientType != "browser") || !validPlatform(input.Platform) {
		writeAPIError(w, http.StatusUnprocessableEntity, "validation_error", "One or more login fields are invalid.")
		return
	}

	var user apiUser
	var passwordHash string
	err := h.db.QueryRowContext(r.Context(), `
		SELECT id,username,role,password_hash FROM users WHERE username=? COLLATE NOCASE
	`, input.Username).Scan(&user.ID, &user.Username, &user.Role, &passwordHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The login request could not be completed.")
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		_ = auth.VerifyPassword(h.dummyPasswordHash, input.Password)
		writeAPIError(w, http.StatusUnauthorized, "invalid_credentials", "Username or password is incorrect.")
		return
	}
	if !auth.VerifyPassword(passwordHash, input.Password) {
		writeAPIError(w, http.StatusUnauthorized, "invalid_credentials", "Username or password is incorrect.")
		return
	}

	deviceID, err := h.upsertClientDevice(r.Context(), user.ID, input, now)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The client device could not be registered.")
		return
	}
	token, tokenHash, err := auth.NewSessionToken()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "A session could not be created.")
		return
	}
	sessionID, err := database.NewID()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "A session could not be created.")
		return
	}
	ttl := nativeSessionTTL
	if input.ClientType == "browser" {
		ttl = browserSessionTTL
	}
	expiresAt := now.Add(ttl)
	_, err = h.db.ExecContext(r.Context(), `
		INSERT INTO auth_sessions(id,user_id,client_device_id,token_hash,expires_at) VALUES(?,?,?,?,?)
	`, sessionID, user.ID, deviceID, tokenHash, expiresAt.Format(time.RFC3339Nano))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "A session could not be created.")
		return
	}

	response := loginResponse{
		User:    user,
		Session: apiSession{ID: sessionID, DeviceID: stringPointer(deviceID), ExpiresAt: expiresAt.Format(time.RFC3339Nano), Current: true},
	}
	if input.ClientType == "browser" {
		setSessionCookie(w, token, expiresAt)
		response.CSRFToken = auth.CSRFToken(token)
	} else {
		response.AccessToken = token
		response.TokenType = "Bearer"
	}
	h.loginLimiter.reset(rateKey)
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) upsertClientDevice(ctx context.Context, userID string, input loginRequest, now time.Time) (string, error) {
	if input.DeviceID != "" {
		var existingID string
		err := h.db.QueryRowContext(ctx,
			`SELECT id FROM client_devices WHERE id=? AND user_id=?`,
			input.DeviceID, userID).Scan(&existingID)
		if err == nil {
			_, err = h.db.ExecContext(ctx, `
				UPDATE client_devices SET device_name=?,platform=?,last_seen_at=? WHERE id=? AND user_id=?
			`, input.DeviceName, input.Platform, now.Format(time.RFC3339Nano), existingID, userID)
			if err != nil {
				return "", fmt.Errorf("update client device: %w", err)
			}
			return existingID, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("look up client device: %w", err)
		}
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = h.db.ExecContext(ctx, `
		INSERT INTO client_devices(id,user_id,device_name,platform,last_seen_at) VALUES(?,?,?,?,?)
	`, id, userID, input.DeviceName, input.Platform, now.Format(time.RFC3339Nano))
	if err != nil {
		return "", fmt.Errorf("create client device: %w", err)
	}
	return id, nil
}

func (h *Handler) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	session, ok := h.authenticateRequest(w, r)
	if !ok {
		return
	}
	if !h.verifyCSRF(w, r, session) {
		return
	}
	_, err := h.db.ExecContext(r.Context(),
		`UPDATE auth_sessions SET revoked_at=? WHERE id=? AND revoked_at IS NULL`,
		time.Now().UTC().Format(time.RFC3339Nano), session.SessionID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The session could not be revoked.")
		return
	}
	if session.Browser {
		clearSessionCookie(w)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handleCurrentSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	session, ok := h.authenticateRequest(w, r)
	if !ok {
		return
	}
	response := currentSessionResponse{
		User: apiUser{ID: session.UserID, Username: session.Username, Role: session.Role},
		Session: apiSession{
			ID: session.SessionID, DeviceID: nullStringPointer(session.DeviceID),
			ExpiresAt: session.ExpiresAt.Format(time.RFC3339Nano), Current: true,
		},
	}
	if session.Browser {
		response.CSRFToken = auth.CSRFToken(session.Token)
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		methodNotAllowed(w, http.MethodPut)
		return
	}
	session, ok := h.authenticateRequest(w, r)
	if !ok {
		return
	}
	if !h.verifyCSRF(w, r, session) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input changePasswordRequest
	if err := decoder.Decode(&input); err != nil || ensureJSONEOF(decoder) != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request", "The password change request is invalid.")
		return
	}
	if input.CurrentPassword == "" || len(input.NewPassword) < 12 || len(input.NewPassword) > 1024 {
		writeAPIError(w, http.StatusUnprocessableEntity, "validation_error", "The new password must contain at least 12 bytes.")
		return
	}
	var currentHash string
	if err := h.db.QueryRowContext(r.Context(),
		`SELECT password_hash FROM users WHERE id=?`, session.UserID).Scan(&currentHash); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The password could not be changed.")
		return
	}
	if !auth.VerifyPassword(currentHash, input.CurrentPassword) {
		writeAPIError(w, http.StatusUnauthorized, "invalid_credentials", "Current password is incorrect.")
		return
	}
	newHash, err := auth.HashPassword(input.NewPassword)
	if err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, "validation_error", "The new password could not be accepted.")
		return
	}
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The password could not be changed.")
		return
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(r.Context(),
		`UPDATE users SET password_hash=?,updated_at=? WHERE id=?`, newHash, now, session.UserID); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The password could not be changed.")
		return
	}
	if _, err := tx.ExecContext(r.Context(), `
		UPDATE auth_sessions SET revoked_at=? WHERE user_id=? AND id<>? AND revoked_at IS NULL
	`, now, session.UserID, session.SessionID); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Other sessions could not be revoked.")
		return
	}
	if err := tx.Commit(); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "The password could not be changed.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type deviceSessionResponse struct {
	ID        string `json:"id"`
	DeviceID  string `json:"device_id"`
	ExpiresAt string `json:"expires_at"`
	Current   bool   `json:"current"`
}

type deviceResponse struct {
	ID         string                  `json:"id"`
	DeviceName string                  `json:"device_name"`
	Platform   string                  `json:"platform"`
	LastSeenAt *string                 `json:"last_seen_at"`
	Sessions   []deviceSessionResponse `json:"sessions"`
}

type deviceListResponse struct {
	Items []deviceResponse `json:"items"`
}

func (h *Handler) handleListDevices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	session, ok := h.authenticateRequest(w, r)
	if !ok {
		return
	}
	rows, err := h.db.QueryContext(r.Context(), `
		SELECT d.id,d.device_name,d.platform,d.last_seen_at,s.id,s.expires_at,s.revoked_at
		FROM client_devices d
		LEFT JOIN auth_sessions s ON s.client_device_id=d.id
		WHERE d.user_id=?
		ORDER BY d.last_seen_at DESC,d.id,s.expires_at DESC
	`, session.UserID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Devices could not be loaded.")
		return
	}
	defer rows.Close()
	devices := make([]deviceResponse, 0)
	indexes := make(map[string]int)
	now := time.Now().UTC()
	for rows.Next() {
		var id, name, platform string
		var lastSeen, sessionID, expiryText, revokedAt sql.NullString
		if err := rows.Scan(&id, &name, &platform, &lastSeen, &sessionID, &expiryText, &revokedAt); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "Devices could not be loaded.")
			return
		}
		index, exists := indexes[id]
		if !exists {
			var seen *string
			if lastSeen.Valid {
				value := lastSeen.String
				seen = &value
			}
			index = len(devices)
			indexes[id] = index
			devices = append(devices, deviceResponse{
				ID: id, DeviceName: name, Platform: platform, LastSeenAt: seen,
				Sessions: make([]deviceSessionResponse, 0),
			})
		}
		if sessionID.Valid && !revokedAt.Valid {
			expiry, parseErr := time.Parse(time.RFC3339Nano, expiryText.String)
			if parseErr == nil && expiry.After(now) {
				devices[index].Sessions = append(devices[index].Sessions, deviceSessionResponse{
					ID: sessionID.String, DeviceID: id, ExpiresAt: expiry.Format(time.RFC3339Nano),
					Current: sessionID.String == session.SessionID,
				})
			}
		}
	}
	if err := rows.Err(); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Devices could not be loaded.")
		return
	}
	writeJSON(w, http.StatusOK, deviceListResponse{Items: devices})
}

func (h *Handler) handleRevokeOwnDeviceSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		methodNotAllowed(w, http.MethodDelete)
		return
	}
	session, ok := h.authenticateRequest(w, r)
	if !ok {
		return
	}
	if !h.verifyCSRF(w, r, session) {
		return
	}
	result, err := h.db.ExecContext(r.Context(), `
		UPDATE auth_sessions SET revoked_at=?
		WHERE id=? AND client_device_id=? AND user_id=? AND revoked_at IS NULL
	`, time.Now().UTC().Format(time.RFC3339Nano), r.PathValue("sessionId"), r.PathValue("deviceId"), session.UserID)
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

func (h *Handler) authenticateRequest(w http.ResponseWriter, r *http.Request) (authenticatedSession, bool) {
	token, browser, ok := requestSessionToken(r)
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "unauthorized", "Authentication is required.")
		return authenticatedSession{}, false
	}
	var session authenticatedSession
	var expiryText string
	err := h.db.QueryRowContext(r.Context(), `
		SELECT s.id,s.user_id,u.username,u.role,s.client_device_id,s.expires_at
		FROM auth_sessions s JOIN users u ON u.id=s.user_id
		WHERE s.token_hash=? AND s.revoked_at IS NULL
	`, auth.HashSessionToken(token)).Scan(
		&session.SessionID, &session.UserID, &session.Username, &session.Role,
		&session.DeviceID, &expiryText,
	)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "unauthorized", "The session is invalid or expired.")
		return authenticatedSession{}, false
	}
	expiresAt, err := time.Parse(time.RFC3339Nano, expiryText)
	if err != nil || !expiresAt.After(time.Now().UTC()) {
		writeAPIError(w, http.StatusUnauthorized, "unauthorized", "The session is invalid or expired.")
		return authenticatedSession{}, false
	}
	session.ExpiresAt = expiresAt
	session.Token = token
	session.Browser = browser
	if session.DeviceID.Valid {
		_, _ = h.db.ExecContext(r.Context(),
			`UPDATE client_devices SET last_seen_at=? WHERE id=?`,
			time.Now().UTC().Format(time.RFC3339Nano), session.DeviceID.String)
	}
	return session, true
}

func (h *Handler) verifyCSRF(w http.ResponseWriter, r *http.Request, session authenticatedSession) bool {
	if !session.Browser {
		return true
	}
	if !auth.VerifyCSRF(session.Token, r.Header.Get("X-CSRF-Token")) {
		writeAPIError(w, http.StatusForbidden, "csrf_failed", "The browser request did not pass CSRF validation.")
		return false
	}
	return true
}

func requestSessionToken(r *http.Request) (string, bool, bool) {
	authorization := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(authorization, "Bearer ") {
		token := strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
		return token, false, token != ""
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err == nil && cookie.Value != "" {
		return cookie.Value, true, true
	}
	return "", false, false
}

func setSessionCookie(w http.ResponseWriter, token string, expiresAt time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookieName, Value: token, Path: "/api/v1", Expires: expiresAt,
		MaxAge: int(time.Until(expiresAt).Seconds()), HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookieName, Value: "", Path: "/api/v1",
		Expires: time.Unix(1, 0), MaxAge: -1, HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func loginRateKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return host
}

func validPlatform(platform string) bool {
	switch platform {
	case "android", "linux", "windows", "macos", "web", "unknown":
		return true
	default:
		return false
	}
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("request contains multiple JSON values")
	}
	return err
}

func methodNotAllowed(w http.ResponseWriter, method string) {
	w.Header().Set("Allow", method)
	writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "This HTTP method is not allowed.")
}

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	requestID := strconv.FormatInt(time.Now().UTC().UnixNano(), 16)
	w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(apiErrorResponse{
		Type: "about:blank", Title: http.StatusText(status), Status: status,
		Code: code, Message: message, RequestID: requestID,
	})
}

func stringPointer(value string) *string { return &value }

func nullStringPointer(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	return stringPointer(value.String)
}
