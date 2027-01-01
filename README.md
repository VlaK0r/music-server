# Music Server

Сервер музыкальной библиотеки: база данных, чтение метаданных, сканер, HTTP API и Docker-развёртывание.

A self-hosted music library and streaming server shared by the Android, Desktop, Web, and Admin applications.

## Product

Music is one self-hosted service with four client experiences:

- **Android** — mobile library browsing and playback, including background playback and Android Auto.
- **Desktop** — full library and playback client for Linux, Windows, and macOS.
- **Web** — responsive browser-based library and playback client.
- **Admin** — separate owner-facing panel for server, library, scan, and device/session operations.

All clients use the same versioned API. The server remains the source of truth for catalogue, library configuration, authentication, artwork, and playlists. See [Client Platform Strategy](docs/CLIENT_PLATFORM_STRATEGY.md) for the architecture and delivery plan.

Existing client repository: [VlaK0r/music-android](https://github.com/VlaK0r/music-android). Proposed repositories: `music-desktop` and `music-web` (the latter will contain separate Web and Admin applications).

## Server goals

- Index music stored on the owner's storage.
- Read common audio metadata and MusicBrainz Picard-style tags without modifying source files.
- Expose one versioned API for every client.
- Stream original audio with HTTP byte-range support.
- Keep catalogue data and playlists under the owner's control.
- Run efficiently on ARM64 Raspberry Pi hardware and AMD64 Linux hosts.

## Project status

**Stage:** SQLite catalogue, read-only metadata reader, first-run owner setup, incremental scanner, multi-platform containers, native/browser authentication, owner-only Admin APIs, and the separate Admin web application are implemented. The authenticated read-only Catalogue API is implemented in PR #8. Protected original-audio streaming with HTTP byte ranges and cached artwork delivery are implemented in PR #9. Playlists and the music player clients remain under development.

## Run with Docker Compose

GitHub Actions builds and publishes a multi-platform image to GitHub Container Registry on every push to `main`, on version tags, and on manual workflow dispatch. Docker automatically selects the correct image for AMD64 VPS hosts and ARM64 Raspberry Pi hosts.

```sh
git clone https://github.com/VlaK0r/music-server.git
cd music-server

cp .env.example .env
mkdir -p music
docker compose pull
docker compose up -d
```

The default image is `ghcr.io/vlak0r/music-server:latest`. The default HTTP port is bound to `127.0.0.1:8080`. The music directory is mounted read-only and the SQLite database/artwork are stored in the persistent Docker volume `music-server-data`.

If the GHCR package is private, authenticate once with a GitHub token that has `read:packages`. To allow unauthenticated pulls, change the package visibility to Public in GitHub Packages settings after its first publication. See [Docker deployment](docs/DOCKER.md).

Check that the container is running:

```sh
docker compose ps
docker compose logs -f music-server
curl http://127.0.0.1:8080/healthz
curl http://127.0.0.1:8080/readyz
curl http://127.0.0.1:8080/v1/server
```

On first start, the container automatically applies database migrations and creates a stable server ID. Initialize the owner and library once:

```sh
read -rsp "Initial owner password: " MUSIC_ADMIN_PASSWORD
echo
export MUSIC_ADMIN_PASSWORD

docker compose run --rm -e MUSIC_ADMIN_PASSWORD music-server library init \
  --username owner \
  --name Music \
  --root /music

unset MUSIC_ADMIN_PASSWORD
```

Keep the printed **Library ID** and **Library root ID**. Scan the music library with:

```sh
docker compose run --rm music-server library scan --root-id <LIBRARY_ROOT_ID>
```

The scanner uses a CPU-aware bounded metadata-worker pool and batched SQLite writes. While a scan is running, the CLI prints a progress snapshot to stderr every three seconds with committed and discovered file counts, added/updated/skipped totals, errors, throughput, and the last committed path. The total is not pre-counted, so the discovered count grows during filesystem traversal. Override the worker count with `--workers N`; ordinary scans do not calculate full-file SHA-256 hashes.

For another music directory, set `MUSIC_LIBRARY_PATH` in `.env` and recreate the container, or mount additional paths in Compose and register them with `library add-root`. See [Docker deployment](docs/DOCKER.md) for administration, backups, network binding, and troubleshooting.

**Current API status:** the server exposes health/readiness and server identity, native/browser authentication, device/session management, owner-only Admin operations, and authenticated catalogue browsing for artists, album groups, releases, tracks, files, tags, and genres. Catalogue search and bounded random track selection are also available. Original-audio streaming by opaque file ID (GET/HEAD with HTTP Range) and protected cached artwork endpoints are implemented. Playlists remain under development.

To update to a new image after a successful GitHub Actions publication:

```sh
docker compose pull
docker compose up -d
```

To stop the container without deleting data:

```sh
docker compose down
```

Do not use `docker compose down -v` unless you intend to delete the database and cached artwork volume.

## Documentation

- [Client platform strategy](docs/CLIENT_PLATFORM_STRATEGY.md)
- [Product requirements](docs/PRODUCT_REQUIREMENTS.md)
- [Architecture](docs/ARCHITECTURE.md)
- [Data model](docs/DATA_MODEL.md)
- [Database operations](docs/DATABASE.md)
- [Docker deployment](docs/DOCKER.md)
- [Metadata and MusicBrainz compatibility](docs/METADATA.md)
- [API contract](docs/API_CONTRACT.md)
- [Roadmap](docs/ROADMAP.md)

## Database bootstrap

The service automatically applies embedded database migrations on startup. To inspect or check the database:

```sh
docker compose run --rm music-server db status
docker compose run --rm music-server db check
```

The default database is `./data/music.db` outside Docker; in Compose it is persisted at `/data/music.db`. See [database operations](docs/DATABASE.md).

## First library setup without Docker

For local Go development, the first-run command creates one owner account, a library, and its initial filesystem root. The root must already exist and must not be a symbolic link. Set a strong password through the environment; the CLI intentionally does not accept passwords as command-line arguments.

```sh
go run ./cmd/music-server db migrate

read -rsp "Initial owner password: " MUSIC_ADMIN_PASSWORD
echo
export MUSIC_ADMIN_PASSWORD
go run ./cmd/music-server library init \
  --username owner \
  --name Music \
  --root /music

unset MUSIC_ADMIN_PASSWORD
```

Embedded artwork is stored separately under `./data/artwork` by default. Override it with `MUSIC_ARTWORK_PATH` or `--artwork-dir`.

## Initial technology direction

- Go modular monolith
- SQLite on local storage via pinned pure-Go `modernc.org/sqlite` driver
- REST/JSON API with an OpenAPI contract shared by every client
- Authenticated byte-range streaming of original audio
- Docker deployment
- HTTPS via a reverse proxy such as Caddy
- GitHub Actions for tests and multi-platform container builds

Client technology decisions are documented per repository and in the [Client Platform Strategy](docs/CLIENT_PLATFORM_STRATEGY.md). The Desktop and Web technology directions remain subject to a prototype before implementation.

## Design principles

1. Original audio files are read-only.
2. MusicBrainz identifiers are stored as external IDs, not display names.
3. Unknown textual tags are retained rather than discarded.
4. The server does not require an external music service to operate.
5. API and database changes are versioned and migrated.
6. Security and data ownership are requirements from the first implementation.
7. Every client uses the same server contract; no client accesses the database or music roots directly.

## Build and tests

The repository includes Go tests, CI checks for formatting and static analysis, and Linux ARM64/AMD64 cross-compilation. GitHub Actions publishes tagged multi-platform images to GHCR.

The Apache-2.0 license covers this project's own work; third-party dependencies keep their respective licenses. See `THIRD_PARTY_NOTICES.md`.

## License

This project is licensed under the **Apache License, Version 2.0**. See [LICENSE](LICENSE).

SPDX identifier: `Apache-2.0`.
