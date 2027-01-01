# API Contract

**Document version:** 0.2  
**Status:** Draft outline; `api/openapi.yaml` will become authoritative before client integration.

## 1. General rules

- Canonical base path: `/api/v1`.
- Data format: JSON, UTF-8.
- Timestamps use RFC 3339.
- Local entity IDs are opaque and stable.
- Catalogue lists are paginated with documented stable sorting and maximum page sizes.
- Errors use a consistent JSON envelope with a stable machine-readable code.
- Protected endpoints require authentication and server-side authorization.
- Audio endpoints support HTTP byte ranges.
- The server identity and capability document is available to every client before it selects a URL or enables optional features.
- All four clients (Android, Desktop, Web, Admin) use this contract. Client applications must not define private server semantics.

Operational endpoints remain outside the versioned API:
- `GET /healthz` — process health.
- `GET /readyz` — database readiness.

The existing `GET /v1/server` endpoint should remain as a temporary compatibility alias. The canonical identity endpoint becomes `GET /api/v1/server`.

## 2. Authentication and sessions

Initial endpoint groups:

- `POST /api/v1/auth/setup` — create the first owner; allowed only before initialization.
- `POST /api/v1/auth/login` — authenticate and create a client session.
- `POST /api/v1/auth/logout` — revoke the current session.
- `POST /api/v1/auth/refresh` — refresh credentials if the chosen session model uses refresh tokens.
- `GET /api/v1/auth/session` — inspect the current authenticated session and its permissions.
- `GET /api/v1/devices` — list the current owner's registered clients/devices where permitted.
- `DELETE /api/v1/devices/{deviceId}/sessions/{sessionId}` — revoke a device session where permitted.

The precise credential format and browser session strategy are not frozen yet. Native clients need revocable device sessions. Browser clients need secure cookie/token handling, CSRF protection where applicable, strict CORS, explicit expiry, and logout behavior. Do not put credentials in URLs or logs. Public self-registration is disabled.

## 3. Library and scan operations

- `GET /api/v1/libraries` — list libraries accessible to the caller.
- `GET /api/v1/libraries/{libraryId}/roots` — list configured roots, subject to permission.
- `POST /api/v1/libraries/{libraryId}/scans` — start a scan.
- `GET /api/v1/libraries/{libraryId}/scans` — list scan history.
- `GET /api/v1/libraries/{libraryId}/scans/{scanId}` — inspect a scan and its durable summary.
- `DELETE /api/v1/libraries/{libraryId}/scans/{scanId}` — request cancellation.
- `GET /api/v1/libraries/{libraryId}/scans/{scanId}/events` — optional SSE stream for live progress; clients can poll the scan resource as a fallback.

Scan controls and detailed errors are restricted to authorized users; initial Admin access is owner-only. The final scan record in SQLite is authoritative.

## 4. Catalogue

Planned read resources:

- `GET /api/v1/artists`
- `GET /api/v1/album-groups`
- `GET /api/v1/releases`
- `GET /api/v1/tracks`
- `GET /api/v1/files`
- `GET /api/v1/genres`
- `GET /api/v1/tracks/{trackId}`
- `GET /api/v1/tracks/{trackId}/tags`
- `GET /api/v1/search`
- `GET /api/v1/random/tracks`

The API must distinguish a Recording/track concept from a physical audio file and from a release-specific track. A single logical Recording may have multiple local audio files. Stream URLs must resolve to an explicit file or a documented selection policy; clients must not infer the physical file from display metadata.

Random selection must have a server-side maximum result limit. It must not return the full library by default.

## 5. Media and artwork

- `GET /api/v1/files/{fileId}/stream` — stream the original indexed audio file.
- `HEAD /api/v1/files/{fileId}/stream` — retrieve stream headers where supported.
- `GET /api/v1/releases/{releaseId}/artwork` — release artwork, where available.
- `GET /api/v1/album-groups/{groupId}/artwork` — album-group artwork, where available.
- `GET /api/v1/artwork/{artworkId}` — retrieve a specific cached artwork asset.

The stream endpoint must implement:
- `Accept-Ranges: bytes`.
- `206 Partial Content` for valid range requests.
- `Content-Range` and correct `Content-Length`.
- `416 Range Not Satisfiable` for invalid ranges.
- `200 OK` for a normal full response.
- `HEAD` behavior where supported.

Requests must be authorized and must never expose absolute filesystem paths. Original audio is streamed without transcoding in the MVP. Actual Android, Desktop, and browser format support must be tested separately.

## 6. Playlists

- `GET /api/v1/playlists`
- `POST /api/v1/playlists`
- `GET /api/v1/playlists/{playlistId}`
- `PUT /api/v1/playlists/{playlistId}`
- `DELETE /api/v1/playlists/{playlistId}`

Playlist item ordering and duplicate entries are significant and must be preserved. Playlist data is server-side and shared across authorized clients. Playback queues are device-local in the MVP.

## 7. Admin API

Admin is a separate application surface and requires an explicit owner/admin authorization check on every operation. Hiding an Admin route or button in the Web application is not sufficient.

Planned administrative resources:

- `GET /api/v1/admin/overview` — safe server identity, version, readiness, and operational summary.
- `GET /api/v1/admin/libraries` and `GET /api/v1/admin/libraries/{libraryId}/roots` — inspect library configuration.
- `POST /api/v1/admin/libraries/{libraryId}/roots` — add a validated root.
- `DELETE /api/v1/admin/libraries/{libraryId}/roots/{rootId}` — remove a root only after explicit confirmation and server-side validation.
- `GET /api/v1/admin/devices` — list registered devices/sessions.
- `DELETE /api/v1/admin/devices/{deviceId}/sessions/{sessionId}` — revoke a session.
- `GET /api/v1/admin/database/status` — inspect migration/integrity state.
- Backup/restore operations — define only after a safe operational workflow and recovery tests exist.

Scan history, progress, and controls may use the library scan endpoints above, guarded by administrative permissions. Diagnostic responses must be sanitized and must not include credentials, tokens, or unnecessary absolute paths.

## 8. Browser security

Before enabling Web and Admin clients, define:
- Allowed origins and strict CORS policy.
- Secure session/cookie or token handling.
- CSRF defenses appropriate to the selected credential model.
- Session expiry, logout, and revocation behavior.
- Content Security Policy and safe handling of user-supplied metadata.
- HTTPS requirements for untrusted networks.

Do not assume native-client bearer-token handling is automatically safe for browser use.

## 9. Server identity, capabilities, and multiple URLs

`GET /api/v1/server` returns a stable `server_id`, application version, API version, and supported capabilities. A client with LAN and remote URLs configured must verify that both endpoints report the same server identity before treating them as alternate routes to one library.

The server should expose capability/version information so older clients can disable unavailable optional features without guessing.

## 10. OpenAPI policy

The OpenAPI document in `api/openapi.yaml` is the contract shared by the Go server and all client repositories. Exact request/response schemas, query parameter names, limits, authentication flows, and error codes must be defined there before client integration.

Server handlers, contract tests, and generated or hand-written client bindings must remain consistent with the document.
