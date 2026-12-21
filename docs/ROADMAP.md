# Roadmap

**Current stage:** planning and repository foundation.

## Phase 0 — Architecture and repository foundation

- [x] Server repository created.
- [x] Initial product requirements documented.
- [x] Architecture and metadata policy documented.
- [x] API contract outline documented.
- [ ] Review and approve architecture baseline.
- [ ] Select license and contribution policy.

## Phase 1 — Server foundation

- [ ] Initialize Go module and executable.
- [ ] Add configuration loading and validation.
- [ ] Add SQLite connection, migrations, and repository layer.
- [ ] Add health and server identity endpoints.
- [ ] Add CI for formatting, tests, and static analysis.
- [ ] Add Dockerfile and multi-architecture build workflow.

## Phase 2 — Metadata and library scanner

- [ ] Implement format-specific metadata readers.
- [ ] Add Picard-oriented metadata fixtures.
- [ ] Implement library roots and safe filesystem traversal.
- [ ] Implement full scan and scan status.
- [ ] Persist normalized catalogue and retained tags.
- [ ] Implement incremental rescans and deletion detection.

## Phase 3 — Catalogue and streaming API

- [ ] Artists, albums, tracks, genres, and search.
- [ ] Random selection and filters.
- [ ] Authenticated audio streaming with Range support.
- [ ] Artwork endpoints.
- [ ] Playlist API.
- [ ] OpenAPI contract and API integration tests.

## Phase 4 — Stability and first server release

- [ ] Backup and restore procedure.
- [ ] Security review.
- [ ] ARM64 and AMD64 deployment tests.
- [ ] Raspberry Pi resource and long-running scan tests.
- [ ] First tagged release.
