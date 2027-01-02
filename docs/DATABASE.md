# Database Operations

**Document version:** 0.3

## SQLite driver

The server uses the pure-Go `modernc.org/sqlite` driver, pinned in `go.mod`. This avoids CGO for Linux ARM64 (Raspberry Pi) and Linux AMD64 (VPS) builds.

The project uses SQLite on a local filesystem. Do not place the live database on NFS, SMB, or another network-mounted filesystem.

## Database path

Default: `./data/music.db`.

Override with the `MUSIC_DB_PATH` environment variable or the `--path` flag on database CLI commands.

## Commands

From the repository root:

```sh
# Compile and run the database management CLI
go run ./cmd/music-server db migrate
go run ./cmd/music-server db status
go run ./cmd/music-server db check
# Override the default 15-minute timeout when needed
go run ./cmd/music-server db check --timeout 20m

# Specify a database file
go run ./cmd/music-server db migrate --path ./data/dev.db

# Show version
go run ./cmd/music-server version
```

- `db migrate` applies pending embedded migrations.
- `db status` lists embedded migrations and checks applied checksums.
- `db check` runs SQLite `integrity_check` and `foreign_key_check` with a 15-minute default timeout; override it with `--timeout` (for example, `--timeout 20m`). The full integrity scan reads every database page and can take several minutes on a Raspberry Pi.

## Playback queue persistence

Migration `0009_playback_queues.sql` adds shared mutable queue records and ordered queue occurrences, plus one active-queue pointer per device and a separate playback-state row for each device/queue pair. Queue items reference indexed audio files; queue revisions support optimistic concurrency. Migration `0010_playback_queue_item_mutations.sql` stores durable receipts for client-generated queue-item IDs so a retried add cannot create a duplicate or resurrect an occurrence that has since been removed. Migration `0011_playback_queue_item_consumptions.sql` records completed consume operations so a response-lost retry cannot consume a second item. The old playlist tables from the initial schema are retained only for migration compatibility and are not used by the API or clients.

## Migration policy

- SQL migration files are embedded into the executable at build time.
- File names use a monotonically increasing numeric prefix, e.g. `0003_add_track_index.sql`.
- Applied migration checksums are stored in `schema_migrations`.
- The executable refuses to continue when an already-applied migration has been edited, removed, or replaced.
- Do not edit a migration after it has been applied to a deployed database. Add a new migration instead.
- Each migration and its checksum record are applied in one transaction.

## SQLite connection policy

The connection layer configures:

- foreign-key enforcement on every physical connection;
- WAL journal mode;
- `synchronous=NORMAL`;
- a 5-second busy timeout;
- a bounded connection pool.

WAL allows readers to continue while a writer is active, but SQLite still serializes write transactions. Scanner writes must remain short and bounded. The Admin database integrity check runs as a background job with a 15-minute server-side deadline; the browser polls its status, so the HTTP request is not held open for the duration of a full database scan. The latest result and last successful check timestamp are persisted in the database.

## Interrupted scan recovery

The scanner updates `scan_runs.updated_at` after each committed batch. At server startup, all queued/running API scans are marked failed because their in-process workers cannot survive a server restart. CLI scans are marked failed only when their last progress update is older than 30 minutes; recent CLI heartbeats are left untouched. The failed run remains in history and can be retried.

## Backup and restore

A live WAL database may consist of the main database file and `-wal` / `-shm` companion files. Do not back up only the main file with an arbitrary filesystem copy while the server is running.

For the initial operational procedure, stop the server cleanly, ensure all connections are closed, then back up the database file and the separate artwork/configuration data. A later backup command should use SQLite's online backup API to create a consistent live snapshot.

After restoring, run:

```sh
go run ./cmd/music-server db check --path ./data/music.db
```

## Test data

`testdata/musicbrainz_fixture.sql` is deterministic synthetic data (not real MusicBrainz entity records). It exercises a shared Recording across two Release Tracks, multiple release editions, multi-disc media, Artist Credit join phrases, Picard-style Recording/Release Track tag mapping, multiple genres, unknown tags, and repeated queue items (separate occurrence IDs).
