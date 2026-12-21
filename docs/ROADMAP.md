# Roadmap

**Current stage:** architecture and data-model review.

## Phase 0 — Architecture and repository foundation

- [x] Server repository created.
- [x] Initial product requirements documented.
- [x] Architecture and metadata policy documented.
- [x] API contract outline documented.
- [x] Apache License 2.0 selected and added.
- [x] Initial relational data model drafted in `docs/DATA_MODEL.md`.
- [ ] Review and approve architecture and data-model baseline.
- [ ] Select contribution policy and add contribution guidance.

## Phase 1 — Server foundation

- [ ] Translate the approved model into SQLite migrations.
- [ ] Initialize Go module and executable.
- [ ] Add configuration loading and validation.
- [ ] Add SQLite connection, migrations, and repository layer.
- [ ] Add health and server identity endpoints.
- [ ] Add CI for formatting, tests, and static analysis.
- [ ] Add Dockerfile and multi-architecture build workflow.

## Phase 2 — Metadata and library scanner

- [ ] Implement format-specific metadata readers.
- [ ] Add Picard-oriented metadata fixtures, including Recording vs Release Track MBID mapping.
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
