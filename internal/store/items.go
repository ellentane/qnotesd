package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/timeutil"
)

func (tx *Tx) InsertItemsFromClassification(ctx context.Context, rawEventID string, items []Item) error {
	for _, item := range items {
		now := item.CreatedAt
		if now.IsZero() {
			now = timeutil.NowUTC()
		}
		if item.ID == "" {
			item.ID = ids.New("item")
		}
		if item.Revision == 0 {
			item.Revision = 1
		}
		if item.Project == "" {
			item.Project = "inbox"
		}
		if item.Priority == "" {
			item.Priority = "normal"
		}
		if item.Status == "" {
			item.Status = "open"
		}
		if item.TagsJSON == "" {
			item.TagsJSON = "[]"
		}
		if item.AcceptanceCriteriaJSON == "" {
			item.AcceptanceCriteriaJSON = "[]"
		}
		if item.MetadataJSON == "" {
			item.MetadataJSON = "{}"
		}
		_, err := tx.tx.ExecContext(ctx, `INSERT INTO items (
			id, revision, project, kind, title, body, status, priority, due_at, confidence,
			source_raw_event_id, tags_json, acceptance_criteria_json, metadata_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			item.ID, item.Revision, item.Project, item.Kind, item.Title, item.Body, item.Status, item.Priority,
			formatOptionalTime(item.DueAt), item.Confidence, rawEventID, item.TagsJSON,
			item.AcceptanceCriteriaJSON, item.MetadataJSON, timeutil.FormatUTC(now), timeutil.FormatUTC(now))
		if err != nil {
			return err
		}
	}
	return nil
}

func (tx *Tx) GetItemForUpdate(ctx context.Context, itemID string) (*Item, error) {
	row := tx.tx.QueryRowContext(ctx, `SELECT id, revision, project, kind, title, body, status, priority,
		due_at, confidence, COALESCE(source_raw_event_id, ''), tags_json, acceptance_criteria_json,
		metadata_json, created_at, updated_at FROM items WHERE id = ?`, itemID)
	return scanItem(row)
}

func (tx *Tx) TransitionItem(ctx context.Context, transition ItemTransition) error {
	if transition.PayloadJSON == "" {
		transition.PayloadJSON = "{}"
	}
	if transition.Now.IsZero() {
		transition.Now = timeutil.NowUTC()
	}
	res, err := tx.tx.ExecContext(ctx, `UPDATE items
		SET status = ?, revision = revision + 1, updated_at = ?
		WHERE id = ? AND revision = ?`,
		transition.NewStatus, timeutil.FormatUTC(transition.Now), transition.ItemID, transition.FromRevision)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	if transition.EventType == "" {
		transition.EventType = "status_changed"
	}
	_, err = tx.tx.ExecContext(ctx, `INSERT INTO item_events (
		id, item_id, item_revision, event_type, payload_json, created_at
	) VALUES (?, ?, ?, ?, ?, ?)`,
		ids.New("evt"), transition.ItemID, transition.FromRevision+1, transition.EventType,
		transition.PayloadJSON, timeutil.FormatUTC(transition.Now))
	return err
}

func (tx *Tx) InsertItemEvent(ctx context.Context, itemID string, itemRevision int, eventType string, payloadJSON string, createdAt time.Time) error {
	if payloadJSON == "" {
		payloadJSON = "{}"
	}
	if createdAt.IsZero() {
		createdAt = timeutil.NowUTC()
	}
	_, err := tx.tx.ExecContext(ctx, `INSERT INTO item_events (
		id, item_id, item_revision, event_type, payload_json, created_at
	) VALUES (?, ?, ?, ?, ?, ?)`,
		ids.New("evt"), itemID, itemRevision, eventType, payloadJSON, timeutil.FormatUTC(createdAt))
	return err
}

func (s *Store) SelectContextCandidates(ctx context.Context, query ContextQuery) ([]Item, error) {
	limit := query.Limit
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	statuses := query.Statuses
	if len(statuses) == 0 {
		statuses = []string{"open", "in_progress", "disputed"}
	}
	args := make([]any, 0, len(statuses)+2)
	parts := make([]string, len(statuses))
	for i, status := range statuses {
		parts[i] = "?"
		args = append(args, status)
	}
	where := "status IN (" + strings.Join(parts, ",") + ")"
	if query.Project != "" {
		where += " AND project = ?"
		args = append(args, query.Project)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `SELECT id, revision, project, kind, title, body, status, priority,
		due_at, confidence, COALESCE(source_raw_event_id, ''), tags_json, acceptance_criteria_json,
		metadata_json, created_at, updated_at FROM items
		WHERE `+where+` ORDER BY updated_at DESC LIMIT ?`, args...)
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

type rowScanner interface {
	Scan(dest ...any) error
}

func scanItem(row rowScanner) (*Item, error) {
	var item Item
	var due sql.NullString
	var created, updated string
	err := row.Scan(&item.ID, &item.Revision, &item.Project, &item.Kind, &item.Title, &item.Body,
		&item.Status, &item.Priority, &due, &item.Confidence, &item.SourceRawEventID,
		&item.TagsJSON, &item.AcceptanceCriteriaJSON, &item.MetadataJSON, &created, &updated)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var parseErr error
	item.CreatedAt, parseErr = timeutil.ParseUTC(created)
	if parseErr != nil {
		return nil, parseErr
	}
	item.UpdatedAt, parseErr = timeutil.ParseUTC(updated)
	if parseErr != nil {
		return nil, parseErr
	}
	if due.Valid {
		t, err := timeutil.ParseUTC(due.String)
		if err != nil {
			return nil, err
		}
		item.DueAt = &t
	}
	return &item, nil
}

func scanItemRows(rows *sql.Rows) (*Item, error) {
	return scanItem(rows)
}
