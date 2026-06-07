package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/redact"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
	"github.com/ellentane/qnotesd/internal/todowidget"
)

func CaptureTodoFile(ctx context.Context, st *store.Store, cfg config.CaptureConfig) (CaptureResult, error) {
	return captureTodoFile(ctx, st, cfg, captureHooks{})
}

func captureTodoFile(ctx context.Context, st *store.Store, cfg config.CaptureConfig, hooks captureHooks) (CaptureResult, error) {
	path := cfg.ExpandedTodoPath
	contentBytes, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return CaptureResult{}, err
			}
			return CaptureResult{}, nil
		}
		return CaptureResult{}, err
	}
	if strings.TrimSpace(string(contentBytes)) == "" {
		_ = auditTodoPath(ctx, st, path, "todo_file_skipped_empty", "warn", map[string]any{})
		return CaptureResult{WidgetAction: "skipped_empty"}, nil
	}
	doc, err := todowidget.Parse(contentBytes)
	if err != nil {
		_ = auditTodoPath(ctx, st, path, "todo_file_skipped_invalid", "warn", map[string]any{"error": err.Error()})
		return CaptureResult{WidgetAction: "skipped_invalid"}, nil
	}

	var result CaptureResult
	err = st.WithTx(ctx, func(tx *store.Tx) error {
		activeLinks, err := tx.ActiveTodoEntriesBySourcePath(ctx, path)
		if err != nil {
			return err
		}
		seen := make(map[string]bool, len(doc.Entries))
		for i := range doc.Entries {
			entry := &doc.Entries[i]
			todoID := entry.LinkID(path)
			seen[todoID] = true
			link, err := tx.GetTodoEntryByTodoID(ctx, todoID)
			if err == nil {
				if err := syncLinkedTodoEntry(ctx, tx, entry, link); err != nil {
					return err
				}
				entry.SetMetadata(todoMetadata(*link, entry.ContentHash()))
				continue
			}
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			restoredTodoID, err := restoreTodoMetadataLink(ctx, tx, path, todoID, entry)
			if err != nil {
				return err
			}
			if restoredTodoID != "" {
				seen[restoredTodoID] = true
				continue
			}
			if strings.TrimSpace(entry.Content) == "" {
				continue
			}
			if err := importTodoEntry(ctx, tx, path, todoID, entry, &result); err != nil {
				return err
			}
		}
		for _, link := range activeLinks {
			if seen[link.TodoID] {
				continue
			}
			if err := syncDeletedTodoEntry(ctx, tx, link); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return CaptureResult{}, err
	}
	if hooks.AfterCommit != nil {
		hooks.AfterCommit()
	}
	if doc.NeedsEncode() {
		written, err := todowidget.WriteIfUnchanged(path, contentBytes, doc)
		if err != nil {
			_ = auditTodoPath(ctx, st, path, "todo_metadata_write_failed", "error", map[string]any{"error": err.Error()})
		} else if !written {
			result.WidgetAction = "skipped_changed"
			_ = auditTodoPath(ctx, st, path, "todo_metadata_write_skipped_changed", "warn", map[string]any{})
		} else {
			result.WidgetAction = "metadata"
		}
	}
	return result, nil
}

func importTodoEntry(ctx context.Context, tx *store.Tx, path, todoID string, entry *todowidget.Entry, result *CaptureResult) error {
	now := timeutil.NowUTC()
	rawID := ids.New("raw")
	itemID := ids.New("item")
	contentHash := entry.ContentHash()
	redacted, redactErr := redact.Text(entry.Content)
	if redactErr != nil {
		redacted = ""
	}
	ingestErr := ""
	if redactErr != nil {
		ingestErr = redactErr.Error()
	}
	if err := tx.InsertRawEvent(ctx, store.RawEvent{
		ID:              rawID,
		CreatedAt:       now,
		CaptureWindowID: ids.New("win"),
		Source:          "quickshell",
		SourcePath:      path,
		ContentHash:     contentHash,
		Content:         entry.Content,
		RedactedContent: redacted,
		IngestStatus:    "classified",
		IngestError:     ingestErr,
	}); err != nil {
		return err
	}
	status := "open"
	if entry.Done {
		status = "done"
	}
	if err := tx.InsertItemsFromClassification(ctx, rawID, []store.Item{{
		ID:                     itemID,
		Kind:                   "task",
		Project:                "inbox",
		Title:                  strings.TrimSpace(entry.Content),
		Body:                   "",
		Status:                 status,
		Priority:               "normal",
		Confidence:             1.0,
		TagsJSON:               "[]",
		AcceptanceCriteriaJSON: "[]",
		MetadataJSON:           mustJSON(map[string]any{"source": "todo_widget", "todo_id": todoID}),
		CreatedAt:              now,
	}}); err != nil {
		return err
	}
	link := store.TodoEntry{
		TodoID:      todoID,
		SourcePath:  path,
		RawEventID:  rawID,
		ItemID:      itemID,
		ContentHash: contentHash,
		LastDone:    entry.Done,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := tx.InsertTodoEntry(ctx, link); err != nil {
		return err
	}
	entry.SetMetadata(todoMetadata(link, contentHash))
	if err := tx.InsertAuditEvent(ctx, audit("todo_imported", "item", itemID, "info", map[string]any{
		"todo_id":      todoID,
		"raw_event_id": rawID,
		"source_path":  path,
	})); err != nil {
		return err
	}
	result.Captured = true
	if result.RawEventID == "" {
		result.RawEventID = rawID
		result.ContentHash = contentHash
	}
	return nil
}

func restoreTodoMetadataLink(ctx context.Context, tx *store.Tx, path, todoID string, entry *todowidget.Entry) (string, error) {
	if entry.Metadata == nil || entry.Metadata.RawEventID == "" || entry.Metadata.ItemID == "" {
		link, err := tx.UniqueActiveTodoEntryBySourcePathContentHash(ctx, path, entry.ContentHash())
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return "", nil
			}
			return "", err
		}
		if err := syncLinkedTodoEntry(ctx, tx, entry, link); err != nil {
			return "", err
		}
		entry.SetMetadata(todoMetadata(*link, entry.ContentHash()))
		return link.TodoID, tx.InsertAuditEvent(ctx, audit("todo_link_restored_by_content_hash", "item", link.ItemID, "info", map[string]any{"todo_id": link.TodoID}))
	}
	if _, err := tx.GetItemForUpdate(ctx, entry.Metadata.ItemID); errors.Is(err, store.ErrNotFound) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	rawExists, err := tx.RawEventExists(ctx, entry.Metadata.RawEventID)
	if err != nil {
		return "", err
	}
	if !rawExists {
		return "", nil
	}
	now := timeutil.NowUTC()
	link := store.TodoEntry{
		TodoID:      todoID,
		SourcePath:  path,
		RawEventID:  entry.Metadata.RawEventID,
		ItemID:      entry.Metadata.ItemID,
		ContentHash: entry.ContentHash(),
		LastDone:    entry.Done,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := tx.InsertTodoEntry(ctx, link); err != nil {
		return "", err
	}
	if err := syncLinkedTodoEntry(ctx, tx, entry, &link); err != nil {
		return "", err
	}
	entry.SetMetadata(todoMetadata(link, entry.ContentHash()))
	return todoID, tx.InsertAuditEvent(ctx, audit("todo_link_restored", "item", link.ItemID, "info", map[string]any{"todo_id": todoID}))
}

func syncLinkedTodoEntry(ctx context.Context, tx *store.Tx, entry *todowidget.Entry, link *store.TodoEntry) error {
	now := timeutil.NowUTC()
	if err := tx.UpdateTodoEntrySeen(ctx, link.TodoID, entry.ContentHash(), entry.Done, now); err != nil {
		return err
	}
	item, err := tx.GetItemForUpdate(ctx, link.ItemID)
	if err != nil {
		return err
	}
	if !entry.Done && item.Status == "done" && !link.LastDone {
		entry.MarkRemoved()
		if err := tx.MarkTodoEntryDeleted(ctx, link.TodoID, now); err != nil {
			return err
		}
		return tx.InsertAuditEvent(ctx, audit("todo_done_stale_pruned", "item", item.ID, "info", map[string]any{"todo_id": link.TodoID}))
	}
	if entry.Done && item.Status == "done" {
		entry.MarkRemoved()
		if err := tx.MarkTodoEntryDeleted(ctx, link.TodoID, now); err != nil {
			return err
		}
		return tx.InsertAuditEvent(ctx, audit("todo_done_pruned", "item", item.ID, "info", map[string]any{"todo_id": link.TodoID}))
	}
	if entry.Done && canTodoMarkDone(item.Status) {
		if err := tx.InsertEvidenceObservation(ctx, store.EvidenceObservation{
			ID:           ids.New("obs"),
			ItemID:       item.ID,
			ItemRevision: item.Revision,
			Kind:         "user_confirmation",
			Subject:      "TODO widget checkmark",
			Result:       "success",
			PayloadJSON:  mustJSON(map[string]any{"todo_id": link.TodoID, "done": true, "source": "todo_widget"}),
			CreatedAt:    now,
		}); err != nil {
			return err
		}
		if err := tx.TransitionItem(ctx, store.ItemTransition{
			ItemID:       item.ID,
			FromRevision: item.Revision,
			NewStatus:    "done",
			EventType:    "todo_marked_done",
			PayloadJSON:  mustJSON(map[string]any{"todo_id": link.TodoID}),
			Now:          now,
		}); err != nil {
			return err
		}
		entry.MarkRemoved()
		if err := tx.MarkTodoEntryDeleted(ctx, link.TodoID, now); err != nil {
			return err
		}
		return tx.InsertAuditEvent(ctx, audit("todo_marked_done", "item", item.ID, "info", map[string]any{"todo_id": link.TodoID}))
	}
	if !entry.Done && link.LastDone && (item.Status == "done" || item.Status == "proposed_done") {
		if err := tx.TransitionItem(ctx, store.ItemTransition{
			ItemID:       item.ID,
			FromRevision: item.Revision,
			NewStatus:    "open",
			EventType:    "todo_reopened",
			PayloadJSON:  mustJSON(map[string]any{"todo_id": link.TodoID}),
			Now:          now,
		}); err != nil {
			return err
		}
		return tx.InsertAuditEvent(ctx, audit("todo_reopened", "item", item.ID, "info", map[string]any{"todo_id": link.TodoID}))
	}
	return nil
}

func syncDeletedTodoEntry(ctx context.Context, tx *store.Tx, link store.TodoEntry) error {
	now := timeutil.NowUTC()
	if err := tx.MarkTodoEntryDeleted(ctx, link.TodoID, now); err != nil {
		return err
	}
	item, err := tx.GetItemForUpdate(ctx, link.ItemID)
	if err != nil {
		return err
	}
	if canTodoDeleteDismiss(item.Status) {
		if err := tx.TransitionItem(ctx, store.ItemTransition{
			ItemID:       item.ID,
			FromRevision: item.Revision,
			NewStatus:    "dismissed",
			EventType:    "todo_deleted_dismissed",
			PayloadJSON:  mustJSON(map[string]any{"todo_id": link.TodoID}),
			Now:          now,
		}); err != nil {
			return err
		}
		return tx.InsertAuditEvent(ctx, audit("todo_deleted_dismissed", "item", item.ID, "info", map[string]any{"todo_id": link.TodoID}))
	}
	return tx.InsertAuditEvent(ctx, audit("todo_deleted", "item", item.ID, "info", map[string]any{"todo_id": link.TodoID}))
}

func todoMetadata(link store.TodoEntry, contentHash string) todowidget.Metadata {
	return todowidget.Metadata{
		Version:     todowidget.MetadataVersion,
		TodoID:      link.TodoID,
		RawEventID:  link.RawEventID,
		ItemID:      link.ItemID,
		ContentHash: contentHash,
	}
}

func canTodoMarkDone(status string) bool {
	switch status {
	case "open", "in_progress", "needs_review", "proposed_done", "disputed":
		return true
	default:
		return false
	}
}

func canTodoDeleteDismiss(status string) bool {
	switch status {
	case "open", "in_progress", "needs_review", "proposed_done", "disputed":
		return true
	default:
		return false
	}
}

func auditTodoPath(ctx context.Context, st *store.Store, path, eventType, severity string, payload map[string]any) error {
	return st.WithTx(ctx, func(tx *store.Tx) error {
		return tx.InsertAuditEvent(ctx, audit(eventType, "todo_widget", path, severity, payload))
	})
}

func mustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(data)
}
