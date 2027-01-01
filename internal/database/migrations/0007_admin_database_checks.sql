CREATE TABLE admin_database_check_state (
  id INTEGER PRIMARY KEY CHECK(id=1),
  status TEXT NOT NULL CHECK(status IN ('ok','failed')),
  checked_at TEXT NOT NULL,
  duration_ms INTEGER NOT NULL CHECK(duration_ms >= 0),
  messages_json TEXT NOT NULL,
  last_success_at TEXT
);
