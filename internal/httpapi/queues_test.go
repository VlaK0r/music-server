package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func insertPlaybackQueueTestFile(t *testing.T, fixture adminTestFixture, id, name string) {
	t.Helper()
	_, err := fixture.db.Exec(
		"INSERT INTO audio_files(id,library_root_id,relative_path,file_name,file_size_bytes,modified_at_ns,container_format,audio_codec,scan_status) VALUES(?,?,?,?,?,?,'MP3','MPEG Audio','indexed')",
		id, fixture.rootID, "queue-test/"+name, name, 1024, time.Now().UnixNano(),
	)
	if err != nil {
		t.Fatalf("insert queue test file: %v", err)
	}
}

func TestSharedMutablePlaybackQueuesAcrossDevices(t *testing.T) {
	fixture := setupAdminTest(t)
	const (
		fileA = "60000000-0000-4000-8000-000000000001"
		fileB = "60000000-0000-4000-8000-000000000002"
		fileC = "60000000-0000-4000-8000-000000000003"
	)
	insertPlaybackQueueTestFile(t, fixture, fileA, "a.mp3")
	insertPlaybackQueueTestFile(t, fixture, fileB, "b.mp3")
	insertPlaybackQueueTestFile(t, fixture, fileC, "c.mp3")

	// First contact creates a device-local automatic queue without deleting anything.
	initial := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	if initial.Code != http.StatusOK {
		t.Fatalf("current queue status=%d body=%s", initial.Code, initial.Body.String())
	}
	var initialBody currentQueueResponse
	if err := json.Unmarshal(initial.Body.Bytes(), &initialBody); err != nil {
		t.Fatal(err)
	}
	oldAutomaticQueueID := initialBody.Queue.ID
	if initialBody.Queue.Kind != "automatic" {
		t.Fatalf("new device queue kind=%q", initialBody.Queue.Kind)
	}

	createBody, _ := json.Marshal(map[string]any{"items": []map[string]string{
		{"file_id": fileA}, {"file_id": fileB}, {"file_id": fileA},
	}})
	created := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/queues", fixture.token, createBody)
	if created.Code != http.StatusCreated {
		t.Fatalf("create queue status=%d body=%s", created.Code, created.Body.String())
	}
	var queue playbackQueueDTO
	if err := json.Unmarshal(created.Body.Bytes(), &queue); err != nil {
		t.Fatal(err)
	}
	if queue.Kind != "automatic" || queue.ItemCount != 3 {
		t.Fatalf("unexpected new queue: %+v", queue)
	}

	// The previous automatic queue is retained when a new one is opened.
	listAfterCreate := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queues", fixture.token, nil)
	var retained struct {
		Items []playbackQueueDTO `json:"items"`
	}
	if listAfterCreate.Code != http.StatusOK {
		t.Fatalf("list queues status=%d body=%s", listAfterCreate.Code, listAfterCreate.Body.String())
	}
	if err := json.Unmarshal(listAfterCreate.Body.Bytes(), &retained); err != nil {
		t.Fatal(err)
	}
	foundOld := false
	for _, item := range retained.Items {
		if item.ID == oldAutomaticQueueID {
			foundOld = true
		}
	}
	if !foundOld {
		t.Fatalf("previous automatic queue %s was lost", oldAutomaticQueueID)
	}

	// Manual save supplies the name and upgrades the active queue in place.
	saveBody, _ := json.Marshal(map[string]string{"queue_id": queue.ID, "name": "Road trip"})
	saveReq := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost, "/api/v1/queue/save", fixture.token, saveBody, map[string]string{"If-Match": "\"1\""})
	if saveReq.Code != http.StatusOK {
		t.Fatalf("save queue status=%d body=%s", saveReq.Code, saveReq.Body.String())
	}
	if err := json.Unmarshal(saveReq.Body.Bytes(), &queue); err != nil {
		t.Fatal(err)
	}
	if queue.Kind != "saved" || queue.Name == nil || *queue.Name != "Road trip" {
		t.Fatalf("manual name not applied: %+v", queue)
	}

	// Mutating the named queue changes the same queue and preserves duplicates.
	addBody, _ := json.Marshal(map[string]any{"item_id": "60000000-0000-4000-8000-000000000004", "file_id": fileC})
	added := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost,
		"/api/v1/queues/"+queue.ID+"/items", fixture.token, addBody, map[string]string{"If-Match": "\"2\""})
	if added.Code != http.StatusCreated {
		t.Fatalf("add queue item status=%d body=%s", added.Code, added.Body.String())
	}
	var addedItem playbackQueueItemDTO
	if err := json.Unmarshal(added.Body.Bytes(), &addedItem); err != nil {
		t.Fatal(err)
	}
	if addedItem.File.ID != fileC || addedItem.Position != 3 {
		t.Fatalf("unexpected added item: %+v", addedItem)
	}

	// Shuffle selection is device-local: the client supplies the next item from
	// its shuffle order, and the server validates it rather than using queue order.
	beforeConsume := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	var current currentQueueResponse
	if err := json.Unmarshal(beforeConsume.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	if current.PlaybackState.CurrentItemID == nil {
		t.Fatal("initial current item is missing")
	}
	shuffleStateBody, _ := json.Marshal(map[string]any{
		"queue_id":        queue.ID,
		"current_item_id": current.PlaybackState.CurrentItemID,
		"position_ms":     0, "playback_status": "paused",
		"shuffle_enabled": true, "repeat_mode": current.PlaybackState.RepeatMode,
		"expected_revision": current.PlaybackState.Revision,
	})
	shuffleState := adminTestRequest(t, fixture.handler, http.MethodPut, "/api/v1/queue/state", fixture.token, shuffleStateBody)
	if shuffleState.Code != http.StatusOK {
		t.Fatalf("enable shuffle status=%d body=%s", shuffleState.Code, shuffleState.Body.String())
	}
	missingShuffleNext, _ := json.Marshal(map[string]string{"queue_id": queue.ID, "item_id": *current.PlaybackState.CurrentItemID})
	missingNextResponse := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost, "/api/v1/queue/consume",
		fixture.token, missingShuffleNext, map[string]string{"If-Match": "\"3\""})
	if missingNextResponse.Code != http.StatusUnprocessableEntity {
		t.Fatalf("shuffle consume without next_item_id status=%d body=%s", missingNextResponse.Code, missingNextResponse.Body.String())
	}
	consumeBody, _ := json.Marshal(map[string]string{
		"queue_id":     queue.ID,
		"item_id":      *current.PlaybackState.CurrentItemID,
		"next_item_id": addedItem.ID,
	})
	consumed := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost, "/api/v1/queue/consume",
		fixture.token, consumeBody, map[string]string{"If-Match": "\"3\""})
	if consumed.Code != http.StatusOK {
		t.Fatalf("consume item status=%d body=%s", consumed.Code, consumed.Body.String())
	}
	if err := json.Unmarshal(consumed.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	if current.Queue.ItemCount != 3 {
		t.Fatalf("consuming one occurrence left %d items, want 3", current.Queue.ItemCount)
	}
	if current.PlaybackState.CurrentItemID == nil || *current.PlaybackState.CurrentItemID != addedItem.ID {
		t.Fatalf("shuffle-selected next item was not preserved: current=%v want=%s", current.PlaybackState.CurrentItemID, addedItem.ID)
	}

	// A retry with the old ETag returns the already-created occurrence instead
	// of creating a duplicate after a lost response.
	replayed := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost,
		"/api/v1/queues/"+queue.ID+"/items", fixture.token, addBody, map[string]string{"If-Match": "\"3\""})
	if replayed.Code != http.StatusOK {
		t.Fatalf("idempotent add replay status=%d body=%s", replayed.Code, replayed.Body.String())
	}
	var replayedItem playbackQueueItemDTO
	if err := json.Unmarshal(replayed.Body.Bytes(), &replayedItem); err != nil {
		t.Fatal(err)
	}
	if replayedItem.ID != addedItem.ID {
		t.Fatalf("idempotent replay returned item %s, want %s", replayedItem.ID, addedItem.ID)
	}
	reusedIDBody, _ := json.Marshal(map[string]string{"item_id": addedItem.ID, "file_id": fileB})
	reusedID := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost,
		"/api/v1/queues/"+queue.ID+"/items", fixture.token, reusedIDBody, map[string]string{"If-Match": "\"3\""})
	if reusedID.Code != http.StatusConflict {
		t.Fatalf("reused item_id with another file status=%d body=%s", reusedID.Code, reusedID.Body.String())
	}

	itemsResponse := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/queues/"+queue.ID+"/items?limit=20", fixture.token, nil)
	var itemsPage struct {
		Items []playbackQueueItemDTO `json:"items"`
	}
	if err := json.Unmarshal(itemsResponse.Body.Bytes(), &itemsPage); err != nil {
		t.Fatal(err)
	}
	want := []string{fileB, fileA, fileC}
	if len(itemsPage.Items) != len(want) {
		t.Fatalf("queue item count=%d, want %d", len(itemsPage.Items), len(want))
	}
	for i, item := range itemsPage.Items {
		if item.Position != i || item.File.ID != want[i] {
			t.Fatalf("item %d got position=%d file=%s", i, item.Position, item.File.ID)
		}
	}

	// Save a device-specific position before another device opens the same queue.
	stateBody, _ := json.Marshal(map[string]any{
		"queue_id":        queue.ID,
		"current_item_id": current.PlaybackState.CurrentItemID,
		"position_ms":     12345, "playback_status": "paused",
		"shuffle_enabled": true, "repeat_mode": "all",
		"expected_revision": current.PlaybackState.Revision,
	})
	stateUpdated := adminTestRequest(t, fixture.handler, http.MethodPut, "/api/v1/queue/state", fixture.token, stateBody)
	if stateUpdated.Code != http.StatusOK {
		t.Fatalf("update playback state status=%d body=%s", stateUpdated.Code, stateUpdated.Body.String())
	}

	// Switching to a new queue must preserve this device's cursor for the named queue.
	otherQueueBody, _ := json.Marshal(map[string]any{"items": []map[string]string{{"file_id": fileC}}})
	otherQueue := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/queues", fixture.token, otherQueueBody)
	if otherQueue.Code != http.StatusCreated {
		t.Fatalf("create second queue status=%d body=%s", otherQueue.Code, otherQueue.Body.String())
	}
	backToSavedBody, _ := json.Marshal(map[string]string{"queue_id": queue.ID})
	backToSaved := adminTestRequest(t, fixture.handler, http.MethodPut, "/api/v1/queue/activate", fixture.token, backToSavedBody)
	if backToSaved.Code != http.StatusOK {
		t.Fatalf("reactivate saved queue status=%d body=%s", backToSaved.Code, backToSaved.Body.String())
	}
	if err := json.Unmarshal(backToSaved.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	if current.PlaybackState.PositionMS != 12345 || current.PlaybackState.RepeatMode != "all" || !current.PlaybackState.ShuffleEnabled {
		t.Fatalf("switching queues lost this device's saved playback state: %+v", current.PlaybackState)
	}

	// A second login is a different device. It can discover and activate the same named queue.
	_, secondLogin := performLogin(t, fixture.handler, "native", "android", "")
	secondQueues := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queues", secondLogin.AccessToken, nil)
	if secondQueues.Code != http.StatusOK {
		t.Fatalf("second device list status=%d body=%s", secondQueues.Code, secondQueues.Body.String())
	}
	if !containsQueueID(t, secondQueues.Body.Bytes(), queue.ID) {
		t.Fatal("named queue is not visible from the second device")
	}
	secondCurrent := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", secondLogin.AccessToken, nil)
	if secondCurrent.Code != http.StatusOK {
		t.Fatalf("second device current status=%d body=%s", secondCurrent.Code, secondCurrent.Body.String())
	}
	var secondCurrentBody currentQueueResponse
	if err := json.Unmarshal(secondCurrent.Body.Bytes(), &secondCurrentBody); err != nil {
		t.Fatal(err)
	}
	activateBody, _ := json.Marshal(map[string]string{"queue_id": queue.ID})
	activated := adminTestRequest(t, fixture.handler, http.MethodPut, "/api/v1/queue/activate", secondLogin.AccessToken, activateBody)
	if activated.Code != http.StatusOK {
		t.Fatalf("activate on second device status=%d body=%s", activated.Code, activated.Body.String())
	}
	if err := json.Unmarshal(activated.Body.Bytes(), &secondCurrentBody); err != nil {
		t.Fatal(err)
	}
	if secondCurrentBody.Queue.ID != queue.ID || secondCurrentBody.PlaybackState.PositionMS != 0 {
		t.Fatalf("second device did not get independent playback state: %+v", secondCurrentBody)
	}

	// Editing the shared queue from device two is visible on device one.
	secondAddBody, _ := json.Marshal(map[string]any{"item_id": "60000000-0000-4000-8000-000000000005", "file_id": fileC})
	secondAdd := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost,
		"/api/v1/queues/"+queue.ID+"/items", secondLogin.AccessToken, secondAddBody, map[string]string{"If-Match": "\"4\""})
	if secondAdd.Code != http.StatusCreated {
		t.Fatalf("second-device queue edit status=%d body=%s", secondAdd.Code, secondAdd.Body.String())
	}
	firstCurrent := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	if err := json.Unmarshal(firstCurrent.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	if current.PlaybackState.PositionMS != 12345 {
		t.Fatalf("first device playback position changed: %d", current.PlaybackState.PositionMS)
	}
	firstItems := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/queues/"+queue.ID+"/items?limit=20", fixture.token, nil)
	if err := json.Unmarshal(firstItems.Body.Bytes(), &itemsPage); err != nil {
		t.Fatal(err)
	}
	if len(itemsPage.Items) != 4 {
		t.Fatalf("shared queue edit was not synced, count=%d", len(itemsPage.Items))
	}

	// Replaying a stale queue revision is rejected instead of silently overwriting device two's edit.
	staleBody, _ := json.Marshal(map[string]any{"item_id": "60000000-0000-4000-8000-000000000006", "file_id": fileC})
	stale := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost,
		"/api/v1/queues/"+queue.ID+"/items", fixture.token, staleBody, map[string]string{"If-Match": "\"4\""})
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale revision status=%d want 409 body=%s", stale.Code, stale.Body.String())
	}
}

func TestPlaybackQueueAddIsIdempotentAfterRemoval(t *testing.T) {
	fixture := setupAdminTest(t)
	const (
		fileA = "60000000-0000-4000-8000-000000000011"
		fileB = "60000000-0000-4000-8000-000000000012"
		itemB = "60000000-0000-4000-8000-000000000013"
	)
	insertPlaybackQueueTestFile(t, fixture, fileA, "a.mp3")
	insertPlaybackQueueTestFile(t, fixture, fileB, "b.mp3")

	currentResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	if currentResponse.Code != http.StatusOK {
		t.Fatalf("current queue status=%d body=%s", currentResponse.Code, currentResponse.Body.String())
	}
	var current currentQueueResponse
	if err := json.Unmarshal(currentResponse.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(map[string]string{"item_id": itemB, "file_id": fileB})
	added := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost,
		"/api/v1/queues/"+current.Queue.ID+"/items", fixture.token, body,
		map[string]string{"If-Match": "\"1\""})
	if added.Code != http.StatusCreated {
		t.Fatalf("initial add status=%d body=%s", added.Code, added.Body.String())
	}

	removed := adminTestRequestWithHeaders(t, fixture.handler, http.MethodDelete,
		"/api/v1/queues/"+current.Queue.ID+"/items/"+itemB, fixture.token, nil,
		map[string]string{"If-Match": "\"2\""})
	if removed.Code != http.StatusNoContent {
		t.Fatalf("remove status=%d body=%s", removed.Code, removed.Body.String())
	}

	// Even though the queue occurrence no longer exists, retrying the original
	// request acknowledges the durable receipt and does not resurrect the item.
	replayed := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost,
		"/api/v1/queues/"+current.Queue.ID+"/items", fixture.token, body,
		map[string]string{"If-Match": "\"1\""})
	if replayed.Code != http.StatusNoContent {
		t.Fatalf("replayed removed add status=%d body=%s", replayed.Code, replayed.Body.String())
	}

	items := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/queues/"+current.Queue.ID+"/items?limit=20", fixture.token, nil)
	var page struct {
		Items []playbackQueueItemDTO `json:"items"`
	}
	if err := json.Unmarshal(items.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 {
		t.Fatalf("replayed add resurrected an item; queue has %d items", len(page.Items))
	}
}

func TestPlaybackQueueRejectsUnauthenticatedAndUnavailableFiles(t *testing.T) {
	fixture := setupAdminTest(t)
	unauthorized := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queues", "", nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d", unauthorized.Code)
	}
	body, _ := json.Marshal(map[string]any{"items": []map[string]string{{"file_id": "60000000-0000-4000-8000-000000000099"}}})
	unavailable := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/queues", fixture.token, body)
	if unavailable.Code != http.StatusNotFound {
		t.Fatalf("unavailable file status=%d body=%s", unavailable.Code, unavailable.Body.String())
	}
}

func containsQueueID(t *testing.T, payload []byte, id string) bool {
	t.Helper()
	var response struct {
		Items []playbackQueueDTO `json:"items"`
	}
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	for _, item := range response.Items {
		if item.ID == id {
			return true
		}
	}
	return false
}

// adminTestRequestWithHeaders keeps the standard auth/test request helper while
// allowing queue revision preconditions to be sent.
func adminTestRequestWithHeaders(t *testing.T, handler http.Handler, method, path, token string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(string(body)))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	request.RemoteAddr = "192.0.2.21:12345"
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestPlaybackQueueKeepsDeviceCursorWhenAnotherDeviceRemovesCurrentItem(t *testing.T) {
	fixture := setupAdminTest(t)
	const (
		fileA = "60000000-0000-4000-8000-000000000021"
		fileB = "60000000-0000-4000-8000-000000000022"
		fileC = "60000000-0000-4000-8000-000000000023"
	)
	insertPlaybackQueueTestFile(t, fixture, fileA, "cursor-a.mp3")
	insertPlaybackQueueTestFile(t, fixture, fileB, "cursor-b.mp3")
	insertPlaybackQueueTestFile(t, fixture, fileC, "cursor-c.mp3")

	createBody, _ := json.Marshal(map[string]any{"items": []map[string]string{
		{"file_id": fileA}, {"file_id": fileB}, {"file_id": fileC},
	}})
	created := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/queues", fixture.token, createBody)
	if created.Code != http.StatusCreated {
		t.Fatalf("create queue status=%d body=%s", created.Code, created.Body.String())
	}
	var queue playbackQueueDTO
	if err := json.Unmarshal(created.Body.Bytes(), &queue); err != nil {
		t.Fatal(err)
	}

	firstCurrentResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	if firstCurrentResponse.Code != http.StatusOK {
		t.Fatalf("first device current queue status=%d body=%s", firstCurrentResponse.Code, firstCurrentResponse.Body.String())
	}
	var firstCurrent currentQueueResponse
	if err := json.Unmarshal(firstCurrentResponse.Body.Bytes(), &firstCurrent); err != nil {
		t.Fatal(err)
	}
	if firstCurrent.PlaybackState.CurrentItemID == nil {
		t.Fatal("first device has no initial current item")
	}
	removedItemID := *firstCurrent.PlaybackState.CurrentItemID

	_, secondLogin := performLogin(t, fixture.handler, "native", "android", "")
	secondInitial := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", secondLogin.AccessToken, nil)
	if secondInitial.Code != http.StatusOK {
		t.Fatalf("second device current queue status=%d body=%s", secondInitial.Code, secondInitial.Body.String())
	}
	activateBody, _ := json.Marshal(map[string]string{"queue_id": queue.ID})
	activated := adminTestRequest(t, fixture.handler, http.MethodPut, "/api/v1/queue/activate", secondLogin.AccessToken, activateBody)
	if activated.Code != http.StatusOK {
		t.Fatalf("second device activate status=%d body=%s", activated.Code, activated.Body.String())
	}

	// Device two removes the occurrence that device one's cursor still references.
	removePath := "/api/v1/queues/" + queue.ID + "/items/" + removedItemID
	removed := adminTestRequestWithHeaders(t, fixture.handler, http.MethodDelete, removePath,
		secondLogin.AccessToken, nil, map[string]string{
			"If-Match": "\"" + strconv.FormatInt(queue.Revision, 10) + "\"",
		})
	if removed.Code != http.StatusNoContent {
		t.Fatalf("remote remove status=%d body=%s", removed.Code, removed.Body.String())
	}
	replayedRemove := adminTestRequestWithHeaders(t, fixture.handler, http.MethodDelete, removePath,
		secondLogin.AccessToken, nil, map[string]string{
			"If-Match": "\"" + strconv.FormatInt(queue.Revision, 10) + "\"",
		})
	if replayedRemove.Code != http.StatusNoContent {
		t.Fatalf("idempotent remote remove retry status=%d body=%s", replayedRemove.Code, replayedRemove.Body.String())
	}

	// The server must not silently overwrite a different device's saved cursor.
	staleCurrentResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	if staleCurrentResponse.Code != http.StatusOK {
		t.Fatalf("first device reload status=%d body=%s", staleCurrentResponse.Code, staleCurrentResponse.Body.String())
	}
	if err := json.Unmarshal(staleCurrentResponse.Body.Bytes(), &firstCurrent); err != nil {
		t.Fatal(err)
	}
	if firstCurrent.PlaybackState.CurrentItemID == nil || *firstCurrent.PlaybackState.CurrentItemID != removedItemID {
		t.Fatalf("server unexpectedly rewrote the first device cursor: %+v", firstCurrent.PlaybackState)
	}

	itemsResponse := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/queues/"+queue.ID+"/items?limit=20", fixture.token, nil)
	if itemsResponse.Code != http.StatusOK {
		t.Fatalf("refreshed queue items status=%d body=%s", itemsResponse.Code, itemsResponse.Body.String())
	}
	var page struct {
		Items []playbackQueueItemDTO `json:"items"`
	}
	if err := json.Unmarshal(itemsResponse.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	var successor *playbackQueueItemDTO
	for i := range page.Items {
		if page.Items[i].ID != removedItemID {
			successor = &page.Items[i]
			break
		}
	}
	if successor == nil {
		t.Fatal("queue has no surviving occurrence for cursor recovery")
	}

	// The client can reconcile locally and persist a valid occurrence against
	// its own state revision, without changing another device's cursor.
	stateBody, _ := json.Marshal(map[string]any{
		"queue_id":          queue.ID,
		"current_item_id":   successor.ID,
		"position_ms":       0,
		"playback_status":   "paused",
		"shuffle_enabled":   firstCurrent.PlaybackState.ShuffleEnabled,
		"repeat_mode":       firstCurrent.PlaybackState.RepeatMode,
		"expected_revision": firstCurrent.PlaybackState.Revision,
	})
	reconciled := adminTestRequest(t, fixture.handler, http.MethodPut, "/api/v1/queue/state", fixture.token, stateBody)
	if reconciled.Code != http.StatusOK {
		t.Fatalf("cursor reconciliation status=%d body=%s", reconciled.Code, reconciled.Body.String())
	}
	var reconciledState devicePlaybackStateDTO
	if err := json.Unmarshal(reconciled.Body.Bytes(), &reconciledState); err != nil {
		t.Fatal(err)
	}
	if reconciledState.CurrentItemID == nil || *reconciledState.CurrentItemID != successor.ID || reconciledState.PositionMS != 0 {
		t.Fatalf("device cursor was not reconciled: %+v", reconciledState)
	}
}

func TestPlaybackQueueConsumeRetryIsIdempotentAfterSwitchingQueues(t *testing.T) {
	fixture := setupAdminTest(t)
	const (
		fileA = "60000000-0000-4000-8000-000000000031"
		fileB = "60000000-0000-4000-8000-000000000032"
		fileC = "60000000-0000-4000-8000-000000000033"
		fileD = "60000000-0000-4000-8000-000000000034"
	)
	insertPlaybackQueueTestFile(t, fixture, fileA, "consume-a.mp3")
	insertPlaybackQueueTestFile(t, fixture, fileB, "consume-b.mp3")
	insertPlaybackQueueTestFile(t, fixture, fileC, "consume-c.mp3")
	insertPlaybackQueueTestFile(t, fixture, fileD, "consume-d.mp3")

	createBody, _ := json.Marshal(map[string]any{"items": []map[string]string{
		{"file_id": fileA}, {"file_id": fileB}, {"file_id": fileC},
	}})
	created := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/queues", fixture.token, createBody)
	if created.Code != http.StatusCreated {
		t.Fatalf("create queue status=%d body=%s", created.Code, created.Body.String())
	}
	var originalQueue playbackQueueDTO
	if err := json.Unmarshal(created.Body.Bytes(), &originalQueue); err != nil {
		t.Fatal(err)
	}

	currentResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	if currentResponse.Code != http.StatusOK {
		t.Fatalf("current queue status=%d body=%s", currentResponse.Code, currentResponse.Body.String())
	}
	var current currentQueueResponse
	if err := json.Unmarshal(currentResponse.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	if current.PlaybackState.CurrentItemID == nil {
		t.Fatal("initial current item is missing")
	}
	consumeBody, _ := json.Marshal(map[string]string{
		"queue_id": originalQueue.ID,
		"item_id":  *current.PlaybackState.CurrentItemID,
	})
	revisionHeader := "\"" + strconv.FormatInt(originalQueue.Revision, 10) + "\""
	consumed := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost, "/api/v1/queue/consume",
		fixture.token, consumeBody, map[string]string{"If-Match": revisionHeader})
	if consumed.Code != http.StatusOK {
		t.Fatalf("initial consume status=%d body=%s", consumed.Code, consumed.Body.String())
	}
	var consumedState currentQueueResponse
	if err := json.Unmarshal(consumed.Body.Bytes(), &consumedState); err != nil {
		t.Fatal(err)
	}
	if consumedState.Queue.ItemCount != 2 || consumedState.PlaybackState.CurrentItemID == nil {
		t.Fatalf("consume did not advance queue: %+v", consumedState)
	}

	// The device moves to another queue before learning whether the consume
	// response was received. The pending retry must still target the old queue.
	otherQueueBody, _ := json.Marshal(map[string]any{"items": []map[string]string{{"file_id": fileD}}})
	otherCreated := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/queues", fixture.token, otherQueueBody)
	if otherCreated.Code != http.StatusCreated {
		t.Fatalf("create second queue status=%d body=%s", otherCreated.Code, otherCreated.Body.String())
	}
	var otherQueue playbackQueueDTO
	if err := json.Unmarshal(otherCreated.Body.Bytes(), &otherQueue); err != nil {
		t.Fatal(err)
	}

	// Same queue/item/next-item request is acknowledged before the stale ETag
	// is checked and does not change the device's active queue.
	replayed := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost, "/api/v1/queue/consume",
		fixture.token, consumeBody, map[string]string{"If-Match": revisionHeader})
	if replayed.Code != http.StatusOK {
		t.Fatalf("consume retry status=%d body=%s", replayed.Code, replayed.Body.String())
	}
	var replayedState currentQueueResponse
	if err := json.Unmarshal(replayed.Body.Bytes(), &replayedState); err != nil {
		t.Fatal(err)
	}
	if replayedState.Queue.ID != originalQueue.ID || replayedState.Queue.ItemCount != 2 ||
		replayedState.PlaybackState.CurrentItemID == nil ||
		*replayedState.PlaybackState.CurrentItemID != *consumedState.PlaybackState.CurrentItemID {
		t.Fatalf("consume retry changed the original queue twice: %+v", replayedState)
	}

	activeResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	var active currentQueueResponse
	if err := json.Unmarshal(activeResponse.Body.Bytes(), &active); err != nil {
		t.Fatal(err)
	}
	if active.Queue.ID != otherQueue.ID {
		t.Fatalf("consume retry switched active queue: got=%s want=%s", active.Queue.ID, otherQueue.ID)
	}

	// Reusing the consumed item ID for a different successor is not the same
	// operation and must be rejected.
	changedRequest, _ := json.Marshal(map[string]string{
		"queue_id":     originalQueue.ID,
		"item_id":      *current.PlaybackState.CurrentItemID,
		"next_item_id": *consumedState.PlaybackState.CurrentItemID,
	})
	changed := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost, "/api/v1/queue/consume",
		fixture.token, changedRequest, map[string]string{"If-Match": revisionHeader})
	if changed.Code != http.StatusConflict {
		t.Fatalf("consume ID reused with a different successor status=%d body=%s", changed.Code, changed.Body.String())
	}

	crossQueueReuse, _ := json.Marshal(map[string]string{
		"queue_id": otherQueue.ID,
		"item_id":  *current.PlaybackState.CurrentItemID,
	})
	crossQueue := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost, "/api/v1/queue/consume",
		fixture.token, crossQueueReuse, map[string]string{"If-Match": revisionHeader})
	if crossQueue.Code != http.StatusConflict {
		t.Fatalf("consume item_id reused for a different queue status=%d body=%s", crossQueue.Code, crossQueue.Body.String())
	}
}

func TestPlaybackQueueReplaceRequiresStableOccurrenceIDs(t *testing.T) {
	fixture := setupAdminTest(t)
	const (
		fileA = "60000000-0000-4000-8000-000000000041"
		fileB = "60000000-0000-4000-8000-000000000042"
	)
	insertPlaybackQueueTestFile(t, fixture, fileA, "replace-a.mp3")
	insertPlaybackQueueTestFile(t, fixture, fileB, "replace-b.mp3")

	createBody, _ := json.Marshal(map[string]any{"items": []map[string]string{
		{"file_id": fileA}, {"file_id": fileB},
	}})
	created := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/queues", fixture.token, createBody)
	if created.Code != http.StatusCreated {
		t.Fatalf("create queue status=%d body=%s", created.Code, created.Body.String())
	}
	var queue playbackQueueDTO
	if err := json.Unmarshal(created.Body.Bytes(), &queue); err != nil {
		t.Fatal(err)
	}

	missingIDsBody, _ := json.Marshal(map[string]any{"items": []map[string]string{
		{"file_id": fileB}, {"file_id": fileA},
	}})
	missingIDs := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPut,
		"/api/v1/queues/"+queue.ID+"/items", fixture.token, missingIDsBody,
		map[string]string{"If-Match": "\"" + strconv.FormatInt(queue.Revision, 10) + "\""})
	if missingIDs.Code != http.StatusUnprocessableEntity {
		t.Fatalf("replace without stable occurrence IDs status=%d body=%s", missingIDs.Code, missingIDs.Body.String())
	}

	itemsResponse := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/queues/"+queue.ID+"/items?limit=20", fixture.token, nil)
	var page struct {
		Items []playbackQueueItemDTO `json:"items"`
	}
	if err := json.Unmarshal(itemsResponse.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Items[0].File.ID != fileA || page.Items[1].File.ID != fileB {
		t.Fatalf("invalid PUT unexpectedly changed queue: %+v", page.Items)
	}

	// A pure reorder preserves each stable occurrence ID and changes only order.
	reorderBody, _ := json.Marshal(map[string]any{"items": []map[string]string{
		{"item_id": page.Items[1].ID, "file_id": fileB},
		{"item_id": page.Items[0].ID, "file_id": fileA},
	}})
	reordered := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPut,
		"/api/v1/queues/"+queue.ID+"/items", fixture.token, reorderBody,
		map[string]string{"If-Match": "\"" + strconv.FormatInt(queue.Revision, 10) + "\""})
	if reordered.Code != http.StatusOK {
		t.Fatalf("reorder queue status=%d body=%s", reordered.Code, reordered.Body.String())
	}

	orderedResponse := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/queues/"+queue.ID+"/items?limit=20", fixture.token, nil)
	if err := json.Unmarshal(orderedResponse.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Items[0].ID != reorderIDFromJSON(t, reorderBody, 0) ||
		page.Items[0].File.ID != fileB || page.Items[1].ID != reorderIDFromJSON(t, reorderBody, 1) ||
		page.Items[1].File.ID != fileA {
		t.Fatalf("reorder did not preserve occurrence IDs: %+v", page.Items)
	}
}

func reorderIDFromJSON(t *testing.T, payload []byte, index int) string {
	t.Helper()
	var body struct {
		Items []struct {
			ItemID string `json:"item_id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		t.Fatal(err)
	}
	if index < 0 || index >= len(body.Items) {
		t.Fatalf("reorder index %d out of range", index)
	}
	return body.Items[index].ItemID
}

func TestPlaybackQueueSaveRetriesAfterSwitchingQueues(t *testing.T) {
	fixture := setupAdminTest(t)
	const (
		fileA = "60000000-0000-4000-8000-000000000051"
		fileB = "60000000-0000-4000-8000-000000000052"
	)
	insertPlaybackQueueTestFile(t, fixture, fileA, "save-a.mp3")
	insertPlaybackQueueTestFile(t, fixture, fileB, "save-b.mp3")

	createA, _ := json.Marshal(map[string]any{"items": []map[string]string{{"file_id": fileA}}})
	createdA := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/queues", fixture.token, createA)
	if createdA.Code != http.StatusCreated {
		t.Fatalf("create first queue status=%d body=%s", createdA.Code, createdA.Body.String())
	}
	var queueA playbackQueueDTO
	if err := json.Unmarshal(createdA.Body.Bytes(), &queueA); err != nil {
		t.Fatal(err)
	}

	saveBody, _ := json.Marshal(map[string]string{"queue_id": queueA.ID, "name": "Evening"})
	saveHeader := "\"" + strconv.FormatInt(queueA.Revision, 10) + "\""
	saved := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost, "/api/v1/queue/save",
		fixture.token, saveBody, map[string]string{"If-Match": saveHeader})
	if saved.Code != http.StatusOK {
		t.Fatalf("save first queue status=%d body=%s", saved.Code, saved.Body.String())
	}

	createB, _ := json.Marshal(map[string]any{"items": []map[string]string{{"file_id": fileB}}})
	createdB := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/queues", fixture.token, createB)
	if createdB.Code != http.StatusCreated {
		t.Fatalf("create second queue status=%d body=%s", createdB.Code, createdB.Body.String())
	}
	var queueB playbackQueueDTO
	if err := json.Unmarshal(createdB.Body.Bytes(), &queueB); err != nil {
		t.Fatal(err)
	}

	// Saving the same queue/name again acknowledges the lost response even
	// with the stale ETag, and does not change the active queue pointer.
	replayed := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost, "/api/v1/queue/save",
		fixture.token, saveBody, map[string]string{"If-Match": saveHeader})
	if replayed.Code != http.StatusOK {
		t.Fatalf("save retry status=%d body=%s", replayed.Code, replayed.Body.String())
	}
	var replayedQueue playbackQueueDTO
	if err := json.Unmarshal(replayed.Body.Bytes(), &replayedQueue); err != nil {
		t.Fatal(err)
	}
	if replayedQueue.ID != queueA.ID || replayedQueue.Kind != "saved" ||
		replayedQueue.Name == nil || *replayedQueue.Name != "Evening" {
		t.Fatalf("save retry did not acknowledge the named queue: %+v", replayedQueue)
	}

	activeResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	var active currentQueueResponse
	if err := json.Unmarshal(activeResponse.Body.Bytes(), &active); err != nil {
		t.Fatal(err)
	}
	if active.Queue.ID != queueB.ID {
		t.Fatalf("save retry changed the active queue: got=%s want=%s", active.Queue.ID, queueB.ID)
	}
}

func TestPlaybackQueueShuffleCanConsumeLastItem(t *testing.T) {
	fixture := setupAdminTest(t)
	const fileA = "60000000-0000-4000-8000-000000000061"
	insertPlaybackQueueTestFile(t, fixture, fileA, "shuffle-last.mp3")

	createBody, _ := json.Marshal(map[string]any{"items": []map[string]string{{"file_id": fileA}}})
	created := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/queues", fixture.token, createBody)
	if created.Code != http.StatusCreated {
		t.Fatalf("create queue status=%d body=%s", created.Code, created.Body.String())
	}
	var queue playbackQueueDTO
	if err := json.Unmarshal(created.Body.Bytes(), &queue); err != nil {
		t.Fatal(err)
	}

	currentResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	var current currentQueueResponse
	if err := json.Unmarshal(currentResponse.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	if current.PlaybackState.CurrentItemID == nil {
		t.Fatal("single-item queue has no current item")
	}

	shuffleStateBody, _ := json.Marshal(map[string]any{
		"queue_id":          queue.ID,
		"current_item_id":   current.PlaybackState.CurrentItemID,
		"position_ms":       0,
		"playback_status":   "paused",
		"shuffle_enabled":   true,
		"repeat_mode":       "off",
		"expected_revision": current.PlaybackState.Revision,
	})
	shuffleEnabled := adminTestRequest(t, fixture.handler, http.MethodPut,
		"/api/v1/queue/state", fixture.token, shuffleStateBody)
	if shuffleEnabled.Code != http.StatusOK {
		t.Fatalf("enable shuffle status=%d body=%s", shuffleEnabled.Code, shuffleEnabled.Body.String())
	}

	consumeBody, _ := json.Marshal(map[string]string{
		"queue_id": queue.ID,
		"item_id":  *current.PlaybackState.CurrentItemID,
	})
	consumed := adminTestRequestWithHeaders(t, fixture.handler, http.MethodPost,
		"/api/v1/queue/consume", fixture.token, consumeBody,
		map[string]string{"If-Match": "\"" + strconv.FormatInt(queue.Revision, 10) + "\""})
	if consumed.Code != http.StatusOK {
		t.Fatalf("consume final shuffled item status=%d body=%s", consumed.Code, consumed.Body.String())
	}
	var result currentQueueResponse
	if err := json.Unmarshal(consumed.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Queue.ItemCount != 0 || result.PlaybackState.CurrentItemID != nil ||
		result.PlaybackState.PlaybackStatus != "paused" {
		t.Fatalf("final item was not consumed cleanly: queue=%+v state=%+v", result.Queue, result.PlaybackState)
	}
}

func TestPlaybackQueueStateUpdateTargetsInactiveQueue(t *testing.T) {
	fixture := setupAdminTest(t)
	const (
		fileA = "60000000-0000-4000-8000-000000000071"
		fileB = "60000000-0000-4000-8000-000000000072"
		fileC = "60000000-0000-4000-8000-000000000073"
	)
	insertPlaybackQueueTestFile(t, fixture, fileA, "state-a.mp3")
	insertPlaybackQueueTestFile(t, fixture, fileB, "state-b.mp3")
	insertPlaybackQueueTestFile(t, fixture, fileC, "state-c.mp3")

	createA, _ := json.Marshal(map[string]any{"items": []map[string]string{
		{"file_id": fileA}, {"file_id": fileB},
	}})
	createdA := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/queues", fixture.token, createA)
	if createdA.Code != http.StatusCreated {
		t.Fatalf("create first queue status=%d body=%s", createdA.Code, createdA.Body.String())
	}
	var queueA playbackQueueDTO
	if err := json.Unmarshal(createdA.Body.Bytes(), &queueA); err != nil {
		t.Fatal(err)
	}
	stateResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	var initial currentQueueResponse
	if err := json.Unmarshal(stateResponse.Body.Bytes(), &initial); err != nil {
		t.Fatal(err)
	}

	createB, _ := json.Marshal(map[string]any{"items": []map[string]string{{"file_id": fileC}}})
	createdB := adminTestRequest(t, fixture.handler, http.MethodPost, "/api/v1/queues", fixture.token, createB)
	if createdB.Code != http.StatusCreated {
		t.Fatalf("create second queue status=%d body=%s", createdB.Code, createdB.Body.String())
	}
	var queueB playbackQueueDTO
	if err := json.Unmarshal(createdB.Body.Bytes(), &queueB); err != nil {
		t.Fatal(err)
	}

	// State for queue A can be read after switching to B without activating A.
	inactiveStateResponse := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/queues/"+queueA.ID+"/state", fixture.token, nil)
	if inactiveStateResponse.Code != http.StatusOK {
		t.Fatalf("read inactive queue state status=%d body=%s", inactiveStateResponse.Code, inactiveStateResponse.Body.String())
	}
	var inactiveState devicePlaybackStateDTO
	if err := json.Unmarshal(inactiveStateResponse.Body.Bytes(), &inactiveState); err != nil {
		t.Fatal(err)
	}
	if inactiveState.QueueID != queueA.ID || inactiveState.Revision != initial.PlaybackState.Revision {
		t.Fatalf("inactive queue state read returned wrong state: %+v", inactiveState)
	}

	updateBody, _ := json.Marshal(map[string]any{
		"queue_id":          queueA.ID,
		"current_item_id":   initial.PlaybackState.CurrentItemID,
		"position_ms":       12345,
		"playback_status":   "paused",
		"shuffle_enabled":   true,
		"repeat_mode":       "one",
		"expected_revision": initial.PlaybackState.Revision,
	})
	updated := adminTestRequest(t, fixture.handler, http.MethodPut, "/api/v1/queue/state", fixture.token, updateBody)
	if updated.Code != http.StatusOK {
		t.Fatalf("update inactive queue state status=%d body=%s", updated.Code, updated.Body.String())
	}
	var savedState devicePlaybackStateDTO
	if err := json.Unmarshal(updated.Body.Bytes(), &savedState); err != nil {
		t.Fatal(err)
	}
	if savedState.QueueID != queueA.ID || savedState.PositionMS != 12345 ||
		savedState.RepeatMode != "one" || !savedState.ShuffleEnabled {
		t.Fatalf("inactive queue state was not saved: %+v", savedState)
	}
	confirmedStateResponse := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/queues/"+queueA.ID+"/state", fixture.token, nil)
	if confirmedStateResponse.Code != http.StatusOK {
		t.Fatalf("read updated inactive queue state status=%d body=%s", confirmedStateResponse.Code, confirmedStateResponse.Body.String())
	}
	var confirmedState devicePlaybackStateDTO
	if err := json.Unmarshal(confirmedStateResponse.Body.Bytes(), &confirmedState); err != nil {
		t.Fatal(err)
	}
	if confirmedState.Revision != savedState.Revision || confirmedState.PositionMS != 12345 {
		t.Fatalf("inactive queue state read did not return latest revision: %+v", confirmedState)
	}

	activeResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	var active currentQueueResponse
	if err := json.Unmarshal(activeResponse.Body.Bytes(), &active); err != nil {
		t.Fatal(err)
	}
	if active.Queue.ID != queueB.ID {
		t.Fatalf("state update changed active queue: got=%s want=%s", active.Queue.ID, queueB.ID)
	}

	activateA, _ := json.Marshal(map[string]string{"queue_id": queueA.ID})
	activated := adminTestRequest(t, fixture.handler, http.MethodPut, "/api/v1/queue/activate", fixture.token, activateA)
	if activated.Code != http.StatusOK {
		t.Fatalf("reactivate first queue status=%d body=%s", activated.Code, activated.Body.String())
	}
	resumedResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	var resumed currentQueueResponse
	if err := json.Unmarshal(resumedResponse.Body.Bytes(), &resumed); err != nil {
		t.Fatal(err)
	}
	if resumed.Queue.ID != queueA.ID || resumed.PlaybackState.PositionMS != 12345 ||
		resumed.PlaybackState.RepeatMode != "one" || !resumed.PlaybackState.ShuffleEnabled {
		t.Fatalf("inactive queue state did not restore after activation: %+v", resumed.PlaybackState)
	}
}


func TestDeletePlaybackQueueRehomesCurrentDeviceAndProtectsOtherDevices(t *testing.T) {
	fixture := setupAdminTest(t)

	firstCurrentResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	if firstCurrentResponse.Code != http.StatusOK {
		t.Fatalf("first current queue status=%d body=%s", firstCurrentResponse.Code, firstCurrentResponse.Body.String())
	}
	var firstCurrent currentQueueResponse
	if err := json.Unmarshal(firstCurrentResponse.Body.Bytes(), &firstCurrent); err != nil {
		t.Fatal(err)
	}
	queueToDelete := firstCurrent.Queue.ID

	_, secondLogin := performLogin(t, fixture.handler, "native", "android", "")
	if secondLogin.AccessToken == "" {
		t.Fatal("second device login failed")
	}
	secondCurrentResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", secondLogin.AccessToken, nil)
	if secondCurrentResponse.Code != http.StatusOK {
		t.Fatalf("second current queue status=%d body=%s", secondCurrentResponse.Code, secondCurrentResponse.Body.String())
	}
	var secondCurrent currentQueueResponse
	if err := json.Unmarshal(secondCurrentResponse.Body.Bytes(), &secondCurrent); err != nil {
		t.Fatal(err)
	}
	secondFallbackQueueID := secondCurrent.Queue.ID

	activateShared, _ := json.Marshal(map[string]string{"queue_id": queueToDelete})
	activatedOnSecond := adminTestRequest(t, fixture.handler, http.MethodPut,
		"/api/v1/queue/activate", secondLogin.AccessToken, activateShared)
	if activatedOnSecond.Code != http.StatusOK {
		t.Fatalf("activate shared queue on second device status=%d body=%s", activatedOnSecond.Code, activatedOnSecond.Body.String())
	}

	blocked := adminTestRequest(t, fixture.handler, http.MethodDelete,
		"/api/v1/queues/"+queueToDelete, fixture.token, nil)
	if blocked.Code != http.StatusConflict {
		t.Fatalf("delete queue active on another device status=%d want=%d body=%s",
			blocked.Code, http.StatusConflict, blocked.Body.String())
	}

	switchSecondBack, _ := json.Marshal(map[string]string{"queue_id": secondFallbackQueueID})
	switched := adminTestRequest(t, fixture.handler, http.MethodPut,
		"/api/v1/queue/activate", secondLogin.AccessToken, switchSecondBack)
	if switched.Code != http.StatusOK {
		t.Fatalf("switch second device away status=%d body=%s", switched.Code, switched.Body.String())
	}

	deleted := adminTestRequest(t, fixture.handler, http.MethodDelete,
		"/api/v1/queues/"+queueToDelete, fixture.token, nil)
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("delete current queue status=%d body=%s", deleted.Code, deleted.Body.String())
	}

	firstAfterDelete := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", fixture.token, nil)
	if firstAfterDelete.Code != http.StatusOK {
		t.Fatalf("first device replacement queue status=%d body=%s", firstAfterDelete.Code, firstAfterDelete.Body.String())
	}
	if err := json.Unmarshal(firstAfterDelete.Body.Bytes(), &firstCurrent); err != nil {
		t.Fatal(err)
	}
	if firstCurrent.Queue.ID == queueToDelete || firstCurrent.Queue.Kind != "automatic" || firstCurrent.Queue.ItemCount != 0 {
		t.Fatalf("deleted active queue was not replaced by a fresh empty queue: %+v", firstCurrent.Queue)
	}

	secondAfterDelete := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/queue", secondLogin.AccessToken, nil)
	if secondAfterDelete.Code != http.StatusOK {
		t.Fatalf("second device current queue status=%d body=%s", secondAfterDelete.Code, secondAfterDelete.Body.String())
	}
	if err := json.Unmarshal(secondAfterDelete.Body.Bytes(), &secondCurrent); err != nil {
		t.Fatal(err)
	}
	if secondCurrent.Queue.ID != secondFallbackQueueID {
		t.Fatalf("deleting first device's queue changed second device's active queue: got=%s want=%s",
			secondCurrent.Queue.ID, secondFallbackQueueID)
	}

	deletedLookup := adminTestRequest(t, fixture.handler, http.MethodGet,
		"/api/v1/queues/"+queueToDelete, fixture.token, nil)
	if deletedLookup.Code != http.StatusNotFound {
		t.Fatalf("deleted queue lookup status=%d want=%d body=%s",
			deletedLookup.Code, http.StatusNotFound, deletedLookup.Body.String())
	}
}
