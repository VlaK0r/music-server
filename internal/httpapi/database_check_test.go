package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestAdminDatabaseCheckRunsAsynchronouslyAndPersistsResult(t *testing.T) {
	fixture := setupAdminTest(t)

	started := adminTestRequest(t, fixture.handler, http.MethodPost,
		"/api/v1/admin/database/check", fixture.token, nil)
	if started.Code != http.StatusAccepted {
		t.Fatalf("start status=%d body=%s", started.Code, started.Body.String())
	}
	var startBody databaseCheckStatusResponse
	if err := json.Unmarshal(started.Body.Bytes(), &startBody); err != nil {
		t.Fatal(err)
	}
	if !startBody.Running || startBody.StartedAt == nil {
		t.Fatalf("check did not enter running state: %+v", startBody)
	}

	deadline := time.Now().Add(5 * time.Second)
	var finished databaseCheckStatusResponse
	for time.Now().Before(deadline) {
		response := adminTestRequest(t, fixture.handler, http.MethodGet,
			"/api/v1/admin/database/check", fixture.token, nil)
		if response.Code != http.StatusOK {
			t.Fatalf("status code=%d body=%s", response.Code, response.Body.String())
		}
		if err := json.Unmarshal(response.Body.Bytes(), &finished); err != nil {
			t.Fatal(err)
		}
		if !finished.Running && finished.LastResult != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if finished.Running || finished.LastResult == nil {
		t.Fatalf("database check did not finish: %+v", finished)
	}
	if finished.LastResult.Status != "ok" {
		t.Fatalf("database check status=%q messages=%v", finished.LastResult.Status, finished.LastResult.Messages)
	}
	if finished.LastResult.LastSuccessAt == nil || finished.LastResult.DurationMS < 0 {
		t.Fatalf("successful check metadata is incomplete: %+v", finished.LastResult)
	}
	if len(finished.LastResult.Messages) == 0 {
		t.Fatal("successful check did not return its result message")
	}
}

func TestAdminDatabaseCheckRequiresOwner(t *testing.T) {
	fixture := setupAdminTest(t)
	response := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/admin/database/check", "", nil)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d, want %d", response.Code, http.StatusUnauthorized)
	}
}
