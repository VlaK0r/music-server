-- Keep a durable receipt for client-issued queue item IDs. These rows are
-- intentionally independent of playback_queue_items so a retry remains
-- idempotent even after the occurrence has been consumed or removed.
CREATE TABLE playback_queue_item_mutations (
  item_id TEXT PRIMARY KEY NOT NULL,
  owner_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  queue_id TEXT NOT NULL,
  audio_file_id TEXT NOT NULL,
  requested_position INTEGER NOT NULL DEFAULT -1,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  CHECK (length(item_id) BETWEEN 1 AND 128),
  CHECK (requested_position >= -1)
);

CREATE INDEX ix_playback_queue_item_mutations_owner_queue
  ON playback_queue_item_mutations(owner_user_id, queue_id, created_at);
