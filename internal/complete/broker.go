package complete

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
	"github.com/ellentane/qnotesd/internal/todosync"
)

var markLinkedItemDone = todosync.MarkLinkedItemDone

type Request struct {
	ItemID           string        `json:"item_id"`
	ExpectedRevision int           `json:"expected_revision"`
	SessionID        string        `json:"session_id,omitempty"`
	Disposition      string        `json:"disposition"`
	Evidence         []EvidenceRef `json:"evidence"`
	Summary          string        `json:"summary"`
	ChangedFiles     []string      `json:"changed_files"`
	IdempotencyKey   string        `json:"idempotency_key"`
}

type EvidenceRef struct {
	ObservationID string `json:"observation_id,omitempty"`
	Type          string `json:"type,omitempty"`
	Value         string `json:"value,omitempty"`
}

type Response struct {
	Accepted                 bool   `json:"accepted"`
	NewStatus                string `json:"new_status"`
	Reason                   string `json:"reason"`
	RequiresUserConfirmation bool   `json:"requires_user_confirmation"`
}

type Broker struct {
	Store      *store.Store
	Capture    config.CaptureConfig
	Completion *config.CompletionConfig
	Now        func() time.Time
}

func (b Broker) Process(ctx context.Context, req Request) (Response, error) {
	if err := req.validate(); err != nil {
		return Response{}, err
	}
	requestHash, err := RequestHash(req)
	if err != nil {
		return Response{}, err
	}
	var response Response
	err = b.Store.WithTx(ctx, func(tx *store.Tx) error {
		existing, err := tx.GetCompletionAttemptByKey(ctx, req.IdempotencyKey)
		if err == nil {
			if existing.RequestHash != requestHash {
				response = Response{Accepted: false, Reason: "Idempotency key was already used with a different request."}
				return nil
			}
			return json.Unmarshal([]byte(existing.ResultJSON), &response)
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}

		response, err = b.evaluateAndMutate(ctx, tx, req)
		if err != nil {
			return err
		}
		itemIDForAttempt := req.ItemID
		if strings.Contains(response.Reason, "Item not found") {
			itemIDForAttempt = ""
		}
		resultJSON, err := json.Marshal(response)
		if err != nil {
			return err
		}
		return tx.InsertCompletionAttempt(ctx, store.CompletionAttempt{
			ID:               ids.New("comp"),
			IdempotencyKey:   req.IdempotencyKey,
			RequestHash:      requestHash,
			ItemID:           itemIDForAttempt,
			ExpectedRevision: req.ExpectedRevision,
			Disposition:      req.Disposition,
			Accepted:         response.Accepted,
			ResultJSON:       string(resultJSON),
			CreatedAt:        b.now(),
		})
	})
	if err != nil {
		return response, err
	}
	if response.Accepted && response.NewStatus == "done" {
		if result, writeErr := markLinkedItemDone(ctx, b.Store, req.ItemID); writeErr != nil {
			_ = b.auditWidgetWrite(ctx, req.ItemID, "todo_done_write_failed", "warn", map[string]any{
				"error": writeErr.Error(),
			})
		} else if result.Skipped {
			_ = b.auditWidgetWrite(ctx, req.ItemID, "todo_done_write_skipped", "warn", map[string]any{})
		}
	}
	return response, nil
}

func (b Broker) evaluateAndMutate(ctx context.Context, tx *store.Tx, req Request) (Response, error) {
	item, err := tx.GetItemForUpdate(ctx, req.ItemID)
	if errors.Is(err, store.ErrNotFound) {
		return Response{Accepted: false, Reason: "Item not found."}, nil
	}
	if err != nil {
		return Response{Accepted: false, Reason: "Item lookup failed."}, nil
	}
	if item.Revision != req.ExpectedRevision {
		return Response{Accepted: false, NewStatus: item.Status, Reason: "Expected revision is stale."}, nil
	}
	if (item.Status == "done" || item.Status == "dismissed") && req.Disposition != "reopened" {
		return Response{Accepted: false, NewStatus: item.Status, Reason: "Terminal item requires reopened disposition."}, nil
	}

	target, err := targetStatus(req.Disposition)
	if err != nil {
		return Response{Accepted: false, NewStatus: item.Status, Reason: err.Error()}, nil
	}
	evidence := b.evaluateEvidence(ctx, tx, req)
	if evidence.invalidReason != "" {
		return Response{Accepted: false, NewStatus: item.Status, Reason: evidence.invalidReason}, nil
	}

	policy := b.policy()
	requiresUser := policy.HighRiskRequiresUserConfirmation && isHighRisk(item) && !evidence.has("user_confirmation")
	if req.Disposition == "done" {
		if item.Confidence < 0.75 {
			return Response{Accepted: false, NewStatus: item.Status, Reason: "Low-confidence item cannot be marked done."}, nil
		}
		if requiresUser {
			return Response{Accepted: false, NewStatus: item.Status, Reason: "High-risk item requires recorded user confirmation.", RequiresUserConfirmation: true}, nil
		}
		if policy.RequireEvidence && !doneSatisfied(item, req, evidence) {
			if evidence.plausible {
				target = "proposed_done"
			} else {
				return Response{Accepted: false, NewStatus: item.Status, Reason: "Recorded evidence is required for done."}, nil
			}
		}
	}
	if req.Disposition == "proposed_done" && requiresUser {
		requiresUser = true
	}

	now := b.now()
	payload := mustJSON(map[string]any{
		"summary": req.Summary,
		"session": req.SessionID,
	})
	if err := tx.TransitionItem(ctx, store.ItemTransition{
		ItemID:       item.ID,
		FromRevision: item.Revision,
		NewStatus:    target,
		EventType:    "completion_" + req.Disposition,
		PayloadJSON:  payload,
		Now:          now,
	}); err != nil {
		return Response{Accepted: false, NewStatus: item.Status, Reason: "State transition rejected: " + err.Error()}, nil
	}
	if err := tx.InsertAuditEvent(ctx, store.AuditEvent{
		ID:          ids.New("audit"),
		EventType:   "completion_" + req.Disposition,
		EntityType:  "item",
		EntityID:    item.ID,
		Severity:    "info",
		PayloadJSON: payload,
		CreatedAt:   now,
	}); err != nil {
		return Response{}, err
	}
	reason := "Completion request accepted."
	if req.Disposition == "done" && target == "proposed_done" {
		reason = "Evidence is plausible but not recorded as sufficient; marked proposed_done."
	}
	return Response{Accepted: true, NewStatus: target, Reason: reason, RequiresUserConfirmation: requiresUser}, nil
}

func (b Broker) auditWidgetWrite(ctx context.Context, itemID, eventType, severity string, payload map[string]any) error {
	return b.Store.WithTx(ctx, func(tx *store.Tx) error {
		return tx.InsertAuditEvent(ctx, store.AuditEvent{
			ID:          ids.New("audit"),
			EventType:   eventType,
			EntityType:  "item",
			EntityID:    itemID,
			Severity:    severity,
			PayloadJSON: mustJSON(payload),
			CreatedAt:   b.now(),
		})
	})
}

func targetStatus(disposition string) (string, error) {
	switch disposition {
	case "done":
		return "done", nil
	case "proposed_done":
		return "proposed_done", nil
	case "dismissed":
		return "dismissed", nil
	case "disputed":
		return "disputed", nil
	case "reopened":
		return "open", nil
	default:
		return "", fmt.Errorf("Unsupported disposition %q.", disposition)
	}
}

func (r Request) validate() error {
	if r.ItemID == "" {
		return fmt.Errorf("item_id is required")
	}
	if r.ExpectedRevision <= 0 {
		return fmt.Errorf("expected_revision must be > 0")
	}
	if r.Disposition == "" {
		return fmt.Errorf("disposition is required")
	}
	if r.IdempotencyKey == "" {
		return fmt.Errorf("idempotency_key is required")
	}
	return nil
}

func RequestHash(req Request) (string, error) {
	data, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func (b Broker) now() time.Time {
	if b.Now != nil {
		return b.Now().UTC()
	}
	return timeutil.NowUTC()
}

func (b Broker) policy() config.CompletionConfig {
	if b.Completion != nil {
		return *b.Completion
	}
	return config.Default().Completion
}

func mustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(data)
}
