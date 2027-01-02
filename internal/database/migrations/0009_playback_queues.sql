-- Shared mutable playback queues. Playback position and transport state are per device.
CREATE TABLE playback_queues (
  id TEXT PRIMARY KEY NOT NULL,
  owner_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  queue_kind TEXT NOT NULL CHECK(queue_kind IN ('automatic','saved')),
  name TEXT,
  origin_device_id TEXT REFERENCES client_devices(id) ON DELETE SET NULL,
  revision INTEGER NOT NULL DEFAULT 1 CHECK(revision > 0),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  CHECK (
    (queue_kind='automatic' AND name IS NULL) OR
    (queue_kind='saved' AND name IS NOT NULL AND length(trim(name)) > 0)
  )
);

CREATE UNIQUE INDEX ux_playback_queues_saved_name
  ON playback_queues(owner_user_id, name COLLATE NOCASE)
  WHERE queue_kind='saved';
CREATE INDEX ix_playback_queues_owner_updated
  ON playback_queues(owner_user_id, updated_at DESC, id);

CREATE TABLE playback_queue_items (
  id TEXT PRIMARY KEY NOT NULL,
  queue_id TEXT NOT NULL REFERENCES playback_queues(id) ON DELETE CASCADE,
  audio_file_id TEXT NOT NULL REFERENCES audio_files(id) ON DELETE CASCADE,
  position INTEGER NOT NULL CHECK(position >= 0),
  added_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  UNIQUE(queue_id, position)
);
CREATE INDEX ix_playback_queue_items_audio_file
  ON playback_queue_items(audio_file_id);
CREATE INDEX ix_playback_queue_items_queue_order
  ON playback_queue_items(queue_id, position, id);

-- Each device has one active queue, but its playback cursor is remembered for
-- every queue it has opened. Switching away from a queue must not lose progress.
CREATE TABLE device_active_queues (
  client_device_id TEXT PRIMARY KEY NOT NULL REFERENCES client_devices(id) ON DELETE CASCADE,
  queue_id TEXT NOT NULL REFERENCES playback_queues(id) ON DELETE RESTRICT,
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX ix_device_active_queues_queue
  ON device_active_queues(queue_id);

CREATE TABLE device_playback_state (
  client_device_id TEXT NOT NULL REFERENCES client_devices(id) ON DELETE CASCADE,
  queue_id TEXT NOT NULL REFERENCES playback_queues(id) ON DELETE CASCADE,
  current_item_id TEXT,
  position_ms INTEGER NOT NULL DEFAULT 0 CHECK(position_ms >= 0),
  playback_status TEXT NOT NULL DEFAULT 'paused'
    CHECK(playback_status IN ('playing','paused','stopped')),
  shuffle_enabled INTEGER NOT NULL DEFAULT 0 CHECK(shuffle_enabled IN (0,1)),
  repeat_mode TEXT NOT NULL DEFAULT 'off' CHECK(repeat_mode IN ('off','one','all')),
  revision INTEGER NOT NULL DEFAULT 1 CHECK(revision > 0),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  PRIMARY KEY(client_device_id, queue_id)
);
CREATE INDEX ix_device_playback_state_queue
  ON device_playback_state(queue_id);
