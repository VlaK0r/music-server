# Client Platform Strategy

**Document version:** 0.1  
**Status:** Proposed product architecture baseline

## 1. Product direction

Music is one self-hosted music service with four user-facing applications:

1. **Android** — mobile library browser and primary mobile playback client.
2. **Desktop** — full desktop library and playback client for Linux, Windows, and macOS.
3. **Web** — browser-based library and playback client.
4. **Admin** — a separate administrative experience for configuring and operating the server.

All four applications connect directly to the same Music Server instance. The server remains the single source of truth for the catalogue, library configuration, accounts, authorization, artwork, and shared mutable queue contents. There is no client-specific backend and no cloud account requirement.

The Admin experience is a distinct application surface, not an administrative mode that is merely hidden in the Web client's navigation. It may share the Web workspace, design system, and generated API types, but it must have its own navigation, authorization checks, and acceptance tests.

## 2. Application responsibilities

### 2.1 Android

Repository: [VlaK0r/music-android](https://github.com/VlaK0r/music-android)

- Browse artists, album groups, releases, tracks, genres, and saved queues.
- Search, filter, inspect tags, and view artwork.
- Stream original audio and manage a local playback queue.
- Provide reliable background playback, media notification, lock-screen, Bluetooth, and Android Auto integration.
- Preserve playback state through ordinary process and network interruptions.
- Use the stable server identity to validate LAN and remote URLs.

Technology direction already documented in the Android repository: Kotlin, Jetpack Compose, AndroidX Media3, Room, DataStore, Retrofit/OkHttp. The player remains service-owned and independent of UI lifecycle.

### 2.2 Desktop

Proposed repository: `VlaK0r/music-desktop`.

- Provide a full library browser, search, filters, track details, artwork, shared queues, and playback.
- Stream original audio with seeking and reliable recovery after network interruptions.
- Support keyboard shortcuts and standard desktop media controls where the operating system exposes them.
- Remember server profiles, window/layout preferences, and the local queue.
- Target Linux, Windows, and macOS; define the exact supported OS/version matrix before implementation.

**Technology direction to evaluate:** Kotlin with Compose Multiplatform is the preferred first candidate because it may allow reuse of platform-independent models, API clients, and domain logic with Android. Playback, OS integrations, and UI-specific behavior remain platform-specific. Validate packaging, audio output, and native media controls in a short desktop prototype before locking the stack.

### 2.3 Web

Proposed application: `web` in the proposed [VlaK0r/music-web](https://github.com/VlaK0r/music-web) workspace.

- Provide responsive browsing, search, filters, track/release details, artwork, shared queues, and browser playback.
- Work on desktop and mobile browsers without requiring installation.
- Use the authenticated server stream endpoint and browser-supported audio formats; report unsupported formats clearly.
- Support secure sign-in, sign-out, session expiry, and server identity verification.
- An installable PWA may be considered, but offline audio downloads and a full offline library are not MVP requirements.

**Technology direction to evaluate:** TypeScript and React for the Web and Admin applications, with shared API types, components, accessibility primitives, and design tokens. Framework and build-tool versions are selected and pinned when implementation begins.

### 2.4 Admin

A separate `admin` application in the proposed `music-web` workspace. It is not the same experience as the Web music player.

Initial owner-facing capabilities:

- Server overview: server identity, application/API version, readiness, uptime, and basic resource/operational state where safely available.
- Library management: view libraries and roots, add/remove roots, start/cancel scans, and inspect live progress.
- Scan operations: view history, totals, duration, status, and per-file errors.
- Device/session management: see registered clients and revoke a lost or unwanted session.
- Database operations: inspect migration/integrity status and access documented backup/restore workflows when implemented.
- Diagnostics: show actionable, sanitized operational errors without exposing passwords, tokens, authorization headers, or unnecessary absolute paths.

The Admin application must not perform direct database or filesystem access. All changes go through authenticated, authorized server APIs. High-impact actions such as deleting a library root or restoring a backup require explicit confirmation and safe server-side validation.

For the initial single-owner release, Admin is owner-only. The existing schema has role boundaries that can support future users, but a full multi-user administration system is not required for the first release.

## 3. Shared server contract

The server is the only supported source of application data and operations.

- Publish one authoritative OpenAPI 3 specification in `music-server/api/openapi.yaml`.
- Use versioned REST/JSON endpoints for identity, authentication, catalogue, shared queues, library operations, and administration.
- Stream original files through authenticated HTTP endpoints with correct byte-range semantics.
- Serve artwork through authenticated or explicitly policy-controlled artwork endpoints.
- Use a common error envelope, stable opaque local IDs, documented pagination, sorting, limits, and filter semantics.
- Expose server capabilities and API compatibility information so clients can handle optional features safely.
- Keep the server identity stable across LAN and remote URLs.
- Provide live scan progress through Server-Sent Events (SSE) where practical, with polling as a fallback. The HTTP API remains authoritative for the final scan result.
- Add contract tests so server behavior cannot silently diverge from the OpenAPI specification.

The existing operational endpoints `/healthz` and `/readyz` remain operational health checks. The versioned server identity endpoint should become `/api/v1/server`; the current `/v1/server` may remain as a temporary compatibility alias during migration.

## 4. Shared behavior and client-specific behavior

The following capabilities should be consistent across Android, Desktop, and Web:

- Browse the same server catalogue and use the same search/filter semantics.
- See the same saved queues and artwork.
- Use the same identity, authorization, and error semantics.
- Stream the same original audio files without client-specific transcoding assumptions.
- Preserve user data on transient network failures.

Some behavior is intentionally platform-specific:

- Android: background service, notification, lock-screen, Bluetooth, Android Auto, mobile network changes.
- Desktop: keyboard shortcuts, desktop media keys, window state, and OS-level media integration.
- Web: browser autoplay restrictions, browser audio format support, responsive interaction, and browser session security.
- Admin: configuration and operational actions; no music playback is required.

Queue contents are shared mutable server data. Each device keeps its own current queue reference and its own playback position/state for every queue it has opened. Switching away and back restores the device's previous cursor; opening a queue on another device does not overwrite that cursor.

## 5. Security and account boundaries

- No public self-registration in the private-server MVP.
- The owner controls initial setup and administrative access.
- Every protected API operation checks authorization on the server; hiding a UI control is not authorization.
- Native clients use revocable device/client sessions.
- Browser clients require a deliberate web-session design, including secure cookie/token handling, CSRF protection where applicable, strict CORS policy, and safe logout/session expiry.
- HTTPS is required over untrusted networks.
- Credentials and tokens must never appear in logs, URLs, analytics, or ordinary client preferences.
- Admin operations use a distinct authorization boundary and are tested independently from normal user operations.
- LAN and remote addresses are treated as alternate routes only after they report the same stable server ID.

The exact credential format, browser session mechanism, refresh/revocation rules, and CORS policy must be decided in the API/security design before client implementation.

## 6. Repository and code-sharing strategy

Recommended repository boundaries:

| Repository | Responsibility |
|---|---|
| `music-server` | Go backend, database, migrations, scanner, OpenAPI source, container images |
| `music-android` | Android application and Android-specific playback/system integration |
| `music-desktop` | Desktop application and desktop-specific playback/system integration |
| `music-web` | Two distinct applications: `web` music client and `admin` panel |

Do not create a separate Admin repository at the outset. Keeping Web and Admin in one workspace avoids maintaining two copies of browser authentication, API bindings, design primitives, and build tooling while preserving separate applications and security boundaries.

Share contracts and generated/API types where useful; do not force all interfaces or playback engines into one cross-platform UI. Each client owns its cache, preferences, Room/local queue mirror, and device-local playback state. The server owns the shared queue contents and canonical catalogue.

The proposed Desktop and Web repositories are planning names, not repositories already created.

## 7. MVP scope and explicit exclusions

The first product release should provide:

- A secure, usable server API.
- An owner-only Admin panel for essential server/library/device operations.
- Android playback and library browsing.
- Desktop library browsing and playback.
- Web library browsing and browser playback.

The following remain outside the initial MVP unless separately approved:

- Full offline music download/library synchronization.
- Audio transcoding.
- Cloud accounts or a vendor-hosted backend.
- Listening analytics, recommendations, or automatic library quality scoring.
- Automatic online metadata rewriting or modification of source audio files.
- Cross-device playback queue synchronization and revision conflict handling.

## 8. Delivery sequence

1. **Contract and platform foundation:** approve this strategy, reconcile endpoint naming, define resource DTOs, authentication, authorization, browser session security, pagination, errors, and OpenAPI.
2. **Server API:** implement authentication/session management, catalogue/search/random APIs, library scan controls and status, artwork, authenticated byte-range streaming, and shared mutable queues.
3. **Admin MVP:** build the shared browser workspace foundations and deliver the owner-only server overview, library/root management, scan progress/history/errors, device/session revocation, and safe database operations. Admin comes first so the owner can operate the server independently of SSH/CLI.
4. **Android MVP:** implement against the frozen contract; validate background playback, queue resilience, seeking, gapless behavior, ReplayGain, Bluetooth, and Android Auto.
5. **Desktop prototype and MVP:** run a focused technology/packaging/playback/OS-integration spike in parallel with Android implementation. After accepting the spike, complete browsing, playback, shared queues, server profiles, and desktop controls.
6. **Web MVP:** implement responsive browsing, search, shared queues, and browser playback in the same browser workspace as Admin, while keeping Web a separate application.
7. **Cross-client hardening:** contract compatibility, security review, backup/restore, performance, accessibility, supported OS/browser matrix, and first tagged release.

The Admin and Android phases can proceed in sequence once the server API is ready. The Desktop prototype deliberately overlaps Android development to surface platform risks early. The Web client follows the proven browser workspace foundations established by Admin. Client teams must not independently invent server request/response semantics.
