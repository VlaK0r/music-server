# Server Architecture

**Document version:** 0.3

## 1. Architectural style

Use a modular monolith: one Go service with clearly separated internal packages. Do not split the MVP into microservices.

The same server supports four client experiences: Android, Desktop, Web, and a separate Admin application. All clients use the same versioned API. They do not connect directly to SQLite, the artwork cache, or music directories.

This keeps deployment and resource usage small while preserving boundaries between the API, catalogue, scanner, metadata extraction, streaming, authentication, administration, and persistence.

## 2. High-level components

```text
 Android client      Desktop client       Web client       Admin app
       |                    |                  |                |
       +--------------------+------------------+----------------+
                                      |
                         HTTPS / versioned REST + JSON
                         audio byte ranges / scan events
                                      |
                             Reverse proxy (optional)
                                      |
                                  Go server
       +------------------------------+------------------------------+
       |                              |                              |
  Authentication                 User API                       Admin API
  and authorization        catalogue/search/queues       library/scan/ops
       |                              |                              |
       +------------------------------+------------------------------+
                                      |
                 +--------------------+--------------------+
                 |                    |                    |
              Scanner             Metadata             Streaming
              and jobs             reader             and artwork
                 |                    |                    |
                 +--------------------+--------------------+
                                      |
                     SQLite database + artwork cache
                                      |
                       read-only mounted music roots
```

The reverse proxy is optional for trusted local-network use. Internet-facing deployments must use HTTPS. Browser clients additionally require a strict CORS and browser-session security policy.

## 3. Client and server boundaries

- The server is the source of truth for the catalogue, accounts, library roots, authorization, artwork metadata, and shared playback-queue contents.
- Android, Desktop, and Web are user-facing music clients. They share API semantics but may use platform-specific UI, playback engines, persistence, and OS integrations.
- Admin is a distinct owner-facing application. It uses separately authorized administrative endpoints; it is not granted access merely because its UI is hidden from normal users.
- Clients may cache catalogue pages and artwork. They must not write directly to the server database or original audio files.
- Queue contents are shared, mutable server data available on every device. Playback position and transport settings are stored per device and per queue; switching away and returning restores that device's saved cursor. Clients also keep a local queue copy for offline resilience. Repeat-one/repeat-all natural completion is handled by the device-local cursor without consuming shared entries; explicit Next still consumes. If a remote edit deletes a device's current item, that client reconciles against its previous local linear/shuffle order and persists a valid cursor with the device-state revision.

## 4. Suggested server package boundaries

- `cmd/music-server`: executable and startup wiring
- `internal/httpapi`: routes, request/response DTOs, validation, middleware
- `internal/auth`: Argon2id password hashing, authentication, sessions, authorization
- `internal/admin`: server/library/device operations exposed to authorized administrators
- `internal/library`: first-run owner setup and configured library roots
- `internal/catalog`: artists, albums/releases, tracks, genres, search. `internal/playback`: queue entries, queue revisions, activation, and per-device playback state
- `internal/streaming`: safe file access, range requests, stream headers
- `internal/scanner`: symlink-safe filesystem traversal, scan jobs, progress, incremental change detection, missing-file handling
- `internal/metadata`: read-only TagLib/WASM metadata reader, Picard canonical mapping, embedded artwork extraction
- `internal/artwork`: artwork validation, attribution, and cache operations
- `internal/database`: SQLite connection, embedded migrations, integrity checks, stable server identity
- `internal/config`: configuration parsing and validation

The exact package layout may evolve, but domain logic must not depend on HTTP handlers.

## 5. Shared API contract

The OpenAPI 3 document in `api/openapi.yaml` is the authoritative contract shared by all clients.

- Use versioned REST/JSON for catalogue, authentication, shared playback queues, library operations, and administration.
- Use authenticated HTTP byte ranges for original-audio streaming.
- Use Server-Sent Events for one-way scan progress where practical; polling remains a fallback.
- Keep health/readiness checks separate from user-facing API resources.
- Use common error envelopes, stable opaque IDs, bounded pagination, sorting, and filters.
- Expose API version and server capabilities so clients can identify supported features.
- Maintain contract/conformance tests so implementations and generated clients do not silently diverge.

The operational endpoints `/healthz` and `/readyz` remain. The canonical versioned identity endpoint should be `/api/v1/server`; keep `/v1/server` as a temporary compatibility alias during transition.

## 6. Database: SQLite

The initial implementation uses the pinned pure-Go `modernc.org/sqlite` driver with WAL mode. This avoids CGO for the Raspberry Pi ARM64 and VPS AMD64 builds. See [DATABASE.md](DATABASE.md) for operational commands and connection settings.

SQLite is the default for MVP because the service is primarily read-heavy, runs as one process, and benefits from a database that does not require a separate daemon.

Operating rules:

- Keep the database on a local filesystem, not a network share.
- Enable foreign-key checks on every connection.
- Use short, bounded write transactions.
- Serialize or bound writes because SQLite permits only one writer at a time even when WAL allows readers and a writer to coexist.
- Keep database migrations explicit, ordered, checksummed, and additive after deployment.
- Provide a safe backup/restore procedure before the first stable release.

## 7. Authentication and authorization

- The first installation creates one owner; public self-registration is disabled.
- Every protected operation is authorized by the server.
- Native clients use revocable device/client sessions.
- Browser clients require secure session handling, CSRF protections where applicable, strict CORS, and explicit expiry/logout semantics.
- Administrative actions have a separate permission boundary and are initially owner-only.
- Credentials, tokens, cookies, and authorization headers must never be logged.
- A configured LAN and remote URL may be treated as alternate paths only after they report the same stable server identity.

Credential format, refresh semantics, browser cookie/token handling, and detailed permissions must be specified before endpoint implementation.

## 8. Streaming and artwork

- Stream the original indexed file; do not transcode in the MVP.
- Resolve file IDs to indexed paths inside the server and verify the path remains under its configured root.
- Never accept arbitrary filesystem paths from clients.
- Implement correct HTTP Range behavior, including 206 and 416 responses.
- Authorize audio and protected artwork requests.
- Serve artwork from the managed cache with correct content type and validators.
- Keep source music directories read-only.

## 9. Scan progress and administration

The scanner already reports progress to the CLI. The next server API phase will expose safe scan controls and status for the Admin app:

- Start, inspect, and cancel an authorized scan.
- Return durable scan-run summaries and per-file errors.
- Publish live progress through SSE where practical, with polling fallback.
- Keep the final scan record in SQLite; UI progress is informational and must not replace the durable result.

The Admin app accesses these operations only through the server API. It does not mount host paths or inspect the database directly.

## 10. Repository boundaries

- `music-server`: backend, database, scanner, API contract, and container images.
- `music-android`: Android app and Android-specific playback/system integration.
- `music-desktop` (proposed): desktop app and desktop-specific integration.
- `music-web` (proposed): two separate browser applications, Web music client and Admin panel.

Keep Web and Admin in one browser workspace initially to share authentication, API types, design primitives, and build tooling. They remain distinct applications with separate navigation and access control. Do not force all clients to share a UI or playback engine.

## 11. Non-functional requirements

- Predictable memory and CPU usage on Raspberry Pi hardware.
- Read requests remain available during normal library scanning.
- Long-running scans are cancellable and report progress.
- API responses are bounded and paginated.
- Errors are actionable and sanitized.
- The service supports ARM64 and AMD64.
- Client compatibility is governed by the versioned API contract, not by assumptions about synchronized deployments.
