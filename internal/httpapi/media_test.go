package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func addMediaFixture(t *testing.T, fixture adminTestFixture) (string, string, string, []byte) {
	t.Helper()
	const (
		fileID    = "20000000-0000-4000-8000-000000000001"
		groupID   = "20000000-0000-4000-8000-000000000002"
		releaseID = "20000000-0000-4000-8000-000000000003"
		mediumID  = "20000000-0000-4000-8000-000000000004"
		trackID   = "20000000-0000-4000-8000-000000000005"
		artID     = "20000000-0000-4000-8000-000000000006"
	)
	relative := filepath.Join("Artist", "Album", "01.mp3")
	absolute := filepath.Join(fixture.rootPath, relative)
	if err := os.MkdirAll(filepath.Dir(absolute), 0o750); err != nil {
		t.Fatal(err)
	}
	audio := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	if err := os.WriteFile(absolute, audio, 0o640); err != nil {
		t.Fatal(err)
	}

	statements := []struct {
		query string
		args  []any
	}{
		{"INSERT INTO release_groups(id,title,identity_status) VALUES(?,?,'unmatched')", []any{groupID, "Test Album"}},
		{"INSERT INTO releases(id,release_group_id,title,identity_status) VALUES(?,?,?,'unmatched')", []any{releaseID, groupID, "Test Release"}},
		{"INSERT INTO release_media(id,release_id,position,format,title) VALUES(?,?,1,'MP3','Disc 1')", []any{mediumID, releaseID}},
		{"INSERT INTO release_tracks(id,medium_id,position,track_number_text,title) VALUES(?,?,1,'01','Test Track')", []any{trackID, mediumID}},
	}
	for _, statement := range statements {
		if _, err := fixture.db.Exec(statement.query, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(absolute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec(
		"INSERT INTO audio_files(id,library_root_id,relative_path,file_name,file_size_bytes,modified_at_ns,container_format,audio_codec,release_track_id,scan_status) VALUES(?,?,?,?,?,?,'MP3','MPEG Audio',?,'indexed')",
		fileID, fixture.rootID, filepath.ToSlash(relative), filepath.Base(relative), len(audio), info.ModTime().UnixNano(), trackID,
	); err != nil {
		t.Fatal(err)
	}

	cover := image.NewRGBA(image.Rect(0, 0, 3, 2))
	cover.Set(0, 0, color.RGBA{R: 255, A: 255})
	cover.Set(1, 0, color.RGBA{G: 255, A: 255})
	cover.Set(2, 0, color.RGBA{B: 255, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, cover); err != nil {
		t.Fatal(err)
	}
	imageBytes := encoded.Bytes()
	sum := sha256.Sum256(imageBytes)
	hash := hex.EncodeToString(sum[:])
	relativeArtwork := filepath.ToSlash(filepath.Join(hash[:2], hash+".png"))
	artworkDir := t.TempDir()
	artworkPath := filepath.Join(artworkDir, filepath.FromSlash(relativeArtwork))
	if err := os.MkdirAll(filepath.Dir(artworkPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(artworkPath, imageBytes, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec(
		"INSERT INTO artwork_assets(id,sha256,mime_type,width,height,file_size_bytes,cache_relative_path) VALUES(?,?,'image/png',3,2,?,?)",
		artID, hash, len(imageBytes), relativeArtwork,
	); err != nil {
		t.Fatal(err)
	}
	links := []struct {
		query string
		args  []any
	}{
		{"INSERT INTO audio_file_artwork(audio_file_id,artwork_id,artwork_type,position) VALUES(?,?,'front',0)", []any{fileID, artID}},
		{"INSERT INTO release_artwork(release_id,artwork_id,source,position) VALUES(?,?,'embedded',0)", []any{releaseID, artID}},
		{"INSERT INTO release_group_artwork(release_group_id,artwork_id,source,position) VALUES(?,?,'embedded',0)", []any{groupID, artID}},
	}
	for _, link := range links {
		if _, err := fixture.db.Exec(link.query, link.args...); err != nil {
			t.Fatal(err)
		}
	}
	fixture.handler.artworkDir = artworkDir
	return fileID, releaseID, groupID, imageBytes
}

func TestMediaStreamSupportsRangeAndHead(t *testing.T) {
	fixture := setupAdminTest(t)
	fileID, _, _, _ := addMediaFixture(t, fixture)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+fileID+"/stream", nil)
	request.Header.Set("Authorization", "Bearer "+fixture.token)
	request.Header.Set("Range", "bytes=3-8")
	response := httptest.NewRecorder()
	fixture.handler.ServeHTTP(response, request)
	if response.Code != http.StatusPartialContent {
		t.Fatalf("range status=%d body=%s", response.Code, response.Body.String())
	}
	if got := response.Body.String(); got != "345678" {
		t.Fatalf("range body=%q, want %q", got, "345678")
	}
	if response.Header().Get("Content-Range") != "bytes 3-8/36" {
		t.Fatalf("unexpected Content-Range: %q", response.Header().Get("Content-Range"))
	}
	if response.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("missing Accept-Ranges: %+v", response.Header())
	}
	if response.Header().Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("unexpected Content-Type: %q", response.Header().Get("Content-Type"))
	}

	head := httptest.NewRequest(http.MethodHead, "/api/v1/files/"+fileID+"/stream", nil)
	head.Header.Set("Authorization", "Bearer "+fixture.token)
	headResponse := httptest.NewRecorder()
	fixture.handler.ServeHTTP(headResponse, head)
	if headResponse.Code != http.StatusOK || headResponse.Body.Len() != 0 {
		t.Fatalf("HEAD status=%d body=%q", headResponse.Code, headResponse.Body.String())
	}
	if headResponse.Header().Get("Content-Length") != "36" {
		t.Fatalf("HEAD Content-Length=%q", headResponse.Header().Get("Content-Length"))
	}

	multiple := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+fileID+"/stream", nil)
	multiple.Header.Set("Authorization", "Bearer "+fixture.token)
	multiple.Header.Set("Range", "bytes=0-1,4-5")
	multipleResponse := httptest.NewRecorder()
	fixture.handler.ServeHTTP(multipleResponse, multiple)
	if multipleResponse.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("multiple ranges status=%d body=%s", multipleResponse.Code, multipleResponse.Body.String())
	}
	if multipleResponse.Header().Get("Content-Range") != "bytes */36" {
		t.Fatalf("multiple range Content-Range=%q", multipleResponse.Header().Get("Content-Range"))
	}
}

func TestMediaStreamRequiresAccessAndConfinesPaths(t *testing.T) {
	fixture := setupAdminTest(t)
	fileID, _, _, _ := addMediaFixture(t, fixture)
	unauthorized := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/files/"+fileID+"/stream", "", nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized stream status=%d", unauthorized.Code)
	}

	outside := filepath.Join(t.TempDir(), "outside.mp3")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(fixture.rootPath, "outside-link.mp3")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	const symlinkFileID = "20000000-0000-4000-8000-000000000010"
	info, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec("INSERT INTO audio_files(id,library_root_id,relative_path,file_name,file_size_bytes,modified_at_ns,scan_status) VALUES(?,?,?,?,?,?,'indexed')", symlinkFileID, fixture.rootID, "outside-link.mp3", "outside-link.mp3", info.Size(), info.ModTime().UnixNano()); err != nil {
		t.Fatal(err)
	}
	symlinkResponse := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/files/"+symlinkFileID+"/stream", fixture.token, nil)
	if symlinkResponse.Code != http.StatusNotFound {
		t.Fatalf("symlink stream status=%d body=%s", symlinkResponse.Code, symlinkResponse.Body.String())
	}
	missing := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/files/30000000-0000-4000-8000-000000000000/stream", fixture.token, nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing stream status=%d body=%s", missing.Code, missing.Body.String())
	}
}

func TestArtworkEndpointsReturnOnlyAccessibleCachedAssets(t *testing.T) {
	fixture := setupAdminTest(t)
	_, releaseID, groupID, imageBytes := addMediaFixture(t, fixture)
	for _, path := range []string{
		"/api/v1/releases/" + releaseID + "/artwork",
		"/api/v1/album-groups/" + groupID + "/artwork",
		"/api/v1/artwork/20000000-0000-4000-8000-000000000006",
	} {
		response := adminTestRequest(t, fixture.handler, http.MethodGet, path, fixture.token, nil)
		if response.Code != http.StatusOK {
			t.Fatalf("artwork %s status=%d body=%s", path, response.Code, response.Body.String())
		}
		if response.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("artwork %s content type=%q", path, response.Header().Get("Content-Type"))
		}
		if !bytes.Equal(response.Body.Bytes(), imageBytes) {
			t.Fatalf("artwork %s body differs from cached image", path)
		}
	}
	hidden := adminTestRequest(t, fixture.handler, http.MethodGet, "/api/v1/artwork/40000000-0000-4000-8000-000000000000", fixture.token, nil)
	if hidden.Code != http.StatusNotFound {
		t.Fatalf("unknown artwork status=%d body=%s", hidden.Code, hidden.Body.String())
	}
}
