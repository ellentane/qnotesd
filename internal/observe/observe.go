package observe

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ellentane/qnotesd/internal/evidencepolicy"
	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
)

type Request struct {
	SessionID    string          `json:"session_id,omitempty"`
	ItemID       string          `json:"item_id"`
	ItemRevision int             `json:"item_revision"`
	Kind         string          `json:"kind"`
	Subject      string          `json:"subject"`
	Result       string          `json:"result"`
	Payload      json.RawMessage `json:"payload,omitempty"`
}

type Response struct {
	Accepted      bool   `json:"accepted"`
	ObservationID string `json:"observation_id,omitempty"`
	Reason        string `json:"reason"`
}

type Recorder struct {
	Store *store.Store
	Now   func() time.Time
}

func (r Recorder) Record(ctx context.Context, req Request) (Response, error) {
	if err := req.validate(); err != nil {
		return Response{Accepted: false, Reason: err.Error()}, nil
	}
	payload := "{}"
	if len(req.Payload) > 0 {
		if !json.Valid(req.Payload) {
			return Response{Accepted: false, Reason: "payload must be valid JSON"}, nil
		}
		payload = string(req.Payload)
	}
	payload = payloadWithSource(payload)
	now := r.now()
	obsID := ids.New("obs")
	err := r.Store.WithTx(ctx, func(tx *store.Tx) error {
		item, err := tx.GetItemForUpdate(ctx, req.ItemID)
		if err != nil {
			if err == store.ErrNotFound {
				return fmt.Errorf("item not found")
			}
			return err
		}
		if item.Revision != req.ItemRevision {
			return fmt.Errorf("item revision mismatch")
		}
		if err := tx.InsertEvidenceObservation(ctx, store.EvidenceObservation{
			ID:           obsID,
			ItemID:       req.ItemID,
			ItemRevision: req.ItemRevision,
			SessionID:    req.SessionID,
			Kind:         req.Kind,
			Subject:      req.Subject,
			Result:       req.Result,
			PayloadJSON:  payload,
			CreatedAt:    now,
		}); err != nil {
			return err
		}
		return tx.InsertAuditEvent(ctx, store.AuditEvent{
			ID:          ids.New("audit"),
			EventType:   "evidence_observed",
			EntityType:  "item",
			EntityID:    req.ItemID,
			Severity:    "info",
			PayloadJSON: mustJSON(map[string]any{"observation_id": obsID, "kind": req.Kind}),
			CreatedAt:   now,
		})
	})
	if err != nil {
		return Response{Accepted: false, Reason: err.Error()}, nil
	}
	return Response{Accepted: true, ObservationID: obsID, Reason: "Evidence observation recorded."}, nil
}

func (r Request) validate() error {
	if !strings.HasPrefix(r.ItemID, "item_") {
		return fmt.Errorf("item_id is required")
	}
	if r.ItemRevision <= 0 {
		return fmt.Errorf("item_revision must be > 0")
	}
	if strings.TrimSpace(r.Kind) == "" {
		return fmt.Errorf("kind is required")
	}
	if strings.TrimSpace(r.Subject) == "" {
		return fmt.Errorf("subject is required")
	}
	if strings.TrimSpace(r.Result) == "" {
		return fmt.Errorf("result is required")
	}
	if !evidencepolicy.KindAllowed(r.Kind) {
		return fmt.Errorf("kind must be one of the supported evidence kinds or explicit other")
	}
	if !evidencepolicy.ResultAllowed(r.Result) {
		return fmt.Errorf("result must be one of the supported evidence results or explicit other")
	}
	return nil
}

func (r Recorder) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return timeutil.NowUTC()
}

func mustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(data)
}

func payloadWithSource(payload string) string {
	var object map[string]any
	if err := json.Unmarshal([]byte(payload), &object); err != nil || object == nil {
		return payload
	}
	if _, ok := object["source"]; !ok {
		object["source"] = "agent_reported"
	}
	return mustJSON(object)
}
