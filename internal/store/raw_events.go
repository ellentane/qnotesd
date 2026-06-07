package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/ellentane/qnotesd/internal/timeutil"
)

func (tx *Tx) InsertRawEvent(ctx context.Context, ev RawEvent) error {
	_, err := tx.tx.ExecContext(ctx, `INSERT INTO raw_events (
		id, created_at, capture_window_id, source, source_path, content_hash, content,
		redacted_content, ingest_status, ingest_error, widget_cleared_at, classification_job_id
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?, NULLIF(?, ''))`,
		ev.ID, timeutil.FormatUTC(ev.CreatedAt), ev.CaptureWindowID, ev.Source, ev.SourcePath,
		ev.ContentHash, ev.Content, ev.RedactedContent, ev.IngestStatus, ev.IngestError,
		formatOptionalTime(ev.WidgetClearedAt), ev.ClassificationJobID)
	return err
}

func (tx *Tx) MarkRawQueued(ctx context.Context, rawEventID string) error {
	_, err := tx.tx.ExecContext(ctx, `UPDATE raw_events SET ingest_status = 'queued', ingest_error = NULL
		WHERE id = ?`, rawEventID)
	return err
}

func (tx *Tx) MarkRawClassified(ctx context.Context, rawEventID string) error {
	_, err := tx.tx.ExecContext(ctx, `UPDATE raw_events SET ingest_status = 'classified', ingest_error = NULL
		WHERE id = ?`, rawEventID)
	return err
}

func (tx *Tx) MarkRawQuarantined(ctx context.Context, rawEventID string, reason string) error {
	_, err := tx.tx.ExecContext(ctx, `UPDATE raw_events SET ingest_status = 'quarantined', ingest_error = ?
		WHERE id = ?`, reason, rawEventID)
	return err
}

func (tx *Tx) MarkWidgetCleared(ctx context.Context, rawEventID string, at time.Time) error {
	_, err := tx.tx.ExecContext(ctx, `UPDATE raw_events SET widget_cleared_at = ? WHERE id = ?`,
		timeutil.FormatUTC(at), rawEventID)
	return err
}

func (s *Store) GetRawEvent(ctx context.Context, rawEventID string) (*RawEvent, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, created_at, capture_window_id, source, source_path,
		content_hash, content, redacted_content, ingest_status, COALESCE(ingest_error, ''),
		widget_cleared_at, COALESCE(classification_job_id, '')
		FROM raw_events WHERE id = ?`, rawEventID)
	ev, err := scanRawEvent(row, true)
	if err != nil {
		return nil, err
	}
	return ev, nil
}

func (tx *Tx) RawEventExists(ctx context.Context, rawEventID string) (bool, error) {
	var count int
	if err := tx.tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM raw_events WHERE id = ?", rawEventID).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *Store) ListRawEvents(ctx context.Context, limit int, showRaw bool) ([]RawEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, created_at, capture_window_id, source, source_path,
		content_hash, content, redacted_content, ingest_status, COALESCE(ingest_error, ''),
		widget_cleared_at, COALESCE(classification_job_id, '')
		FROM raw_events ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []RawEvent
	for rows.Next() {
		ev, err := scanRawEvent(rows, showRaw)
		if err != nil {
			return nil, err
		}
		if !showRaw {
			ev.Content = ev.RedactedContent
		}
		events = append(events, *ev)
	}
	return events, rows.Err()
}

func scanRawEvent(row rowScanner, showRaw bool) (*RawEvent, error) {
	var ev RawEvent
	var created string
	var cleared sql.NullString
	if err := row.Scan(&ev.ID, &created, &ev.CaptureWindowID, &ev.Source, &ev.SourcePath,
		&ev.ContentHash, &ev.Content, &ev.RedactedContent, &ev.IngestStatus, &ev.IngestError,
		&cleared, &ev.ClassificationJobID); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	t, err := timeutil.ParseUTC(created)
	if err != nil {
		return nil, err
	}
	ev.CreatedAt = t
	if cleared.Valid {
		clearedAt, err := timeutil.ParseUTC(cleared.String)
		if err != nil {
			return nil, err
		}
		ev.WidgetClearedAt = &clearedAt
	}
	if !showRaw {
		ev.Content = ev.RedactedContent
	}
	return &ev, nil
}

func formatOptionalTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return timeutil.FormatUTC(*t)
}
