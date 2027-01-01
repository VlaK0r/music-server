-- Indexes supporting bounded catalogue browsing and lookup on large libraries.
CREATE INDEX ix_artists_name ON artists(name COLLATE NOCASE,id);
CREATE INDEX ix_artists_sort_name ON artists(sort_name COLLATE NOCASE,id);
CREATE INDEX ix_artist_credit_parts_artist ON artist_credit_parts(artist_id,artist_credit_id);
CREATE INDEX ix_release_groups_title ON release_groups(title COLLATE NOCASE,id);
CREATE INDEX ix_releases_group_date ON releases(release_group_id,release_date_text);
CREATE INDEX ix_releases_title ON releases(title COLLATE NOCASE,id);
CREATE INDEX ix_release_tracks_title ON release_tracks(title COLLATE NOCASE,id);
CREATE INDEX ix_audio_files_status_filename ON audio_files(scan_status,file_name COLLATE NOCASE,id);
CREATE INDEX ix_audio_files_codec_container ON audio_files(scan_status,audio_codec,container_format);
CREATE INDEX ix_genres_name ON genres(name COLLATE NOCASE,id);
CREATE INDEX ix_audio_file_genres_genre_file ON audio_file_genres(genre_id,audio_file_id);
CREATE INDEX ix_file_tags_file_order ON file_tags(audio_file_id,canonical_name,source_tag_name,value_index,id);
