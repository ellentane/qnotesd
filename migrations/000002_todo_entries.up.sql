CREATE TABLE IF NOT EXISTS todo_entries (
  todo_id TEXT PRIMARY KEY CHECK (todo_id LIKE 'todo_%'),
  source_path TEXT NOT NULL,
  raw_event_id TEXT NOT NULL REFERENCES raw_events(id) ON DELETE RESTRICT,
  item_id TEXT NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
  content_hash TEXT NOT NULL CHECK (length(content_hash) = 64 AND content_hash NOT GLOB '*[^0-9a-f]*'),
  last_done INTEGER NOT NULL CHECK (last_done IN (0, 1)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT
);

CREATE INDEX IF NOT EXISTS idx_todo_entries_source_active ON todo_entries(source_path, deleted_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_todo_entries_raw ON todo_entries(raw_event_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_todo_entries_item ON todo_entries(item_id);

DROP TRIGGER IF EXISTS items_legal_status_transition;

CREATE TRIGGER IF NOT EXISTS items_legal_status_transition BEFORE UPDATE OF status ON items
WHEN OLD.status <> NEW.status AND NOT (
  (OLD.status = 'open' AND NEW.status IN ('in_progress', 'proposed_done', 'done', 'dismissed', 'disputed', 'needs_review')) OR
  (OLD.status = 'in_progress' AND NEW.status IN ('open', 'proposed_done', 'done', 'dismissed', 'disputed')) OR
  (OLD.status = 'needs_review' AND NEW.status IN ('open', 'done', 'dismissed', 'disputed')) OR
  (OLD.status = 'proposed_done' AND NEW.status IN ('done', 'open', 'dismissed', 'disputed')) OR
  (OLD.status = 'done' AND NEW.status = 'open') OR
  (OLD.status = 'dismissed' AND NEW.status = 'open') OR
  (OLD.status = 'disputed' AND NEW.status IN ('open', 'done', 'dismissed', 'needs_review'))
)
BEGIN
  SELECT RAISE(ABORT, 'illegal item status transition');
END;
