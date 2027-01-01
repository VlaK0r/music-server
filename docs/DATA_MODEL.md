# Music Library Data Model

**Document version:** 0.6  
**Status:** Implemented in SQLite migrations 0001–0005  
**Database target:** SQLite

## 1. Purpose and design boundary

This document defines the server's own catalogue model. It is inspired by the entity relationships used by MusicBrainz, but it is **not** a copy of the complete MusicBrainz database.

The server indexes files the owner actually has. It must preserve the distinction between:

1. A physical audio file stored on disk.
2. A recording represented by that file.
3. A track's position on a particular release medium.
4. A particular release/edition.
5. The broader album concept that groups editions.

These are not interchangeable. In MusicBrainz, one Recording can be referenced by multiple Release Tracks; a Release is a particular issued product; and a Release Group groups editions of the same broader album concept. See the [MusicBrainz database overview](https://musicbrainz.org/doc/MusicBrainz_Database), [Recording](https://musicbrainz.org/doc/Recording), [Release](https://musicbrainz.org/doc/Release), and [Release Group](https://musicbrainz.org/doc/Release_Group) documentation.

## 2. Core modelling rules

- Local primary keys are opaque IDs owned by this application. They are never MusicBrainz IDs.
- MusicBrainz IDs are optional external identifiers. Missing MBIDs must not prevent a file from being indexed or played.
- A file is not a Recording, and a Recording is not a Release Track.
- A Release Track belongs to one medium; a medium belongs to one release.
- Every known Release Track points to one Recording. An incomplete local tracklist may temporarily have no Recording linked.
- A Recording may be referenced by many Release Tracks.
- Multiple local audio files may represent the same Recording, for example different encodings or duplicate copies.
- A local album grouping is not automatically asserted to be an authoritative MusicBrainz Release Group.
- Tags are stored per physical file because different copies of the same Recording can contain different metadata.
- Original music files are read-only in the MVP.

## 3. Entity relationship overview

```mermaid
erDiagram
    USERS ||--o{ LIBRARIES : owns
    LIBRARIES ||--o{ LIBRARY_ROOTS : contains
    LIBRARY_ROOTS ||--o{ AUDIO_FILES : indexes

    AUDIO_FILES }o--o| RECORDINGS : represents
    AUDIO_FILES }o--o| RELEASE_TRACKS : matches
    AUDIO_FILES ||--o{ FILE_TAGS : contains
    AUDIO_FILES ||--o{ AUDIO_FILE_GENRES : classified_as

    RELEASE_GROUPS ||--o{ RELEASES : groups
    RELEASES ||--|{ RELEASE_MEDIA : contains
    RELEASE_MEDIA ||--o{ RELEASE_TRACKS : lists
    RELEASE_TRACKS }o--o| RECORDINGS : references

    ARTISTS ||--o{ ARTIST_CREDIT_PARTS : credited_as
    ARTIST_CREDITS ||--|{ ARTIST_CREDIT_PARTS : contains
    RECORDINGS }o--o| ARTIST_CREDITS : credited_to
    RELEASES }o--o| ARTIST_CREDITS : credited_to
    RELEASE_GROUPS }o--o| ARTIST_CREDITS : credited_to
    RELEASE_TRACKS }o--o| ARTIST_CREDITS : credited_to

    RECORDINGS ||--o{ RECORDING_WORKS : based_on
    WORKS ||--o{ RECORDING_WORKS : describes

    USERS ||--o{ PLAYBACK_QUEUES : owns
    PLAYBACK_QUEUES ||--o{ PLAYBACK_QUEUE_ITEMS : contains
    AUDIO_FILES ||--o{ PLAYBACK_QUEUE_ITEMS : selected_as
    CLIENT_DEVICES ||--o| DEVICE_ACTIVE_QUEUES : selects
    PLAYBACK_QUEUES ||--o{ DEVICE_ACTIVE_QUEUES : active_on
    CLIENT_DEVICES ||--o{ DEVICE_PLAYBACK_STATE : stores
    PLAYBACK_QUEUES ||--o{ DEVICE_PLAYBACK_STATE : remembers_state
```

The diagram is conceptual. Optional foreign keys are shown with optional cardinality; implementation constraints are described below.

## 4. Identity strategy

### 4.1 Local IDs

Every application-owned entity receives an opaque local ID (UUID text is the proposed representation). API routes use these IDs.

A local ID remains stable if a MusicBrainz match is later added, corrected, or removed.

### 4.2 MusicBrainz IDs

Store recognized MBIDs in dedicated nullable columns on the corresponding entities:

| Application entity | External MBID |
|---|---|
| `artists` | Artist MBID |
| `recordings` | Recording MBID |
| `release_groups` | Release Group MBID |
| `releases` | Release MBID |
| `release_tracks` | Release Track MBID |
| `works` | Work MBID |

Use a unique partial index for each MBID column where the value is not NULL. Store a canonical lower-case UUID representation with hyphens. When a tag reader encounters a valid 32-hex-character compact form or a 36-character hyphenated form, it may normalize it for matching; the original tag value must still be retained unchanged in `file_tags`. Invalid or ambiguous values remain raw tags and must not be promoted to entity identity.

MusicBrainz documents MBIDs as UUID-based identifiers. A MusicBrainz entity may have redirected IDs after merges, so an MBID is an external identity reference, not the local database primary key. See [MusicBrainz Identifier](https://musicbrainz.org/doc/MusicBrainz_Identifier).

### 4.3 Tag-name distinction for Picard

Picard's internal tag names do not always match the physical field name stored in every format:

| Picard internal name | Meaning | Example physical mapping |
|---|---|---|
| `musicbrainz_recordingid` | Recording MBID | Vorbis: `MUSICBRAINZ_TRACKID`; ID3: MusicBrainz UFID |
| `musicbrainz_trackid` | Release Track MBID | Vorbis: `MUSICBRAINZ_RELEASETRACKID`; ID3: `TXXX:MusicBrainz Release Track Id` |
| `musicbrainz_albumid` | Release MBID | Vorbis: `MUSICBRAINZ_ALBUMID` |
| `musicbrainz_releasegroupid` | Release Group MBID | Vorbis: `MUSICBRAINZ_RELEASEGROUPID` |
| `musicbrainz_artistid` | Track artist MBIDs | Vorbis: `MUSICBRAINZ_ARTISTID` |
| `musicbrainz_albumartistid` | Release artist MBIDs | Vorbis: `MUSICBRAINZ_ALBUMARTISTID` |

The exact source frame/key varies by format and is mapped by a format adapter. Do not infer identity from a raw key name alone without considering its format and Picard mapping. See the official [Picard basic tags](https://picard-docs.musicbrainz.org/en/latest/variables/tags_basic.html) and [tag mapping](https://picard-docs.musicbrainz.org/en/latest/appendices/tag_mapping.html).

## 5. Tables

The following describes the implemented initial SQLite schema. Exact constraints and indexes live in `internal/database/migrations/0001_core.sql`, `0002_indexes_and_integrity.sql`, and `0003_release_track_integrity.sql`; the Go migration runner records SHA-256 checksums in `schema_migrations`.

### 5.1 Server identity, ownership, and library roots

#### `server_settings`

- `setting_key` — primary key
- `setting_value`
- `updated_at`

The `server_id` value is generated once and remains stable if the server is reached through different LAN, Internet, or VPN addresses.

#### `users`

- `id` — local primary key
- `username` — unique login name
- `password_hash` — password hash; never plaintext
- `role` — owner/admin/user, with only owner used in MVP
- `created_at`, `updated_at`

The initial setup flow creates one owner. Public registration is disabled.

#### `libraries`

- `id`
- `owner_user_id` — FK to users
- `name`
- `created_at`, `updated_at`

A library is a logical collection and may contain more than one filesystem root.

#### `library_access`

- `library_id` — FK to libraries
- `user_id` — FK to users
- `permission` — `read`, `write`, or `admin`

The owner relationship exists in `libraries.owner_user_id`; this join table is the future-compatible mechanism for granting other users access.

#### `library_roots`

- `id`
- `library_id` — FK to libraries
- `configured_path` — server-side path, never exposed in public API responses
- `display_name`
- `is_enabled`
- `created_at`, `updated_at`

A root is the security boundary for file resolution. Every stored file path is relative to exactly one configured root.

### 5.2 Physical audio files

#### `audio_files`

One row represents one file discovered on disk.

- `id`
- `library_root_id` — FK to library_roots
- `relative_path` — normalized path relative to the root
- `file_name`
- `file_size_bytes`
- `modified_at_ns` or equivalent high-resolution modification time
- `content_hash_sha256` — nullable; compute on demand or during an explicit verification pass, not necessarily during every scan
- `container_format` — e.g. FLAC, MP3, MP4/M4A, Ogg, WAV
- `audio_codec` — e.g. FLAC, MPEG Audio, AAC, Opus, Vorbis, PCM
- `duration_ms`
- `bitrate_bps` — nullable
- `sample_rate_hz` — nullable
- `channels` — nullable
- `bits_per_sample` — nullable
- `recording_id` — nullable FK to recordings
- `release_track_id` — nullable FK to release_tracks
- `scan_status`, `last_scanned_at`
- `last_scan_run_id` — FK to the scan run that last observed this file
- `created_at`, `updated_at`

Constraints and behavior:

- Unique: (`library_root_id`, `relative_path`).
- The path is never supplied by a client to select a file; clients use the opaque file ID.
- Resolve paths under the configured root and reject path traversal and symlink escapes.
- A file may exist without a recognized Recording or Release Track.
- Several files may point to the same Recording and/or Release Track.
- If both `recording_id` and `release_track_id` are populated, application validation must ensure the linked Release Track references the same Recording.
- A rescan updates file facts without changing the source file.

A file's technical properties are not text tags and are stored separately.

### 5.3 Recordings

#### `recordings`

One row represents a distinct recording concept in the local catalogue. It can be linked to a MusicBrainz Recording, but can also exist locally without an MBID.

- `id`
- `musicbrainz_recording_mbid` — nullable, unique when present
- `title`
- `artist_credit_id` — nullable FK to artist_credits
- `length_ms` — nullable
- `disambiguation` — nullable
- `identity_source` — e.g. musicbrainz, file_tags, manual, local
- `created_at`, `updated_at`

Many audio files can represent the same Recording. Do not merge two files into one Recording solely because title and artist strings match; those strings are not reliable identifiers. Prefer a valid MBID or explicit user confirmation.

#### `recording_isrcs`

- `id` — local primary key
- `recording_id` — FK to recordings
- `isrc`
- optional `source`

A Recording may have more than one ISRC. Keep the original file-level ISRC tag too.

### 5.4 Artists and artist credits

#### `artists`

- `id`
- `musicbrainz_artist_mbid` — nullable, unique when present
- `name`
- `sort_name` — nullable
- `disambiguation` — nullable
- `artist_type` — nullable
- `created_at`, `updated_at`

#### `artist_credits`

An artist credit preserves how one or more artists are credited in a particular context.

- `id`
- `display_name` — exact credited display string
- `sort_name` — nullable
- `identity_key` — nullable SHA-256 fingerprint of ordered names, MBIDs, display name, and sort name; unique when present
- `created_at`

#### `artist_credit_parts`

- `artist_credit_id` — FK to artist_credits
- `position` — zero- or one-based ordered position, chosen consistently
- `artist_id` — nullable FK to artists
- `credited_name` — the name shown in this credit
- `join_phrase` — text after this part, e.g. ` & `, `, `, or ` feat. `

Primary key: (`artist_credit_id`, `position`).

Do not split a single artist string on commas, ampersands, or the word “feat.” and assume the result is authoritative. Join phrases and credited names are data. If artist MBIDs are available as ordered multi-value tags, align them by their specified value order and retain the original tags as well.

Artist credits may be attached independently to an album group, release, recording, and release track. A track's credited artist can differ from its release artist.

### 5.5 Local album groupings, releases, and media

The application uses `release_groups` as its local browsing concept for an album-level grouping. When a MusicBrainz Release Group MBID is known, it is stored on that row. When it is not known, the row is explicitly local/unmatched; it must not be presented as a verified MusicBrainz entity.

#### `release_groups`

- `id`
- `musicbrainz_release_group_mbid` — nullable, unique when present
- `title`
- `artist_credit_id` — nullable FK to artist_credits
- `primary_type` — nullable, e.g. album, single, EP
- `secondary_types` — normalized child table or structured field; do not assume one type only
- `identity_status` — unmatched, matched, conflict, or manually_confirmed
- `identity_source`
- `created_at`, `updated_at`

A local Release Group may contain one or more local Release editions. If grouping is inferred only from tags or directory layout, retain that provenance and allow later correction.

#### `release_group_secondary_types`

- `release_group_id` — FK to release_groups
- `secondary_type` — e.g. compilation, live, soundtrack
- `position` — preserves display order

The primary type is stored on `release_groups`; multiple secondary types are stored as ordered child rows.

#### `releases`

One row represents a particular edition/issue in the local library.

- `id`
- `release_group_id` — FK to release_groups
- `musicbrainz_release_mbid` — nullable, unique when present
- `title`
- `artist_credit_id` — nullable FK to artist_credits
- `release_date_text` — partial-precision text such as YYYY, YYYY-MM, or YYYY-MM-DD
- `country_code` — nullable
- `status` — nullable
- `barcode` — nullable
- `packaging` — nullable
- `disambiguation` — nullable
- `identity_status`, `identity_source`
- `created_at`, `updated_at`

A Release Group corresponds to the broader album concept; a Release is a specific edition, for example a particular country, format, or deluxe edition. One album group can therefore contain multiple releases.

#### `release_labels`

- `release_id` — FK to releases
- `label_name`
- `label_mbid` — nullable
- `catalog_number` — nullable
- `position`

Keep label/catalog-number pairs together. Do not put several labels or catalogue numbers into a single comma-separated database field.

#### `release_media`

A medium is a CD, vinyl record, cassette side, digital medium, or another part of a Release.

- `id`
- `release_id` — FK to releases
- `position` — ordered medium position
- `format` — nullable, e.g. CD, Vinyl, Digital Media
- `title` — nullable, e.g. a disc subtitle
- `created_at`

Unique: (`release_id`, `position`).

#### `medium_disc_ids`

- `medium_id` — FK to release_media
- `disc_id`
- optional source/provenance

A medium can have more than one Disc ID/TOC association. Disc IDs belong to the medium rather than being treated as an album-wide identifier.

#### `release_tracks`

One row represents one track-list entry on one medium of one release.

- `id`
- `medium_id` — FK to release_media
- `musicbrainz_release_track_mbid` — Release Track MBID; nullable, unique when present
- `recording_id` — nullable FK to recordings while local metadata is incomplete
- `position` — sequential sort position on that medium
- `track_number_text` — display/tag value, e.g. `03`, `3/12`, or `A1`
- `title`
- `artist_credit_id` — nullable FK to artist_credits; may differ from release credit
- `length_ms` — nullable
- `created_at`, `updated_at`

Unique: (`medium_id`, `position`). A Recording may be used by many Release Tracks; every Release Track belongs to one medium.

Do not reduce track number to an integer only. Preserve its original textual form and use a separate numeric sort position.

### 5.6 Works

#### `works`

- `id`
- `musicbrainz_work_mbid` — nullable, unique when present
- `title`
- `disambiguation` — nullable
- `created_at`, `updated_at`

#### `recording_works`

- `recording_id` — FK to recordings
- `work_id` — FK to works
- `position`

Primary key: (`recording_id`, `work_id`).

A Work describes the underlying composition, while a Recording represents a particular recorded audio performance/mix. One Work may be related to multiple Recordings. Composer, lyricist, arranger, conductor, and performer role tags must also remain visible in file-level tags. A richer MusicBrainz relationship graph is a later extension, not a requirement for the first scanner.

### 5.7 File-level tags and genres

#### `file_tags`

One row represents one value of one tag read from one physical file.

- `id`
- `audio_file_id` — FK to audio_files
- `source_format` — ID3v2, Vorbis Comments, MP4, APEv2, RIFF INFO, etc.
- `source_tag_name` — original frame/key/atom name as exposed by the parser
- `canonical_name` — nullable normalized Picard-style name; NULL for unknown tags
- `value_text` — text value
- `value_index` — order among repeated values
- `description` — nullable, e.g. an ID3 comment description
- `language` — nullable when supplied by the format
- `created_at`

Indexes should support lookup by (`audio_file_id`, `canonical_name`) and by (`canonical_name`, `value_text`) for selected searchable tags.

Rules:

- Do not concatenate multi-value tags into a comma-separated string.
- Preserve repeated values and their order.
- Preserve the source format and source tag name.
- Unknown textual tags are retained.
- Do not claim that unsupported binary frames were preserved as text. The source audio file remains the authoritative untouched copy.
- If two source frames map to one canonical property, preserve both source records and let normalization rules decide which value powers the catalogue field.

#### `genres` and `audio_file_genres`

`genres` contains normalized genre labels. `audio_file_genres` links files to one or more genres with a position.

The original `GENRE` tag values remain in `file_tags`. Normalization is for filtering and browsing only; it must not rewrite the original spelling or merge distinct labels without a defined rule.

### 5.8 Artwork

#### `artwork_assets`

- `id`
- `sha256` — content identity for cached image data
- `mime_type`
- `width`, `height` — nullable
- `file_size_bytes`
- `cache_relative_path`
- `created_at`

Artwork bytes should normally live in the filesystem cache, not as large blobs in SQLite.

#### `audio_file_artwork`

- `audio_file_id` — FK to audio_files
- `artwork_id` — FK to artwork_assets
- `artwork_type` — front cover, back cover, artist image, other
- `position`

#### `release_group_artwork` and `release_artwork`

Join tables linking artwork assets to local album groups and release editions, with source and display order. Artwork obtained from a file is attributable to that file; artwork from an external service is separately attributed and cached under its own provenance.

### 5.9 Playback queues and user settings

#### `playback_queues`

One row is one mutable queue shared by the owner across all registered devices.

- `id` — stable queue ID
- `owner_user_id` — FK to users
- `queue_kind` — `automatic` or `saved`
- `name` — nullable for automatic queues; manually entered for saved queues
- `origin_device_id` — nullable FK to the device that first created an automatic queue
- `revision` — monotonically increasing queue-content/name revision
- `created_at`, `updated_at`

Creating a new automatic queue and activating it on a device does not delete or overwrite that device's previous queue. All queues remain in the owner's shared queue collection and can be opened on any device. Manually saving the current queue changes this same row to `saved` and assigns the name entered by the user. It is not a frozen copy: changes to its entries and consumed tracks continue to update the same queue.

Saved names are unique per owner, case-insensitively. Queue mutations use optimistic concurrency with the current `revision`; a stale client must reload before retrying instead of silently overwriting another device's changes.

#### `playback_queue_items`

Each row is one occurrence in a queue.

- `id` — stable occurrence ID; two occurrences of the same file have different IDs
- `queue_id` — FK to playback_queues
- `audio_file_id` — FK to audio_files
- `position` — ordered zero-based position
- `added_at`

Unique: (`queue_id`, `position`). Do not make (`queue_id`, `audio_file_id`) unique: the same audio file may intentionally appear more than once. Removing or consuming an occurrence acts on its occurrence ID, not on all copies of the file.

#### `device_active_queues`

One row per registered client device, pointing to the queue currently opened on that device. Switching this pointer does not alter playback state saved for other queues.

#### `device_playback_state`

One row per registered client device and queue. A device therefore resumes a queue from its previously saved cursor when it opens that queue again.

- (`client_device_id`, `queue_id`) — composite PK; device and queue FKs
- `current_item_id` — current queue occurrence; intentionally not a hard FK because another device may remove that occurrence while audio is already playing locally
- `position_ms`
- `playback_status` — playing, paused, or stopped
- `shuffle_enabled`
- `repeat_mode` — off, one, or all
- `revision` — independent playback-state revision
- `updated_at`

Playback position and transport state are not shared between devices. Each device retains its own cursor for each queue it has opened. Opening the same queue on a second device changes only that device's active queue reference and its own queue-specific cursor. Queue contents remain shared.

The initial schema migration also created dormant `playlists` and `playlist_items` tables. They are retained solely for migration compatibility; no API route, client feature, or active data model uses them. Do not build on these legacy tables.

#### `user_settings`

- `user_id` — FK to users
- `setting_key`
- `setting_value`
- `updated_at`

Use an explicit schema for security-sensitive settings; this table is for ordinary user preferences only.

#### `client_devices` and `auth_sessions`

Store registered device metadata and revocable authentication sessions separately. Never store plaintext passwords or reusable bearer tokens.

### 5.10 Scan history

#### `scan_runs`

- `id`
- `library_root_id` — FK to library_roots
- `status` — queued, running, completed, failed, cancelled
- `started_at`, `finished_at`
- `files_seen`, `files_added`, `files_updated`, `files_skipped`, `files_missing`, `errors_count`
- `last_error` — nullable summary

A separate `scan_errors` table retains per-file failure details. A file is marked missing only after a complete traversal; partial filesystem errors do not trigger missing-file detection. The scanner records the run that last observed each indexed path.

## 6. Important scenarios the schema must support

### Scenario A — Same recording on multiple editions

A studio recording appears on the original CD, a remastered CD, and a digital release.

- One `recordings` row, identified by Recording MBID.
- Several `release_groups`/ `releases` as the MusicBrainz data indicates.
- A separate `release_tracks` row for each release-medium position.
- Each physical file points to its own release-track entry, while the files can share the same Recording.

This prevents edition-specific track numbers, titles, dates, and artwork from being incorrectly collapsed into the Recording.

### Scenario B — Compilation album

A compilation has one release artist credit (often Various Artists), but each track has its own artist credit.

- `releases.artist_credit_id` holds the release credit.
- `release_tracks.artist_credit_id` holds an optional per-track override.
- `recordings.artist_credit_id` holds the Recording's own credit when known.
- The file-level `artist` and MBID tags remain retained.

### Scenario C — Multi-disc release

- One `releases` row.
- Multiple ordered `release_media` rows.
- Each medium has its own ordered `release_tracks`.
- Disc number and original track-number text are preserved.

### Scenario D — Multiple audio copies

A lossless file and a lossy copy represent the same Recording.

- Two `audio_files` rows.
- One shared `recordings` row if they have the same valid Recording MBID or are explicitly linked.
- Each file retains its own tags, codec properties, path, and artwork.

### Scenario E — No MusicBrainz tags

A file with ordinary title/artist/album tags must still be playable and searchable.

- Create local catalogue records as needed.
- Leave MBID columns NULL.
- Mark inferred album groupings as local/unmatched.
- Preserve every textual tag.
- Never fabricate an MBID or claim an unverified MusicBrainz match.

### Scenario F — Multiple artists and join phrases

A credit such as `Artist A feat. Artist B & Artist C` must not be reconstructed by splitting the display text. Store ordered artist-credit parts, linked artist IDs where known, credited names, and join phrases.

## 7. Indexes and integrity rules

At minimum, plan indexes for:

- unique non-NULL MBIDs on each entity table
- a partial unique index limiting the initial deployment to one `owner` account
- `recording_isrcs(recording_id)` and `recording_isrcs(isrc)`
- `audio_files(library_root_id, relative_path)` unique
- `audio_files(recording_id)`
- `audio_files(release_track_id)`
- `file_tags(audio_file_id, canonical_name)`
- `file_tags(canonical_name, value_text)` for selected common searchable tags
- `release_media(release_id, position)` unique
- `release_tracks(medium_id, position)` unique
- `playback_queues(owner_user_id, name)` unique for saved queues
- `playback_queues(owner_user_id, updated_at)`
- `playback_queue_items(queue_id, position)` unique
- `playback_queue_items(audio_file_id)`
- `device_active_queues(queue_id)`
- `device_playback_state(client_device_id, queue_id)`
- artist-credit part ordering
- scan-run lookup by root and start time

Enable SQLite foreign-key enforcement on every connection. The Go catalogue repository normalizes and validates MBIDs before inserting them, while partial unique indexes prevent duplicate external identities. Database triggers reject an audio file whose `recording_id` conflicts with the Recording linked through its `release_track_id`, and reject changing a Release Track's Recording when existing files would become inconsistent. Use short write transactions. Scanner writes should be serialized or bounded because SQLite permits only one writer at a time even when WAL allows readers and a writer to coexist.

Use explicit delete policies. Removing an indexed file should not delete a Recording that is still referenced by another file or Release Track. Prefer soft deletion or a controlled cleanup process for catalogue entities.

## 8. Search strategy

The first implementation can use indexed normalized fields and SQLite FTS5 after validating availability in the chosen SQLite build.

Search must not require parsing every tag row for every request. Promote frequently queried properties (title, artist-credit display, album/release title, normalized genre, MBIDs) into indexed catalogue columns/relations while retaining the complete file-level tag collection.

## 9. MVP boundary

The MVP implements:

- users, libraries, library roots
- audio files and scan history
- artists and artist credits
- recordings
- local album groups, releases, media, release tracks
- file tags and normalized genres
- artwork cache metadata
- playback queues, device playback state, and user settings
- MusicBrainz IDs read from files and retained in normalized entity fields
- safe authenticated streaming from indexed audio files

The MVP does **not** import the full MusicBrainz database, implement all MusicBrainz relationship types, or automatically edit files. A future optional MusicBrainz lookup module can enrich records without becoming a runtime dependency for playback.

## 10. Implementation sequence

1. Review and approve the initial model.
2. Initial SQLite migrations and indexes are implemented.
3. The Go database package, checksum-aware migration runner, integrity checks, and initial catalogue repository are implemented.
4. A deterministic SQL fixture and integration tests cover the central MusicBrainz relationships and Picard MBID mapping.
5. The read-only TagLib reader, generated real-container fixtures, Picard MBID mapping, safe scanner, incremental rescans, artwork cache, and persistence are implemented.
6. Validate additional fixtures produced directly by Picard desktop and extend the format matrix.
7. Finalize API DTOs and OpenAPI schemas from the implemented resource boundaries.

## 11. Reference documentation

- [MusicBrainz Database overview](https://musicbrainz.org/doc/MusicBrainz_Database)
- [MusicBrainz database schema overview](https://musicbrainz.org/doc/MusicBrainz_Database/Schema)
- [MusicBrainz Identifier](https://musicbrainz.org/doc/MusicBrainz_Identifier)
- [Recording](https://musicbrainz.org/doc/Recording)
- [Release](https://musicbrainz.org/doc/Release)
- [Release Group](https://musicbrainz.org/doc/Release_Group)
- [MusicBrainz relationships](https://musicbrainz.org/doc/Relationships)
- [Picard basic tags](https://picard-docs.musicbrainz.org/en/latest/variables/tags_basic.html)
- [Picard tag mapping](https://picard-docs.musicbrainz.org/en/latest/appendices/tag_mapping.html)
