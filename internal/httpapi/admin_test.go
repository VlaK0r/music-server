package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/VlaK0r/music-server/internal/auth"
	"github.com/VlaK0r/music-server/internal/database"
)

type adminTestFixture struct {
	db        *sql.DB
	handler   *Handler
	token     string
	userID    string
	libraryID string
	rootID    string
	rootPath  string
}

func setupAdminTest(t *testing.T) adminTestFixture {
	t.Helper()
	db, rawHandler, ownerID := newAuthTestHandler(t)
	handler := rawHandler.(*Handler)
	libraryID, err := database.NewID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO libraries(id,owner_user_id,name) VALUES(?,?,?)", libraryID, ownerID, "Music"); err != nil {
		t.Fatal(err)
	}
	rootPath := t.TempDir()
	rootID, err := database.NewID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO library_roots(id,library_id,configured_path,display_name) VALUES(?,?,?,?)", rootID, libraryID, rootPath, "Main"); err != nil {
		t.Fatal(err)
	}
	loginResponseRecorder, login := performLogin(t, handler, "native", "linux", "")
	if loginResponseRecorder.Code != http.StatusOK {
		t.Fatalf("owner login status=%d body=%s", loginResponseRecorder.Code, loginResponseRecorder.Body.String())
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := handler.Shutdown(ctx); err != nil {
			t.Errorf("shutdown Admin test handler: %v", err)
		}
	})
	return adminTestFixture{
		db: db, handler: handler, token: login.AccessToken, userID: ownerID,
		libraryID: libraryID, rootID: rootID, rootPath: rootPath,
	}
}

func adminTestRequest(t *testing.T, handler http.Handler, method, path, token string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(string(body)))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	request.RemoteAddr = "192.0.2.20:12345"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestAdminOverviewAndLibraryRootManagement(t *testing.T) {
	fixture := setupAdminTest(t)

	overview := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/admin/overview", fixture.token, nil)
	if overview.Code != http.StatusOK {
		t.Fatalf("overview status=%d body=%s", overview.Code, overview.Body.String())
	}
	var overviewBody map[string]any
	if err := json.Unmarshal(overview.Body.Bytes(), &overviewBody); err != nil {
		t.Fatal(err)
	}
	librariesSummary := overviewBody["libraries"].(map[string]any)
	if librariesSummary["count"] != float64(1) {
		t.Fatalf("unexpected overview libraries: %+v", librariesSummary)
	}
	if overviewBody["server"] == nil || overviewBody["database"] == nil {
		t.Fatalf("overview is missing server or database summary: %+v", overviewBody)
	}

	libraries := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/admin/libraries", fixture.token, nil)
	if libraries.Code != http.StatusOK {
		t.Fatalf("libraries status=%d body=%s", libraries.Code, libraries.Body.String())
	}
	var libraryBody map[string]any
	if err := json.Unmarshal(libraries.Body.Bytes(), &libraryBody); err != nil {
		t.Fatal(err)
	}
	items := libraryBody["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["root_count"] != float64(1) {
		t.Fatalf("unexpected library listing: %+v", libraryBody)
	}

	extraPath := t.TempDir()
	sentinel := filepath.Join(extraPath, "keep-me.txt")
	if err := os.WriteFile(sentinel, []byte("source files remain untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	createBody, err := json.Marshal(map[string]string{"path": extraPath, "display_name": "Archive"})
	if err != nil {
		t.Fatal(err)
	}
	created := adminTestRequest(t, fixture.handler, http.MethodPost,
		"/api/v1/admin/libraries/"+fixture.libraryID+"/roots", fixture.token, createBody)
	if created.Code != http.StatusCreated {
		t.Fatalf("root create status=%d body=%s", created.Code, created.Body.String())
	}
	if strings.Contains(created.Body.String(), extraPath) || strings.Contains(created.Body.String(), "\"path\"") {
		t.Fatalf("API leaked the configured absolute path: %s", created.Body.String())
	}
	var root map[string]any
	if err := json.Unmarshal(created.Body.Bytes(), &root); err != nil {
		t.Fatal(err)
	}
	rootID, _ := root["id"].(string)
	if rootID == "" || root["display_name"] != "Archive" || root["is_enabled"] != true {
		t.Fatalf("unexpected root create response: %+v", root)
	}

	patchBody, _ := json.Marshal(map[string]any{"display_name": "Cold storage", "is_enabled": false})
	patched := adminTestRequest(t, fixture.handler, http.MethodPatch,
		"/api/v1/admin/libraries/"+fixture.libraryID+"/roots/"+rootID, fixture.token, patchBody)
	if patched.Code != http.StatusOK {
		t.Fatalf("root patch status=%d body=%s", patched.Code, patched.Body.String())
	}
	var patchResult map[string]any
	if err := json.Unmarshal(patched.Body.Bytes(), &patchResult); err != nil {
		t.Fatal(err)
	}
	if patchResult["display_name"] != "Cold storage" || patchResult["is_enabled"] != false {
		t.Fatalf("unexpected root patch response: %+v", patchResult)
	}

	missingConfirmation := adminTestRequest(t, fixture.handler, http.MethodDelete,
		"/api/v1/admin/libraries/"+fixture.libraryID+"/roots/"+rootID, fixture.token, nil)
	if missingConfirmation.Code != http.StatusBadRequest {
		t.Fatalf("delete without confirmation status=%d", missingConfirmation.Code)
	}
	request := httptest.NewRequest(http.MethodDelete,
		"/api/v1/admin/libraries/"+fixture.libraryID+"/roots/"+rootID, nil)
	request.Header.Set("Authorization", "Bearer "+fixture.token)
	request.Header.Set("X-Confirm-Action", "remove-library-root")
	request.RemoteAddr = "192.0.2.20:12345"
	removeResponse := httptest.NewRecorder()
	fixture.handler.ServeHTTP(removeResponse, request)
	if removeResponse.Code != http.StatusNoContent {
		t.Fatalf("root removal status=%d body=%s", removeResponse.Code, removeResponse.Body.String())
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("removing a root altered original source files: %v", err)
	}
	var remaining int
	if err := fixture.db.QueryRow("SELECT COUNT(*) FROM library_roots WHERE id=?", rootID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatal("removed root remains registered")
	}
}

func TestAdminOperationsAreOwnerOnly(t *testing.T) {
	fixture := setupAdminTest(t)
	userID, err := database.NewID()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("ordinary listener password for tests")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec("INSERT INTO users(id,username,password_hash,role) VALUES(?,?,?,'user')",
		userID, "listener", hash); err != nil {
		t.Fatal(err)
	}
	body := `{"username":"listener","password":"ordinary listener password for tests","client_type":"native","platform":"android","device_name":"Listener"}`
	loginRequest := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	loginRequest.RemoteAddr = "192.0.2.21:12345"
	loginRecorder := httptest.NewRecorder()
	fixture.handler.ServeHTTP(loginRecorder, loginRequest)
	if loginRecorder.Code != http.StatusOK {
		t.Fatalf("non-owner login status=%d body=%s", loginRecorder.Code, loginRecorder.Body.String())
	}
	var login loginResponse
	if err := json.Unmarshal(loginRecorder.Body.Bytes(), &login); err != nil {
		t.Fatal(err)
	}
	forbidden := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/admin/overview", login.AccessToken, nil)
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("non-owner Admin access status=%d body=%s", forbidden.Code, forbidden.Body.String())
	}
}

func TestAdminScanLifecycleHistoryErrorsAndSSE(t *testing.T) {
	fixture := setupAdminTest(t)
	if err := os.WriteFile(filepath.Join(fixture.rootPath, "readme.txt"), []byte("not an audio file"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"root_id":%q,"force":false,"workers":1}`, fixture.rootID)
	startedResponse := adminTestRequest(t, fixture.handler, http.MethodPost,
		"/api/v1/admin/libraries/"+fixture.libraryID+"/scans", fixture.token, []byte(body))
	if startedResponse.Code != http.StatusAccepted {
		t.Fatalf("scan start status=%d body=%s", startedResponse.Code, startedResponse.Body.String())
	}
	var started map[string]any
	if err := json.Unmarshal(startedResponse.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	scanID, _ := started["id"].(string)
	if scanID == "" {
		t.Fatalf("scan start response has no ID: %+v", started)
	}

	deadline := time.Now().Add(5 * time.Second)
	var finished map[string]any
	for time.Now().Before(deadline) {
		response := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/admin/scans/"+scanID, fixture.token, nil)
		if response.Code != http.StatusOK {
			t.Fatalf("scan status=%d body=%s", response.Code, response.Body.String())
		}
		if err := json.Unmarshal(response.Body.Bytes(), &finished); err != nil {
			t.Fatal(err)
		}
		status, _ := finished["status"].(string)
		if status == "completed" || status == "failed" || status == "cancelled" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if finished["status"] != "completed" || finished["files_seen"] != float64(0) {
		t.Fatalf("unexpected completed scan: %+v", finished)
	}
	if finished["live_progress"] != nil {
		t.Fatalf("completed scan should not include live progress: %+v", finished)
	}

	history := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/admin/libraries/"+fixture.libraryID+"/scans", fixture.token, nil)
	if history.Code != http.StatusOK {
		t.Fatalf("scan history status=%d body=%s", history.Code, history.Body.String())
	}
	var historyBody map[string]any
	if err := json.Unmarshal(history.Body.Bytes(), &historyBody); err != nil {
		t.Fatal(err)
	}
	page := historyBody["page"].(map[string]any)
	historyItems := historyBody["items"].([]any)
	if page["total"] != float64(1) || len(historyItems) != 1 {
		t.Fatalf("unexpected scan history: %+v", historyBody)
	}

	errorList := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/admin/scans/"+scanID+"/errors", fixture.token, nil)
	if errorList.Code != http.StatusOK {
		t.Fatalf("scan errors status=%d body=%s", errorList.Code, errorList.Body.String())
	}
	var errorBody map[string]any
	if err := json.Unmarshal(errorList.Body.Bytes(), &errorBody); err != nil {
		t.Fatal(err)
	}
	if errorBody["page"].(map[string]any)["total"] != float64(0) {
		t.Fatalf("unexpected scan errors: %+v", errorBody)
	}

	events := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/admin/scans/"+scanID+"/events", fixture.token, nil)
	if events.Code != http.StatusOK || !strings.Contains(events.Header().Get("Content-Type"), "text/event-stream") ||
		!strings.Contains(events.Body.String(), "event: scan.completed") {
		t.Fatalf("unexpected terminal SSE: status=%d headers=%v body=%s", events.Code, events.Header(), events.Body.String())
	}
}

func TestAdminScanRejectsConcurrentRunForSameRoot(t *testing.T) {
	fixture := setupAdminTest(t)
	activeID, err := database.NewID()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := fixture.db.Exec("INSERT INTO scan_runs(id,library_root_id,status,updated_at) VALUES(?,?,'queued',?)",
		activeID, fixture.rootID, now); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"root_id":%q}`, fixture.rootID)
	response := adminTestRequest(t, fixture.handler, http.MethodPost,
		"/api/v1/admin/libraries/"+fixture.libraryID+"/scans", fixture.token, []byte(body))
	if response.Code != http.StatusConflict {
		t.Fatalf("concurrent scan status=%d body=%s", response.Code, response.Body.String())
	}
}
