package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/VlaK0r/music-server/internal/database"
)

// Repository persists normalized catalogue entities. File-level tag values
// remain independent from normalized artist/release data.
type Repository struct{ db *sql.DB }

func NewRepository(db *sql.DB) *Repository { return &Repository{db: db} }

type ArtistCreditPart struct {
	ArtistID     string
	CreditedName string
	JoinPhrase   string
}

type AudioFile struct {
	LibraryRootID  string
	RelativePath   string
	FileName       string
	FileSizeBytes  int64
	Container      string
	Codec          string
	DurationMS     *int64
	RecordingID    string
	ReleaseTrackID string
}

type FileTag struct {
	AudioFileID   string
	SourceFormat  string
	SourceName    string
	CanonicalName string
	Value         string
	ValueIndex    int
}

func (r *Repository) CreateUser(ctx context.Context, username, passwordHash, role string) (string, error) {
	if strings.TrimSpace(username) == "" || passwordHash == "" {
		return "", fmt.Errorf("username and password hash are required")
	}
	if role == "" {
		role = "owner"
	}
	if role != "owner" && role != "admin" && role != "user" {
		return "", fmt.Errorf("invalid user role %q", role)
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO users(id,username,password_hash,role) VALUES(?,?,?,?)`,
		id, strings.TrimSpace(username), passwordHash, role)
	if err != nil {
		return "", fmt.Errorf("create user: %w", err)
	}
	return id, nil
}

func (r *Repository) CreateLibrary(ctx context.Context, ownerID, name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("library name is required")
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO libraries(id,owner_user_id,name) VALUES(?,?,?)`, id, ownerID, strings.TrimSpace(name))
	if err != nil {
		return "", fmt.Errorf("create library: %w", err)
	}
	return id, nil
}

func (r *Repository) CreateLibraryRoot(ctx context.Context, libraryID, configuredPath, displayName string) (string, error) {
	if !filepath.IsAbs(configuredPath) {
		return "", fmt.Errorf("library root path must be absolute")
	}
	if strings.TrimSpace(displayName) == "" {
		return "", fmt.Errorf("library root display name is required")
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO library_roots(id,library_id,configured_path,display_name) VALUES(?,?,?,?)`,
		id, libraryID, filepath.Clean(configuredPath), strings.TrimSpace(displayName))
	if err != nil {
		return "", fmt.Errorf("create library root: %w", err)
	}
	return id, nil
}

func (r *Repository) CreateArtist(ctx context.Context, name, mbid, sortName string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("artist name is required")
	}
	var normalized any
	if mbid != "" {
		value, err := NormalizeMBID(mbid)
		if err != nil {
			return "", err
		}
		normalized = value
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO artists(id,musicbrainz_artist_mbid,name,sort_name) VALUES(?,?,?,?)`,
		id, normalized, strings.TrimSpace(name), nullableString(sortName))
	if err != nil {
		return "", fmt.Errorf("create artist: %w", err)
	}
	return id, nil
}

func (r *Repository) CreateArtistCredit(ctx context.Context, displayName, sortName string, parts []ArtistCreditPart) (string, error) {
	if strings.TrimSpace(displayName) == "" || len(parts) == 0 {
		return "", fmt.Errorf("artist credit requires a display name and at least one part")
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin artist credit: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO artist_credits(id,display_name,sort_name) VALUES(?,?,?)`,
		id, displayName, nullableString(sortName)); err != nil {
		return "", fmt.Errorf("insert artist credit: %w", err)
	}
	for i, part := range parts {
		if strings.TrimSpace(part.CreditedName) == "" {
			return "", fmt.Errorf("artist credit part %d has an empty credited name", i)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO artist_credit_parts(artist_credit_id,position,artist_id,credited_name,join_phrase) VALUES(?,?,?,?,?)`,
			id, i, nullableString(part.ArtistID), part.CreditedName, part.JoinPhrase); err != nil {
			return "", fmt.Errorf("insert artist credit part %d: %w", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit artist credit: %w", err)
	}
	return id, nil
}

func (r *Repository) CreateRecording(ctx context.Context, title, mbid, artistCreditID string, lengthMS *int64) (string, error) {
	if strings.TrimSpace(title) == "" {
		return "", fmt.Errorf("recording title is required")
	}
	var normalized, credit any
	if mbid != "" {
		value, err := NormalizeMBID(mbid)
		if err != nil {
			return "", err
		}
		normalized = value
	}
	if artistCreditID != "" {
		credit = artistCreditID
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO recordings(id,musicbrainz_recording_mbid,title,artist_credit_id,length_ms) VALUES(?,?,?,?,?)`,
		id, normalized, title, credit, lengthMS)
	if err != nil {
		return "", fmt.Errorf("create recording: %w", err)
	}
	return id, nil
}

func (r *Repository) AddRecordingISRC(ctx context.Context, recordingID, isrc, source string) (string, error) {
	if strings.TrimSpace(isrc) == "" {
		return "", fmt.Errorf("ISRC is required")
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO recording_isrcs(id,recording_id,isrc,source) VALUES(?,?,?,?)`,
		id, recordingID, strings.ToUpper(strings.TrimSpace(isrc)), nullableString(source))
	if err != nil {
		return "", fmt.Errorf("add Recording ISRC: %w", err)
	}
	return id, nil
}

func (r *Repository) CreateReleaseGroup(ctx context.Context, title, mbid, artistCreditID, primaryType string) (string, error) {
	if strings.TrimSpace(title) == "" {
		return "", fmt.Errorf("release group title is required")
	}
	var normalized, credit any
	if mbid != "" {
		value, err := NormalizeMBID(mbid)
		if err != nil {
			return "", err
		}
		normalized = value
	}
	if artistCreditID != "" {
		credit = artistCreditID
	}
	identityStatus := "unmatched"
	if normalized != nil {
		identityStatus = "matched"
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO release_groups(id,musicbrainz_releasegroup_mbid,title,artist_credit_id,primary_type,identity_status) VALUES(?,?,?,?,?,?)`,
		id, normalized, title, credit, nullableString(primaryType), identityStatus)
	if err != nil {
		return "", fmt.Errorf("create release group: %w", err)
	}
	return id, nil
}

func (r *Repository) CreateRelease(ctx context.Context, groupID, title, mbid, artistCreditID, releaseDate string) (string, error) {
	if strings.TrimSpace(title) == "" {
		return "", fmt.Errorf("release title is required")
	}
	var normalized, credit any
	if mbid != "" {
		value, err := NormalizeMBID(mbid)
		if err != nil {
			return "", err
		}
		normalized = value
	}
	if artistCreditID != "" {
		credit = artistCreditID
	}
	identityStatus := "unmatched"
	if normalized != nil {
		identityStatus = "matched"
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO releases(id,release_group_id,musicbrainz_release_mbid,title,artist_credit_id,release_date_text,identity_status) VALUES(?,?,?,?,?,?,?)`,
		id, groupID, normalized, title, credit, nullableString(releaseDate), identityStatus)
	if err != nil {
		return "", fmt.Errorf("create release: %w", err)
	}
	return id, nil
}

func (r *Repository) CreateMedium(ctx context.Context, releaseID string, position int, format, title string) (string, error) {
	if position < 1 {
		return "", fmt.Errorf("medium position must be greater than zero")
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO release_media(id,release_id,position,format,title) VALUES(?,?,?,?,?)`,
		id, releaseID, position, nullableString(format), nullableString(title))
	if err != nil {
		return "", fmt.Errorf("create release medium: %w", err)
	}
	return id, nil
}

func (r *Repository) CreateReleaseTrack(ctx context.Context, mediumID, mbid, recordingID string, position int, trackNumber, title, artistCreditID string, lengthMS *int64) (string, error) {
	if position < 1 || strings.TrimSpace(trackNumber) == "" || strings.TrimSpace(title) == "" {
		return "", fmt.Errorf("release track requires positive position, track number, and title")
	}
	var normalized, recording, credit any
	if mbid != "" {
		value, err := NormalizeMBID(mbid)
		if err != nil {
			return "", err
		}
		normalized = value
	}
	if recordingID != "" {
		recording = recordingID
	}
	if artistCreditID != "" {
		credit = artistCreditID
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO release_tracks(id,medium_id,musicbrainz_release_track_mbid,recording_id,position,track_number_text,title,artist_credit_id,length_ms) VALUES(?,?,?,?,?,?,?,?,?)`,
		id, mediumID, normalized, recording, position, trackNumber, title, credit, lengthMS)
	if err != nil {
		return "", fmt.Errorf("create release track: %w", err)
	}
	return id, nil
}

func (r *Repository) CreateAudioFile(ctx context.Context, item AudioFile) (string, error) {
	clean := filepath.ToSlash(filepath.Clean(item.RelativePath))
	if item.RelativePath == "" || filepath.IsAbs(item.RelativePath) || clean == "." ||
		clean != item.RelativePath || clean == ".." || strings.HasPrefix(clean, "../") ||
		strings.Contains(clean, "\\") || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("audio file path must be a normalized relative path inside a library root")
	}
	if item.FileSizeBytes < 0 {
		return "", fmt.Errorf("file size must not be negative")
	}
	if item.FileName == "" {
		item.FileName = path.Base(clean)
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO audio_files(id,library_root_id,relative_path,file_name,file_size_bytes,
			container_format,audio_codec,duration_ms,recording_id,release_track_id)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		id, item.LibraryRootID, clean, item.FileName, item.FileSizeBytes,
		nullableString(item.Container), nullableString(item.Codec), item.DurationMS,
		nullableString(item.RecordingID), nullableString(item.ReleaseTrackID))
	if err != nil {
		return "", fmt.Errorf("create audio file: %w", err)
	}
	return id, nil
}

func (r *Repository) AddFileTag(ctx context.Context, tag FileTag) (string, error) {
	if tag.AudioFileID == "" || tag.SourceFormat == "" || tag.SourceName == "" {
		return "", fmt.Errorf("file tag requires file ID, source format, and source tag name")
	}
	if tag.ValueIndex < 0 {
		return "", fmt.Errorf("tag value index must not be negative")
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO file_tags(id,audio_file_id,source_format,source_tag_name,canonical_name,value_text,value_index) VALUES(?,?,?,?,?,?,?)`,
		id, tag.AudioFileID, tag.SourceFormat, tag.SourceName, nullableString(tag.CanonicalName), tag.Value, tag.ValueIndex)
	if err != nil {
		return "", fmt.Errorf("add file tag: %w", err)
	}
	return id, nil
}

func (r *Repository) CreatePlaylist(ctx context.Context, ownerID, name, description string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("playlist name is required")
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO playlists(id,owner_user_id,name,description) VALUES(?,?,?,?)`,
		id, ownerID, strings.TrimSpace(name), nullableString(description))
	if err != nil {
		return "", fmt.Errorf("create playlist: %w", err)
	}
	return id, nil
}

func (r *Repository) AddPlaylistItem(ctx context.Context, playlistID, audioFileID string, position int) (string, error) {
	if position < 0 {
		return "", fmt.Errorf("playlist position must not be negative")
	}
	id, err := database.NewID()
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO playlist_items(id,playlist_id,audio_file_id,position) VALUES(?,?,?,?)`,
		id, playlistID, audioFileID, position)
	if err != nil {
		return "", fmt.Errorf("add playlist item: %w", err)
	}
	return id, nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
