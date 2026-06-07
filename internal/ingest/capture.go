package ingest

import (
	"context"
	"encoding/json"

	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
)

type CaptureResult struct {
	Captured     bool
	RawEventID   string
	ContentHash  string
	WidgetAction string
}

type captureHooks struct {
	AfterCommit func()
}

func CaptureFile(ctx context.Context, st *store.Store, cfg config.CaptureConfig) (CaptureResult, error) {
	return CaptureTodoFile(ctx, st, cfg)
}

func audit(eventType, entityType, entityID, severity string, payload map[string]any) store.AuditEvent {
	data, err := json.Marshal(payload)
	if err != nil {
		data = []byte(`{}`)
	}
	return store.AuditEvent{
		ID:          ids.New("audit"),
		EventType:   eventType,
		EntityType:  entityType,
		EntityID:    entityID,
		Severity:    severity,
		PayloadJSON: string(data),
		CreatedAt:   timeutil.NowUTC(),
	}
}
