-- Support owner-scoped playlist browsing and reverse lookup by audio file.
CREATE INDEX IF NOT EXISTS ix_playlists_owner_name
    ON playlists(owner_user_id, name COLLATE NOCASE, id);

CREATE INDEX IF NOT EXISTS ix_playlist_items_audio_file
    ON playlist_items(audio_file_id);
