package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func insertPlaylistTestFile(t *testing.T, fixture adminTestFixture, id, name string) {
	t.Helper()
	_, err := fixture.db.Exec(
		"INSERT INTO audio_files(id,library_root_id,relative_path,file_name,file_size_bytes,modified_at_ns,container_format,audio_codec,scan_status) VALUES(?,?,?,?,?,?,'MP3','MPEG Audio','indexed')",
		id, fixture.rootID, "playlist-test/"+name, name, 1024, time.Now().UnixNano(),
	)
	if err != nil {
		t.Fatalf("insert playlist test file: %v", err)
	}
}

type playlistTestItem struct {
	ID       string `json:"id"`
	Position int    `json:"position"`
	File     struct {
		ID string `json:"id"`
	} `json:"file"`
}
type playlistTestDetail struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Description *string             `json:"description"`
	ItemCount   int                 `json:"item_count"`
	Items       []playlistTestItem `json:"items"`
}

func TestPlaylistCRUDPreservesOrderedDuplicateItems(t *testing.T) {
	fixture := setupAdminTest(t)
	const (
		fileA = "50000000-0000-4000-8000-000000000001"
		fileB = "50000000-0000-4000-8000-000000000002"
	)
	insertPlaylistTestFile(t, fixture, fileA, "a.mp3")
	insertPlaylistTestFile(t, fixture, fileB, "b.mp3")

	createBody, _ := json.Marshal(map[string]any{"name": "Road trip", "description": "First description"})
	created := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/playlists", fixture.token, createBody)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	var playlist playlistDTO
	if err := json.Unmarshal(created.Body.Bytes(), &playlist); err != nil {
		t.Fatal(err)
	}
	if playlist.ID == "" || playlist.Name != "Road trip" || playlist.ItemCount != 0 {
		t.Fatalf("unexpected created playlist: %+v", playlist)
	}

	add := func(fileID string, position *int) playlistTestItem {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"file_id": fileID, "position": position})
		response := adminTestRequest(t, fixture.handler, http.MethodPost,
			"/api/v1/playlists/"+playlist.ID+"/items", fixture.token, body)
		if response.Code != http.StatusCreated {
			t.Fatalf("add item status=%d body=%s", response.Code, response.Body.String())
		}
		var item playlistTestItem
		if err := json.Unmarshal(response.Body.Bytes(), &item); err != nil {
			t.Fatal(err)
		}
		return item
	}

	one := add(fileA, nil)
	zero := 0
	two := add(fileB, &zero)
	oneAgain := 1
	three := add(fileA, &oneAgain)
	if one.ID == two.ID || one.ID == three.ID || two.ID == three.ID {
		t.Fatal("each playlist occurrence must have a distinct item ID")
	}

	detailResponse := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/playlists/"+playlist.ID, fixture.token, nil)
	if detailResponse.Code != http.StatusOK {
		t.Fatalf("get detail status=%d body=%s", detailResponse.Code, detailResponse.Body.String())
	}
	var detail playlistTestDetail
	if err := json.Unmarshal(detailResponse.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	want := []string{fileB, fileA, fileA}
	if detail.ItemCount != 3 || len(detail.Items) != 3 {
		t.Fatalf("unexpected playlist item count: %+v", detail)
	}
	for i, item := range detail.Items {
		if item.Position != i || item.File.ID != want[i] {
			t.Fatalf("item %d: position=%d file=%s want position=%d file=%s",
				i, item.Position, item.File.ID, i, want[i])
		}
	}

	page := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/playlists/"+playlist.ID+"/items?limit=2&offset=0", fixture.token, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("list items status=%d body=%s", page.Code, page.Body.String())
	}
	var pageBody struct {
		Items []playlistTestItem `json:"items"`
		Page struct {
			Total   int64 `json:"total"`
			HasMore bool  `json:"has_more"`
		} `json:"page"`
	}
	if err := json.Unmarshal(page.Body.Bytes(), &pageBody); err != nil {
		t.Fatal(err)
	}
	if len(pageBody.Items) != 2 || pageBody.Page.Total != 3 || !pageBody.Page.HasMore {
		t.Fatalf("unexpected playlist item page: %+v", pageBody)
	}

	replacementBody, _ := json.Marshal(map[string]any{
		"items": []map[string]string{{"file_id": fileA}, {"file_id": fileB}, {"file_id": fileA}},
	})
	replaced := adminTestRequest(t, fixture.handler, http.MethodPut,
		"/api/v1/playlists/"+playlist.ID+"/items", fixture.token, replacementBody)
	if replaced.Code != http.StatusOK {
		t.Fatalf("replace items status=%d body=%s", replaced.Code, replaced.Body.String())
	}
	var replacedBody struct {
		Items []playlistTestItem `json:"items"`
	}
	if err := json.Unmarshal(replaced.Body.Bytes(), &replacedBody); err != nil {
		t.Fatal(err)
	}
	if len(replacedBody.Items) != 3 ||
		replacedBody.Items[0].File.ID != fileA ||
		replacedBody.Items[1].File.ID != fileB ||
		replacedBody.Items[2].File.ID != fileA ||
		replacedBody.Items[0].ID == replacedBody.Items[2].ID {
		t.Fatalf("replace did not preserve order and duplicate occurrences: %+v", replacedBody.Items)
	}

	removeID := replacedBody.Items[1].ID
	removed := adminTestRequest(t, fixture.handler, http.MethodDelete,
		"/api/v1/playlists/"+playlist.ID+"/items/"+removeID, fixture.token, nil)
	if removed.Code != http.StatusNoContent {
		t.Fatalf("remove item status=%d body=%s", removed.Code, removed.Body.String())
	}
	afterRemove := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/playlists/"+playlist.ID, fixture.token, nil)
	if err := json.Unmarshal(afterRemove.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Items) != 2 || detail.Items[0].Position != 0 || detail.Items[1].Position != 1 ||
		detail.Items[0].File.ID != fileA || detail.Items[1].File.ID != fileA {
		t.Fatalf("removing one occurrence damaged duplicates or positions: %+v", detail.Items)
	}

	patchBody, _ := json.Marshal(map[string]any{"name": "Road trip 2", "description": nil})
	updated := adminTestRequest(t, fixture.handler, http.MethodPatch,
		"/api/v1/playlists/"+playlist.ID, fixture.token, patchBody)
	if updated.Code != http.StatusOK {
		t.Fatalf("patch playlist status=%d body=%s", updated.Code, updated.Body.String())
	}
	if err := json.Unmarshal(updated.Body.Bytes(), &playlist); err != nil {
		t.Fatal(err)
	}
	if playlist.Name != "Road trip 2" || playlist.Description != nil || playlist.ItemCount != 2 {
		t.Fatalf("unexpected updated playlist: %+v", playlist)
	}

	list := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/playlists", fixture.token, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list playlists status=%d body=%s", list.Code, list.Body.String())
	}
	var listBody struct {
		Items []playlistDTO `json:"items"`
		Page struct {
			Total int64 `json:"total"`
		} `json:"page"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listBody); err != nil {
		t.Fatal(err)
	}
	if listBody.Page.Total != 1 || len(listBody.Items) != 1 || listBody.Items[0].Name != "Road trip 2" {
		t.Fatalf("unexpected playlists page: %+v", listBody)
	}

	deleted := adminTestRequest(t, fixture.handler, http.MethodDelete,
		"/api/v1/playlists/"+playlist.ID, fixture.token, nil)
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("delete playlist status=%d body=%s", deleted.Code, deleted.Body.String())
	}
	missing := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/playlists/"+playlist.ID, fixture.token, nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("deleted playlist status=%d body=%s", missing.Code, missing.Body.String())
	}
}

func TestPlaylistRejectsUnauthorizedAndUnavailableFiles(t *testing.T) {
	fixture := setupAdminTest(t)
	body, _ := json.Marshal(map[string]string{"name": "Private"})
	unauthorized := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/playlists", "", body)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized create status=%d", unauthorized.Code)
	}
	created := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/playlists", fixture.token, body)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	var playlist playlistDTO
	if err := json.Unmarshal(created.Body.Bytes(), &playlist); err != nil {
		t.Fatal(err)
	}
	missingBody, _ := json.Marshal(map[string]string{"file_id": "50000000-0000-4000-8000-000000000099"})
	response := adminTestRequest(t, fixture.handler, http.MethodPost,
		"/api/v1/playlists/"+playlist.ID+"/items", fixture.token, missingBody)
	if response.Code != http.StatusNotFound {
		t.Fatalf("unavailable file status=%d body=%s", response.Code, response.Body.String())
	}
}
