package ingest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ellentane/qnotesd/internal/complete"
	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
	"github.com/ellentane/qnotesd/internal/todowidget"
)

func todoCaptureConfig(path string) config.CaptureConfig {
	return config.CaptureConfig{ExpandedTodoPath: path}
}

func captureTestStore(t *testing.T) (*store.Store, context.Context) {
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
	return st, ctx
}

func TestCaptureTodoImportsTasksAndWritesMetadata(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	if err := os.WriteFile(todoPath, []byte(`[{"content":"There is no way to delete a quarry.","done":false,"color":"red"}]`), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath))
	if err != nil {
		t.Fatal(err)
	}
	if !result.Captured || result.WidgetAction != "metadata" {
		t.Fatalf("unexpected result: %+v", result)
	}
	items, err := st.ListItems(ctx, "inbox", "open", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}
	if items[0].Kind != "task" || items[0].Confidence != 1.0 {
		t.Fatalf("unexpected item: %+v", items[0])
	}
	var links int
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM todo_entries WHERE item_id = ?", items[0].ID).Scan(&links); err != nil {
		t.Fatal(err)
	}
	if links != 1 {
		t.Fatalf("links = %d", links)
	}
	data, err := os.ReadFile(todoPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"qnotesd"`) || !strings.Contains(string(data), `"color": "red"`) {
		t.Fatalf("metadata or unknown field missing: %s", data)
	}
}

func TestCaptureTodoDoesNotDuplicateExistingMetadata(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	if err := os.WriteFile(todoPath, []byte(`[{"content":"same task","done":false}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	assertRawCount(t, ctx, st, 1)
	assertTodoLinkCount(t, ctx, st, 1)
}

func TestCaptureTodoRestoresExistingMetadataLink(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	content := "metadata already knows this item"
	rawID := ids.New("raw")
	itemID := ids.New("item")
	hash := todowidget.SHA256Hex(content)
	if err := st.WithTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertRawEvent(ctx, store.RawEvent{
			ID:              rawID,
			CreatedAt:       timeutil.NowUTC(),
			CaptureWindowID: ids.New("win"),
			Source:          "quickshell",
			SourcePath:      todoPath,
			ContentHash:     hash,
			Content:         content,
			RedactedContent: content,
			IngestStatus:    "classified",
		}); err != nil {
			return err
		}
		return tx.InsertItemsFromClassification(ctx, rawID, []store.Item{{
			ID:         itemID,
			Kind:       "task",
			Title:      content,
			Status:     "open",
			Priority:   "normal",
			Confidence: 1,
		}})
	}); err != nil {
		t.Fatal(err)
	}
	todoID := "todo_restore"
	file := `[{"content":"` + content + `","done":false,"qnotesd":{"version":1,"todo_id":"` + todoID + `","raw_event_id":"` + rawID + `","item_id":"` + itemID + `","content_hash":"` + hash + `"}}]`
	if err := os.WriteFile(todoPath, []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath))
	if err != nil {
		t.Fatal(err)
	}
	if result.Captured {
		t.Fatalf("metadata restore should not import a new raw event: %+v", result)
	}
	assertRawCount(t, ctx, st, 1)
	assertTodoLinkCount(t, ctx, st, 1)
}

func TestCaptureTodoDoesNotDuplicateWhenMetadataWriteWasSkipped(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	initial := `[{"content":"same task","done":false}]`
	if err := os.WriteFile(todoPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := captureTodoFile(ctx, st, todoCaptureConfig(todoPath), captureHooks{AfterCommit: func() {
		if err := os.WriteFile(todoPath, []byte(`[{"content":"same task","done":false,"user":"changed"}]`), 0o644); err != nil {
			t.Error(err)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if result.WidgetAction != "skipped_changed" {
		t.Fatalf("widget action = %q", result.WidgetAction)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	assertRawCount(t, ctx, st, 1)
	assertTodoLinkCount(t, ctx, st, 1)
}

func TestCaptureTodoReorderAfterSkippedMetadataWriteDoesNotDuplicateOrDismiss(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	initial := `[{"content":"first task","done":false},{"content":"second task","done":false}]`
	if err := os.WriteFile(todoPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := captureTodoFile(ctx, st, todoCaptureConfig(todoPath), captureHooks{AfterCommit: func() {
		if err := os.WriteFile(todoPath, []byte(`[{"content":"second task","done":false},{"content":"first task","done":false}]`), 0o644); err != nil {
			t.Error(err)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if result.WidgetAction != "skipped_changed" {
		t.Fatalf("widget action = %q", result.WidgetAction)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	assertRawCount(t, ctx, st, 2)
	assertTodoLinkCount(t, ctx, st, 2)
	assertDeletedLinkCount(t, ctx, st, 0)
	items, err := st.ListItems(ctx, "inbox", "open", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d", len(items))
	}
}

func TestCaptureTodoDoneTrueTransitionsLinkedItem(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	if err := os.WriteFile(todoPath, []byte(`[{"content":"mark me done","done":false}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	setTodoDone(t, todoPath, true)
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	itemID := onlyTodoItemID(t, ctx, st)
	status, revision := itemStatus(t, ctx, st, itemID)
	if status != "done" || revision != 2 {
		t.Fatalf("status=%s revision=%d", status, revision)
	}
	var observations int
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM evidence_observations WHERE item_id = ? AND kind = 'user_confirmation'", itemID).Scan(&observations); err != nil {
		t.Fatal(err)
	}
	if observations != 1 {
		t.Fatalf("observations = %d", observations)
	}
	doc := readTodoDoc(t, todoPath)
	if len(doc.Entries) != 0 {
		t.Fatalf("done widget entry should be removed, got %d entries", len(doc.Entries))
	}
	assertDeletedLinkCount(t, ctx, st, 1)
}

func TestCaptureTodoDoneFalseReopensLinkedDoneItem(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	if err := os.WriteFile(todoPath, []byte(`[{"content":"already done","done":true}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	setTodoDone(t, todoPath, false)
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	itemID := onlyTodoItemID(t, ctx, st)
	status, revision := itemStatus(t, ctx, st, itemID)
	if status != "open" || revision != 2 {
		t.Fatalf("status=%s revision=%d", status, revision)
	}
}

func TestCaptureTodoDeletionDismissesOpenItem(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	if err := os.WriteFile(todoPath, []byte(`[{"content":"delete me","done":false}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(todoPath, []byte(`[]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	itemID := onlyTodoItemID(t, ctx, st)
	status, _ := itemStatus(t, ctx, st, itemID)
	if status != "dismissed" {
		t.Fatalf("status = %s", status)
	}
	assertDeletedLinkCount(t, ctx, st, 1)
}

func TestCaptureTodoDeletionLeavesDoneItemDone(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	if err := os.WriteFile(todoPath, []byte(`[{"content":"done and deleted","done":true}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(todoPath, []byte(`[]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	itemID := onlyTodoItemID(t, ctx, st)
	status, _ := itemStatus(t, ctx, st, itemID)
	if status != "done" {
		t.Fatalf("status = %s", status)
	}
	assertDeletedLinkCount(t, ctx, st, 1)
}

func TestCaptureTodoMalformedJSONDoesNotMutate(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	bad := []byte(`[{"content":"broken","done":false}`)
	if err := os.WriteFile(todoPath, bad, 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath))
	if err != nil {
		t.Fatal(err)
	}
	if result.WidgetAction != "skipped_invalid" {
		t.Fatalf("widget action = %q", result.WidgetAction)
	}
	data, err := os.ReadFile(todoPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(bad) {
		t.Fatalf("malformed file mutated: %s", data)
	}
	assertRawCount(t, ctx, st, 0)
}

func TestCaptureTodoEmptyStableFileDoesNotMutateLinks(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	if err := os.WriteFile(todoPath, []byte(`[{"content":"keep me","done":false}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(todoPath, []byte(``), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath))
	if err != nil {
		t.Fatal(err)
	}
	if result.WidgetAction != "skipped_empty" {
		t.Fatalf("widget action = %q", result.WidgetAction)
	}
	assertRawCount(t, ctx, st, 1)
	assertTodoLinkCount(t, ctx, st, 1)
	assertDeletedLinkCount(t, ctx, st, 0)
	itemID := onlyTodoItemID(t, ctx, st)
	status, revision := itemStatus(t, ctx, st, itemID)
	if status != "open" || revision != 1 {
		t.Fatalf("status=%s revision=%d", status, revision)
	}
}

func TestCaptureTodoMalformedStableFileDoesNotMutateLinks(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	if err := os.WriteFile(todoPath, []byte(`[{"content":"keep me","done":false}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(todoPath, []byte(`[{"content":"broken","done":false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath))
	if err != nil {
		t.Fatal(err)
	}
	if result.WidgetAction != "skipped_invalid" {
		t.Fatalf("widget action = %q", result.WidgetAction)
	}
	assertRawCount(t, ctx, st, 1)
	assertTodoLinkCount(t, ctx, st, 1)
	assertDeletedLinkCount(t, ctx, st, 0)
	itemID := onlyTodoItemID(t, ctx, st)
	status, revision := itemStatus(t, ctx, st, itemID)
	if status != "open" || revision != 1 {
		t.Fatalf("status=%s revision=%d", status, revision)
	}
}

func TestCompletionDoneRemovesLinkedTodoEntryFromWidget(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	if err := os.WriteFile(todoPath, []byte(`[{"content":"complete through broker","done":false}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	itemID := onlyTodoItemID(t, ctx, st)
	obsID := ids.New("obs")
	if err := st.WithTx(ctx, func(tx *store.Tx) error {
		return tx.InsertEvidenceObservation(ctx, store.EvidenceObservation{
			ID:           obsID,
			ItemID:       itemID,
			ItemRevision: 1,
			Kind:         "user_confirmation",
			Subject:      "user confirmed",
			Result:       "success",
			PayloadJSON:  "{}",
		})
	}); err != nil {
		t.Fatal(err)
	}
	resp, err := (complete.Broker{Store: st, Capture: todoCaptureConfig(todoPath)}).Process(ctx, complete.Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "done",
		Evidence:         []complete.EvidenceRef{{ObservationID: obsID}},
		IdempotencyKey:   "todo-complete",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.NewStatus != "done" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	doc := readTodoDoc(t, todoPath)
	if len(doc.Entries) != 0 {
		t.Fatalf("done widget entry should be removed, got %d entries", len(doc.Entries))
	}
	assertDeletedLinkCount(t, ctx, st, 1)
}

func TestCompletionProposedDoneDoesNotMarkLinkedTodoEntryDone(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	if err := os.WriteFile(todoPath, []byte(`[{"content":"propose through broker","done":false}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	itemID := onlyTodoItemID(t, ctx, st)
	resp, err := (complete.Broker{Store: st, Capture: todoCaptureConfig(todoPath)}).Process(ctx, complete.Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "proposed_done",
		IdempotencyKey:   "todo-proposed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.NewStatus != "proposed_done" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	doc := readTodoDoc(t, todoPath)
	if doc.Entries[0].Done {
		t.Fatal("proposed_done should not mark the TODO entry done")
	}
	if _, err := CaptureFile(ctx, st, todoCaptureConfig(todoPath)); err != nil {
		t.Fatal(err)
	}
	status, revision := itemStatus(t, ctx, st, itemID)
	if status != "proposed_done" || revision != 2 {
		t.Fatalf("status=%s revision=%d", status, revision)
	}
}

func setTodoDone(t *testing.T, path string, done bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := todowidget.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	doc.Entries[0].SetDone(done)
	encoded, err := doc.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(encoded, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTodoDoc(t *testing.T, path string) *todowidget.Document {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := todowidget.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func onlyTodoItemID(t *testing.T, ctx context.Context, st *store.Store) string {
	t.Helper()
	var itemID string
	if err := st.DB().QueryRowContext(ctx, "SELECT item_id FROM todo_entries LIMIT 1").Scan(&itemID); err != nil {
		t.Fatal(err)
	}
	return itemID
}

func itemStatus(t *testing.T, ctx context.Context, st *store.Store, itemID string) (string, int) {
	t.Helper()
	var status string
	var revision int
	if err := st.DB().QueryRowContext(ctx, "SELECT status, revision FROM items WHERE id = ?", itemID).Scan(&status, &revision); err != nil {
		t.Fatal(err)
	}
	return status, revision
}

func assertRawCount(t *testing.T, ctx context.Context, st *store.Store, want int) {
	t.Helper()
	var got int
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM raw_events").Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("raw count = %d, want %d", got, want)
	}
}

func assertTodoLinkCount(t *testing.T, ctx context.Context, st *store.Store, want int) {
	t.Helper()
	var got int
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM todo_entries").Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("todo link count = %d, want %d", got, want)
	}
}

func assertDeletedLinkCount(t *testing.T, ctx context.Context, st *store.Store, want int) {
	t.Helper()
	var got int
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM todo_entries WHERE deleted_at IS NOT NULL").Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("deleted link count = %d, want %d", got, want)
	}
}
