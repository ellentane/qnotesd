package store

import (
	"context"
	"strings"
	"time"

	"github.com/ellentane/qnotesd/internal/timeutil"
)

func (s *Store) ListItems(ctx context.Context, project, status string, limit int) ([]Item, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	where := []string{"1=1"}
	args := []any{}
	if project != "" {
		where = append(where, "project = ?")
		args = append(args, project)
	}
	if status != "" {
		where = append(where, "status = ?")
		args = append(args, status)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `SELECT id, revision, project, kind, title, body, status, priority,
		due_at, confidence, COALESCE(source_raw_event_id, ''), tags_json, acceptance_criteria_json,
		metadata_json, created_at, updated_at FROM items
		WHERE `+strings.Join(where, " AND ")+` ORDER BY updated_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Item
	for rows.Next() {
		item, err := scanItemRows(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *item)
	}
	return items, rows.Err()
}

func (s *Store) ListClassificationQuarantines(ctx context.Context, limit int) ([]ClassificationQuarantine, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, job_id, raw_event_id, reason, details_json, created_at
		FROM classification_quarantines ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ClassificationQuarantine
	for rows.Next() {
		var q ClassificationQuarantine
		var created string
		if err := rows.Scan(&q.ID, &q.JobID, &q.RawEventID, &q.Reason, &q.DetailsJSON, &created); err != nil {
			return nil, err
		}
		t, err := timeutil.ParseUTC(created)
		if err != nil {
			return nil, err
		}
		q.CreatedAt = t
		out = append(out, q)
	}
	return out, rows.Err()
}

func (s *Store) DueItems(ctx context.Context, now time.Time, limit int) ([]Item, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, revision, project, kind, title, body, status, priority,
		due_at, confidence, COALESCE(source_raw_event_id, ''), tags_json, acceptance_criteria_json,
		metadata_json, created_at, updated_at FROM items
		WHERE due_at IS NOT NULL
		  AND due_at <= ?
		  AND status IN ('open', 'in_progress')
		ORDER BY due_at ASC,
		  CASE priority
		    WHEN 'urgent' THEN 0
		    WHEN 'high' THEN 1
		    WHEN 'normal' THEN 2
		    WHEN 'low' THEN 3
		    ELSE 2
		  END ASC,
		  updated_at DESC
		LIMIT ?`, timeutil.FormatUTC(now), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Item
	for rows.Next() {
		item, err := scanItemRows(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *item)
	}
	return items, rows.Err()
}

func (s *Store) RecentlyNotified(ctx context.Context, itemID, dueAt string, since time.Time) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM item_events
		WHERE item_id = ?
		  AND event_type = 'notified'
		  AND created_at >= ?
		  AND json_extract(payload_json, '$.due_at') = ?`,
		itemID, timeutil.FormatUTC(since), dueAt).Scan(&count)
	return count > 0, err
}
