package scanner

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/VlaK0r/music-server/internal/database"
	"github.com/VlaK0r/music-server/internal/metadata"
)

func persistFileTx(
	ctx context.Context,
	tx *sql.Tx,
	absolutePath string,
	rootID, relativePath string,
	info os.FileInfo,
	runID, scannedAt, artworkDir string,
	file metadata.File,
	artworkProcessed map[string]bool,
) error {
	trackCreditID, err := ensureArtistCredit(ctx, tx, file, false)
	if err != nil {
		return err
	}
	albumCreditID, err := ensureArtistCredit(ctx, tx, file, true)
	if err != nil {
		return err
	}

	recordingID, err := ensureRecording(ctx, tx, file, filepath.Base(relativePath), trackCreditID)
	if err != nil {
		return err
	}
	if recordingID != "" {
		if err := ensureRecordingIdentifiers(ctx, tx, recordingID, file); err != nil {
			return err
		}
	}
	releaseGroupID, err := ensureReleaseGroup(ctx, tx, file, albumCreditID)
	if err != nil {
		return err
	}
	releaseID, err := ensureRelease(ctx, tx, file, releaseGroupID, albumCreditID)
	if err != nil {
		return err
	}
	releaseTrackID, err := ensureReleaseTrack(ctx, tx, file, releaseID, recordingID, trackCreditID, filepath.Base(relativePath))
	if err != nil {
		return err
	}

	fileID, err := database.NewID()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO audio_files(
			id,library_root_id,relative_path,file_name,file_size_bytes,modified_at_ns,
			content_hash_sha256,container_format,audio_codec,duration_ms,bitrate_bps,
			sample_rate_hz,channels,bits_per_sample,recording_id,release_track_id,
			scan_status,last_scanned_at,last_scan_run_id
		) VALUES(?,?,?,?,?,?,NULL,?,?,?,?,?,?,?,?,?,'indexed',?,?)
		ON CONFLICT(library_root_id,relative_path) DO UPDATE SET
			file_name=excluded.file_name,
			file_size_bytes=excluded.file_size_bytes,
			modified_at_ns=excluded.modified_at_ns,
			content_hash_sha256=NULL,
			container_format=excluded.container_format,
			audio_codec=excluded.audio_codec,
			duration_ms=excluded.duration_ms,
			bitrate_bps=excluded.bitrate_bps,
			sample_rate_hz=excluded.sample_rate_hz,
			channels=excluded.channels,
			bits_per_sample=excluded.bits_per_sample,
			recording_id=excluded.recording_id,
			release_track_id=excluded.release_track_id,
			scan_status='indexed',
			last_scanned_at=excluded.last_scanned_at,
			last_scan_run_id=excluded.last_scan_run_id
	`, fileID, rootID, relativePath, filepath.Base(relativePath), info.Size(), info.ModTime().UnixNano(),
		nullable(file.Properties.Container), nullable(file.Properties.Codec),
		nullableInt(file.Properties.DurationMS), nullableInt(file.Properties.BitrateBPS),
		nullableInt(file.Properties.SampleRateHz), nullableInt(file.Properties.Channels),
		nullableInt(file.Properties.BitsPerSample), nullable(recordingID), nullable(releaseTrackID),
		scannedAt, runID)
	if err != nil {
		return fmt.Errorf("upsert audio file: %w", err)
	}

	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM audio_files WHERE library_root_id=? AND relative_path=?`,
		rootID, relativePath).Scan(&fileID); err != nil {
		return fmt.Errorf("read audio file ID after upsert: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM file_tags WHERE audio_file_id=?`, fileID); err != nil {
		return fmt.Errorf("replace file tags: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM audio_file_genres WHERE audio_file_id=?`, fileID); err != nil {
		return fmt.Errorf("replace file genres: %w", err)
	}

	sourceFormat := file.Properties.Container
	if sourceFormat == "" {
		sourceFormat = "unknown"
	}
	for _, tag := range file.Tags {
		tagID, err := database.NewID()
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO file_tags(
				id,audio_file_id,source_format,source_tag_name,canonical_name,value_text,value_index
			) VALUES(?,?,?,?,?,?,?)
		`, tagID, fileID, sourceFormat, tag.SourceName, nullable(tag.CanonicalName), tag.Value, tag.ValueIndex); err != nil {
			return fmt.Errorf("insert source tag %s[%d]: %w", tag.SourceName, tag.ValueIndex, err)
		}
	}

	genres := make([]string, 0)
	seenGenres := make(map[string]struct{})
	for _, name := range append(file.Values("GENRE"), file.Values("GENRES")...) {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if _, exists := seenGenres[key]; exists {
			continue
		}
		seenGenres[key] = struct{}{}
		genres = append(genres, name)
	}
	for position, name := range genres {
		genreID, err := ensureGenre(ctx, tx, name)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO audio_file_genres(audio_file_id,genre_id,position) VALUES(?,?,?)`,
			fileID, genreID, position); err != nil {
			return fmt.Errorf("link genre %q: %w", name, err)
		}
	}

	if file.HasEmbeddedArtwork {
		artworkKey := "directory:" + filepath.ToSlash(filepath.Dir(relativePath))
		if releaseID != "" {
			artworkKey = "release:" + releaseID
		} else if releaseGroupID != "" {
			artworkKey = "release-group:" + releaseGroupID
		}
		if !artworkProcessed[artworkKey] {
			hasArtwork, err := hasReleaseArtwork(ctx, tx, releaseID, releaseGroupID)
			if err != nil {
				return err
			}
			if hasArtwork {
				artworkProcessed[artworkKey] = true
			} else {
				images, err := metadata.ReadEmbeddedArtwork(absolutePath)
				if err != nil {
					return fmt.Errorf("read embedded artwork: %w", err)
				}
				if len(images) > 0 {
					file.Artwork = images
					artworkProcessed[artworkKey] = true
				}
			}
		}
	}

	if err := persistArtwork(ctx, tx, artworkDir, fileID, releaseID, releaseGroupID, file.Artwork); err != nil {
		return err
	}
	return nil
}

func hasReleaseArtwork(ctx context.Context, tx *sql.Tx, releaseID, releaseGroupID string) (bool, error) {
	hasTarget := false
	if releaseID != "" {
		hasTarget = true
		var exists int
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM release_artwork WHERE release_id=?)`,
			releaseID).Scan(&exists); err != nil {
			return false, fmt.Errorf("check Release artwork: %w", err)
		}
		if exists == 0 {
			return false, nil
		}
	}
	if releaseGroupID != "" {
		hasTarget = true
		var exists int
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM release_group_artwork WHERE release_group_id=?)`,
			releaseGroupID).Scan(&exists); err != nil {
			return false, fmt.Errorf("check Release Group artwork: %w", err)
		}
		if exists == 0 {
			return false, nil
		}
	}
	return hasTarget, nil
}

func ensureArtistCredit(ctx context.Context, tx *sql.Tx, file metadata.File, album bool) (string, error) {
	var names, mbids, sortNames []string
	var displayName, sortName string
	if album {
		names = file.Values("ALBUMARTISTS")
		if len(names) == 0 {
			names = file.Values("ALBUMARTIST")
		}
		mbids = file.Identifiers.AlbumArtistMBIDs
		sortNames = file.Values("ALBUMARTISTSORT")
		displayName = firstNonEmpty(file.FirstValue("ALBUMARTIST_CREDIT"), strings.Join(names, ", "), file.FirstValue("ALBUMARTIST"))
		sortName = firstNonEmpty(file.FirstValue("ALBUMARTISTSORT"), displayName)
	} else {
		names = file.Values("ARTISTS")
		if len(names) == 0 {
			names = file.Values("ARTIST")
		}
		mbids = file.Identifiers.ArtistMBIDs
		sortNames = file.Values("ARTISTSORT")
		displayName = firstNonEmpty(file.FirstValue("ARTIST_CREDIT"), strings.Join(names, ", "), file.FirstValue("ARTIST"))
		sortName = firstNonEmpty(file.FirstValue("ARTISTSORT"), displayName)
	}
	hasName := false
	for index := range names {
		names[index] = strings.TrimSpace(names[index])
		if names[index] != "" {
			hasName = true
		}
	}
	if !hasName && displayName != "" {
		names = []string{displayName}
		mbids = nil
		sortNames = nil
	}
	if len(names) == 0 {
		return "", nil
	}
	if displayName == "" {
		displayName = strings.Join(names, ", ")
	}
	if sortName == "" {
		sortName = displayName
	}

	hash := sha256.New()
	_, _ = fmt.Fprintf(hash, "%s\x00%s\x00", displayName, sortName)
	for index, name := range names {
		mbid := ""
		if index < len(mbids) {
			mbid = mbids[index]
		}
		_, _ = fmt.Fprintf(hash, "%d\x00%s\x00%s\x00", index, name, mbid)
	}
	identityKey := hex.EncodeToString(hash.Sum(nil))

	var existingID string
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM artist_credits WHERE identity_key=?`, identityKey).Scan(&existingID)
	if err == nil {
		return existingID, nil
	}
	if err != sql.ErrNoRows {
		return "", fmt.Errorf("look up Artist Credit identity: %w", err)
	}

	creditID, err := database.NewID()
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO artist_credits(id,display_name,sort_name,identity_key) VALUES(?,?,?,?)`,
		creditID, displayName, sortName, identityKey); err != nil {
		return "", fmt.Errorf("create Artist Credit: %w", err)
	}
	for index, name := range names {
		artistID := ""
		artistMBID := ""
		artistSortName := ""
		if index < len(mbids) {
			artistMBID = mbids[index]
		}
		if index < len(sortNames) {
			artistSortName = sortNames[index]
		} else if len(names) == 1 {
			artistSortName = sortName
		}
		if artistMBID != "" {
			artistName := firstNonEmpty(name, artistMBID)
			artistID, err = ensureArtist(ctx, tx, artistMBID, artistName, artistSortName)
			if err != nil {
				return "", err
			}
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO artist_credit_parts(artist_credit_id,position,artist_id,credited_name,join_phrase)
			VALUES(?,?,?,?,?)
		`, creditID, index, nullable(artistID), name, ""); err != nil {
			return "", fmt.Errorf("create Artist Credit part %d: %w", index, err)
		}
	}
	return creditID, nil
}

func ensureArtist(ctx context.Context, tx *sql.Tx, mbid, creditedName, sortName string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM artists WHERE musicbrainz_artist_mbid=?`, mbid).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return "", fmt.Errorf("look up Artist MBID: %w", err)
	}
	id, err = database.NewID()
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO artists(id,musicbrainz_artist_mbid,name,sort_name,identity_source) VALUES(?,?,?,?,'picard')`,
		id, mbid, creditedName, nullable(sortName))
	if err != nil {
		return "", fmt.Errorf("create Artist from Picard tags: %w", err)
	}
	return id, nil
}

func ensureRecording(ctx context.Context, tx *sql.Tx, file metadata.File, fallbackTitle, artistCreditID string) (string, error) {
	mbid := file.Identifiers.RecordingMBID
	if mbid == "" {
		return "", nil
	}
	var id string
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM recordings WHERE musicbrainz_recording_mbid=?`, mbid).Scan(&id)
	if err == nil {
		title := firstNonEmpty(file.FirstValue("TITLE"), strings.TrimSuffix(fallbackTitle, filepath.Ext(fallbackTitle)))
		_, err = tx.ExecContext(ctx,
			`UPDATE recordings SET title=?,length_ms=COALESCE(?,length_ms),artist_credit_id=COALESCE(artist_credit_id,?),identity_source='picard' WHERE id=?`,
			title, nullableInt(file.Properties.DurationMS), nullable(artistCreditID), id)
		if err != nil {
			return "", fmt.Errorf("refresh Recording metadata: %w", err)
		}
		return id, nil
	}
	if err != sql.ErrNoRows {
		return "", fmt.Errorf("look up Recording MBID: %w", err)
	}

	id, err = database.NewID()
	if err != nil {
		return "", err
	}
	title := firstNonEmpty(file.FirstValue("TITLE"), strings.TrimSuffix(fallbackTitle, filepath.Ext(fallbackTitle)))
	_, err = tx.ExecContext(ctx, `
		INSERT INTO recordings(id,musicbrainz_recording_mbid,title,artist_credit_id,length_ms,identity_source)
		VALUES(?,?,?,?,?,'picard')
	`, id, mbid, title, nullable(artistCreditID), nullableInt(file.Properties.DurationMS))
	if err != nil {
		return "", fmt.Errorf("create Recording from Picard tags: %w", err)
	}
	return id, nil
}

func ensureRecordingIdentifiers(ctx context.Context, tx *sql.Tx, recordingID string, file metadata.File) error {
	for _, value := range file.Values("ISRC") {
		isrc := strings.ToUpper(strings.TrimSpace(value))
		if isrc == "" {
			continue
		}
		isrcID, err := database.NewID()
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO recording_isrcs(id,recording_id,isrc,source)
			VALUES(?,?,?,'picard')
			ON CONFLICT(recording_id,isrc) DO NOTHING
		`, isrcID, recordingID, isrc)
		if err != nil {
			return fmt.Errorf("store Recording ISRC %q: %w", isrc, err)
		}
	}
	if workMBID := file.Identifiers.WorkMBID; workMBID != "" {
		var workID string
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM works WHERE musicbrainz_work_mbid=?`, workMBID).Scan(&workID)
		if err == sql.ErrNoRows {
			workID, err = database.NewID()
			if err != nil {
				return err
			}
			title := firstNonEmpty(file.FirstValue("WORK"), file.FirstValue("TITLE"), "Unknown Work")
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO works(id,musicbrainz_work_mbid,title) VALUES(?,?,?)`,
				workID, workMBID, title); err != nil {
				return fmt.Errorf("create Work from Picard tags: %w", err)
			}
		} else if err != nil {
			return fmt.Errorf("look up Work MBID: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO recording_works(recording_id,work_id,position)
			VALUES(?,?,0)
			ON CONFLICT(recording_id,work_id) DO NOTHING
		`, recordingID, workID); err != nil {
			return fmt.Errorf("link Recording to Work: %w", err)
		}
	}
	return nil
}

func ensureReleaseGroup(ctx context.Context, tx *sql.Tx, file metadata.File, artistCreditID string) (string, error) {
	mbid := file.Identifiers.ReleaseGroupMBID
	if mbid == "" {
		return "", nil
	}
	var id string
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM release_groups WHERE musicbrainz_releasegroup_mbid=?`, mbid).Scan(&id)
	if err == nil {
		if artistCreditID != "" {
			if _, err := tx.ExecContext(ctx,
				`UPDATE release_groups SET artist_credit_id=COALESCE(artist_credit_id,?) WHERE id=?`,
				artistCreditID, id); err != nil {
				return "", fmt.Errorf("attach Release Group Artist Credit: %w", err)
			}
		}
		return id, nil
	}
	if err != sql.ErrNoRows {
		return "", fmt.Errorf("look up Release Group MBID: %w", err)
	}
	id, err = database.NewID()
	if err != nil {
		return "", err
	}
	title := firstNonEmpty(file.FirstValue("ALBUM"), file.FirstValue("TITLE"), "Unknown Release Group")
	_, err = tx.ExecContext(ctx, `
		INSERT INTO release_groups(
			id,musicbrainz_releasegroup_mbid,title,artist_credit_id,primary_type,identity_status,identity_source
		) VALUES(?,?,?,?,?,'matched','picard')
	`, id, mbid, title, nullable(artistCreditID), nullable(file.FirstValue("RELEASETYPE")))
	if err != nil {
		return "", fmt.Errorf("create Release Group from Picard tags: %w", err)
	}
	return id, nil
}

func ensureRelease(ctx context.Context, tx *sql.Tx, file metadata.File, releaseGroupID, artistCreditID string) (string, error) {
	mbid := file.Identifiers.ReleaseMBID
	if mbid == "" {
		return "", nil
	}
	var id string
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM releases WHERE musicbrainz_release_mbid=?`, mbid).Scan(&id)
	if err == nil {
		if artistCreditID != "" {
			if _, err := tx.ExecContext(ctx,
				`UPDATE releases SET artist_credit_id=COALESCE(artist_credit_id,?) WHERE id=?`,
				artistCreditID, id); err != nil {
				return "", fmt.Errorf("attach Release Artist Credit: %w", err)
			}
		}
		if releaseGroupID != "" {
			if _, err := tx.ExecContext(ctx, `
				UPDATE releases SET release_group_id=?
				WHERE id=? AND release_group_id<>?
				  AND (SELECT musicbrainz_releasegroup_mbid FROM release_groups WHERE id=releases.release_group_id) IS NULL
			`, releaseGroupID, id, releaseGroupID); err != nil {
				return "", fmt.Errorf("attach Release to matched Release Group: %w", err)
			}
		}
		return id, nil
	}
	if err != sql.ErrNoRows {
		return "", fmt.Errorf("look up Release MBID: %w", err)
	}

	if releaseGroupID == "" {
		releaseGroupID, err = database.NewID()
		if err != nil {
			return "", err
		}
		title := firstNonEmpty(file.FirstValue("ALBUM"), file.FirstValue("TITLE"), "Unknown Release Group")
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO release_groups(id,title,artist_credit_id,identity_status,identity_source)
			VALUES(?,?,?,'unmatched','local')
		`, releaseGroupID, title, nullable(artistCreditID)); err != nil {
			return "", fmt.Errorf("create local Release Group for identified Release: %w", err)
		}
	}

	id, err = database.NewID()
	if err != nil {
		return "", err
	}
	title := firstNonEmpty(file.FirstValue("ALBUM"), file.FirstValue("TITLE"), "Unknown Release")
	_, err = tx.ExecContext(ctx, `
		INSERT INTO releases(
			id,release_group_id,musicbrainz_release_mbid,title,artist_credit_id,release_date_text,
			identity_status,identity_source,country_code,barcode
		) VALUES(?,?,?,?,?,?,'matched','picard',?,?)
	`, id, releaseGroupID, mbid, title, nullable(artistCreditID),
		nullable(file.FirstValue("DATE")), nullable(file.FirstValue("RELEASECOUNTRY")),
		nullable(file.FirstValue("BARCODE")))
	if err != nil {
		return "", fmt.Errorf("create Release from Picard tags: %w", err)
	}
	return id, nil
}

func ensureReleaseTrack(
	ctx context.Context,
	tx *sql.Tx,
	file metadata.File,
	releaseID, recordingID, artistCreditID, fallbackTitle string,
) (string, error) {
	mbid := file.Identifiers.ReleaseTrackMBID
	if mbid == "" {
		return "", nil
	}
	var id, existingMediumID string
	var existingRecordingID sql.NullString
	err := tx.QueryRowContext(ctx, `
		SELECT id,medium_id,recording_id FROM release_tracks
		WHERE musicbrainz_release_track_mbid=?
	`, mbid).Scan(&id, &existingMediumID, &existingRecordingID)
	if err == nil {
		if releaseID != "" {
			var actualReleaseID string
			if err := tx.QueryRowContext(ctx,
				`SELECT release_id FROM release_media WHERE id=?`, existingMediumID,
			).Scan(&actualReleaseID); err != nil {
				return "", fmt.Errorf("read existing Release Track edition: %w", err)
			}
			if actualReleaseID != releaseID {
				return "", nil
			}
		}
		if recordingID != "" && existingRecordingID.Valid && existingRecordingID.String != recordingID {
			return "", nil
		}
		if recordingID != "" && !existingRecordingID.Valid {
			if _, err := tx.ExecContext(ctx,
				`UPDATE release_tracks SET recording_id=? WHERE id=? AND recording_id IS NULL`,
				recordingID, id); err != nil {
				return "", fmt.Errorf("attach Recording to existing Release Track: %w", err)
			}
		}
		if artistCreditID != "" {
			if _, err := tx.ExecContext(ctx,
				`UPDATE release_tracks SET artist_credit_id=COALESCE(artist_credit_id,?) WHERE id=?`,
				artistCreditID, id); err != nil {
				return "", fmt.Errorf("attach Release Track Artist Credit: %w", err)
			}
		}
		return id, nil
	}
	if err != sql.ErrNoRows {
		return "", fmt.Errorf("look up Release Track MBID: %w", err)
	}
	if releaseID == "" {
		return "", nil
	}

	discNumber := parsePositiveNumber(file.FirstValue("DISCNUMBER"), 1)
	trackNumber := parsePositiveNumber(file.FirstValue("TRACKNUMBER"), 1)
	mediumID, err := ensureMedium(ctx, tx, releaseID, discNumber, file.FirstValue("MEDIA"))
	if err != nil {
		return "", err
	}
	if discID := strings.TrimSpace(file.FirstValue("MUSICBRAINZ_DISCID")); discID != "" {
		if err := ensureMediumDiscID(ctx, tx, mediumID, discID); err != nil {
			return "", err
		}
	}
	id, err = database.NewID()
	if err != nil {
		return "", err
	}
	trackText := strings.TrimSpace(file.FirstValue("TRACKNUMBER"))
	if trackText == "" {
		trackText = strconv.Itoa(trackNumber)
	}
	title := firstNonEmpty(file.FirstValue("TITLE"), strings.TrimSuffix(fallbackTitle, filepath.Ext(fallbackTitle)))
	_, err = tx.ExecContext(ctx, `
		INSERT INTO release_tracks(
			id,medium_id,musicbrainz_release_track_mbid,recording_id,position,
			track_number_text,title,artist_credit_id,length_ms
		) VALUES(?,?,?,?,?,?,?,?,?)
	`, id, mediumID, mbid, nullable(recordingID), trackNumber, trackText,
		title, nullable(artistCreditID), nullableInt(file.Properties.DurationMS))
	if err != nil {
		return "", fmt.Errorf("create Release Track from Picard tags: %w", err)
	}
	return id, nil
}

func ensureMedium(ctx context.Context, tx *sql.Tx, releaseID string, position int, format string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM release_media WHERE release_id=? AND position=?`,
		releaseID, position).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return "", fmt.Errorf("look up release medium: %w", err)
	}
	id, err = database.NewID()
	if err != nil {
		return "", err
	}
	title := fmt.Sprintf("Disc %d", position)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO release_media(id,release_id,position,format,title) VALUES(?,?,?,?,?)`,
		id, releaseID, position, nullable(format), title); err != nil {
		return "", fmt.Errorf("create release medium: %w", err)
	}
	return id, nil
}

func ensureMediumDiscID(ctx context.Context, tx *sql.Tx, mediumID, discID string) error {
	var existing string
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM medium_disc_ids WHERE medium_id=? AND disc_id=?`,
		mediumID, discID).Scan(&existing)
	if err == nil {
		return nil
	}
	if err != sql.ErrNoRows {
		return fmt.Errorf("look up medium Disc ID: %w", err)
	}
	id, err := database.NewID()
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO medium_disc_ids(id,medium_id,disc_id,source) VALUES(?,?,?,'picard')`,
		id, mediumID, discID); err != nil {
		return fmt.Errorf("store medium Disc ID: %w", err)
	}
	return nil
}

func ensureGenre(ctx context.Context, tx *sql.Tx, name string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM genres WHERE name=?`, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return "", fmt.Errorf("look up genre: %w", err)
	}
	id, err = database.NewID()
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO genres(id,name) VALUES(?,?) ON CONFLICT(name) DO NOTHING`, id, name); err != nil {
		return "", fmt.Errorf("insert genre: %w", err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT id FROM genres WHERE name=?`, name).Scan(&id); err != nil {
		return "", fmt.Errorf("read inserted genre: %w", err)
	}
	return id, nil
}

func persistArtwork(
	ctx context.Context,
	tx *sql.Tx,
	artworkDir, fileID, releaseID, releaseGroupID string,
	images []metadata.Artwork,
) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM audio_file_artwork WHERE audio_file_id=?`, fileID); err != nil {
		return fmt.Errorf("clear old file artwork links: %w", err)
	}
	for position, image := range images {
		if len(image.Data) == 0 || image.MIMEType == "" {
			continue
		}
		sum := sha256.Sum256(image.Data)
		hash := hex.EncodeToString(sum[:])
		extension := artworkExtension(image.MIMEType)
		relativePath := filepath.ToSlash(filepath.Join(hash[:2], hash+extension))
		cachePath := filepath.Join(artworkDir, filepath.FromSlash(relativePath))
		if err := writeArtworkAtomically(cachePath, image.Data); err != nil {
			return fmt.Errorf("cache embedded artwork: %w", err)
		}

		artworkID, err := database.NewID()
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO artwork_assets(id,sha256,mime_type,width,height,file_size_bytes,cache_relative_path)
			VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(sha256) DO NOTHING
		`, artworkID, hash, image.MIMEType, image.Width, image.Height, len(image.Data), relativePath); err != nil {
			return fmt.Errorf("register embedded artwork: %w", err)
		}
		if err := tx.QueryRowContext(ctx,
			`SELECT id FROM artwork_assets WHERE sha256=?`, hash).Scan(&artworkID); err != nil {
			return fmt.Errorf("read registered artwork ID: %w", err)
		}

		artworkType := normalizeArtworkType(image.Type)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO audio_file_artwork(audio_file_id,artwork_id,artwork_type,position)
			VALUES(?,?,?,?)
			ON CONFLICT(audio_file_id,artwork_id,artwork_type) DO UPDATE SET position=excluded.position
		`, fileID, artworkID, artworkType, position); err != nil {
			return fmt.Errorf("link artwork to audio file: %w", err)
		}
		if releaseID != "" {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO release_artwork(release_id,artwork_id,source,position)
				VALUES(?,?,'embedded',?)
				ON CONFLICT(release_id,artwork_id) DO UPDATE SET source='embedded',position=excluded.position
			`, releaseID, artworkID, position); err != nil {
				return fmt.Errorf("link artwork to Release: %w", err)
			}
		}
		if releaseGroupID != "" {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO release_group_artwork(release_group_id,artwork_id,source,position)
				VALUES(?,?,'embedded',?)
				ON CONFLICT(release_group_id,artwork_id) DO UPDATE SET source='embedded',position=excluded.position
			`, releaseGroupID, artworkID, position); err != nil {
				return fmt.Errorf("link artwork to Release Group: %w", err)
			}
		}
	}
	return nil
}

func writeArtworkAtomically(path string, data []byte) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect artwork cache file: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create artwork cache directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".artwork-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary artwork file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write artwork cache: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync artwork cache: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close artwork cache: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		if _, statErr := os.Stat(path); statErr == nil {
			return nil
		}
		return fmt.Errorf("publish artwork cache file: %w", err)
	}
	return nil
}

func artworkExtension(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ".bin"
	}
}

func normalizeArtworkType(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "front cover", "front":
		return "front"
	case "back cover", "back":
		return "back"
	case "artist", "lead artist", "artist/performer":
		return "artist"
	default:
		return "other"
	}
}

func persistUnreadableTx(
	ctx context.Context,
	tx *sql.Tx,
	rootID, relativePath string,
	info os.FileInfo,
	runID, scannedAt string,
) error {
	id, err := database.NewID()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO audio_files(
			id,library_root_id,relative_path,file_name,file_size_bytes,modified_at_ns,
			scan_status,last_scanned_at,last_scan_run_id
		) VALUES(?,?,?,?,?,?,'unreadable',?,?)
		ON CONFLICT(library_root_id,relative_path) DO UPDATE SET
			file_name=excluded.file_name,
			file_size_bytes=excluded.file_size_bytes,
			modified_at_ns=excluded.modified_at_ns,
			scan_status='unreadable',
			content_hash_sha256=NULL,
			last_scanned_at=excluded.last_scanned_at,
			last_scan_run_id=excluded.last_scan_run_id
	`, id, rootID, relativePath, filepath.Base(relativePath), info.Size(),
		info.ModTime().UnixNano(), scannedAt, runID)
	if err != nil {
		return fmt.Errorf("store unreadable file: %w", err)
	}
	return nil
}

func parsePositiveNumber(value string, fallback int) int {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	if before, _, ok := strings.Cut(value, "/"); ok {
		value = before
	}
	number, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || number < 1 {
		return fallback
	}
	return number
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableInt(value int64) any {
	if value <= 0 {
		return nil
	}
	return value
}
