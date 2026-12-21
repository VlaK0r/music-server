# Product Requirements

**Document version:** 0.1  
**Status:** Initial baseline

## 1. Product scope

Build a self-hosted server that indexes the owner's music collection and provides authenticated access to its catalogue and audio streams.

The first release targets one owner and one or more libraries. The design must not prevent adding additional users later.

## 2. MVP requirements

### Library indexing

- Configure one or more library root directories.
- Recursively discover supported audio files.
- Read tags and technical audio properties.
- Extract embedded artwork and discover supported sidecar artwork.
- Store normalized catalogue data and recognized textual tags.
- Preserve unknown textual tags and their original tag names.
- Detect added, changed, and deleted files; detect moves where practical.
- Run full scans and incremental rescans.
- Expose scan progress and per-file errors.
- Never modify, rename, delete, or rewrite source music files.

### Catalogue

Provide paginated and sortable access to artists, album artists, albums/releases, tracks, genres, and playlists.

The data model must distinguish a local audio file from the MusicBrainz entities it may reference. A Recording, a Track on a Release, a Release, and a Release Group are different entities.

### Search and random selection

- Search by title, artist, album, genre, and supported indexed metadata.
- Filter by artist, album, genre, and other documented fields.
- Return bounded random selections; never send the full catalogue by default.
- Provide stable pagination and sorting for normal browsing.

### Audio streaming

- Stream original files without transcoding in the MVP.
- Support HTTP Range requests and partial-content responses.
- Support seeking and resuming from a byte range.
- Require authorization before serving audio or artwork.
- Do not expose absolute filesystem paths.
- Return correct content type, length, and validators when available.

### Playlists

- Create, update, retrieve, and delete playlists.
- Preserve explicit track order.
- Allow duplicate entries.
- Scope playlists to a user, even though the MVP creates only one owner account.

### Authentication

- Provide first-run owner setup.
- Disable public self-registration.
- Store password hashes, never plaintext passwords.
- Issue revocable credentials for client devices.
- Support logout/revocation and password changes.
- Never log passwords, tokens, or authorization headers.

### Deployment and operations

- Run as an unprivileged process inside Docker.
- Support Linux ARM64 and AMD64.
- Keep database, artwork cache, configuration, and music roots separate.
- Include health/readiness endpoints and graceful shutdown.
- Provide backup and restore documentation.
- Use explicit, versioned database migrations.

## 3. Future-compatible requirements

Full multi-user administration is out of scope for MVP, but the schema and authorization boundaries must include users, libraries, library roots, user-to-library access, user-owned playlists, and user settings.

No global mutable singleton state should make a future second user impossible.

## 4. Explicitly out of scope for MVP

- Audio transcoding
- Offline music downloads to the Android device
- Web player
- Recommendations, listening analytics, or automatic library quality scoring
- Mandatory external music-service integration
- Automatic online metadata rewriting
- Editing tags in source files

## 5. Non-functional requirements

- Predictable memory and CPU usage on Raspberry Pi hardware.
- No separate database service required for MVP.
- Read requests remain available during normal library scanning.
- Long-running scans are cancellable and report progress.
- API responses are bounded and paginated.
- Errors are actionable and visible in structured logs.
- Migrations must not silently discard metadata.

## 6. Acceptance principles

A release is not complete merely because the server starts. Tests must cover scanning, metadata retention, authorization, range streaming, playlist ordering, migrations, and recovery after restart.
