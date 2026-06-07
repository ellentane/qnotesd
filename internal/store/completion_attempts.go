package store

import (
	"context"
	"database/sql"

	"github.com/ellentane/qnotesd/internal/timeutil"
)

func (tx *Tx) GetCompletionAttemptByKey(ctx context.Context, key string) (*CompletionAttempt, error) {
	row := tx.tx.QueryRowContext(ctx, `SELECT id, idempotency_key, request_hash, COALESCE(item_id, ''),
		COALESCE(expected_revision, 0), disposition, accepted, result_json, created_at
		FROM completion_attempts WHERE idempotency_key = ?`, key)
	var attempt CompletionAttempt
	var accepted int
	var created string
	if err := row.Scan(&attempt.ID, &attempt.IdempotencyKey, &attempt.RequestHash, &attempt.ItemID,
		&attempt.ExpectedRevision, &attempt.Disposition, &accepted, &attempt.ResultJSON, &created); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	attempt.Accepted = accepted == 1
	t, err := timeutil.ParseUTC(created)
	if err != nil {
		return nil, err
	}
	attempt.CreatedAt = t
	return &attempt, nil
}

func (tx *Tx) InsertCompletionAttempt(ctx context.Context, attempt CompletionAttempt) error {
	if attempt.CreatedAt.IsZero() {
		attempt.CreatedAt = timeutil.NowUTC()
	}
	accepted := 0
	if attempt.Accepted {
		accepted = 1
	}
	_, err := tx.tx.ExecContext(ctx, `INSERT INTO completion_attempts (
		id, idempotency_key, request_hash, item_id, expected_revision, disposition, accepted, result_json, created_at
	) VALUES (?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?)`,
		attempt.ID, attempt.IdempotencyKey, attempt.RequestHash, attempt.ItemID, attempt.ExpectedRevision,
		attempt.Disposition, accepted, attempt.ResultJSON, timeutil.FormatUTC(attempt.CreatedAt))
	return err
}
