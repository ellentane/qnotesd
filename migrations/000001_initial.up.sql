CREATE TABLE IF NOT EXISTS raw_events (
  id TEXT PRIMARY KEY CHECK (id LIKE 'raw_%'),
  created_at TEXT NOT NULL,
  capture_window_id TEXT NOT NULL,
  source TEXT NOT NULL CHECK (source IN ('quickshell')),
  source_path TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  content TEXT NOT NULL,
  redacted_content TEXT NOT NULL,
  ingest_status TEXT NOT NULL CHECK (ingest_status IN ('captured', 'queued', 'classified', 'quarantined', 'failed')),
  ingest_error TEXT,
  widget_cleared_at TEXT,
  classification_job_id TEXT,
  UNIQUE (source_path, capture_window_id)
);

CREATE TABLE IF NOT EXISTS classification_jobs (
  id TEXT PRIMARY KEY CHECK (id LIKE 'job_%'),
  raw_event_id TEXT NOT NULL UNIQUE REFERENCES raw_events(id) ON DELETE RESTRICT,
  status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'quarantined')),
  attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
  next_attempt_at TEXT NOT NULL,
  started_at TEXT,
  finished_at TEXT,
  last_error TEXT,
  model_used TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_classification_jobs_claim ON classification_jobs(status, next_attempt_at, created_at);

CREATE TABLE IF NOT EXISTS classification_quarantines (
  id TEXT PRIMARY KEY CHECK (id LIKE 'quar_%'),
  job_id TEXT NOT NULL REFERENCES classification_jobs(id) ON DELETE RESTRICT,
  raw_event_id TEXT NOT NULL REFERENCES raw_events(id) ON DELETE RESTRICT,
  reason TEXT NOT NULL,
  details_json TEXT NOT NULL CHECK (json_valid(details_json)),
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS items (
  id TEXT PRIMARY KEY CHECK (id LIKE 'item_%'),
  revision INTEGER NOT NULL DEFAULT 1 CHECK (revision >= 1),
  project TEXT NOT NULL DEFAULT 'inbox',
  kind TEXT NOT NULL CHECK (kind IN ('task', 'decision', 'question', 'risk', 'reference', 'event', 'context', 'idea')),
  title TEXT NOT NULL,
  body TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL CHECK (status IN ('open', 'in_progress', 'needs_review', 'proposed_done', 'done', 'dismissed', 'disputed')),
  priority TEXT NOT NULL DEFAULT 'normal' CHECK (priority IN ('low', 'normal', 'high', 'urgent')),
  due_at TEXT,
  confidence REAL NOT NULL CHECK (confidence >= 0.0 AND confidence <= 1.0),
  source_raw_event_id TEXT REFERENCES raw_events(id) ON DELETE RESTRICT,
  tags_json TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(tags_json)),
  acceptance_criteria_json TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(acceptance_criteria_json)),
  metadata_json TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(metadata_json)),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_items_context ON items(project, status, priority, updated_at);
CREATE INDEX IF NOT EXISTS idx_items_source_raw ON items(source_raw_event_id);

CREATE TABLE IF NOT EXISTS item_events (
  id TEXT PRIMARY KEY CHECK (id LIKE 'evt_%'),
  item_id TEXT NOT NULL REFERENCES items(id) ON DELETE RESTRICT,
  item_revision INTEGER NOT NULL CHECK (item_revision >= 1),
  event_type TEXT NOT NULL,
  payload_json TEXT NOT NULL CHECK (json_valid(payload_json)),
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_item_events_item ON item_events(item_id, created_at);

CREATE TABLE IF NOT EXISTS completion_attempts (
  id TEXT PRIMARY KEY CHECK (id LIKE 'comp_%'),
  idempotency_key TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  item_id TEXT REFERENCES items(id) ON DELETE RESTRICT,
  expected_revision INTEGER,
  disposition TEXT NOT NULL,
  accepted INTEGER NOT NULL CHECK (accepted IN (0, 1)),
  result_json TEXT NOT NULL CHECK (json_valid(result_json)),
  created_at TEXT NOT NULL,
  UNIQUE (idempotency_key)
);

CREATE TABLE IF NOT EXISTS evidence_observations (
  id TEXT PRIMARY KEY CHECK (id LIKE 'obs_%'),
  item_id TEXT REFERENCES items(id) ON DELETE RESTRICT,
  item_revision INTEGER,
  session_id TEXT,
  kind TEXT NOT NULL,
  subject TEXT NOT NULL,
  result TEXT NOT NULL,
  payload_json TEXT NOT NULL CHECK (json_valid(payload_json)),
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_evidence_item ON evidence_observations(item_id, item_revision, session_id);

CREATE TABLE IF NOT EXISTS project_aliases (
  id TEXT PRIMARY KEY CHECK (id LIKE 'alias_%'),
  project TEXT NOT NULL,
  alias TEXT NOT NULL,
  revision INTEGER NOT NULL DEFAULT 1 CHECK (revision >= 1),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE (project, alias)
);

CREATE TABLE IF NOT EXISTS audit_events (
  id TEXT PRIMARY KEY CHECK (id LIKE 'audit_%'),
  event_type TEXT NOT NULL,
  entity_type TEXT NOT NULL,
  entity_id TEXT NOT NULL,
  severity TEXT NOT NULL CHECK (severity IN ('info', 'warn', 'error')),
  payload_json TEXT NOT NULL CHECK (json_valid(payload_json)),
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_audit_events_entity ON audit_events(entity_type, entity_id, created_at);

CREATE TRIGGER IF NOT EXISTS classification_quarantines_no_update BEFORE UPDATE ON classification_quarantines BEGIN
  SELECT RAISE(ABORT, 'classification_quarantines is append-only');
END;
CREATE TRIGGER IF NOT EXISTS classification_quarantines_no_delete BEFORE DELETE ON classification_quarantines BEGIN
  SELECT RAISE(ABORT, 'classification_quarantines is append-only');
END;

CREATE TRIGGER IF NOT EXISTS item_events_no_update BEFORE UPDATE ON item_events BEGIN
  SELECT RAISE(ABORT, 'item_events is append-only');
END;
CREATE TRIGGER IF NOT EXISTS item_events_no_delete BEFORE DELETE ON item_events BEGIN
  SELECT RAISE(ABORT, 'item_events is append-only');
END;

CREATE TRIGGER IF NOT EXISTS completion_attempts_no_update BEFORE UPDATE ON completion_attempts BEGIN
  SELECT RAISE(ABORT, 'completion_attempts is append-only');
END;
CREATE TRIGGER IF NOT EXISTS completion_attempts_no_delete BEFORE DELETE ON completion_attempts BEGIN
  SELECT RAISE(ABORT, 'completion_attempts is append-only');
END;

CREATE TRIGGER IF NOT EXISTS evidence_observations_no_update BEFORE UPDATE ON evidence_observations BEGIN
  SELECT RAISE(ABORT, 'evidence_observations is append-only');
END;
CREATE TRIGGER IF NOT EXISTS evidence_observations_no_delete BEFORE DELETE ON evidence_observations BEGIN
  SELECT RAISE(ABORT, 'evidence_observations is append-only');
END;

CREATE TRIGGER IF NOT EXISTS audit_events_no_update BEFORE UPDATE ON audit_events BEGIN
  SELECT RAISE(ABORT, 'audit_events is append-only');
END;
CREATE TRIGGER IF NOT EXISTS audit_events_no_delete BEFORE DELETE ON audit_events BEGIN
  SELECT RAISE(ABORT, 'audit_events is append-only');
END;

CREATE TRIGGER IF NOT EXISTS raw_events_no_delete BEFORE DELETE ON raw_events BEGIN
  SELECT RAISE(ABORT, 'raw_events cannot be deleted');
END;

CREATE TRIGGER IF NOT EXISTS raw_events_immutable_fields BEFORE UPDATE ON raw_events
WHEN NEW.id <> OLD.id
  OR NEW.created_at <> OLD.created_at
  OR NEW.capture_window_id <> OLD.capture_window_id
  OR NEW.source <> OLD.source
  OR NEW.source_path <> OLD.source_path
  OR NEW.content_hash <> OLD.content_hash
  OR NEW.content <> OLD.content
  OR NEW.redacted_content <> OLD.redacted_content
BEGIN
  SELECT RAISE(ABORT, 'raw_events immutable fields cannot be changed');
END;

CREATE TRIGGER IF NOT EXISTS items_revision_increment BEFORE UPDATE ON items
WHEN NEW.revision <> OLD.revision + 1
BEGIN
  SELECT RAISE(ABORT, 'items revision must increment by exactly one');
END;

CREATE TRIGGER IF NOT EXISTS items_legal_status_transition BEFORE UPDATE OF status ON items
WHEN OLD.status <> NEW.status AND NOT (
  (OLD.status = 'open' AND NEW.status IN ('in_progress', 'proposed_done', 'done', 'dismissed', 'disputed', 'needs_review')) OR
  (OLD.status = 'in_progress' AND NEW.status IN ('open', 'proposed_done', 'done', 'dismissed', 'disputed')) OR
  (OLD.status = 'needs_review' AND NEW.status IN ('open', 'dismissed', 'disputed')) OR
  (OLD.status = 'proposed_done' AND NEW.status IN ('done', 'open', 'dismissed', 'disputed')) OR
  (OLD.status = 'done' AND NEW.status = 'open') OR
  (OLD.status = 'dismissed' AND NEW.status = 'open') OR
  (OLD.status = 'disputed' AND NEW.status IN ('open', 'dismissed', 'needs_review'))
)
BEGIN
  SELECT RAISE(ABORT, 'illegal item status transition');
END;

CREATE TRIGGER IF NOT EXISTS project_aliases_revision_increment BEFORE UPDATE ON project_aliases
WHEN NEW.revision <> OLD.revision + 1
BEGIN
  SELECT RAISE(ABORT, 'project_aliases revision must increment by exactly one');
END;
