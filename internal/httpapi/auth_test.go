package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/VlaK0r/music-server/internal/auth"
	"github.com/VlaK0r/music-server/internal/database"
)

const authTestPassword = "correct horse battery staple for tests"

func newAuthTestHandler(t *testing.T) (*sql.DB, http.Handler, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "music.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	userID, err := database.NewID()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword(authTestPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO users(id,username,password_hash,role) VALUES(?,?,?,'owner')`,
		userID, "owner", hash); err != nil {
		t.Fatal(err)
	}
	serverID, err := database.EnsureServerID(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	return db, NewHandler(db, serverID, "test-version"), userID
}

func performLogin(t *testing.T, handler http.Handler, clientType, platform string, deviceID string) (httptest.ResponseRecorder, loginResponse) {
	t.Helper()
	body := fmt.Sprintf(
		`{"username":"owner","password":%q,"client_type":%q,"platform":%q,"device_name":"Test device"`,
		authTestPassword, clientType, platform,
	)
	if deviceID != "" {
		body += fmt.Sprintf(`,"device_id":%q`, deviceID)
	}
	body += "}"
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	request.RemoteAddr = "192.0.2.10:43210"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	var decoded loginResponse
	if response.Code == http.StatusOK {
		if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
			t.Fatal(err)
		}
	}
	return *response, decoded
}

func TestNativeLoginSessionDevicesAndRevocation(t *testing.T) {
	db, handler, userID := newAuthTestHandler(t)
	response, login := performLogin(t, handler, "native", "android", "")
	if response.Code != http.StatusOK {
		t.Fatalf("login status = %d, body=%s", response.Code, response.Body.String())
	}
	if login.AccessToken == "" || login.TokenType != "Bearer" || login.Session.ID == "" || login.Session.DeviceID == nil {
		t.Fatalf("native login response is incomplete: %+v", login)
	}
	if response.Header().Get("Set-Cookie") != "" {
		t.Fatal("native login unexpectedly set a browser cookie")
	}

	var storedHash string
	if err := db.QueryRow(`SELECT token_hash FROM auth_sessions WHERE id=?`, login.Session.ID).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	if storedHash != auth.HashSessionToken(login.AccessToken) || storedHash == login.AccessToken {
		t.Fatal("database must store only the token hash")
	}

	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	request.Header.Set("Authorization", "Bearer "+login.AccessToken)
	response2 := httptest.NewRecorder()
	handler.ServeHTTP(response2, request)
	if response2.Code != http.StatusOK {
		t.Fatalf("session status = %d, body=%s", response2.Code, response2.Body.String())
	}
	var current currentSessionResponse
	if err := json.Unmarshal(response2.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	if current.User.ID != userID || current.Session.ID != login.Session.ID || !current.Session.Current {
		t.Fatalf("unexpected current session: %+v", current)
	}

	listRequest := httptest.NewRequest(http.MethodGet, "/api/v1/devices", nil)
	listRequest.Header.Set("Authorization", "Bearer "+login.AccessToken)
	listResponse := httptest.NewRecorder()
	handler.ServeHTTP(listResponse, listRequest)
	if listResponse.Code != http.StatusOK {
		t.Fatalf("device list status = %d, body=%s", listResponse.Code, listResponse.Body.String())
	}
	var list deviceListResponse
	if err := json.Unmarshal(listResponse.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].ID != *login.Session.DeviceID ||
		len(list.Items[0].Sessions) != 1 || !list.Items[0].Sessions[0].Current {
		t.Fatalf("unexpected device list: %+v", list)
	}

	revokeRequest := httptest.NewRequest(
		http.MethodDelete,
		"/api/v1/devices/"+*login.Session.DeviceID+"/sessions/"+login.Session.ID,
		nil,
	)
	revokeRequest.Header.Set("Authorization", "Bearer "+login.AccessToken)
	revokeResponse := httptest.NewRecorder()
	handler.ServeHTTP(revokeResponse, revokeRequest)
	if revokeResponse.Code != http.StatusNoContent {
		t.Fatalf("revoke status = %d, body=%s", revokeResponse.Code, revokeResponse.Body.String())
	}

	checkRequest := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	checkRequest.Header.Set("Authorization", "Bearer "+login.AccessToken)
	checkResponse := httptest.NewRecorder()
	handler.ServeHTTP(checkResponse, checkRequest)
	if checkResponse.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session status = %d, want 401", checkResponse.Code)
	}
}

func TestBrowserLoginEnforcesCSRFAndClearsCookieOnLogout(t *testing.T) {
	_, handler, _ := newAuthTestHandler(t)
	response, login := performLogin(t, handler, "browser", "web", "")
	if response.Code != http.StatusOK {
		t.Fatalf("browser login status = %d, body=%s", response.Code, response.Body.String())
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookieName ||
		!cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected browser session cookie: %+v", cookies)
	}
	if login.AccessToken != "" || login.CSRFToken == "" {
		t.Fatalf("browser login should return CSRF token, not bearer token: %+v", login)
	}

	rejected := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	rejected.AddCookie(cookies[0])
	rejectedResponse := httptest.NewRecorder()
	handler.ServeHTTP(rejectedResponse, rejected)
	if rejectedResponse.Code != http.StatusForbidden {
		t.Fatalf("logout without CSRF status = %d, want 403", rejectedResponse.Code)
	}

	logout := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	logout.AddCookie(cookies[0])
	logout.Header.Set("X-CSRF-Token", login.CSRFToken)
	logoutResponse := httptest.NewRecorder()
	handler.ServeHTTP(logoutResponse, logout)
	if logoutResponse.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, body=%s", logoutResponse.Code, logoutResponse.Body.String())
	}
	cleared := logoutResponse.Result().Cookies()
	if len(cleared) != 1 || cleared[0].Name != sessionCookieName || cleared[0].MaxAge >= 0 {
		t.Fatalf("session cookie was not cleared: %+v", cleared)
	}
}

func TestChangePasswordRevokesOtherSessionsAndPreservesCurrent(t *testing.T) {
	_, handler, _ := newAuthTestHandler(t)
	firstResponse, first := performLogin(t, handler, "native", "linux", "")
	if firstResponse.Code != http.StatusOK {
		t.Fatalf("first login status = %d", firstResponse.Code)
	}
	secondResponse, second := performLogin(t, handler, "native", "windows", "")
	if secondResponse.Code != http.StatusOK {
		t.Fatalf("second login status = %d", secondResponse.Code)
	}

	body, err := json.Marshal(changePasswordRequest{
		CurrentPassword: authTestPassword,
		NewPassword:     "a different and sufficiently long passphrase",
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPut, "/api/v1/auth/password", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+first.AccessToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("change password status = %d, body=%s", response.Code, response.Body.String())
	}

	for _, test := range []struct {
		token string
		want  int
	}{
		{token: first.AccessToken, want: http.StatusOK},
		{token: second.AccessToken, want: http.StatusUnauthorized},
	} {
		check := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
		check.Header.Set("Authorization", "Bearer "+test.token)
		checkResponse := httptest.NewRecorder()
		handler.ServeHTTP(checkResponse, check)
		if checkResponse.Code != test.want {
			t.Errorf("session status = %d, want %d", checkResponse.Code, test.want)
		}
	}
}

func TestLoginRejectsInvalidCredentialsWithoutUserEnumeration(t *testing.T) {
	_, handler, _ := newAuthTestHandler(t)
	for _, username := range []string{"owner", "missing-user"} {
		body := fmt.Sprintf(
			`{"username":%q,"password":"wrong password","client_type":"native","platform":"android","device_name":"Test"}`,
			username,
		)
		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
		request.RemoteAddr = "198.51.100.5:20000"
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("username %q got status %d, want 401", username, response.Code)
		}
		var payload apiErrorResponse
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Code != "invalid_credentials" {
			t.Errorf("username %q got error code %q", username, payload.Code)
		}
	}
}
