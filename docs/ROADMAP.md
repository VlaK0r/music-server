# Roadmap

**Current stage:** SQLite database foundation implemented; hosted CI is the next verification gate.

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
- [ ] Add application configuration loading and validation.
- [x] Add SQLite connection, WAL setup, migrations, and initial repository layer.
- [x] Add stable server identity persistence.
- [ ] Add HTTP health and server identity endpoints.
- [x] Add CI for formatting, tests, static analysis, and ARM64/AMD64 cross-builds.
- [x] Add Dockerfile and multi-architecture GHCR release workflow.

## Phase 2 — Metadata and library scanner

- [ ] Implement format-specific metadata readers.
- [x] Add deterministic SQL fixture for Recording vs Release Track MBID mapping.
- [ ] Add real audio files tagged with Picard for each supported container format.
- [ ] Implement library roots and safe filesystem traversal.
- [ ] Implement full scan and scan status.
- [ ] Persist normalized catalogue and retained tags.
- [ ] Implement incremental rescans and deletion detection.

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
