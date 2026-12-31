package catalog

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/VlaK0r/music-server/internal/database"
)

func openCatalogTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatalf("database.Open(): %v", err)
	}
	if _, err := database.Migrate(context.Background(), db); err != nil {
		_ = db.Close()
		t.Fatalf("database.Migrate(): %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func applyMusicBrainzFixture(t *testing.T, db *sql.DB) {
	t.Helper()
	fixture, err := os.ReadFile(filepath.Join("..", "..", "testdata", "musicbrainz_fixture.sql"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	if _, err := db.ExecContext(context.Background(), string(fixture)); err != nil {
		t.Fatalf("apply fixture: %v", err)
	}
}

func TestMusicBrainzFixturePreservesRelationshipsAndTags(t *testing.T) {
	db := openCatalogTestDB(t)
	applyMusicBrainzFixture(t, db)

	checks := []struct {
		name, query string
		want        int
	}{
		{"one shared recording", `SELECT COUNT(*) FROM recordings`, 1},
		{"two editions in one release group", `SELECT COUNT(*) FROM releases WHERE release_group_id='00000000-0000-4000-8000-000000000040'`, 2},
		{"two media in remastered release", `SELECT COUNT(*) FROM release_media WHERE release_id='00000000-0000-4000-8000-000000000051'`, 2},
		{"recording reused by two release tracks", `SELECT COUNT(*) FROM release_tracks WHERE recording_id='00000000-0000-4000-8000-000000000030'`, 2},
		{"two physical encodings/files can reference one recording", `SELECT COUNT(*) FROM audio_files WHERE recording_id='00000000-0000-4000-8000-000000000030'`, 2},
		{"multi-value genres retained", `SELECT COUNT(*) FROM file_tags WHERE audio_file_id='00000000-0000-4000-8000-000000000100' AND canonical_name='genre'`, 2},
		{"unknown custom tag retained", `SELECT COUNT(*) FROM file_tags WHERE canonical_name IS NULL AND source_tag_name='MY_CUSTOM_RATING'`, 1},
		{"duplicate playlist entries permitted", `SELECT COUNT(*) FROM playlist_items WHERE playlist_id='00000000-0000-4000-8000-000000000140'`, 2},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			var got int
			if err := db.QueryRowContext(context.Background(), tc.query).Scan(&got); err != nil {
				t.Fatalf("query: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}

	var recordingTag, releaseTrackTag string
	err := db.QueryRowContext(context.Background(), `
		SELECT
		  (SELECT canonical_name FROM file_tags WHERE source_tag_name='MUSICBRAINZ_TRACKID' AND audio_file_id='00000000-0000-4000-8000-000000000100'),
		  (SELECT canonical_name FROM file_tags WHERE source_tag_name='MUSICBRAINZ_RELEASETRACKID' AND audio_file_id='00000000-0000-4000-8000-000000000100')
	`).Scan(&recordingTag, &releaseTrackTag)
	if err != nil {
		t.Fatalf("read Picard mapping: %v", err)
	}
	if recordingTag != "musicbrainz_recordingid" || releaseTrackTag != "musicbrainz_trackid" {
		t.Fatalf("Picard MBID mapping wrong: recording=%q releaseTrack=%q", recordingTag, releaseTrackTag)
	}

	var joinPhrase string
	if err := db.QueryRowContext(context.Background(),
		`SELECT join_phrase FROM artist_credit_parts WHERE artist_credit_id=? AND position=0`,
		"00000000-0000-4000-8000-000000000020").Scan(&joinPhrase); err != nil {
		t.Fatalf("read artist credit join phrase: %v", err)
	}
	if joinPhrase != " feat. " {
		t.Fatalf("join phrase=%q", joinPhrase)
	}
	if err := database.CheckIntegrity(context.Background(), db); err != nil {
		t.Fatalf("integrity check: %v", err)
	}
}

func TestAudioFileCannotContradictLinkedRecording(t *testing.T) {
	db := openCatalogTestDB(t)
	applyMusicBrainzFixture(t, db)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx,
		`INSERT INTO recordings(id,title) VALUES(?,?)`,
		"00000000-0000-4000-8000-000000000199", "Different Recording"); err != nil {
		t.Fatal(err)
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO audio_files(id,library_root_id,relative_path,file_name,file_size_bytes,recording_id,release_track_id)
		VALUES(?,?,?,?,?,?,?)
	`, "00000000-0000-4000-8000-000000000198",
		"00000000-0000-4000-8000-000000000003", "bad.flac", "bad.flac", 10,
		"00000000-0000-4000-8000-000000000199",
		"00000000-0000-4000-8000-000000000080")
	if err == nil {
		t.Fatal("expected integrity trigger to reject mismatched Recording")
	}
}

func TestRepositoryCreatesCatalogueRecordsAndRejectsTraversal(t *testing.T) {
	db := openCatalogTestDB(t)
	ctx := context.Background()
	r := NewRepository(db)

	userID, err := r.CreateUser(ctx, "owner", "$argon2id$test-placeholder", "owner")
	if err != nil {
		t.Fatalf("CreateUser(): %v", err)
	}
	libraryID, err := r.CreateLibrary(ctx, userID, "Music")
	if err != nil {
		t.Fatalf("CreateLibrary(): %v", err)
	}
	rootID, err := r.CreateLibraryRoot(ctx, libraryID, "/music", "Music")
	if err != nil {
		t.Fatalf("CreateLibraryRoot(): %v", err)
	}

	artistID, err := r.CreateArtist(ctx, "Test Artist", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "Artist, Test")
	if err != nil {
		t.Fatalf("CreateArtist(): %v", err)
	}
	creditID, err := r.CreateArtistCredit(ctx, "Test Artist feat. Guest", "Artist, Test feat. Guest", []ArtistCreditPart{
		{ArtistID: artistID, CreditedName: "Test Artist", JoinPhrase: " feat. "},
		{CreditedName: "Guest"},
	})
	if err != nil {
		t.Fatalf("CreateArtistCredit(): %v", err)
	}
	length := int64(201000)
	recordingID, err := r.CreateRecording(ctx, "Test Recording", "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", creditID, &length)
	if err != nil {
		t.Fatalf("CreateRecording(): %v", err)
	}
	if _, err := r.AddRecordingISRC(ctx, recordingID, "usabc2600001", "fixture"); err != nil {
		t.Fatalf("AddRecordingISRC(): %v", err)
	}
	groupID, err := r.CreateReleaseGroup(ctx, "Test Album", "cccccccc-cccc-4ccc-8ccc-cccccccccccc", creditID, "Album")
	if err != nil {
		t.Fatalf("CreateReleaseGroup(): %v", err)
	}
	releaseID, err := r.CreateRelease(ctx, groupID, "Test Album Deluxe", "dddddddd-dddd-4ddd-8ddd-dddddddddddd", creditID, "2026-12")
	if err != nil {
		t.Fatalf("CreateRelease(): %v", err)
	}
	mediumID, err := r.CreateMedium(ctx, releaseID, 1, "Digital Media", "Main")
	if err != nil {
		t.Fatalf("CreateMedium(): %v", err)
	}
	releaseTrackID, err := r.CreateReleaseTrack(ctx, mediumID,
		"eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee", recordingID, 1, "01", "Test Recording", creditID, &length)
	if err != nil {
		t.Fatalf("CreateReleaseTrack(): %v", err)
	}

	fileID, err := r.CreateAudioFile(ctx, AudioFile{
		LibraryRootID: rootID, RelativePath: "Artist/Album/01.flac", FileName: "01.flac",
		FileSizeBytes: 12345, Container: "FLAC", Codec: "FLAC", DurationMS: &length,
		RecordingID: recordingID, ReleaseTrackID: releaseTrackID,
	})
	if err != nil {
		t.Fatalf("CreateAudioFile(): %v", err)
	}
	if _, err := r.AddFileTag(ctx, FileTag{
		AudioFileID: fileID, SourceFormat: "Vorbis Comments", SourceName: "MUSICBRAINZ_TRACKID",
		CanonicalName: "musicbrainz_recordingid", Value: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
	}); err != nil {
		t.Fatalf("AddFileTag(): %v", err)
	}

	playlistID, err := r.CreatePlaylist(ctx, userID, "Favorites", "test")
	if err != nil {
		t.Fatalf("CreatePlaylist(): %v", err)
	}
	if _, err := r.AddPlaylistItem(ctx, playlistID, fileID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AddPlaylistItem(ctx, playlistID, fileID, 1); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{"../escape.flac", "Artist/../escape.flac", "/absolute.flac"} {
		if _, err := r.CreateAudioFile(ctx, AudioFile{
			LibraryRootID: rootID, RelativePath: bad, FileName: "escape.flac", FileSizeBytes: 1,
		}); err == nil {
			t.Errorf("expected unsafe path %q to be rejected", bad)
		}
	}
	if err := database.CheckIntegrity(ctx, db); err != nil {
		t.Fatalf("integrity check: %v", err)
	}
}


func TestLocalReleaseEntitiesRemainUnmatchedWithoutMBIDs(t *testing.T) {
	db := openCatalogTestDB(t)
	ctx := context.Background()
	r := NewRepository(db)

	groupID, err := r.CreateReleaseGroup(ctx, "Local Album", "", "", "Album")
	if err != nil {
		t.Fatalf("CreateReleaseGroup(): %v", err)
	}
	var groupStatus string
	if err := db.QueryRowContext(ctx,
		`SELECT identity_status FROM release_groups WHERE id=?`, groupID,
	).Scan(&groupStatus); err != nil {
		t.Fatal(err)
	}
	if groupStatus != "unmatched" {
		t.Fatalf("release group status=%q, want unmatched", groupStatus)
	}

	releaseID, err := r.CreateRelease(ctx, groupID, "Local Edition", "", "", "")
	if err != nil {
		t.Fatalf("CreateRelease(): %v", err)
	}
	var releaseStatus string
	if err := db.QueryRowContext(ctx,
		`SELECT identity_status FROM releases WHERE id=?`, releaseID,
	).Scan(&releaseStatus); err != nil {
		t.Fatal(err)
	}
	if releaseStatus != "unmatched" {
		t.Fatalf("release status=%q, want unmatched", releaseStatus)
	}

	if _, err := r.CreateRelease(ctx, groupID, "   ", "", "", ""); err == nil {
		t.Fatal("expected empty release title to be rejected")
	}
}

func TestReleaseTrackCannotBeChangedToConflictingRecording(t *testing.T) {
	db := openCatalogTestDB(t)
	applyMusicBrainzFixture(t, db)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx,
		`INSERT INTO recordings(id,title) VALUES(?,?)`,
		"00000000-0000-4000-8000-000000000198", "Different Recording",
	); err != nil {
		t.Fatal(err)
	}
	_, err := db.ExecContext(ctx,
		`UPDATE release_tracks SET recording_id=? WHERE id=?`,
		"00000000-0000-4000-8000-000000000198",
		"00000000-0000-4000-8000-000000000080",
	)
	if err == nil {
		t.Fatal("expected Release Track update to reject conflicting audio file Recording")
	}
}

func TestNormalizeMBID(t *testing.T) {
	got, err := NormalizeMBID("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	if err != nil {
		t.Fatalf("NormalizeMBID(): %v", err)
	}
	if got != "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa" {
		t.Fatalf("NormalizeMBID()=%q", got)
	}
	for _, invalid := range []string{"not-an-mbid", "aaaaaaaa-aaaaaaaa-aaaa-aaaaaaaaaaaa"} {
		if _, err := NormalizeMBID(invalid); err == nil {
			t.Errorf("NormalizeMBID(%q) unexpectedly succeeded", invalid)
		}
	}
}
