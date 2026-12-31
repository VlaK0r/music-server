-- Initial Music library schema. Audio source files are always read-only.
CREATE TABLE server_settings (
  setting_key TEXT PRIMARY KEY NOT NULL,
  setting_value TEXT NOT NULL,
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE TABLE users (
  id TEXT PRIMARY KEY NOT NULL,
  username TEXT NOT NULL COLLATE NOCASE UNIQUE,
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT 'owner' CHECK(role IN ('owner','admin','user')),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE TABLE libraries (
  id TEXT PRIMARY KEY NOT NULL,
  owner_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  name TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  UNIQUE(owner_user_id,name)
);
CREATE TABLE library_access (
  library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  permission TEXT NOT NULL CHECK(permission IN ('read','write','admin')),
  PRIMARY KEY(library_id,user_id)
);
CREATE TABLE library_roots (
  id TEXT PRIMARY KEY NOT NULL,
  library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  configured_path TEXT NOT NULL,
  display_name TEXT NOT NULL,
  is_enabled INTEGER NOT NULL DEFAULT 1 CHECK(is_enabled IN (0,1)),
  UNIQUE(library_id,configured_path)
);

CREATE TABLE artists (
  id TEXT PRIMARY KEY NOT NULL,
  musicbrainz_artist_mbid TEXT,
  name TEXT NOT NULL,
  sort_name TEXT,
  disambiguation TEXT,
  artist_type TEXT,
  identity_source TEXT NOT NULL DEFAULT 'local'
);
CREATE TABLE artist_credits (
  id TEXT PRIMARY KEY NOT NULL,
  display_name TEXT NOT NULL,
  sort_name TEXT
);
CREATE TABLE artist_credit_parts (
  artist_credit_id TEXT NOT NULL REFERENCES artist_credits(id) ON DELETE CASCADE,
  position INTEGER NOT NULL CHECK(position >= 0),
  artist_id TEXT REFERENCES artists(id) ON DELETE SET NULL,
  credited_name TEXT NOT NULL,
  join_phrase TEXT NOT NULL DEFAULT '',
  PRIMARY KEY(artist_credit_id,position)
);
CREATE TABLE recordings (
  id TEXT PRIMARY KEY NOT NULL,
  musicbrainz_recording_mbid TEXT,
  title TEXT NOT NULL,
  artist_credit_id TEXT REFERENCES artist_credits(id) ON DELETE SET NULL,
  length_ms INTEGER CHECK(length_ms IS NULL OR length_ms >= 0),
  disambiguation TEXT,
  identity_source TEXT NOT NULL DEFAULT 'local'
);
CREATE TABLE recording_isrcs (
  id TEXT PRIMARY KEY NOT NULL,
  recording_id TEXT NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
  isrc TEXT NOT NULL,
  source TEXT,
  UNIQUE(recording_id,isrc)
);
CREATE TABLE release_groups (
  id TEXT PRIMARY KEY NOT NULL,
  musicbrainz_releasegroup_mbid TEXT,
  title TEXT NOT NULL,
  artist_credit_id TEXT REFERENCES artist_credits(id) ON DELETE SET NULL,
  primary_type TEXT,
  identity_status TEXT NOT NULL DEFAULT 'unmatched'
    CHECK(identity_status IN ('unmatched','matched','conflict','manually_confirmed')),
  identity_source TEXT NOT NULL DEFAULT 'local',
  disambiguation TEXT
);
CREATE TABLE release_group_secondary_types (
  release_group_id TEXT NOT NULL REFERENCES release_groups(id) ON DELETE CASCADE,
  secondary_type TEXT NOT NULL,
  position INTEGER NOT NULL CHECK(position >= 0),
  PRIMARY KEY(release_group_id,position),
  UNIQUE(release_group_id,secondary_type)
);
CREATE TABLE releases (
  id TEXT PRIMARY KEY NOT NULL,
  release_group_id TEXT NOT NULL REFERENCES release_groups(id) ON DELETE RESTRICT,
  musicbrainz_release_mbid TEXT,
  title TEXT NOT NULL,
  artist_credit_id TEXT REFERENCES artist_credits(id) ON DELETE SET NULL,
  release_date_text TEXT,
  country_code TEXT,
  status TEXT,
  barcode TEXT,
  packaging TEXT,
  disambiguation TEXT,
  identity_status TEXT NOT NULL DEFAULT 'unmatched'
    CHECK(identity_status IN ('unmatched','matched','conflict','manually_confirmed')),
  identity_source TEXT NOT NULL DEFAULT 'local'
);
CREATE TABLE release_labels (
  id TEXT PRIMARY KEY NOT NULL,
  release_id TEXT NOT NULL REFERENCES releases(id) ON DELETE CASCADE,
  label_name TEXT NOT NULL,
  label_mbid TEXT,
  catalog_number TEXT,
  position INTEGER NOT NULL DEFAULT 0 CHECK(position >= 0)
);
CREATE TABLE release_media (
  id TEXT PRIMARY KEY NOT NULL,
  release_id TEXT NOT NULL REFERENCES releases(id) ON DELETE CASCADE,
  position INTEGER NOT NULL CHECK(position > 0),
  format TEXT,
  title TEXT,
  UNIQUE(release_id,position)
);
CREATE TABLE medium_disc_ids (
  id TEXT PRIMARY KEY NOT NULL,
  medium_id TEXT NOT NULL REFERENCES release_media(id) ON DELETE CASCADE,
  disc_id TEXT NOT NULL,
  source TEXT
);
CREATE TABLE release_tracks (
  id TEXT PRIMARY KEY NOT NULL,
  medium_id TEXT NOT NULL REFERENCES release_media(id) ON DELETE CASCADE,
  musicbrainz_release_track_mbid TEXT,
  recording_id TEXT REFERENCES recordings(id) ON DELETE RESTRICT,
  position INTEGER NOT NULL CHECK(position > 0),
  track_number_text TEXT NOT NULL,
  title TEXT NOT NULL,
  artist_credit_id TEXT REFERENCES artist_credits(id) ON DELETE SET NULL,
  length_ms INTEGER CHECK(length_ms IS NULL OR length_ms >= 0),
  UNIQUE(medium_id,position)
);
CREATE TABLE works (
  id TEXT PRIMARY KEY NOT NULL,
  musicbrainz_work_mbid TEXT,
  title TEXT NOT NULL,
  disambiguation TEXT
);
CREATE TABLE recording_works (
  recording_id TEXT NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
  work_id TEXT NOT NULL REFERENCES works(id) ON DELETE RESTRICT,
  position INTEGER NOT NULL DEFAULT 0 CHECK(position >= 0),
  PRIMARY KEY(recording_id,work_id)
);

CREATE TABLE audio_files (
  id TEXT PRIMARY KEY NOT NULL,
  library_root_id TEXT NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
  relative_path TEXT NOT NULL CHECK(length(relative_path)>0 AND substr(relative_path,1,1)<>'/'),
  file_name TEXT NOT NULL,
  file_size_bytes INTEGER NOT NULL CHECK(file_size_bytes>=0),
  modified_at_ns INTEGER,
  content_hash_sha256 TEXT,
  container_format TEXT,
  audio_codec TEXT,
  duration_ms INTEGER CHECK(duration_ms IS NULL OR duration_ms>=0),
  bitrate_bps INTEGER CHECK(bitrate_bps IS NULL OR bitrate_bps>=0),
  sample_rate_hz INTEGER CHECK(sample_rate_hz IS NULL OR sample_rate_hz>0),
  channels INTEGER CHECK(channels IS NULL OR channels>0),
  bits_per_sample INTEGER CHECK(bits_per_sample IS NULL OR bits_per_sample>0),
  recording_id TEXT REFERENCES recordings(id) ON DELETE SET NULL,
  release_track_id TEXT REFERENCES release_tracks(id) ON DELETE SET NULL,
  scan_status TEXT NOT NULL DEFAULT 'indexed'
    CHECK(scan_status IN ('indexed','unreadable','unsupported','missing')),
  last_scanned_at TEXT,
  UNIQUE(library_root_id,relative_path)
);
CREATE TABLE file_tags (
  id TEXT PRIMARY KEY NOT NULL,
  audio_file_id TEXT NOT NULL REFERENCES audio_files(id) ON DELETE CASCADE,
  source_format TEXT NOT NULL,
  source_tag_name TEXT NOT NULL,
  canonical_name TEXT,
  value_text TEXT NOT NULL,
  value_index INTEGER NOT NULL DEFAULT 0 CHECK(value_index>=0),
  description TEXT,
  language TEXT
);
CREATE TABLE genres (
  id TEXT PRIMARY KEY NOT NULL,
  name TEXT NOT NULL COLLATE NOCASE UNIQUE
);
CREATE TABLE audio_file_genres (
  audio_file_id TEXT NOT NULL REFERENCES audio_files(id) ON DELETE CASCADE,
  genre_id TEXT NOT NULL REFERENCES genres(id) ON DELETE RESTRICT,
  position INTEGER NOT NULL DEFAULT 0 CHECK(position>=0),
  PRIMARY KEY(audio_file_id,genre_id),
  UNIQUE(audio_file_id,position)
);
CREATE TABLE artwork_assets (
  id TEXT PRIMARY KEY NOT NULL,
  sha256 TEXT NOT NULL UNIQUE,
  mime_type TEXT NOT NULL,
  width INTEGER CHECK(width IS NULL OR width>0),
  height INTEGER CHECK(height IS NULL OR height>0),
  file_size_bytes INTEGER NOT NULL CHECK(file_size_bytes>=0),
  cache_relative_path TEXT NOT NULL
);
CREATE TABLE audio_file_artwork (
  audio_file_id TEXT NOT NULL REFERENCES audio_files(id) ON DELETE CASCADE,
  artwork_id TEXT NOT NULL REFERENCES artwork_assets(id) ON DELETE RESTRICT,
  artwork_type TEXT NOT NULL DEFAULT 'front'
    CHECK(artwork_type IN ('front','back','artist','other')),
  position INTEGER NOT NULL DEFAULT 0 CHECK(position>=0),
  PRIMARY KEY(audio_file_id,artwork_id,artwork_type)
);
CREATE TABLE release_group_artwork (
  release_group_id TEXT NOT NULL REFERENCES release_groups(id) ON DELETE CASCADE,
  artwork_id TEXT NOT NULL REFERENCES artwork_assets(id) ON DELETE RESTRICT,
  source TEXT NOT NULL DEFAULT 'local',
  position INTEGER NOT NULL DEFAULT 0 CHECK(position>=0),
  PRIMARY KEY(release_group_id,artwork_id)
);
CREATE TABLE release_artwork (
  release_id TEXT NOT NULL REFERENCES releases(id) ON DELETE CASCADE,
  artwork_id TEXT NOT NULL REFERENCES artwork_assets(id) ON DELETE RESTRICT,
  source TEXT NOT NULL DEFAULT 'local',
  position INTEGER NOT NULL DEFAULT 0 CHECK(position>=0),
  PRIMARY KEY(release_id,artwork_id)
);
CREATE TABLE playlists (
  id TEXT PRIMARY KEY NOT NULL,
  owner_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  description TEXT
);
CREATE TABLE playlist_items (
  id TEXT PRIMARY KEY NOT NULL,
  playlist_id TEXT NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
  audio_file_id TEXT NOT NULL REFERENCES audio_files(id) ON DELETE CASCADE,
  position INTEGER NOT NULL CHECK(position>=0),
  added_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  UNIQUE(playlist_id,position)
);
CREATE TABLE user_settings (
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  setting_key TEXT NOT NULL,
  setting_value TEXT NOT NULL,
  PRIMARY KEY(user_id,setting_key)
);
CREATE TABLE client_devices (
  id TEXT PRIMARY KEY NOT NULL,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  device_name TEXT NOT NULL,
  platform TEXT NOT NULL,
  last_seen_at TEXT
);
CREATE TABLE auth_sessions (
  id TEXT PRIMARY KEY NOT NULL,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  client_device_id TEXT REFERENCES client_devices(id) ON DELETE SET NULL,
  token_hash TEXT NOT NULL UNIQUE,
  expires_at TEXT NOT NULL,
  revoked_at TEXT
);
CREATE TABLE scan_runs (
  id TEXT PRIMARY KEY NOT NULL,
  library_root_id TEXT NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
  status TEXT NOT NULL CHECK(status IN ('queued','running','completed','failed','cancelled')),
  started_at TEXT,
  finished_at TEXT,
  files_seen INTEGER NOT NULL DEFAULT 0 CHECK(files_seen>=0),
  files_added INTEGER NOT NULL DEFAULT 0 CHECK(files_added>=0),
  files_updated INTEGER NOT NULL DEFAULT 0 CHECK(files_updated>=0),
  files_missing INTEGER NOT NULL DEFAULT 0 CHECK(files_missing>=0),
  errors_count INTEGER NOT NULL DEFAULT 0 CHECK(errors_count>=0),
  last_error TEXT
);
CREATE TABLE scan_errors (
  id TEXT PRIMARY KEY NOT NULL,
  scan_run_id TEXT NOT NULL REFERENCES scan_runs(id) ON DELETE CASCADE,
  relative_path TEXT,
  error_code TEXT NOT NULL,
  message TEXT NOT NULL
);
