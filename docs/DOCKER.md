# Docker deployment

## What runs in the container

The Compose service starts the persistent HTTP process. On startup it applies pending SQLite migrations, creates the stable server ID if this is a fresh database, and then listens on port 8080.

Operational endpoints:

- `GET /healthz` — process health.
- `GET /readyz` — checks that the database is reachable.
- `GET /v1/server` — server ID, application version, and API version.

The catalogue, authentication, search, artwork, and audio-streaming HTTP endpoints are not implemented yet. Library initialization and scanning are currently invoked as one-shot CLI commands through the same image.

## Requirements

- Docker Engine with the Compose plugin.
- A host directory containing music files.
- A writable Docker volume for the database and cached artwork.

## First launch

From the repository directory:

```sh
cp .env.example .env
mkdir -p music
docker compose up -d --build
```

The Compose file builds for the native host architecture. It works on Linux AMD64 and ARM64, including a 64-bit Raspberry Pi OS installation.

The default host binding is `127.0.0.1:8080`. Verify the deployment:

```sh
docker compose ps
docker compose logs -f music-server
curl http://127.0.0.1:8080/healthz
curl http://127.0.0.1:8080/readyz
curl http://127.0.0.1:8080/v1/server
```

## Configure the music directory

Edit `.env`:

```dotenv
MUSIC_LIBRARY_PATH=/absolute/path/to/your/music
MUSIC_SERVER_BIND=127.0.0.1
MUSIC_SERVER_PORT=8080
```

The music directory is mounted at `/music` inside the container with read-only access. The scanner cannot alter the original audio files.

To make the service reachable on the LAN, change `MUSIC_SERVER_BIND` to the host's LAN IP address. Binding to `0.0.0.0` exposes the operational endpoints on every host interface; do this only behind an appropriate firewall or reverse proxy. The current HTTP endpoints do not provide user authentication.

After changing the Compose configuration:

```sh
docker compose up -d
```

## First-time owner and library initialization

Run this once for a new database. The password is passed as an environment variable and is not placed in the command line:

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

Save the printed Library ID and Library root ID. The root ID is required for scanning.

## Scan and maintain the library

```sh
docker compose run --rm music-server library scan --root-id <LIBRARY_ROOT_ID>
docker compose run --rm music-server library scan --root-id <LIBRARY_ROOT_ID> --force
docker compose run --rm music-server db status
docker compose run --rm music-server db check
```

An ordinary scan skips unchanged files using size and modification time. The `--force` option rereads metadata and recalculates hashes.

The service stores its SQLite database and artwork cache in the named volume `music-server-data`. One-shot CLI containers reuse this same volume.

## Stop, update, and backup

Stop the service while retaining all data:

```sh
docker compose down
```

Start again after pulling source changes:

```sh
git pull
docker compose up -d --build
```

Do not remove the named volume when updating. `docker compose down -v` deletes the database and cached artwork.

For a consistent SQLite backup, stop the service first, then back up the named volume. The database may use SQLite WAL companion files while running; do not copy only `music.db` from a live volume. See [Database Operations](DATABASE.md).

## Komodo deployment

Create a Komodo Stack from this repository and use the root `compose.yaml`. Configure the Stack environment variables to match `.env.example`. Set `MUSIC_LIBRARY_PATH` to the host directory that contains the collection and make sure that directory is accessible to the Docker daemon. The Compose service builds the image locally and keeps its database/artwork in the persistent named volume.

If a reverse proxy runs in another container, the default host-loopback port binding will not be reachable from that container. Configure a shared Docker network and proxy to `music-server:8080`, or deliberately bind a host interface and firewall it. Do not expose the unauthenticated operational endpoints directly to the public Internet.
