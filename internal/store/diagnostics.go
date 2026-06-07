package store

import "context"

func (s *Store) Counts(ctx context.Context) (Counts, error) {
	var counts Counts
	queries := []struct {
		dest *int
		sql  string
	}{
		{&counts.RawEvents, "SELECT COUNT(*) FROM raw_events"},
		{&counts.QueuedJobs, "SELECT COUNT(*) FROM classification_jobs WHERE status = 'queued'"},
		{&counts.RunningJobs, "SELECT COUNT(*) FROM classification_jobs WHERE status = 'running'"},
		{&counts.FailedJobs, "SELECT COUNT(*) FROM classification_jobs WHERE status = 'failed'"},
		{&counts.QuarantinedJobs, "SELECT COUNT(*) FROM classification_jobs WHERE status = 'quarantined'"},
		{&counts.ActiveTodoEntries, "SELECT COUNT(*) FROM todo_entries WHERE deleted_at IS NULL"},
	}
	for _, query := range queries {
		if err := s.db.QueryRowContext(ctx, query.sql).Scan(query.dest); err != nil {
			return counts, err
		}
	}
	return counts, nil
}

func (s *Store) PragmaString(ctx context.Context, name string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, "PRAGMA "+name).Scan(&value)
	return value, err
}
