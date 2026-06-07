package store

import (
	"context"

	"github.com/ellentane/qnotesd/internal/timeutil"
)

func (tx *Tx) InsertAuditEvent(ctx context.Context, ev AuditEvent) error {
	if ev.PayloadJSON == "" {
		ev.PayloadJSON = "{}"
	}
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = timeutil.NowUTC()
	}
	_, err := tx.tx.ExecContext(ctx, `INSERT INTO audit_events (
		id, event_type, entity_type, entity_id, severity, payload_json, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ev.ID, ev.EventType, ev.EntityType, ev.EntityID, ev.Severity, ev.PayloadJSON, timeutil.FormatUTC(ev.CreatedAt))
	return err
}
