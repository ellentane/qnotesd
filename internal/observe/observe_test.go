package observe

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/todowidget"
)

func observeTestStore(t *testing.T) (*store.Store, context.Context, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, store.DBConfig{Path: filepath.Join(t.TempDir(), "qnotesd.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	rawID := ids.New("raw")
	itemID := ids.New("item")
	if err := st.WithTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertRawEvent(ctx, store.RawEvent{
			ID:              rawID,
			CreatedAt:       time.Now().UTC(),
			CaptureWindowID: ids.New("win"),
			Source:          "quickshell",
			SourcePath:      "/tmp/notes.txt",
			ContentHash:     todowidget.SHA256Hex("task"),
			Content:         "task",
			RedactedContent: "task",
			IngestStatus:    "classified",
		}); err != nil {
			return err
		}
		return tx.InsertItemsFromClassification(ctx, rawID, []store.Item{{
			ID:         itemID,
			Kind:       "task",
			Title:      "Task",
			Status:     "open",
			Priority:   "normal",
			Confidence: 0.95,
		}})
	}); err != nil {
		t.Fatal(err)
	}
	return st, ctx, itemID
}

func TestRecordObservation(t *testing.T) {
	st, ctx, itemID := observeTestStore(t)
	resp, err := Recorder{Store: st}.Record(ctx, Request{
		SessionID:    "session-1",
		ItemID:       itemID,
		ItemRevision: 1,
		Kind:         "test_exit",
		Subject:      "go test ./...",
		Result:       "success",
		Payload:      json.RawMessage(`{"exit_code":0}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.ObservationID == "" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	var count int
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM evidence_observations WHERE item_id = ?", itemID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("observation count = %d", count)
	}
	var payload string
	if err := st.DB().QueryRowContext(ctx, "SELECT payload_json FROM evidence_observations WHERE id = ?", resp.ObservationID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(payload)) {
		t.Fatalf("stored payload is invalid JSON: %s", payload)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(payload), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["source"] != "agent_reported" {
		t.Fatalf("source = %v", decoded["source"])
	}
}

func TestRecordObservationRejectsStaleRevision(t *testing.T) {
	st, ctx, itemID := observeTestStore(t)
	resp, err := Recorder{Store: st}.Record(ctx, Request{
		ItemID:       itemID,
		ItemRevision: 2,
		Kind:         "test_exit",
		Subject:      "go test ./...",
		Result:       "success",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Accepted || resp.Reason == "" {
		t.Fatalf("expected rejection: %+v", resp)
	}
}

func TestRecordObservationRejectsUnsupportedKindAndResult(t *testing.T) {
	for name, req := range map[string]Request{
		"kind": {
			Kind:    "mystery_kind",
			Subject: "unknown kind",
			Result:  "success",
		},
		"result": {
			Kind:    "other",
			Subject: "unknown result",
			Result:  "mystery_result",
		},
	} {
		t.Run(name, func(t *testing.T) {
			st, ctx, itemID := observeTestStore(t)
			req.ItemID = itemID
			req.ItemRevision = 1
			resp, err := Recorder{Store: st}.Record(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			if resp.Accepted {
				t.Fatalf("expected rejection: %+v", resp)
			}
		})
	}
}

func TestRecordObservationAllowsExplicitOther(t *testing.T) {
	st, ctx, itemID := observeTestStore(t)
	resp, err := Recorder{Store: st}.Record(ctx, Request{
		ItemID:       itemID,
		ItemRevision: 1,
		Kind:         "other",
		Subject:      "manual note",
		Result:       "other",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted {
		t.Fatalf("expected accepted: %+v", resp)
	}
}
