-- Durable acknowledgements for queue-consume operations. A response may be
-- lost after the queue mutation commits; retrying the same item occurrence
-- must not consume again or depend on the queue still being active on device.
CREATE TABLE playback_queue_item_consumptions (
  item_id TEXT PRIMARY KEY NOT NULL,
  owner_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  queue_id TEXT NOT NULL REFERENCES playback_queues(id) ON DELETE CASCADE,
  requested_next_item_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
  CHECK (length(item_id) BETWEEN 1 AND 128),
  CHECK (length(requested_next_item_id) <= 128)
);

CREATE INDEX ix_playback_queue_item_consumptions_owner_queue
  ON playback_queue_item_consumptions(owner_user_id, queue_id, created_at);
