# Docker deployment

## What runs in the container

The Compose service pulls the published multi-platform image from GitHub Container Registry (GHCR). GitHub Actions builds and publishes Linux AMD64 and ARM64 images on every push to `main`, on version tags (`v*`), and when manually dispatched.

On startup the process applies pending SQLite migrations, creates the stable server ID if this is a fresh database, and then listens on port 8080.

Operational endpoints:

- `GET /healthz` — process health.
- `GET /readyz` — checks that the database is reachable.
- `GET /v1/server` — server ID, application version, and API version.

The server exposes authenticated catalogue/search APIs, original-audio streaming with HTTP Range support, artwork delivery, shared mutable playback queues, device-specific playback state, native/browser sessions, and owner-only library/scan/database administration APIs. The separate Admin web application is maintained in [music-web](https://github.com/VlaK0r/music-web). Playback queues are shared across devices; manual queue names label the same mutable queue rather than creating snapshots. There is no playlist feature. The initial owner and library root are provisioned through the CLI.

## Requirements

- Docker Engine with the Compose plugin.
- A host directory containing music files.
- A writable Docker volume for the database and cached artwork.

## First launch

From the repository directory:

```sh
git clone https://github.com/VlaK0r/music-server.git
cd music-server

cp .env.example .env
mkdir -p music

docker compose pull
docker compose up -d
```

The published image is a multi-platform manifest. Docker automatically selects Linux AMD64 for a typical VPS or Linux ARM64 for a 64-bit Raspberry Pi. No Go toolchain or local source build is needed on the server.

The default image is `ghcr.io/vlak0r/music-server:latest`. Override it with `MUSIC_SERVER_IMAGE` in `.env` to pin a specific version or SHA tag.

The default host binding is `127.0.0.1:8080`. Verify the deployment:

```sh
docker compose ps
docker compose logs -f music-server
curl http://127.0.0.1:8080/healthz
curl http://127.0.0.1:8080/readyz
curl http://127.0.0.1:8080/v1/server
```

## GHCR package access

The first successful publish creates the package `ghcr.io/vlak0r/music-server`. GitHub Container Registry packages may initially be private. To allow Raspberry Pi/VPS hosts to pull without credentials, open the repository's **Packages** section, open `music-server`, then use **Package settings → Change visibility → Public**.

If you keep the package private, authenticate Docker on each host with a GitHub token that has `read:packages`:

```sh
echo "$GHCR_TOKEN" | docker login ghcr.io -u YOUR_GITHUB_USERNAME --password-stdin
```

## Configure the music directory

Edit `.env`:

```dotenv
MUSIC_LIBRARY_PATH=/absolute/path/to/your/music
MUSIC_SERVER_BIND=127.0.0.1
MUSIC_SERVER_PORT=8080
MUSIC_SERVER_IMAGE=ghcr.io/vlak0r/music-server:latest
```

The music directory is mounted at `/music` inside the container with read-only access. The scanner and playback API cannot alter the original audio files. The SQLite database and artwork cache are stored separately in the named `music-server-data` volume.

To make the service reachable on the LAN, change `MUSIC_SERVER_BIND` to the host's LAN IP address. Binding to `0.0.0.0` exposes the service on every host interface; do this only behind an appropriate firewall or reverse proxy. Health and server-identity endpoints are public, while `/api/v1` catalogue, media, playback, session, and Admin operations enforce their documented authentication and authorization rules. Public self-registration is disabled.

After changing the Compose configuration:

```sh
docker compose pull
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

The service stores its SQLite database and artwork cache in the named volume `music-server-data`. One-shot CLI containers reuse this same volume. The playback-queue feature uses additive SQLite migrations `0009_playback_queues.sql`, `0010_playback_queue_item_mutations.sql`, and `0011_playback_queue_item_consumptions.sql`. These add queue/state and retry-receipt tables; they do not recreate or clear the existing catalogue tables or music directory.

## Update, stop, and backup

Pull the newest image published by GitHub Actions and recreate the container:

```sh
docker compose pull
docker compose up -d
```

To pin an immutable build, set `MUSIC_SERVER_IMAGE=ghcr.io/vlak0r/music-server:sha-<commit>` in `.env` instead of `latest`.

Stop the service while retaining all data:

```sh
docker compose down
```

Do not remove the named volume when updating. `docker compose down -v` deletes the database and cached artwork.

For a consistent SQLite backup, stop the service first, then back up the entire named volume, including `music.db`, any SQLite WAL/SHM companions, and the artwork directory. Do not copy only `music.db` from a live volume. Before applying queue migrations to an existing installation, verify the `music-server-data` volume name and create a dated backup; never run `docker compose down -v`, delete the named volume, or reinitialize the library as part of an ordinary update. See [Database Operations](DATABASE.md).

## Komodo deployment

Create a Komodo Stack from this repository and use the root `compose.yaml`. Configure the Stack environment variables to match `.env.example`. Set `MUSIC_LIBRARY_PATH` to the host directory that contains the collection and make sure that directory is accessible to the Docker daemon. Komodo will pull the prebuilt GHCR image; there is no need to build the Go project on the host. Redeploy after a new image has been published, or run `docker compose pull` before restarting the Stack.

If a reverse proxy runs in another container, the default host-loopback port binding will not be reachable from that container. Configure a shared Docker network and proxy to `music-server:8080`, or deliberately bind a host interface and firewall it. Do not expose the unauthenticated operational endpoints directly to the public Internet.
