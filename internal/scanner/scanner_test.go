package scanner

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/VlaK0r/music-server/internal/catalog"
	"github.com/VlaK0r/music-server/internal/database"
	"go.senan.xyz/taglib"
)

const (
	scanRecordingMBID    = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	scanReleaseTrackMBID = "11111111-1111-4111-8111-111111111111"
	scanReleaseMBID      = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
	scanReleaseGroupMBID = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
)

func openScannerTestDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "music.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Migrate(ctx, db); err != nil {
		_ = db.Close()
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	root := t.TempDir()
	repo := catalog.NewRepository(db)
	userID, err := repo.CreateUser(ctx, "owner", "$argon2id$test-only-placeholder", "owner")
	if err != nil {
		t.Fatal(err)
	}
	libraryID, err := repo.CreateLibrary(ctx, userID, "Music")
	if err != nil {
		t.Fatal(err)
	}
	rootID, err := repo.CreateLibraryRoot(ctx, libraryID, root, "Music")
	if err != nil {
		t.Fatal(err)
	}
	return db, rootID
}

func makeTaggedFlac(t *testing.T, path string) {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is required to generate a real FLAC fixture")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(ffmpeg,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "anullsrc=sample_rate=44100:channel_layout=stereo",
		"-t", "0.5", "-c:a", "flac", path,
	)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, output)
	}
	if err := taglib.WriteTags(path, map[string][]string{
		taglib.Title:                     {"Scanner Test Track"},
		taglib.Artist:                    {"Scanner Artist", "Guest Artist"},
		taglib.AlbumArtist:               {"Scanner Album Artist"},
		taglib.Album:                     {"Scanner Test Release"},
		taglib.TrackNumber:               {"01/10"},
		taglib.DiscNumber:                {"1/2"},
		taglib.Genre:                     {"Electronic", "Ambient"},
		taglib.MusicBrainzTrackID:        {scanRecordingMBID},
		taglib.MusicBrainzReleaseTrackID: {scanReleaseTrackMBID},
		taglib.MusicBrainzAlbumID:        {scanReleaseMBID},
		taglib.MusicBrainzReleaseGroupID: {scanReleaseGroupMBID},
		taglib.MusicBrainzArtistID:       {"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"},
		taglib.MusicBrainzAlbumArtistID:  {"44444444-4444-4444-8444-444444444444"},
		taglib.MusicBrainzWorkID:         {"55555555-5555-4555-8555-555555555555"},
		taglib.ISRC:                      {"usabc2600001"},
		"MUSICBRAINZ_DISCID":             {"DISC-123456"},
		"X_SCANNER_FIXTURE":              {"original"},
	}, 0); err != nil {
		t.Fatalf("tag FLAC fixture: %v", err)
	}
}

func TestScanRootPersistsPicardMetadataIncrementallyAndNeverWritesAudio(t *testing.T) {
	db, rootID := openScannerTestDB(t)
	ctx := context.Background()
	rootPath := ""
	if err := db.QueryRowContext(ctx,
		`SELECT configured_path FROM library_roots WHERE id=?`, rootID,
	).Scan(&rootPath); err != nil {
		t.Fatal(err)
	}

	audioPath := filepath.Join(rootPath, "Artist", "Album", "01.flac")
	makeTaggedFlac(t, audioPath)

	outsideDir := t.TempDir()
	outsideAudio := filepath.Join(outsideDir, "outside.flac")
	makeTaggedFlac(t, outsideAudio)
	symlinkPath := filepath.Join(rootPath, "outside-link.flac")
	if err := os.Symlink(outsideAudio, symlinkPath); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, "readme.txt"), []byte("not audio"), 0o644); err != nil {
		t.Fatal(err)
	}

	before, err := os.ReadFile(audioPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeHash := sha256.Sum256(before)

	service := New(db)
	var progressSnapshots []Stats
	first, err := service.ScanRoot(ctx, rootID, Options{
		OnProgress: func(snapshot Stats) {
			progressSnapshots = append(progressSnapshots, snapshot)
		},
	})
	if err != nil {
		t.Fatalf("first scan: %v", err)
	}
	if first.Status != "completed" || first.FilesSeen != 1 || first.FilesAdded != 1 ||
		first.FilesUpdated != 0 || first.FilesSkipped != 0 || first.FilesMissing != 0 || first.Errors != 0 {
		t.Fatalf("unexpected first scan stats: %+v", first)
	}
	if len(progressSnapshots) == 0 {
		t.Fatal("scanner did not emit progress snapshots")
	}
	lastProgress := progressSnapshots[len(progressSnapshots)-1]
	if lastProgress.Status != "completed" || lastProgress.FilesSeen != 1 ||
		lastProgress.FilesDiscovered != 1 || lastProgress.CurrentPath != "Artist/Album/01.flac" {
		t.Fatalf("unexpected final progress snapshot: %+v", lastProgress)
	}

	var audioID, recordingID, releaseTrackID, sourceFormat string
	var contentHash sql.NullString
	var fileCount, tagCount, genreCount int
	if err := db.QueryRowContext(ctx, `
		SELECT id,recording_id,release_track_id,content_hash_sha256,container_format
		FROM audio_files WHERE library_root_id=? AND relative_path=?
	`, rootID, "Artist/Album/01.flac").Scan(&audioID, &recordingID, &releaseTrackID, &contentHash, &sourceFormat); err != nil {
		t.Fatalf("read indexed audio file: %v", err)
	}
	if recordingID == "" || releaseTrackID == "" || contentHash.Valid || sourceFormat != "flac" {
		t.Fatalf("file was not fully normalized: recording=%q releaseTrack=%q hash_valid=%t format=%q",
			recordingID, releaseTrackID, contentHash.Valid, sourceFormat)
	}
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM audio_files WHERE library_root_id=?`, rootID).Scan(&fileCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM file_tags WHERE audio_file_id=?`, audioID).Scan(&tagCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM audio_file_genres WHERE audio_file_id=?`, audioID).Scan(&genreCount); err != nil {
		t.Fatal(err)
	}
	if fileCount != 1 || tagCount < 10 || genreCount != 2 {
		t.Fatalf("expected one file, retained tags and two genres: files=%d tags=%d genres=%d",
			fileCount, tagCount, genreCount)
	}

	var recordingMBID, releaseTrackMBID string
	if err := db.QueryRowContext(ctx, `
		SELECT r.musicbrainz_recording_mbid,rt.musicbrainz_release_track_mbid
		FROM audio_files f
		JOIN recordings r ON r.id=f.recording_id
		JOIN release_tracks rt ON rt.id=f.release_track_id
		WHERE f.id=?
	`, audioID).Scan(&recordingMBID, &releaseTrackMBID); err != nil {
		t.Fatalf("read normalized MusicBrainz links: %v", err)
	}
	if recordingMBID != scanRecordingMBID || releaseTrackMBID != scanReleaseTrackMBID {
		t.Fatalf("MusicBrainz ID mapping wrong: recording=%q releaseTrack=%q",
			recordingMBID, releaseTrackMBID)
	}

	var artistCount, trackCreditParts, albumCreditParts, isrcCount, workCount, discIDCount int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM artists
		WHERE musicbrainz_artist_mbid IN (
			'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa',
			'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb',
			'44444444-4444-4444-8444-444444444444'
		)
	`).Scan(&artistCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM artist_credit_parts p
		JOIN recordings r ON r.artist_credit_id=p.artist_credit_id
		WHERE r.id=?
	`, recordingID).Scan(&trackCreditParts); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM artist_credit_parts p
		JOIN releases r ON r.artist_credit_id=p.artist_credit_id
		WHERE r.musicbrainz_release_mbid=?
	`, scanReleaseMBID).Scan(&albumCreditParts); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM recording_isrcs WHERE recording_id=? AND isrc='USABC2600001'
	`, recordingID).Scan(&isrcCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM recording_works rw
		JOIN works w ON w.id=rw.work_id
		WHERE rw.recording_id=? AND w.musicbrainz_work_mbid='55555555-5555-4555-8555-555555555555'
	`, recordingID).Scan(&workCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM medium_disc_ids d
		JOIN release_tracks rt ON rt.medium_id=d.medium_id
		WHERE rt.musicbrainz_release_track_mbid=? AND d.disc_id='DISC-123456'
	`, scanReleaseTrackMBID).Scan(&discIDCount); err != nil {
		t.Fatal(err)
	}
	if artistCount != 3 || trackCreditParts != 2 || albumCreditParts != 1 ||
		isrcCount != 1 || workCount != 1 || discIDCount != 1 {
		t.Fatalf("normalized contributor IDs missing: artists=%d trackCreditParts=%d albumCreditParts=%d isrc=%d work=%d discID=%d",
			artistCount, trackCreditParts, albumCreditParts, isrcCount, workCount, discIDCount)
	}

	var sourceName, canonicalName, sourceValue string
	if err := db.QueryRowContext(ctx, `
		SELECT source_tag_name,canonical_name,value_text
		FROM file_tags WHERE audio_file_id=? AND source_tag_name='MUSICBRAINZ_TRACKID'
	`, audioID).Scan(&sourceName, &canonicalName, &sourceValue); err != nil {
		t.Fatal(err)
	}
	if sourceName != "MUSICBRAINZ_TRACKID" || canonicalName != "musicbrainz_recordingid" || sourceValue != scanRecordingMBID {
		t.Fatalf("Picard source tag mapping wrong: %s %s %s", sourceName, canonicalName, sourceValue)
	}

	after, err := os.ReadFile(audioPath)
	if err != nil {
		t.Fatal(err)
	}
	afterHash := sha256.Sum256(after)
	if beforeHash != afterHash {
		t.Fatal("scanner modified the original audio file")
	}
	if err := database.CheckIntegrity(ctx, db); err != nil {
		t.Fatalf("database integrity after scan: %v", err)
	}

	second, err := service.ScanRoot(ctx, rootID, Options{})
	if err != nil {
		t.Fatalf("second scan: %v", err)
	}
	if second.FilesSeen != 1 || second.FilesSkipped != 1 || second.FilesAdded != 0 ||
		second.FilesUpdated != 0 || second.FilesMissing != 0 {
		t.Fatalf("unchanged second scan was not incremental: %+v", second)
	}

	if err := taglib.WriteTags(audioPath, map[string][]string{
		"X_SCANNER_FIXTURE": {"updated"},
	}, 0); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(audioPath, future, future); err != nil {
		t.Fatal(err)
	}
	third, err := service.ScanRoot(ctx, rootID, Options{})
	if err != nil {
		t.Fatalf("third scan after changed tag: %v", err)
	}
	if third.FilesUpdated != 1 || third.FilesAdded != 0 {
		t.Fatalf("changed file not detected as update: %+v", third)
	}
	var updatedValue string
	if err := db.QueryRowContext(ctx,
		`SELECT value_text FROM file_tags WHERE audio_file_id=? AND source_tag_name='X_SCANNER_FIXTURE'`,
		audioID).Scan(&updatedValue); err != nil {
		t.Fatal(err)
	}
	if updatedValue != "updated" {
		t.Fatalf("updated tag value=%q", updatedValue)
	}

	var creditsAfterRescan int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM artist_credits`).Scan(&creditsAfterRescan); err != nil {
		t.Fatal(err)
	}
	if creditsAfterRescan != 2 {
		t.Fatalf("repeated scans created duplicate artist credits: got %d want 2", creditsAfterRescan)
	}

	if err := os.Remove(audioPath); err != nil {
		t.Fatal(err)
	}
	fourth, err := service.ScanRoot(ctx, rootID, Options{})
	if err != nil {
		t.Fatalf("scan after file removal: %v", err)
	}
	if fourth.FilesMissing != 1 {
		t.Fatalf("missing file count=%d, want 1", fourth.FilesMissing)
	}
	var status string
	if err := db.QueryRowContext(ctx,
		`SELECT scan_status FROM audio_files WHERE id=?`, audioID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "missing" {
		t.Fatalf("removed file status=%q, want missing", status)
	}
}

func TestScanRootRecordsUnreadableAudioAndDoesNotAbort(t *testing.T) {
	db, rootID := openScannerTestDB(t)
	ctx := context.Background()
	var root string
	if err := db.QueryRowContext(ctx,
		`SELECT configured_path FROM library_roots WHERE id=?`, rootID).Scan(&root); err != nil {
		t.Fatal(err)
	}
	badPath := filepath.Join(root, "bad.flac")
	if err := os.WriteFile(badPath, []byte("not actually FLAC"), 0o644); err != nil {
		t.Fatal(err)
	}
	stats, err := New(db).ScanRoot(ctx, rootID, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Status != "completed" || stats.FilesSeen != 1 || stats.Errors != 1 || stats.FilesAdded != 1 {
		t.Fatalf("unexpected unreadable-file scan stats: %+v", stats)
	}
	var status string
	if err := db.QueryRowContext(ctx,
		`SELECT scan_status FROM audio_files WHERE library_root_id=? AND relative_path='bad.flac'`, rootID,
	).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "unreadable" {
		t.Fatalf("unreadable file status=%q", status)
	}
}

func TestScanRootRejectsSymbolicLinkRoot(t *testing.T) {
	db, rootID := openScannerTestDB(t)
	ctx := context.Background()
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "music-link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE library_roots SET configured_path=? WHERE id=?`, link, rootID); err != nil {
		t.Fatal(err)
	}
	if _, err := New(db).ScanRoot(ctx, rootID, Options{}); err == nil {
		t.Fatal("symlink library root unexpectedly scanned")
	}
	var status string
	if err := db.QueryRowContext(ctx,
		`SELECT status FROM scan_runs ORDER BY started_at DESC LIMIT 1`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "failed" {
		t.Fatalf("scan status=%q, want failed", status)
	}
}

func TestScanRootUsesBoundedConcurrentMetadataReaders(t *testing.T) {
	db, rootID := openScannerTestDB(t)
	ctx := context.Background()
	var root string
	if err := db.QueryRowContext(ctx,
		`SELECT configured_path FROM library_roots WHERE id=?`, rootID).Scan(&root); err != nil {
		t.Fatal(err)
	}

	const trackCount = 4
	for i := 0; i < trackCount; i++ {
		path := filepath.Join(root, "Concurrent Artist", "Concurrent Album", fmt.Sprintf("%02d.flac", i+1))
		makeTaggedFlac(t, path)
		recordingID := fmt.Sprintf("%08x-cccc-4ccc-8ccc-cccccccccccc", i+1)
		releaseTrackID := fmt.Sprintf("%08x-1111-4111-8111-111111111111", i+1)
		if err := taglib.WriteTags(path, map[string][]string{
			taglib.Title:                     {fmt.Sprintf("Concurrent Track %02d", i+1)},
			taglib.TrackNumber:               {fmt.Sprintf("%02d/%02d", i+1, trackCount)},
			taglib.MusicBrainzTrackID:        {recordingID},
			taglib.MusicBrainzReleaseTrackID: {releaseTrackID},
		}, 0); err != nil {
			t.Fatalf("tag concurrent fixture %d: %v", i, err)
		}
	}

	stats, err := New(db).ScanRoot(ctx, rootID, Options{Workers: trackCount})
	if err != nil {
		t.Fatalf("concurrent scan: %v", err)
	}
	if stats.Status != "completed" || stats.FilesSeen != trackCount ||
		stats.FilesAdded != trackCount || stats.Errors != 0 {
		t.Fatalf("unexpected concurrent scan stats: %+v", stats)
	}
	if err := database.CheckIntegrity(ctx, db); err != nil {
		t.Fatalf("database integrity after concurrent scan: %v", err)
	}
}


func TestScanRootUpdatesPrecreatedQueuedRunAndPersistsFinalProgress(t *testing.T) {
	db, rootID := openScannerTestDB(t)
	ctx := context.Background()
	var rootPath string
	if err := db.QueryRowContext(ctx,
		"SELECT configured_path FROM library_roots WHERE id=?", rootID).Scan(&rootPath); err != nil {
		t.Fatal(err)
	}
	makeTaggedFlac(t, filepath.Join(rootPath, "Artist", "Album", "01.flac"))

	runID, err := database.NewID()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.ExecContext(ctx,
		"INSERT INTO scan_runs(id,library_root_id,status,updated_at) VALUES(?,?,'queued',?)",
		runID, rootID, now); err != nil {
		t.Fatal(err)
	}

	stats, err := New(db).ScanRoot(ctx, rootID, Options{RunID: runID})
	if err != nil {
		t.Fatalf("scan queued run: %v", err)
	}
	if stats.RunID != runID || stats.Status != "completed" || stats.FilesSeen != 1 ||
		stats.FilesDiscovered != 1 || stats.FilesAdded != 1 {
		t.Fatalf("unexpected queued-run stats: %+v", stats)
	}

	var storedID, status, updatedAt, currentPath string
	var seen, discovered, added, skipped int64
	if err := db.QueryRowContext(ctx,
		"SELECT id,status,updated_at,current_relative_path,files_seen,files_discovered,files_added,files_skipped FROM scan_runs WHERE id=?",
		runID).Scan(&storedID, &status, &updatedAt, &currentPath,
		&seen, &discovered, &added, &skipped); err != nil {
		t.Fatal(err)
	}
	if storedID != runID || status != "completed" || updatedAt == "" ||
		currentPath != "Artist/Album/01.flac" || seen != 1 || discovered != 1 ||
		added != 1 || skipped != 0 {
		t.Fatalf("unexpected persisted scan progress: id=%q status=%q updated=%q path=%q seen=%d discovered=%d added=%d skipped=%d",
			storedID, status, updatedAt, currentPath, seen, discovered, added, skipped)
	}
}
