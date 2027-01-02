package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogueReadAPI(t *testing.T) {
	db, rawHandler, ownerID := newAuthTestHandler(t)
	handler := rawHandler.(*Handler)
	loginRecorder, login := performLogin(t, handler, "native", "linux", "")
	if loginRecorder.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", loginRecorder.Code, loginRecorder.Body.String())
	}

	const (
		libraryID = "00000000-0000-4000-8000-000000000002"
		rootID    = "00000000-0000-4000-8000-000000000003"
		artistID  = "00000000-0000-4000-8000-000000000010"
		creditID  = "00000000-0000-4000-8000-000000000020"
		recordID  = "00000000-0000-4000-8000-000000000030"
		groupID   = "00000000-0000-4000-8000-000000000040"
		releaseID = "00000000-0000-4000-8000-000000000050"
		mediumID  = "00000000-0000-4000-8000-000000000060"
		trackID   = "00000000-0000-4000-8000-000000000080"
		fileID    = "00000000-0000-4000-8000-000000000100"
		genreID   = "00000000-0000-4000-8000-000000000120"
		tagID     = "00000000-0000-4000-8000-000000000130"
	)
	rootPath := t.TempDir()
	statements := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO libraries(id,owner_user_id,name) VALUES(?,?,?)`, []any{libraryID, ownerID, "Music"}},
		{`INSERT INTO library_roots(id,library_id,configured_path,display_name) VALUES(?,?,?,?)`, []any{rootID, libraryID, rootPath, "Music"}},
		{`INSERT INTO artists(id,name,sort_name) VALUES(?,?,?)`, []any{artistID, "Test Artist", "Artist, Test"}},
		{`INSERT INTO artist_credits(id,display_name,sort_name) VALUES(?,?,?)`, []any{creditID, "Test Artist", "Artist, Test"}},
		{`INSERT INTO artist_credit_parts(artist_credit_id,position,artist_id,credited_name,join_phrase) VALUES(?,?,?,?,?)`, []any{creditID, 0, artistID, "Test Artist", ""}},
		{`INSERT INTO recordings(id,title,artist_credit_id,length_ms) VALUES(?,?,?,?)`, []any{recordID, "Test Song", creditID, 123000}},
		{`INSERT INTO release_groups(id,title,artist_credit_id,primary_type,identity_status) VALUES(?,?,?,?,?)`, []any{groupID, "Test Album", creditID, "Album", "unmatched"}},
		{`INSERT INTO releases(id,release_group_id,title,artist_credit_id,release_date_text,identity_status) VALUES(?,?,?,?,?,?)`, []any{releaseID, groupID, "Test Album Edition", creditID, "2024", "unmatched"}},
		{`INSERT INTO release_media(id,release_id,position,format,title) VALUES(?,?,?,?,?)`, []any{mediumID, releaseID, 1, "FLAC", "Disc 1"}},
		{`INSERT INTO release_tracks(id,medium_id,recording_id,position,track_number_text,title,artist_credit_id,length_ms) VALUES(?,?,?,?,?,?,?,?)`, []any{trackID, mediumID, recordID, 1, "01", "Test Song", creditID, 123000}},
		{`INSERT INTO audio_files(id,library_root_id,relative_path,file_name,file_size_bytes,container_format,audio_codec,duration_ms,recording_id,release_track_id) VALUES(?,?,?,?,?,?,?,?,?,?)`, []any{fileID, rootID, "Artist/Album/01.flac", "01.flac", 1024, "FLAC", "FLAC", 123000, recordID, trackID}},
		{`INSERT INTO genres(id,name) VALUES(?,?)`, []any{genreID, "Electronic"}},
		{`INSERT INTO audio_file_genres(audio_file_id,genre_id,position) VALUES(?,?,?)`, []any{fileID, genreID, 0}},
		{`INSERT INTO file_tags(id,audio_file_id,source_format,source_tag_name,canonical_name,value_text,value_index) VALUES(?,?,?,?,?,?,?)`, []any{tagID, fileID, "Vorbis Comments", "TITLE", "title", "Test Song", 0}},
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement.query, statement.args...); err != nil {
			t.Fatalf("fixture insert failed: %v; SQL: %s", err, statement.query)
		}
	}

	requests := []struct {
		name, path string
		want       int
	}{
		{"libraries", "/api/v1/libraries", http.StatusOK},
		{"artists", "/api/v1/artists?limit=1", http.StatusOK},
		{"artist detail", "/api/v1/artists/" + artistID, http.StatusOK},
		{"album groups", "/api/v1/album-groups", http.StatusOK},
		{"album group detail", "/api/v1/album-groups/" + groupID, http.StatusOK},
		{"releases", "/api/v1/releases", http.StatusOK},
		{"release detail", "/api/v1/releases/" + releaseID, http.StatusOK},
		{"tracks", "/api/v1/tracks", http.StatusOK},
		{"track detail", "/api/v1/tracks/" + trackID, http.StatusOK},
		{"track files", "/api/v1/tracks/" + trackID + "/files", http.StatusOK},
		{"files", "/api/v1/files", http.StatusOK},
		{"file detail", "/api/v1/files/" + fileID, http.StatusOK},
		{"file tags", "/api/v1/files/" + fileID + "/tags", http.StatusOK},
		{"genres", "/api/v1/genres", http.StatusOK},
		{"search", "/api/v1/search?q=Test", http.StatusOK},
		{"random tracks", "/api/v1/random/tracks?limit=1", http.StatusOK},
	}
	for _, test := range requests {
		t.Run(test.name, func(t *testing.T) {
			response := adminTestRequest(t, handler, http.MethodGet, test.path, login.AccessToken, nil)
			if response.Code != test.want {
				t.Fatalf("status=%d want=%d body=%s", response.Code, test.want, response.Body.String())
			}
			var decoded any
			if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
				t.Fatalf("invalid JSON response: %v", err)
			}
			if strings.Contains(response.Body.String(), rootPath) || strings.Contains(response.Body.String(), "Artist/Album/01.flac") {
				t.Fatalf("catalogue API leaked a physical root or relative file path: %s", response.Body.String())
			}
		})
	}

	t.Run("catalogue artwork URLs follow every supported artwork source", func(t *testing.T) {
		handler.artworkDir = t.TempDir()
		const artworkID = "00000000-0000-4000-8000-000000000140"
		const artworkPath = "catalog-test.jpg"
		if err := os.WriteFile(filepath.Join(handler.artworkDir, artworkPath), []byte("test artwork"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO artwork_assets(id,sha256,mime_type,file_size_bytes,cache_relative_path) VALUES(?,?,?,?,?)`,
			artworkID, strings.Repeat("a", 64), "image/jpeg", int64(12), artworkPath); err != nil {
			t.Fatal(err)
		}

		assertURLs := func() {
			t.Helper()
			wantGroupURL := "/api/v1/album-groups/" + groupID + "/artwork"
			wantReleaseURL := "/api/v1/releases/" + releaseID + "/artwork"

			groupListResponse := adminTestRequest(t, handler, http.MethodGet, "/api/v1/album-groups", login.AccessToken, nil)
			var groupPage catalogPage[catalogAlbumGroup]
			if err := json.Unmarshal(groupListResponse.Body.Bytes(), &groupPage); err != nil {
				t.Fatal(err)
			}
			if groupListResponse.Code != http.StatusOK || len(groupPage.Items) != 1 || groupPage.Items[0].ArtworkURL == nil || *groupPage.Items[0].ArtworkURL != wantGroupURL {
				t.Fatalf("unexpected album-group list artwork: status=%d body=%s", groupListResponse.Code, groupListResponse.Body.String())
			}

			groupDetailResponse := adminTestRequest(t, handler, http.MethodGet, "/api/v1/album-groups/"+groupID, login.AccessToken, nil)
			var groupDetail catalogAlbumGroup
			if err := json.Unmarshal(groupDetailResponse.Body.Bytes(), &groupDetail); err != nil {
				t.Fatal(err)
			}
			if groupDetailResponse.Code != http.StatusOK || groupDetail.ArtworkURL == nil || *groupDetail.ArtworkURL != wantGroupURL {
				t.Fatalf("unexpected album-group detail artwork: status=%d body=%s", groupDetailResponse.Code, groupDetailResponse.Body.String())
			}

			releaseListResponse := adminTestRequest(t, handler, http.MethodGet, "/api/v1/releases", login.AccessToken, nil)
			var releasePage catalogPage[catalogRelease]
			if err := json.Unmarshal(releaseListResponse.Body.Bytes(), &releasePage); err != nil {
				t.Fatal(err)
			}
			if releaseListResponse.Code != http.StatusOK || len(releasePage.Items) != 1 || releasePage.Items[0].ArtworkURL == nil || *releasePage.Items[0].ArtworkURL != wantReleaseURL {
				t.Fatalf("unexpected release list artwork: status=%d body=%s", releaseListResponse.Code, releaseListResponse.Body.String())
			}

			releaseDetailResponse := adminTestRequest(t, handler, http.MethodGet, "/api/v1/releases/"+releaseID, login.AccessToken, nil)
			var releaseDetail struct {
				ArtworkURL *string `json:"artwork_url"`
			}
			if err := json.Unmarshal(releaseDetailResponse.Body.Bytes(), &releaseDetail); err != nil {
				t.Fatal(err)
			}
			if releaseDetailResponse.Code != http.StatusOK || releaseDetail.ArtworkURL == nil || *releaseDetail.ArtworkURL != wantReleaseURL {
				t.Fatalf("unexpected release detail artwork: status=%d body=%s", releaseDetailResponse.Code, releaseDetailResponse.Body.String())
			}

			searchResponse := adminTestRequest(t, handler, http.MethodGet, "/api/v1/search?q=Test&types=album_group,release", login.AccessToken, nil)
			var searchPage catalogPage[catalogSearchResult]
			if err := json.Unmarshal(searchResponse.Body.Bytes(), &searchPage); err != nil {
				t.Fatal(err)
			}
			if searchResponse.Code != http.StatusOK || len(searchPage.Items) != 2 {
				t.Fatalf("unexpected search response: status=%d body=%s", searchResponse.Code, searchResponse.Body.String())
			}
			for _, item := range searchPage.Items {
				want := wantGroupURL
				if item.ResourceType == "release" {
					want = wantReleaseURL
				}
				if item.ArtworkURL == nil || *item.ArtworkURL != want {
					t.Fatalf("unexpected %s search artwork URL: %+v", item.ResourceType, item)
				}
			}
		}

		// With no linked asset, the catalogue must keep artwork_url null.
		noArtworkResponse := adminTestRequest(t, handler, http.MethodGet, "/api/v1/album-groups", login.AccessToken, nil)
		var noArtworkPage catalogPage[catalogAlbumGroup]
		if err := json.Unmarshal(noArtworkResponse.Body.Bytes(), &noArtworkPage); err != nil {
			t.Fatal(err)
		}
		if noArtworkResponse.Code != http.StatusOK || len(noArtworkPage.Items) != 1 || noArtworkPage.Items[0].ArtworkURL != nil {
			t.Fatalf("expected no artwork URL before an asset is linked: status=%d body=%s", noArtworkResponse.Code, noArtworkResponse.Body.String())
		}

		// Direct release-group artwork is used by both group and release URLs.
		if _, err := db.Exec(`INSERT INTO release_group_artwork(release_group_id,artwork_id,source,position) VALUES(?,?,?,?)`, groupID, artworkID, "local", 0); err != nil {
			t.Fatal(err)
		}
		assertURLs()
		for _, path := range []string{
			"/api/v1/album-groups/" + groupID + "/artwork",
			"/api/v1/releases/" + releaseID + "/artwork",
		} {
			response := adminTestRequest(t, handler, http.MethodGet, path, login.AccessToken, nil)
			if response.Code != http.StatusOK || response.Body.String() != "test artwork" {
				t.Fatalf("artwork endpoint %s status=%d body=%q", path, response.Code, response.Body.String())
			}
		}
		if _, err := db.Exec("DELETE FROM release_group_artwork WHERE release_group_id=? AND artwork_id=?", groupID, artworkID); err != nil {
			t.Fatal(err)
		}

		// Release artwork is also exposed as the album-group fallback.
		if _, err := db.Exec(`INSERT INTO release_artwork(release_id,artwork_id,source,position) VALUES(?,?,?,?)`, releaseID, artworkID, "local", 0); err != nil {
			t.Fatal(err)
		}
		assertURLs()
		if _, err := db.Exec("DELETE FROM release_artwork WHERE release_id=? AND artwork_id=?", releaseID, artworkID); err != nil {
			t.Fatal(err)
		}

		// Embedded audio-file artwork is the final fallback for both endpoints.
		if _, err := db.Exec(`INSERT INTO audio_file_artwork(audio_file_id,artwork_id,artwork_type,position) VALUES(?,?,?,?)`, fileID, artworkID, "front", 0); err != nil {
			t.Fatal(err)
		}
		assertURLs()
	})
	
	t.Run("catalogue is scoped to owned and shared libraries", func(t *testing.T) {
		var passwordHash string
		if err := db.QueryRow("SELECT password_hash FROM users WHERE id=?", ownerID).Scan(&passwordHash); err != nil {
			t.Fatal(err)
		}
		const readerID = "00000000-0000-4000-8000-000000000200"
		if _, err := db.Exec("INSERT INTO users(id,username,password_hash,role) VALUES(?,?,?,'user')",
			readerID, "catalog-reader", passwordHash); err != nil {
			t.Fatal(err)
		}

		payload, err := json.Marshal(map[string]string{
			"username": "catalog-reader", "password": authTestPassword,
			"client_type": "native", "platform": "linux", "device_name": "Catalog reader",
		})
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(string(payload)))
		request.RemoteAddr = "192.0.2.11:43210"
		loginResponseRecorder := httptest.NewRecorder()
		handler.ServeHTTP(loginResponseRecorder, request)
		if loginResponseRecorder.Code != http.StatusOK {
			t.Fatalf("reader login status=%d body=%s", loginResponseRecorder.Code, loginResponseRecorder.Body.String())
		}
		var readerLogin loginResponse
		if err := json.Unmarshal(loginResponseRecorder.Body.Bytes(), &readerLogin); err != nil {
			t.Fatal(err)
		}

		assertHidden := func() {
			t.Helper()
			response := adminTestRequest(t, handler, http.MethodGet, "/api/v1/artists", readerLogin.AccessToken, nil)
			if response.Code != http.StatusOK {
				t.Fatalf("unshared artists status=%d body=%s", response.Code, response.Body.String())
			}
			var page struct {
				Items []json.RawMessage `json:"items"`
				Page  struct {
					Total int64 `json:"total"`
				} `json:"page"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			if len(page.Items) != 0 || page.Page.Total != 0 {
				t.Fatalf("unshared library leaked catalogue entries: %+v", page)
			}
			fileResponse := adminTestRequest(t, handler, http.MethodGet, "/api/v1/files/"+fileID, readerLogin.AccessToken, nil)
			if fileResponse.Code != http.StatusNotFound {
				t.Fatalf("unshared file status=%d body=%s, want 404", fileResponse.Code, fileResponse.Body.String())
			}
		}
		assertHidden()

		if _, err := db.Exec("INSERT INTO library_access(library_id,user_id,permission) VALUES(?,?,'read')", libraryID, readerID); err != nil {
			t.Fatal(err)
		}
		visible := adminTestRequest(t, handler, http.MethodGet, "/api/v1/artists", readerLogin.AccessToken, nil)
		if visible.Code != http.StatusOK {
			t.Fatalf("shared artists status=%d body=%s", visible.Code, visible.Body.String())
		}
		var sharedPage struct {
			Items []json.RawMessage `json:"items"`
			Page  struct {
				Total int64 `json:"total"`
			} `json:"page"`
		}
		if err := json.Unmarshal(visible.Body.Bytes(), &sharedPage); err != nil {
			t.Fatal(err)
		}
		if len(sharedPage.Items) != 1 || sharedPage.Page.Total != 1 {
			t.Fatalf("shared library was not visible: %+v", sharedPage)
		}
		sharedFile := adminTestRequest(t, handler, http.MethodGet, "/api/v1/files/"+fileID, readerLogin.AccessToken, nil)
		if sharedFile.Code != http.StatusOK {
			t.Fatalf("shared file status=%d body=%s", sharedFile.Code, sharedFile.Body.String())
		}
	})

	t.Run("album group artist credit preserves parts", func(t *testing.T) {
		response := adminTestRequest(t, handler, http.MethodGet, "/api/v1/album-groups/"+groupID, login.AccessToken, nil)
		var body map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		credit := body["artist_credit"].(map[string]any)
		if credit["display_name"] != "Test Artist" || len(credit["parts"].([]any)) != 1 {
			t.Fatalf("unexpected artist credit: %+v", credit)
		}
	})
	t.Run("catalogue visibility uses selective indexes", func(t *testing.T) {
		assertPlanUsesIndexes := func(name, query string, args []any, expectedIndexes ...string) {
			t.Helper()
			rows, err := db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
			if err != nil {
				t.Fatalf("%s query plan failed: %v", name, err)
			}
			defer rows.Close()

			var details strings.Builder
			for rows.Next() {
				var id, parent, unused int
				var detail string
				if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
					t.Fatalf("%s query plan scan failed: %v", name, err)
				}
				details.WriteString(detail)
				details.WriteByte('\n')
			}
			if err := rows.Err(); err != nil {
				t.Fatalf("%s query plan iteration failed: %v", name, err)
			}

			plan := details.String()
			if strings.Contains(plan, "ix_audio_files_codec_container") {
				t.Fatalf("%s visibility plan scans indexed audio files globally:\n%s", name, plan)
			}
			for _, index := range expectedIndexes {
				if !strings.Contains(plan, index) {
					t.Fatalf("%s visibility plan does not use %s:\n%s", name, index, plan)
				}
			}
		}

		assertPlanUsesIndexes(
			"album groups",
			"SELECT 1 FROM release_groups rg WHERE "+catalogVisibleGroup("rg"),
			[]any{ownerID, ownerID},
			"ix_releases_group_date",
			"ix_release_media_release",
			"ix_audio_files_release_track",
		)
		assertPlanUsesIndexes(
			"artists",
			"SELECT 1 FROM artists a WHERE "+catalogVisibleArtist("a"),
			[]any{ownerID, ownerID, ownerID, ownerID, ownerID, ownerID, ownerID, ownerID},
			"ix_recordings_artist_credit",
			"ix_release_tracks_artist_credit",
			"ix_releases_artist_credit",
			"ix_release_groups_artist_credit",
		)
	})
	t.Run("catalogue requires authentication", func(t *testing.T) {
		response := adminTestRequest(t, handler, http.MethodGet, "/api/v1/artists", "", nil)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
		}
	})
	t.Run("invalid pagination is rejected", func(t *testing.T) {
		response := adminTestRequest(t, handler, http.MethodGet, "/api/v1/artists?limit=201", login.AccessToken, nil)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
		}
	})
	t.Run("pagination reports total", func(t *testing.T) {
		response := adminTestRequest(t, handler, http.MethodGet, "/api/v1/tracks?limit=1&offset=0", login.AccessToken, nil)
		var body struct {
			Items []any `json:"items"`
			Page  struct {
				Total   int64 `json:"total"`
				HasMore bool  `json:"has_more"`
			} `json:"page"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Items) != 1 || body.Page.Total != 1 || body.Page.HasMore {
			t.Fatalf("unexpected page: %+v", body)
		}
	})
}
