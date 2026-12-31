-- Query indexes and cross-entity integrity constraints.
CREATE UNIQUE INDEX ux_users_single_owner ON users(role) WHERE role='owner';
CREATE UNIQUE INDEX ux_artists_mbid ON artists(musicbrainz_artist_mbid) WHERE musicbrainz_artist_mbid IS NOT NULL;
CREATE UNIQUE INDEX ux_recordings_mbid ON recordings(musicbrainz_recording_mbid) WHERE musicbrainz_recording_mbid IS NOT NULL;
CREATE UNIQUE INDEX ux_release_groups_mbid ON release_groups(musicbrainz_releasegroup_mbid) WHERE musicbrainz_releasegroup_mbid IS NOT NULL;
CREATE UNIQUE INDEX ux_releases_mbid ON releases(musicbrainz_release_mbid) WHERE musicbrainz_release_mbid IS NOT NULL;
CREATE UNIQUE INDEX ux_release_tracks_mbid ON release_tracks(musicbrainz_release_track_mbid) WHERE musicbrainz_release_track_mbid IS NOT NULL;
CREATE UNIQUE INDEX ux_works_mbid ON works(musicbrainz_work_mbid) WHERE musicbrainz_work_mbid IS NOT NULL;
CREATE INDEX ix_audio_files_recording ON audio_files(recording_id);
CREATE INDEX ix_audio_files_release_track ON audio_files(release_track_id);
CREATE INDEX ix_audio_files_root ON audio_files(library_root_id);
CREATE INDEX ix_file_tags_file_name ON file_tags(audio_file_id,canonical_name,value_index);
CREATE INDEX ix_file_tags_name_value ON file_tags(canonical_name,value_text);
CREATE INDEX ix_release_tracks_recording ON release_tracks(recording_id);
CREATE INDEX ix_release_media_release ON release_media(release_id,position);
CREATE INDEX ix_playlist_items_order ON playlist_items(playlist_id,position);
CREATE INDEX ix_playlist_items_file ON playlist_items(audio_file_id);
CREATE INDEX ix_scan_runs_root ON scan_runs(library_root_id,started_at);

CREATE TRIGGER trg_audio_file_recording_insert
BEFORE INSERT ON audio_files
WHEN NEW.recording_id IS NOT NULL AND NEW.release_track_id IS NOT NULL
BEGIN
  SELECT CASE
    WHEN (SELECT recording_id FROM release_tracks WHERE id=NEW.release_track_id) IS NOT NULL
      AND (SELECT recording_id FROM release_tracks WHERE id=NEW.release_track_id) <> NEW.recording_id
    THEN RAISE(ABORT,'audio file Recording does not match Release Track Recording')
  END;
END;

CREATE TRIGGER trg_audio_file_recording_update
BEFORE UPDATE OF recording_id,release_track_id ON audio_files
WHEN NEW.recording_id IS NOT NULL AND NEW.release_track_id IS NOT NULL
BEGIN
  SELECT CASE
    WHEN (SELECT recording_id FROM release_tracks WHERE id=NEW.release_track_id) IS NOT NULL
      AND (SELECT recording_id FROM release_tracks WHERE id=NEW.release_track_id) <> NEW.recording_id
    THEN RAISE(ABORT,'audio file Recording does not match Release Track Recording')
  END;
END;
