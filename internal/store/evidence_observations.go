package store

import (
	"context"
	"strings"

	"github.com/ellentane/qnotesd/internal/timeutil"
)

func (tx *Tx) InsertEvidenceObservation(ctx context.Context, obs EvidenceObservation) error {
	if obs.PayloadJSON == "" {
		obs.PayloadJSON = "{}"
	}
	if obs.CreatedAt.IsZero() {
		obs.CreatedAt = timeutil.NowUTC()
	}
	_, err := tx.tx.ExecContext(ctx, `INSERT INTO evidence_observations (
		id, item_id, item_revision, session_id, kind, subject, result, payload_json, created_at
	) VALUES (?, NULLIF(?, ''), ?, NULLIF(?, ''), ?, ?, ?, ?, ?)`,
		obs.ID, obs.ItemID, obs.ItemRevision, obs.SessionID, obs.Kind, obs.Subject,
		obs.Result, obs.PayloadJSON, timeutil.FormatUTC(obs.CreatedAt))
	return err
}

func (tx *Tx) GetEvidenceObservations(ctx context.Context, ids []string) ([]EvidenceObservation, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	args := make([]any, len(ids))
	parts := make([]string, len(ids))
	for i, id := range ids {
		args[i] = id
		parts[i] = "?"
	}
	rows, err := tx.tx.QueryContext(ctx, `SELECT id, COALESCE(item_id, ''), COALESCE(item_revision, 0),
		COALESCE(session_id, ''), kind, subject, result, payload_json, created_at
		FROM evidence_observations WHERE id IN (`+strings.Join(parts, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EvidenceObservation
	for rows.Next() {
		var obs EvidenceObservation
		var created string
		if err := rows.Scan(&obs.ID, &obs.ItemID, &obs.ItemRevision, &obs.SessionID, &obs.Kind,
			&obs.Subject, &obs.Result, &obs.PayloadJSON, &created); err != nil {
			return nil, err
		}
		t, err := timeutil.ParseUTC(created)
		if err != nil {
			return nil, err
		}
		obs.CreatedAt = t
		out = append(out, obs)
	}
	return out, rows.Err()
}
