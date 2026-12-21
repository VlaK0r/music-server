# API Contract

**Document version:** 0.1  
**Status:** Draft outline; the OpenAPI 3 specification will become authoritative before client integration.

## 1. General rules

- Base path: `/api/v1`
- Data format: JSON, UTF-8.
- Timestamps use RFC 3339.
- Local entity IDs are opaque and stable.
- Catalogue lists are paginated.
- Errors use a consistent JSON envelope with a stable machine-readable code.
- Protected endpoints require authentication.
- Audio endpoints support HTTP byte ranges.

## 2. Initial endpoint groups

### Server and authentication

- `GET /api/v1/server` — server identity and protocol capabilities
- `GET /api/v1/health` — process health
- `POST /api/v1/auth/setup` — first-owner setup; allowed only before initialization
- `POST /api/v1/auth/login` — create a client session
- `POST /api/v1/auth/logout` — revoke current session
- `POST /api/v1/auth/refresh` — refresh credentials, if refresh tokens are used

### Library

- `GET /api/v1/libraries`
- `POST /api/v1/libraries/{libraryId}/scan`
- `GET /api/v1/libraries/{libraryId}/scan`

### Catalogue

- `GET /api/v1/artists`
- `GET /api/v1/albums`
- `GET /api/v1/tracks`
- `GET /api/v1/genres`
- `GET /api/v1/tracks/{trackId}`
- `GET /api/v1/tracks/{trackId}/tags`
- `GET /api/v1/search`
- `GET /api/v1/random/tracks`

### Media

- `GET /api/v1/tracks/{trackId}/stream`
- `GET /api/v1/albums/{albumId}/artwork`
- `GET /api/v1/artwork/{artworkId}`

### Playlists

- `GET /api/v1/playlists`
- `POST /api/v1/playlists`
- `GET /api/v1/playlists/{playlistId}`
- `PUT /api/v1/playlists/{playlistId}`
- `DELETE /api/v1/playlists/{playlistId}`

Exact request/response schemas, query parameter names, limits, and error codes must be defined in `api/openapi.yaml` before client integration.

## 3. Pagination and filtering

Catalogue endpoints must document pagination/cursor semantics, stable sorting, maximum page size, and filter names.

Random selection must have a server-side maximum result limit. It must not return the full library by default.

## 4. Audio range behavior

The stream endpoint must implement:

- `Accept-Ranges: bytes`
- `206 Partial Content` for valid range requests
- `Content-Range` and correct `Content-Length`
- `416 Range Not Satisfiable` for invalid ranges
- `200 OK` for a normal full response
- `HEAD` behavior where supported

Range handling must be tested with actual Android Media3 playback and seeking.

## 5. Server identity and multiple URLs

`GET /api/v1/server` returns a stable `server_id`, API version, and supported capabilities. A client with LAN and remote URLs configured must verify that both endpoints report the same server identity before treating them as alternate routes to one library.

## 6. OpenAPI policy

The OpenAPI document is the contract shared by the server and Android repositories. Implementations and generated clients must not silently diverge from it.
