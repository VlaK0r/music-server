# Roadmap

**Current stage:** Server foundation, SQLite catalogue storage, metadata reader, incremental scanner, scan progress, multi-platform container publishing, native/browser authentication, owner-only Admin APIs, the Admin web application, authenticated catalogue/media APIs, and shared mutable playback queues are implemented on their respective feature branches/PRs. PR #11 now specifies and tests device-local repeat behavior, stale-cursor recovery after remote deletion, queue-scoped offline state/consume/save operations, idempotent add/consume/delete/save retries, stable-ID-only queue reordering, and shuffle consumption of the final item. Additive migrations 0010 and 0011 persist mutation receipts. The latest CI run is pending for the current PR head; the PR remains draft, open, unmerged, and undeployed. No queue feature has been deployed to the Raspberry Pi.

The product consists of one self-hosted server and four client experiences: Android, Desktop, Web, and a separate Admin application. See [Client Platform Strategy](CLIENT_PLATFORM_STRATEGY.md) for product scope, responsibilities, repository boundaries, and shared API principles.

## Phase 0 — Architecture and repository foundation

- [x] Server repository created.
- [x] Initial product requirements documented.
- [x] Architecture and metadata policy documented.
- [x] API contract outline documented.
- [x] Apache License 2.0 selected and added.
- [x] Initial relational data model documented in `docs/DATA_MODEL.md`.
- [x] SQLite schema migrations, indexes, integrity triggers, Go connection/migration code, and initial catalogue repository added.
- [ ] Review and approve architecture and data-model baseline.
- [ ] Select contribution policy and add contribution guidance.

## Phase 1 — Server foundation

- [x] Translate the initial model into SQLite migrations and indexes.
- [x] Initialize Go module and database CLI executable.
- [x] Add secure first-run owner/library/root initialization with Argon2id password hashing.
- [x] Add SQLite connection, WAL setup, migrations, and initial repository layer.
- [x] Add stable server identity persistence.
- [x] Add CLI commands for owner/library initialization, adding library roots, and scans.
- [x] Add HTTP health, readiness, and server identity endpoints.
- [x] Add a persistent HTTP process with graceful shutdown.
- [x] Add Docker Compose deployment with persistent data, read-only music mount, and healthcheck.
- [x] Add CI for formatting, tests, static analysis, and ARM64/AMD64 cross-builds.
- [x] Add Dockerfile and multi-architecture GHCR release workflow.

## Phase 2 — Metadata and library scanner

- [x] Implement the read-only TagLib metadata reader with multi-value tags and technical audio properties.
- [x] Add Picard MusicBrainz key mapping for Recording, Release Track, Release, Release Group, Artist, and Work IDs.
- [x] Generate real MP3, FLAC, M4A, Ogg Vorbis, Opus, WAV, and WavPack fixtures in CI using FFmpeg.
- [ ] Validate an additional hand-tagged fixture set created with the Picard desktop application.
- [x] Implement safe filesystem traversal; reject symlink roots and ignore symlinked files/directories.
- [x] Implement full scans, scan history, per-file scan errors, and cancellation.
- [x] Persist technical properties, source tags, normalized Recording/Release/Release Group/Release Track links, Artist Credits, ISRC, Work, genres, and embedded artwork.
- [x] Implement incremental rescans by size and modification time, forced rescans, and missing-file detection after complete walks only.
- [x] Add bounded parallel metadata reading, batched SQLite writes, and incremental-scan performance improvements.
- [x] Add periodic CLI scan progress output.

## Phase 3 — Product platform and API contract

- [x] Document the four client experiences and their responsibilities: Android, Desktop, Web, and Admin.
- [x] Document the shared-server architecture, proposed repository boundaries, security principles, and delivery sequence.
- [ ] Review and approve the multi-client product strategy.
- [ ] Reconcile the current `/v1/server` endpoint with the planned `/api/v1` API namespace; define compatibility behavior.
- [ ] Define stable resource IDs, DTOs, pagination, sorting, filters, limits, and a common error envelope.
- [ ] Define authentication, device sessions, revocation, role/permission matrix, and browser session security.
- [ ] Define the authenticated library/scan control API and live progress transport (SSE with polling fallback).
- [x] Draft the shared OpenAPI 3.1 contract at `api/openapi.yaml`, covering authentication, catalogue, media, shared playback queues, library scans, and Admin operations.
- [x] Add an OpenAPI lint step to GitHub Actions CI.
- [ ] Review and freeze the OpenAPI contract before client implementation.
- [ ] Add server API conformance/integration tests against the OpenAPI contract.
- [ ] Confirm the first supported browser matrix and validate the Web technology choice before implementation. The Desktop technology spike is scheduled to run in parallel with Android implementation in Phase 7.

## Phase 4 — Server API and shared services

### Authentication and authorization

- [x] Provision the first owner securely through the CLI; public self-registration remains disabled.
- [x] Implement native/browser login/logout, current session, password change, revocable client/device sessions, and session expiry.
- [x] Enforce server-side authorization on authentication/device and owner-only Admin endpoints.
- [x] Implement secure browser cookies and CSRF validation for state-changing requests.
- [ ] Define and implement strict allowed-origin CORS policy before supporting separately hosted Web/Admin frontends.
- [x] Keep public self-registration disabled.

### Library and administration services

- [x] Expose libraries and library roots through owner-only Admin endpoints.
- [x] Start, inspect, and cancel scans through authenticated endpoints.
- [x] Expose scan history, counters, duration, status, and per-file errors.
- [x] Publish live scan progress using SSE, with polling fallback.
- [x] Expose safe server/database status needed by the Admin application.
- [x] Prevent overlapping scans per root and recover interrupted API-managed scans after a server restart.
- [ ] Implement safe backup/restore operations and document recovery before exposing destructive restore actions.

### Catalogue and media

- [x] Implement paginated artists, album groups, releases, tracks/files, genres, and tag-detail endpoints.
- [x] Implement search, filters, stable sorting, and bounded random selection.
- [x] Implement authenticated original-audio streaming with HTTP Range and seeking support (PR #9).
- [x] Implement authenticated artwork endpoints (PR #9).
- [x] Implement shared mutable playback queues: automatic queue retention, user-supplied names, ordered occurrences, cross-device access, and per-device playback state (PR #11).
- [x] Make queue-add, consume, delete, and manual-save retries idempotent after lost responses; bind delayed operations to explicit queue IDs (PR #11; current CI run pending).
- [x] Add integration tests for catalogue authorization, pagination, filtering, search, and bounded random selection.
- [x] Add integration tests for streaming ranges, artwork, queue order/revisions, cross-device access, stale cursor reconciliation, shuffle final-item consumption, stable-ID reordering, offline queue-scoped retries, and queue migrations (PRs #9 and #11).

## Phase 5 — Admin panel MVP

**Server-side Admin API:** implemented in PR #6. The owner-only browser Admin application is implemented in `VlaK0r/music-web/apps/admin`; backup/restore operations and a few operational hardening checks remain.

Proposed application: `admin` in the same `VlaK0r/music-web` workspace. It is a distinct owner-only application, not a hidden section of the music player.

Admin is deliberately delivered before the music clients so the owner can operate and diagnose the server without relying on SSH or CLI commands.

- [x] Establish the shared Web workspace foundations: build tooling, API client, secure browser authentication, routing, and responsive application shell.
- [x] Implement an owner-only sign-in and separate administrative navigation.
- [x] Show server identity, version, readiness, and operational overview.
- [x] View and manage library roots with validation and explicit destructive-action confirmation.
- [x] Start/cancel scans and show live progress, history, and per-file errors.
- [x] View registered clients/devices and revoke sessions.
- [x] Show database migration/integrity state.
- [ ] Implement safe backup/restore workflows with documented recovery testing.
- [x] Provide sanitized diagnostics without exposing credentials, tokens, or unnecessary absolute paths.
- [ ] Test that non-owner sessions cannot call administrative API operations, regardless of UI state.

The shared Web workspace foundations may be reused by the later Web client, but Admin and Web remain separate applications with independent navigation and authorization.

## Phase 6 — Android client MVP

Repository: [VlaK0r/music-android](https://github.com/VlaK0r/music-android).

- [ ] Implement server profiles, secure sign-in, server identity verification, and resilient LAN/remote endpoint selection.
- [ ] Implement library browsing, search, filters, track details, tags, and artwork.
- [ ] Implement playback, shared queues, shuffle/repeat, and seeking.
- [ ] Implement reliable background playback, notification, lock-screen, Bluetooth, and audio-focus behavior.
- [ ] Persist the local queue copy and device playback state across process/device restarts; synchronize shared queue contents with the server.
- [ ] Implement and validate ReplayGain and gapless behavior on the supported device/codec matrix.
- [ ] Validate Android Auto browsing/playback, network interruption recovery, and queue reconciliation between devices.

## Phase 7 — Desktop client MVP

Proposed repository: `VlaK0r/music-desktop`.

Run the Desktop technology spike in parallel with Android implementation, then complete the Desktop MVP after the spike is accepted.

- [ ] Prototype and validate the desktop framework, packaging, playback engine, and OS media integration while Android is being developed.
- [ ] Decide and document the supported Linux, Windows, and macOS versions based on prototype results.
- [ ] Implement server profiles, secure sign-in, and server identity verification.
- [ ] Implement library browsing, search, filters, track details, tags, and artwork.
- [ ] Implement playback, shared queues, seeking, shuffle/repeat, and named queue management.
- [ ] Implement keyboard shortcuts, desktop media controls, and persistent local preferences.
- [ ] Validate install/update/uninstall and playback behavior on the supported OS matrix.

## Phase 8 — Web client MVP

Proposed application: `web` in `VlaK0r/music-web`, sharing workspace infrastructure with Admin but remaining a separate user-facing application.

- [ ] Implement the Web client shell, responsive navigation, API integration, and browser authentication using the shared workspace foundations.
- [ ] Implement responsive library browsing, search, filters, track details, and artwork.
- [ ] Implement browser playback, shared queues, seeking, and named queue management.
- [ ] Handle browser autoplay policy, supported formats, expired sessions, and network recovery.
- [ ] Validate accessibility and the supported desktop/mobile browser matrix.
- [ ] Evaluate installable PWA support without making offline audio downloads an MVP dependency.

## Phase 9 — Cross-client stability and first release

- [ ] Approve and maintain the supported client/server compatibility matrix.
- [ ] Add end-to-end contract tests across Android, Desktop, Web, and Admin.
- [ ] Complete security review of authentication, browser sessions, streaming, and administrative actions.
- [ ] Complete backup and restore procedure and recovery testing.
- [ ] Run ARM64 Raspberry Pi and AMD64 deployment/resource tests.
- [ ] Validate concurrent clients and long-running library operation.
- [ ] Complete accessibility, packaging, update, and operational documentation.
- [ ] Cut the first tagged server and client releases.

## Explicitly out of scope for the initial product release

- Full offline audio download/library synchronization.
- Audio transcoding.
- Cloud accounts or a vendor-hosted backend.
- Listening analytics, recommendations, or automatic library quality scoring.
- Automatic metadata rewriting or modification of source audio files.
- Full offline audio download/library synchronization.
