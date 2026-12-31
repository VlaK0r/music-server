# Server Architecture

**Document version:** 0.2

## 1. Architectural style

Use a modular monolith: one Go service with clearly separated internal packages. Do not split the MVP into microservices.

This keeps deployment and resource usage small while preserving boundaries between the API, catalogue, scanner, metadata extraction, streaming, authentication, and persistence.

## 2. High-level components

```text
Android client
    |
    | HTTPS / REST + JSON / audio byte ranges
    v
Reverse proxy (Caddy or equivalent)
    |
    v
Go server
    +-- API and request validation
    +-- Authentication and authorization
    +-- Catalogue and search
    +-- Library scanner
    +-- Metadata normalization
    +-- Artwork handling
    +-- Audio streaming
    +-- Playlist management
    |
    +-- SQLite database on local disk
    +-- Artwork cache
    |
    +-- Read-only mounted music directories
```

The reverse proxy is optional for trusted local-network use. Internet-facing deployments must use HTTPS.

## 3. Suggested package boundaries

- `cmd/server`: executable and startup wiring
- `internal/api`: routes, request/response DTOs, validation
- `internal/auth`: Argon2id password hashing and password verification
- `internal/library`: first-run owner setup and configured library roots
- `internal/library`: library roots and catalogue operations
- `internal/scanner`: symlink-safe filesystem traversal, scan jobs, incremental change detection, missing-file handling
- `internal/metadata`: read-only TagLib/WASM metadata reader, Picard canonical mapping, embedded artwork extraction
- `internal/catalog`: artists, albums/releases, tracks, genres, search
- `internal/streaming`: safe file access, range requests, stream headers
- `internal/artwork`: embedded/sidecar image extraction and cache
- `internal/playlists`: playlist and ordered playlist-entry operations
- `internal/database`: SQLite connection, embedded migrations, integrity checks, stable server identity
- `internal/config`: configuration parsing and validation

The exact package layout may evolve, but domain logic must not depend on HTTP handlers.

## 4. Database: SQLite

The initial implementation uses the pinned pure-Go driver `modernc.org/sqlite` (version `v1.64.0`) with Go `1.27.5` toolchain. This avoids CGO for the Raspberry Pi ARM64 and VPS AMD64 builds. See [DATABASE.md](DATABASE.md) for operational commands and connection settings.

SQLite is the default for MVP because the service is primarily read-heavy, runs as one process, and benefits from a database that does not require a separate daemon.

Operating rules:

- Keep the database on a local filesystem, not a network share.
- Enable foreign-key enforcement.
- Use WAL mode after validating the selected SQLite driver and deployment filesystem.
- Configure a bounded busy timeout.
- Keep write transactions short.
- Serialize scanner writes through a single writer or bounded write queue.
- Batch metadata changes in small transactions.
- Use explicit schema migrations.
- Use SQLite's online backup API or a consistent backup procedure; do not assume copying only the main database file is safe while WAL is active.

WAL allows readers to continue while a writer is active, but SQLite still has one writer at a time. If deployment grows to multiple server instances or sustained concurrent writes, reassess PostgreSQL. Do not migrate merely because a second user is added.

The initial schema and its implementation status are documented in [DATA_MODEL.md](DATA_MODEL.md). The SQL migrations are embedded in the binary, checksummed, and applied transactionally.

## 5. Core data concepts

Keep the local file identity separate from external music entities.

Suggested core records:

- `users`: owner account now; future accounts later
- `libraries`: logical music collections
- `library_roots`: configured filesystem roots
- `audio_files`: local audio files and technical properties
- `recordings` and `release_tracks`: separate catalogue entities, linked to physical files
- `file_tags`: multi-valued canonical and source tag values, retained per physical file
- `artists`: catalogue artist identities
- `albums` / `releases`: local release grouping
- `release_groups`: optional MusicBrainz Release Group identity
- `genres`: normalized genre values
- `artist_credits` / `artist_credit_parts`: ordered artist names and join phrases
- `artwork`: artwork metadata and cache references
- `playlists` and `playlist_tracks`: user-owned ordered lists
- `user_settings`: per-user preferences

MusicBrainz IDs should be stored in dedicated typed fields or a normalized external-identifier table. Do not use display strings as entity identity.

A local `tracks` row represents a file. Its Recording MBID and Release Track MBID are references to external entities; they do not replace the local file ID.

## 6. Metadata ingestion

Format-specific readers map file tags into:

1. Canonical catalogue properties used for browsing and search.
2. A loss-minimizing tag collection retaining the source tag name, canonical name when known, value, and value order.
3. Technical file properties such as codec, duration, sample rate, channel count, and bit depth when reliably available.
4. Artwork records stored outside the text tag table.

Do not rewrite tags or audio files during scanning.

Unknown textual tags must be retained. Unsupported binary frames must not be misrepresented as text; record their presence only when the parser can identify them safely. The original source file remains unchanged.

The metadata reader uses `go.senan.xyz/taglib` (TagLib 2.1.1 through an embedded WebAssembly binary) and performs read-only tag/property/image operations. The scanner preserves every returned multi-value tag, maps Picard Recording and Release Track identifiers separately, and stores embedded artwork in a content-addressed cache.

The scanner considers a file unchanged when its size and nanosecond modification time match the previous scan. Changed files are read by a bounded metadata-worker pool; one SQLite writer persists results in small batches. Ordinary scans do not read full audio contents to calculate SHA-256: `content_hash_sha256` remains nullable and is reserved for an explicit verification or on-demand operation. Embedded artwork bytes are extracted only when a release or release group does not already have artwork, avoiding repeated extraction from every track on an album. Files are marked missing only after a complete successful traversal; partial filesystem errors never trigger mass-missing updates.

## 7. Filesystem safety

- Library roots are configured by the administrator.
- Resolve file IDs to stored relative paths under a configured root.
- Reject path traversal and symlink escapes outside the root.
- Mount music directories read-only in Docker.
- Never accept an arbitrary path from an API request.
- Treat unreadable or malformed files as per-file scan errors, not fatal whole-scan failures.

## 8. API and compatibility

- Prefix endpoints with `/api/v1`.
- Maintain an OpenAPI document as the API source of truth.
- Use stable opaque IDs for local entities.
- Paginate catalogue endpoints.
- Return structured errors with stable error codes.
- Do not expose internal database rows directly.
- Introduce a new API version only for an intentional breaking change.

## 9. Network deployment

The same server has a stable `server_id` regardless of whether the client connects through a LAN URL, public HTTPS URL, or VPN address.

The Android client may store multiple base URLs for the same server. It must verify server identity before switching endpoints.

A VPS is not required for server operation. It may optionally provide a VPN relay or reverse-proxy entry point where direct inbound access is unavailable.

## 10. Observability

Provide structured logs and health endpoints. Logs may include scan IDs, local track IDs, operation names, and error codes, but must not contain passwords, tokens, or full authorization headers.
