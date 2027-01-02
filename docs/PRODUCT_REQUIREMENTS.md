# Product Requirements

**Document version:** 0.2  
**Status:** Initial multi-client product baseline

## 1. Product scope

Build a self-hosted music service that indexes the owner's collection and provides secure access to its catalogue, shared playback queues, artwork, and original audio streams.

The product has one server and four client experiences:

- Android application.
- Desktop application for Linux, Windows, and macOS.
- Responsive Web music client.
- Separate owner-facing Admin application.

All clients use the same versioned server API. The server is the source of truth for catalogue data, library configuration, identities, authorization, and shared mutable queue contents. Playback position and transport state are stored separately per device and per queue, so switching queues does not lose progress. No cloud account or vendor-hosted service is required.

The first release targets one owner and one or more libraries. The design must not prevent adding additional users later.

See [Client Platform Strategy](CLIENT_PLATFORM_STRATEGY.md) for responsibilities, repository boundaries, feature differences, and delivery sequencing.

## 2. Shared server requirements

### Library indexing

- Configure one or more library root directories.
- Recursively discover supported audio files.
- Read tags and technical audio properties.
- Extract embedded artwork and discover supported sidecar artwork.
- Store normalized catalogue data and recognized textual tags.
- Preserve unknown textual tags and their original tag names.
- Detect added, changed, and deleted files; detect moves where practical.
- Run full scans and incremental rescans.
- Expose scan progress and per-file errors to the CLI and authorized Admin client.
- Never modify, rename, delete, or rewrite source music files.

### Catalogue

Provide paginated and sortable access to artists, album artists, album groups, releases, tracks/files, and genres.

The data model must distinguish a local audio file from the MusicBrainz entities it may reference. A Recording, a Track on a Release, a Release, and a Release Group are different entities.

### Search and random selection

- Search by title, artist, album, genre, and supported indexed metadata.
- Filter by artist, album, genre, and other documented fields.
- Return bounded random selections; never send the full catalogue by default.
- Provide stable pagination and sorting for normal browsing.
- Keep search/filter semantics consistent across all user-facing clients.

### Audio streaming

- Stream original files without transcoding in the MVP.
- Support HTTP Range requests and partial-content responses.
- Support seeking and resuming from a byte range.
- Require authorization before serving audio or protected artwork.
- Do not expose absolute filesystem paths.
- Return correct content type, length, and validators when available.
- Document which formats can be played by supported browser and native clients.

### Shared playback queues and device state

- Store queue contents on the server so every authenticated device can list and open every queue.
- Create automatic queues when a device starts a new queue; switching queues must retain the previous queue rather than overwrite it.
- Allow a user to save the current queue manually with a name they enter.
- A named queue is the same mutable queue, not a frozen copy: adding, reordering, deleting, and consuming entries updates it.
- Preserve explicit order and duplicate occurrences; each occurrence has its own stable queue-item ID.
- With repeat off, remove naturally completed entries through queue-consume; an explicit Next also consumes the current occurrence regardless of repeat mode. With repeat one, natural completion restarts the same occurrence without consuming it. With repeat all, natural completion advances through this device's linear or shuffled order and wraps to its first surviving occurrence without changing shared queue contents.
- Keep the current item, playback position, playing/paused state, shuffle, and repeat settings per device and per queue, restoring that state when the device reopens the queue. Repeat behavior and cursor movement are device-local; one device must not unexpectedly control another device's playback.
- If another device removes this device's current occurrence, the stored cursor may temporarily reference a missing item. On refresh, the client reconciles against its previous local order (including its persisted shuffle order), selects the next surviving occurrence, wraps only for repeat all, resets position, and persists the corrected cursor with the expected device-state revision. If no successor exists, clear the current item and pause; never submit a stale item ID.
- Use queue revisions to reject stale edits from another device instead of silently overwriting changes.
- Keep a local Room copy and pending changes on Android so playback and queue editing remain available during network outages; synchronize when connectivity returns. Every queued state/consume outbox operation identifies its queue explicitly and can be synchronized after switching to another queue.

### Authentication and authorization

- Provide secure first-run owner setup.
- Disable public self-registration.
- Store password hashes, never plaintext passwords.
- Issue revocable credentials/sessions for client devices.
- Support logout/revocation and password changes.
- Enforce authorization at the API boundary for every protected operation.
- Separate administrative permissions from ordinary music browsing/playback permissions.
- Never log passwords, tokens, session cookies, or authorization headers.

## 3. Client application requirements

### 3.1 Android

- Browse artists, albums/releases, tracks, genres, and saved queues.
- Search and filter the server catalogue.
- Display track/release/artist details, supported tags, MusicBrainz IDs, and artwork.
- Stream original audio and manage queue, shuffle, repeat, and seeking.
- Support reliable background playback, notification, lock-screen, Bluetooth/headset controls, and Android Auto.
- Preserve queue and playback position across ordinary process/device restarts.
- Recover from transient network loss without silently clearing the queue.
- Verify stable server identity before switching between LAN and remote URLs.

### 3.2 Desktop

- Provide library browsing, search, filters, track details, artwork, shared queues, and playback.
- Support queue management, seeking, shuffle, and repeat.
- Support keyboard shortcuts and standard OS media controls where available.
- Preserve server profiles, preferences, and local playback queue.
- Target Linux, Windows, and macOS; exact OS/version support is defined before implementation.

### 3.3 Web

- Provide responsive library browsing, search, filters, track details, artwork, and saved queues.
- Support browser playback of server-provided original audio formats supported by the browser.
- Handle browser autoplay restrictions, session expiry, and network interruptions clearly.
- Work on desktop and mobile browsers without requiring installation.
- Optional installable PWA support may be added, but full offline downloads are not an MVP requirement.

### 3.4 Admin

Admin is a separate application experience, initially accessible only to the owner.

- Show server identity, application/API version, readiness, and basic operational status.
- View and manage library roots with safe path validation.
- Start and cancel scans.
- Display live scan progress, scan history, summary counters, and per-file errors.
- View registered clients/devices and revoke sessions.
- Inspect database migration/integrity status.
- Provide documented safe backup/restore operations when available.
- Show actionable sanitized diagnostics without leaking credentials, tokens, or unnecessary absolute paths.
- Require explicit confirmation for destructive or high-impact operations.

Admin actions must go through authenticated server APIs. The browser application must never access the server database or filesystem directly.

## 4. Shared API and cross-client consistency

- Maintain one authoritative OpenAPI 3 contract in the server repository.
- Use common resource IDs, response DTOs, pagination, error codes, sorting, filters, and limits.
- Keep server identity stable across all configured URLs.
- Provide capability/version information for feature negotiation.
- Provide authenticated byte-range streaming for native and browser clients.
- Expose scan progress as a server API capability (SSE with polling fallback is the preferred direction).
- Add API contract tests and client compatibility tests.
- Do not allow client-specific behavior to silently redefine server-side catalogue semantics.

## 5. Local data and sync boundaries

- The server owns the canonical catalogue, library configuration, accounts, authorization, artwork, and shared queues.
- Clients may cache catalogue pages and artwork for responsiveness.
- Clients own local preferences, Room/cache copies of queue data, and device-local playback state. Queue contents synchronize through the server.
- Credentials must be stored using platform-appropriate secure storage.
- Full offline audio downloads are outside the initial MVP; queue synchronization across devices is an MVP requirement.

## 6. Security and operations

- Run as an unprivileged process inside Docker.
- Support Linux ARM64 and AMD64 server deployments.
- Keep database, artwork cache, configuration, and read-only music roots separate.
- Include health/readiness endpoints and graceful shutdown.
- Provide backup and restore documentation.
- Use explicit, versioned database migrations.
- Require HTTPS over untrusted networks.
- Define strict CORS and browser-session protections before enabling browser clients.
- Verify authorization on the server, not merely by hiding UI controls.
- Avoid exposing absolute paths and sensitive operational data to ordinary clients.

## 7. Future-compatible requirements

Full multi-user administration is out of scope for MVP, but the schema and authorization boundaries must include users, libraries, library roots, user-to-library access, user-owned queues, client devices, per-device playback state, and user settings.

No global mutable singleton state should make a future second user impossible.

## 8. Explicitly out of scope for MVP

- Full offline music library/download manager.
- Audio transcoding.
- Listening analytics or recommendation engine.
- Automatic library quality scoring.
- Web-based tag editing or automatic online metadata rewriting.
- Cloud account or vendor-controlled backend.
- Full offline audio download/library synchronization.

## 9. Acceptance principles

A release is not complete merely because the server starts or one client connects. Tests must cover scanning, metadata retention, authorization, range streaming, queue ordering and duplicate entries, cross-device queue synchronization and revision conflicts, migrations, backup/recovery, and concurrent access.

The server API must be contract-tested. Android, Desktop, Web, and Admin must each have a defined platform test matrix and must not bypass server authorization.
