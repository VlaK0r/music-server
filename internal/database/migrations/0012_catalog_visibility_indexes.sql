-- Support selective nested catalogue visibility checks.
-- These indexes keep the checks anchored to each recording/track and avoid
-- scanning every indexed audio file for every catalogue row.
CREATE INDEX ix_recordings_artist_credit ON recordings(artist_credit_id,id);
CREATE INDEX ix_release_tracks_artist_credit ON release_tracks(artist_credit_id,id);
CREATE INDEX ix_releases_artist_credit ON releases(artist_credit_id,id);
CREATE INDEX ix_release_groups_artist_credit ON release_groups(artist_credit_id,id);
CREATE INDEX ix_audio_files_track_status_root ON audio_files(release_track_id,scan_status,library_root_id);
CREATE INDEX ix_audio_files_recording_status_root ON audio_files(recording_id,scan_status,library_root_id);
