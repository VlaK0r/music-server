# Music Server

Сервер, API, сканер музыкальной библиотеки, база данных и Docker-развёртывание.

A self-hosted music library and streaming server for the Music project.

## Goals

- Index music stored on the owner's storage.
- Read common audio metadata and MusicBrainz Picard-style tags without modifying source files.
- Expose a versioned API for the Android client.
- Stream original audio files with HTTP byte-range support.
- Keep catalogue data and playlists under the owner's control.
- Run efficiently on ARM64 Raspberry Pi hardware and AMD64 Linux hosts.

## Project status

**Stage:** architecture and repository foundation, version 0.1. No production server functionality has been implemented yet.

## Documentation

- [Product requirements](docs/PRODUCT_REQUIREMENTS.md)
- [Architecture](docs/ARCHITECTURE.md)
- [Data model](docs/DATA_MODEL.md)
- [Database operations](docs/DATABASE.md)
- [Metadata and MusicBrainz compatibility](docs/METADATA.md)
- [API contract](docs/API_CONTRACT.md)
- [Roadmap](docs/ROADMAP.md)

## Database bootstrap

```sh
go run ./cmd/music-server db migrate
go run ./cmd/music-server db status
go run ./cmd/music-server db check
```

The default database is `./data/music.db`; set `MUSIC_DB_PATH` to override it. See [database operations](docs/DATABASE.md).

## Initial technology direction

- Go modular monolith
- SQLite on local storage via pinned pure-Go `modernc.org/sqlite` driver, WAL mode
- REST/JSON API with an OpenAPI contract
- Docker deployment
- HTTPS via a reverse proxy such as Caddy
- GitHub Actions for tests and multi-platform container builds

Exact library and tool versions will be selected and pinned when implementation begins.

## Design principles

1. Original audio files are read-only.
2. MusicBrainz identifiers are stored as external IDs, not display names.
3. Unknown textual tags are retained rather than discarded.
4. The server does not require an external music service to operate.
5. API and database changes are versioned and migrated.
6. Security and data ownership are requirements from the first implementation.

## Build and tests

The repository includes Go tests, CI checks for formatting and static analysis, and Linux ARM64/AMD64 cross-compilation. Tagged releases can publish a multi-platform image to GitHub Container Registry.

The Apache-2.0 license covers this project's own work; third-party dependencies keep their respective licenses. See [third-party notices](THIRD_PARTY_NOTICES.md).

## License

This project is licensed under the **Apache License, Version 2.0**. See [LICENSE](LICENSE).

SPDX identifier: `Apache-2.0`.
