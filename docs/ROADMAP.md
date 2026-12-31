# Roadmap

**Current stage:** SQLite catalogue, metadata reader, incremental scanner, and initial persistent HTTP process implemented; catalogue/streaming API remains next.

## Phase 0 — Architecture and repository foundation

- [x] Server repository created.
- [x] Initial product requirements documented.
- [x] Architecture and metadata policy documented.
- [x] API contract outline documented.
- [x] Apache License 2.0 selected and added.
- [x] Initial relational data model documented in `docs/DATA_MODEL.md`.
- [x] SQLite schema migrations, indexes, integrity triggers, Go connection/migration code, and initial catalogue repository added.
- [x] Deterministic MusicBrainz/Picard fixture and database/catalogue integration tests added.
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

## Phase 3 — Catalogue and streaming API

- [ ] Define resource IDs and DTOs from the approved data model.
- [ ] Publish the OpenAPI contract shared with the Android repository.
- [ ] Artists, album groups, releases, tracks, files, genres, and search.
- [ ] Random selection and filters.
- [ ] Authenticated audio streaming with Range support.
- [ ] Artwork endpoints.
- [ ] Playlist API and integration tests.

## Phase 4 — Stability and first server release

- [ ] Backup and restore procedure.
- [ ] Security review.
- [ ] ARM64 and AMD64 deployment tests.
- [ ] Raspberry Pi resource and long-running scan tests.
- [ ] First tagged release.
