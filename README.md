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

**Stage:** SQLite catalogue, read-only metadata reader, first-run owner setup, and incremental library scanner are implemented. The versioned HTTP API, search, authentication endpoints, and audio streaming remain future phases.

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

## First library setup

The first-run command creates one owner account, a library, and its initial filesystem root. The root must already exist and must not be a symbolic link. Set a strong password through the environment; the CLI intentionally does not accept passwords as command-line arguments.

```sh
go run ./cmd/music-server db migrate

read -rsp "Initial owner password: " MUSIC_ADMIN_PASSWORD
echo
export MUSIC_ADMIN_PASSWORD

go run ./cmd/music-server library init \
  --username owner \
  --name Music \
  --root /music
```

Save the printed **Library root ID**. Use it for scanning:

```sh
go run ./cmd/music-server library scan --root-id <LIBRARY_ROOT_ID>
```

The scanner reads audio files without changing them. Add another directory with `library add-root --library-id <LIBRARY_ID> --root /archive`. An unchanged file is skipped using its size and modification time; `--force` rereads its metadata and recalculates its SHA-256 hash.

Embedded artwork is stored separately under `./data/artwork` by default. Override it with `MUSIC_ARTWORK_PATH` or `--artwork-dir`. In Docker, mount `/data` as a writable volume and mount the music directory read-only.

## Initial technology direction

- Go modular monolith
- SQLite on local storage via pinned pure-Go `modernc.org/sqlite` driver, WAL mode
- REST/JSON API with an OpenAPI contract
- Docker deployment
- HTTPS via a reverse proxy such as Caddy
- GitHub Actions for real audio-container fixtures, tests, and multi-platform container builds

Go toolchain and direct dependencies are pinned in `go.mod`; CI verifies the selected versions and transitive dependency checksums.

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
