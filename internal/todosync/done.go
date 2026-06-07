package todosync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
	"github.com/ellentane/qnotesd/internal/todowidget"
)

type DoneWriteResult struct {
	Linked  bool
	Written bool
	Skipped bool
	Removed bool
}

func MarkLinkedItemDone(ctx context.Context, st *store.Store, itemID string) (DoneWriteResult, error) {
	link, err := st.GetActiveTodoEntryByItemID(ctx, itemID)
	if errors.Is(err, store.ErrNotFound) {
		return DoneWriteResult{}, nil
	}
	if err != nil {
		return DoneWriteResult{}, err
	}
	original, err := os.ReadFile(link.SourcePath)
	if err != nil {
		return DoneWriteResult{Linked: true}, err
	}
	doc, err := todowidget.Parse(original)
	if err != nil {
		return DoneWriteResult{Linked: true}, err
	}
	found := false
	for i := range doc.Entries {
		entry := &doc.Entries[i]
		if entry.HasItemID(itemID) || entry.LinkID(link.SourcePath) == link.TodoID {
			found = true
			entry.SetMetadata(todowidget.Metadata{
				Version:     todowidget.MetadataVersion,
				TodoID:      link.TodoID,
				RawEventID:  link.RawEventID,
				ItemID:      link.ItemID,
				ContentHash: entry.ContentHash(),
			})
			entry.MarkRemoved()
			break
		}
	}
	if !found {
		auditErr := audit(ctx, st, itemID, "todo_done_write_missing", map[string]any{"todo_id": link.TodoID})
		return DoneWriteResult{Linked: true, Skipped: true}, auditErr
	}
	current, err := os.ReadFile(link.SourcePath)
	if err != nil {
		return DoneWriteResult{Linked: true}, err
	}
	if !bytes.Equal(current, original) {
		auditErr := audit(ctx, st, itemID, "todo_done_write_skipped_changed", map[string]any{"todo_id": link.TodoID})
		return DoneWriteResult{Linked: true, Skipped: true}, auditErr
	}
	encoded, err := doc.Encode()
	if err != nil {
		return DoneWriteResult{Linked: true}, err
	}
	encoded = append(encoded, '\n')
	if err := os.WriteFile(link.SourcePath, encoded, 0o644); err != nil {
		return DoneWriteResult{Linked: true}, err
	}
	now := timeutil.NowUTC()
	err = st.WithTx(ctx, func(tx *store.Tx) error {
		if err := tx.UpdateTodoEntryDone(ctx, link.TodoID, true, now); err != nil {
			return err
		}
		if err := tx.MarkTodoEntryDeleted(ctx, link.TodoID, now); err != nil {
			return err
		}
		return tx.InsertAuditEvent(ctx, store.AuditEvent{
			ID:          ids.New("audit"),
			EventType:   "todo_done_removed",
			EntityType:  "item",
			EntityID:    itemID,
			Severity:    "info",
			PayloadJSON: mustJSON(map[string]any{"todo_id": link.TodoID}),
			CreatedAt:   now,
		})
	})
	return DoneWriteResult{Linked: true, Written: true, Removed: true}, err
}

func audit(ctx context.Context, st *store.Store, itemID, eventType string, payload map[string]any) error {
	return st.WithTx(ctx, func(tx *store.Tx) error {
		return tx.InsertAuditEvent(ctx, store.AuditEvent{
			ID:          ids.New("audit"),
			EventType:   eventType,
			EntityType:  "item",
			EntityID:    itemID,
			Severity:    "warn",
			PayloadJSON: mustJSON(payload),
			CreatedAt:   timeutil.NowUTC(),
		})
	})
}

func mustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(data)
}
