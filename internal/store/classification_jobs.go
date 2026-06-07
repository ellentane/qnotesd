package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/timeutil"
)

var ErrNotFound = errors.New("not found")

func (tx *Tx) EnqueueClassification(ctx context.Context, rawEventID string) error {
	now := timeutil.NowUTC()
	jobID := ids.New("job")
	_, err := tx.tx.ExecContext(ctx, `INSERT INTO classification_jobs (
		id, raw_event_id, status, attempt_count, next_attempt_at, created_at, updated_at
	) VALUES (?, ?, 'queued', 0, ?, ?, ?)
	ON CONFLICT(raw_event_id) DO NOTHING`,
		jobID, rawEventID, timeutil.FormatUTC(now), timeutil.FormatUTC(now), timeutil.FormatUTC(now))
	if err != nil {
		return err
	}
	_, err = tx.tx.ExecContext(ctx, `UPDATE raw_events
		SET ingest_status = 'queued',
		    classification_job_id = COALESCE(classification_job_id, (SELECT id FROM classification_jobs WHERE raw_event_id = ?))
		WHERE id = ?`, rawEventID, rawEventID)
	return err
}

func (tx *Tx) ClaimClassificationJob(ctx context.Context, now time.Time) (*ClassificationJob, error) {
	stale := now.Add(-10 * time.Minute)
	row := tx.tx.QueryRowContext(ctx, `UPDATE classification_jobs
		SET status = 'running', started_at = ?, updated_at = ?
		WHERE id = (
			SELECT id FROM classification_jobs
			WHERE (status = 'queued' AND next_attempt_at <= ?)
			   OR (status = 'running' AND started_at <= ?)
			ORDER BY created_at
			LIMIT 1
		)
		RETURNING id, raw_event_id, status, attempt_count, next_attempt_at,
			started_at, finished_at, COALESCE(last_error, ''), COALESCE(model_used, ''), created_at, updated_at`,
		timeutil.FormatUTC(now), timeutil.FormatUTC(now), timeutil.FormatUTC(now), timeutil.FormatUTC(stale))
	return scanJob(row)
}

func (tx *Tx) MarkClassificationSucceeded(ctx context.Context, jobID string, modelUsed string) error {
	now := timeutil.NowUTC()
	_, err := tx.tx.ExecContext(ctx, `UPDATE classification_jobs
		SET status = 'succeeded', finished_at = ?, updated_at = ?, model_used = ?, last_error = NULL
		WHERE id = ?`, timeutil.FormatUTC(now), timeutil.FormatUTC(now), modelUsed, jobID)
	return err
}

func (tx *Tx) MarkClassificationFailed(ctx context.Context, jobID string, nextAttempt time.Time, errText string) error {
	now := timeutil.NowUTC()
	_, err := tx.tx.ExecContext(ctx, `UPDATE classification_jobs
		SET status = 'queued', attempt_count = attempt_count + 1, next_attempt_at = ?,
		    started_at = NULL, updated_at = ?, last_error = ?
		WHERE id = ?`, timeutil.FormatUTC(nextAttempt), timeutil.FormatUTC(now), errText, jobID)
	return err
}

func (tx *Tx) MarkClassificationTerminalFailed(ctx context.Context, jobID string, errText string) error {
	now := timeutil.NowUTC()
	_, err := tx.tx.ExecContext(ctx, `UPDATE classification_jobs
		SET status = 'failed', attempt_count = attempt_count + 1, finished_at = ?, updated_at = ?, last_error = ?
		WHERE id = ?`, timeutil.FormatUTC(now), timeutil.FormatUTC(now), errText, jobID)
	return err
}

func (tx *Tx) MarkClassificationQuarantined(ctx context.Context, jobID string, quarantine ClassificationQuarantine) error {
	if quarantine.DetailsJSON == "" {
		quarantine.DetailsJSON = "{}"
	}
	if quarantine.CreatedAt.IsZero() {
		quarantine.CreatedAt = timeutil.NowUTC()
	}
	_, err := tx.tx.ExecContext(ctx, `INSERT INTO classification_quarantines (
		id, job_id, raw_event_id, reason, details_json, created_at
	) VALUES (?, ?, ?, ?, ?, ?)`,
		quarantine.ID, jobID, quarantine.RawEventID, quarantine.Reason, quarantine.DetailsJSON, timeutil.FormatUTC(quarantine.CreatedAt))
	if err != nil {
		return err
	}
	now := timeutil.NowUTC()
	_, err = tx.tx.ExecContext(ctx, `UPDATE classification_jobs
		SET status = 'quarantined', finished_at = ?, updated_at = ?, last_error = ?
		WHERE id = ?`, timeutil.FormatUTC(now), timeutil.FormatUTC(now), quarantine.Reason, jobID)
	return err
}

func scanJob(row *sql.Row) (*ClassificationJob, error) {
	var job ClassificationJob
	var nextAttempt, created, updated string
	var started, finished sql.NullString
	if err := row.Scan(&job.ID, &job.RawEventID, &job.Status, &job.AttemptCount, &nextAttempt,
		&started, &finished, &job.LastError, &job.ModelUsed, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var err error
	job.NextAttemptAt, err = timeutil.ParseUTC(nextAttempt)
	if err != nil {
		return nil, err
	}
	job.CreatedAt, err = timeutil.ParseUTC(created)
	if err != nil {
		return nil, err
	}
	job.UpdatedAt, err = timeutil.ParseUTC(updated)
	if err != nil {
		return nil, err
	}
	if started.Valid {
		t, err := timeutil.ParseUTC(started.String)
		if err != nil {
			return nil, err
		}
		job.StartedAt = &t
	}
	if finished.Valid {
		t, err := timeutil.ParseUTC(finished.String)
		if err != nil {
			return nil, err
		}
		job.FinishedAt = &t
	}
	return &job, nil
}
