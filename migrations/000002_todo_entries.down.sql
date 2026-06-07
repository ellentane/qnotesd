DROP TABLE IF EXISTS todo_entries;

DROP TRIGGER IF EXISTS items_legal_status_transition;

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
