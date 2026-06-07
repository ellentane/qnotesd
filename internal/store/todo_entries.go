package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/ellentane/qnotesd/internal/timeutil"
)

func (tx *Tx) InsertTodoEntry(ctx context.Context, entry TodoEntry) error {
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = timeutil.NowUTC()
	}
	if entry.UpdatedAt.IsZero() {
		entry.UpdatedAt = entry.CreatedAt
	}
	_, err := tx.tx.ExecContext(ctx, `INSERT INTO todo_entries (
		todo_id, source_path, raw_event_id, item_id, content_hash, last_done,
		created_at, updated_at, deleted_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.TodoID, entry.SourcePath, entry.RawEventID, entry.ItemID, entry.ContentHash,
		boolInt(entry.LastDone), timeutil.FormatUTC(entry.CreatedAt), timeutil.FormatUTC(entry.UpdatedAt),
		formatOptionalTime(entry.DeletedAt))
	return err
}

func (tx *Tx) GetTodoEntryByTodoID(ctx context.Context, todoID string) (*TodoEntry, error) {
	row := tx.tx.QueryRowContext(ctx, `SELECT todo_id, source_path, raw_event_id, item_id,
		content_hash, last_done, created_at, updated_at, deleted_at
		FROM todo_entries WHERE todo_id = ?`, todoID)
	return scanTodoEntry(row)
}

func (tx *Tx) ActiveTodoEntriesBySourcePath(ctx context.Context, sourcePath string) ([]TodoEntry, error) {
	rows, err := tx.tx.QueryContext(ctx, `SELECT todo_id, source_path, raw_event_id, item_id,
		content_hash, last_done, created_at, updated_at, deleted_at
		FROM todo_entries WHERE source_path = ? AND deleted_at IS NULL`, sourcePath)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TodoEntry
	for rows.Next() {
		entry, err := scanTodoEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *entry)
	}
	return out, rows.Err()
}

func (tx *Tx) UniqueActiveTodoEntryBySourcePathContentHash(ctx context.Context, sourcePath, contentHash string) (*TodoEntry, error) {
	rows, err := tx.tx.QueryContext(ctx, `SELECT todo_id, source_path, raw_event_id, item_id,
		content_hash, last_done, created_at, updated_at, deleted_at
		FROM todo_entries
		WHERE source_path = ? AND content_hash = ? AND deleted_at IS NULL
		ORDER BY updated_at DESC
		LIMIT 2`, sourcePath, contentHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var matches []TodoEntry
	for rows.Next() {
		entry, err := scanTodoEntry(rows)
		if err != nil {
			return nil, err
		}
		matches = append(matches, *entry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(matches) != 1 {
		return nil, ErrNotFound
	}
	return &matches[0], nil
}

func (tx *Tx) UpdateTodoEntrySeen(ctx context.Context, todoID, contentHash string, done bool, now time.Time) error {
	if now.IsZero() {
		now = timeutil.NowUTC()
	}
	_, err := tx.tx.ExecContext(ctx, `UPDATE todo_entries
		SET content_hash = ?, last_done = ?, updated_at = ?, deleted_at = NULL
		WHERE todo_id = ?`,
		contentHash, boolInt(done), timeutil.FormatUTC(now), todoID)
	return err
}

func (tx *Tx) UpdateTodoEntryDone(ctx context.Context, todoID string, done bool, now time.Time) error {
	if now.IsZero() {
		now = timeutil.NowUTC()
	}
	_, err := tx.tx.ExecContext(ctx, `UPDATE todo_entries
		SET last_done = ?, updated_at = ?
		WHERE todo_id = ?`, boolInt(done), timeutil.FormatUTC(now), todoID)
	return err
}

func (tx *Tx) MarkTodoEntryDeleted(ctx context.Context, todoID string, now time.Time) error {
	if now.IsZero() {
		now = timeutil.NowUTC()
	}
	_, err := tx.tx.ExecContext(ctx, `UPDATE todo_entries
		SET deleted_at = COALESCE(deleted_at, ?), updated_at = ?
		WHERE todo_id = ?`, timeutil.FormatUTC(now), timeutil.FormatUTC(now), todoID)
	return err
}

func (s *Store) GetActiveTodoEntryByItemID(ctx context.Context, itemID string) (*TodoEntry, error) {
	row := s.db.QueryRowContext(ctx, `SELECT todo_id, source_path, raw_event_id, item_id,
		content_hash, last_done, created_at, updated_at, deleted_at
		FROM todo_entries WHERE item_id = ? AND deleted_at IS NULL`, itemID)
	return scanTodoEntry(row)
}

func (s *Store) ListTodoEntryLinks(ctx context.Context, sourcePath string, includeHistory bool, limit int) ([]TodoEntryLink, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	where := "source_path = ? AND deleted_at IS NULL"
	if includeHistory {
		where = "source_path = ?"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT todo_id, item_id, last_done, deleted_at
		FROM todo_entries WHERE `+where+`
		ORDER BY updated_at DESC LIMIT ?`, sourcePath, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TodoEntryLink
	for rows.Next() {
		var link TodoEntryLink
		var lastDone int
		var deleted sql.NullString
		if err := rows.Scan(&link.TodoID, &link.ItemID, &lastDone, &deleted); err != nil {
			return nil, err
		}
		link.LastDone = lastDone == 1
		if deleted.Valid {
			t, err := timeutil.ParseUTC(deleted.String)
			if err != nil {
				return nil, err
			}
			link.DeletedAt = &t
		}
		out = append(out, link)
	}
	return out, rows.Err()
}

type todoEntryScanner interface {
	Scan(dest ...any) error
}

func scanTodoEntry(row todoEntryScanner) (*TodoEntry, error) {
	var entry TodoEntry
	var lastDone int
	var created, updated string
	var deleted sql.NullString
	err := row.Scan(&entry.TodoID, &entry.SourcePath, &entry.RawEventID, &entry.ItemID,
		&entry.ContentHash, &lastDone, &created, &updated, &deleted)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var parseErr error
	entry.CreatedAt, parseErr = timeutil.ParseUTC(created)
	if parseErr != nil {
		return nil, parseErr
	}
	entry.UpdatedAt, parseErr = timeutil.ParseUTC(updated)
	if parseErr != nil {
		return nil, parseErr
	}
	entry.LastDone = lastDone == 1
	if deleted.Valid {
		t, err := timeutil.ParseUTC(deleted.String)
		if err != nil {
			return nil, err
		}
		entry.DeletedAt = &t
	}
	return &entry, nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
