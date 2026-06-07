package complete

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/ingest"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
	"github.com/ellentane/qnotesd/internal/todosync"
	"github.com/ellentane/qnotesd/internal/todowidget"
)

func completeTestStore(t *testing.T) (*store.Store, context.Context) {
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

func seedItem(t *testing.T, ctx context.Context, st *store.Store, item store.Item) string {
	t.Helper()
	rawID := ids.New("raw")
	if item.ID == "" {
		item.ID = ids.New("item")
	}
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertRawEvent(ctx, store.RawEvent{
			ID:              rawID,
			CreatedAt:       timeutil.NowUTC(),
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
		return tx.InsertItemsFromClassification(ctx, rawID, []store.Item{item})
	})
	if err != nil {
		t.Fatal(err)
	}
	return item.ID
}

func insertObservation(t *testing.T, ctx context.Context, st *store.Store, obs store.EvidenceObservation) string {
	t.Helper()
	if obs.ID == "" {
		obs.ID = ids.New("obs")
	}
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		return tx.InsertEvidenceObservation(ctx, obs)
	})
	if err != nil {
		t.Fatal(err)
	}
	return obs.ID
}

func itemState(t *testing.T, ctx context.Context, st *store.Store, itemID string) (string, int) {
	t.Helper()
	var status string
	var revision int
	if err := st.DB().QueryRowContext(ctx, "SELECT status, revision FROM items WHERE id = ?", itemID).Scan(&status, &revision); err != nil {
		t.Fatal(err)
	}
	return status, revision
}

func TestDoneWithoutVerifiedEvidenceRejects(t *testing.T) {
	st, ctx := completeTestStore(t)
	itemID := seedItem(t, ctx, st, store.Item{
		ID:         ids.New("item"),
		Kind:       "task",
		Title:      "Generic task",
		Status:     "open",
		Priority:   "normal",
		Confidence: 0.95,
		TagsJSON:   "[]",
	})
	resp, err := (Broker{Store: st}).Process(ctx, Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "done",
		IdempotencyKey:   "no-evidence",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Accepted {
		t.Fatalf("expected rejection: %+v", resp)
	}
	status, revision := itemState(t, ctx, st, itemID)
	if status != "open" || revision != 1 {
		t.Fatalf("status=%s revision=%d", status, revision)
	}
}

func TestRequireEvidenceFalseAllowsDoneWithoutEvidence(t *testing.T) {
	st, ctx := completeTestStore(t)
	itemID := seedItem(t, ctx, st, store.Item{
		ID:         ids.New("item"),
		Kind:       "task",
		Title:      "Generic task",
		Status:     "open",
		Priority:   "normal",
		Confidence: 0.95,
		TagsJSON:   "[]",
	})
	policy := config.CompletionConfig{
		RequireEvidence:                  false,
		HighRiskRequiresUserConfirmation: true,
	}
	resp, err := (Broker{Store: st, Completion: &policy}).Process(ctx, Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "done",
		IdempotencyKey:   "evidence-disabled",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.NewStatus != "done" {
		t.Fatalf("expected done: %+v", resp)
	}
	var attempts int
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM completion_attempts WHERE idempotency_key = ?", "evidence-disabled").Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d", attempts)
	}
}

func TestHighRiskConfirmationCanBeDisabledWithoutDisablingEvidence(t *testing.T) {
	st, ctx := completeTestStore(t)
	itemID := seedItem(t, ctx, st, store.Item{
		ID:         ids.New("item"),
		Kind:       "task",
		Title:      "Deploy code",
		Status:     "open",
		Priority:   "high",
		Confidence: 0.95,
		TagsJSON:   `["code","deploy"]`,
	})
	obsID := insertObservation(t, ctx, st, store.EvidenceObservation{
		ItemID:       itemID,
		ItemRevision: 1,
		Kind:         "files_changed",
		Subject:      "deploy-safe fix and tests",
		Result:       "success",
		PayloadJSON:  `{"changed_files":["internal/foo.go"],"checks":["go test ./..."]}`,
		CreatedAt:    time.Now().UTC(),
	})
	policy := config.CompletionConfig{
		RequireEvidence:                  true,
		HighRiskRequiresUserConfirmation: false,
	}
	resp, err := (Broker{Store: st, Completion: &policy}).Process(ctx, Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "done",
		Evidence:         []EvidenceRef{{ObservationID: obsID}},
		ChangedFiles:     []string{"internal/foo.go"},
		IdempotencyKey:   "high-risk-confirmation-disabled",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.NewStatus != "done" || resp.RequiresUserConfirmation {
		t.Fatalf("expected done without user confirmation gate: %+v", resp)
	}
}

func TestDefaultHighRiskPolicyRequiresUserConfirmation(t *testing.T) {
	st, ctx := completeTestStore(t)
	itemID := seedItem(t, ctx, st, store.Item{
		ID:         ids.New("item"),
		Kind:       "task",
		Title:      "Deploy code",
		Status:     "open",
		Priority:   "high",
		Confidence: 0.95,
		TagsJSON:   `["code","deploy"]`,
	})
	obsID := insertObservation(t, ctx, st, store.EvidenceObservation{
		ItemID:       itemID,
		ItemRevision: 1,
		Kind:         "files_changed",
		Subject:      "deploy-safe fix and tests",
		Result:       "success",
		PayloadJSON:  `{"changed_files":["internal/foo.go"],"checks":["go test ./..."]}`,
		CreatedAt:    time.Now().UTC(),
	})
	resp, err := (Broker{Store: st}).Process(ctx, Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "done",
		Evidence:         []EvidenceRef{{ObservationID: obsID}},
		ChangedFiles:     []string{"internal/foo.go"},
		IdempotencyKey:   "default-high-risk",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Accepted || !resp.RequiresUserConfirmation {
		t.Fatalf("expected user confirmation requirement: %+v", resp)
	}
}

func TestPlausibleOnlyEvidenceBecomesProposedDone(t *testing.T) {
	st, ctx := completeTestStore(t)
	itemID := seedItem(t, ctx, st, store.Item{
		ID:         ids.New("item"),
		Kind:       "task",
		Title:      "Generic task",
		Status:     "open",
		Priority:   "normal",
		Confidence: 0.95,
		TagsJSON:   "[]",
	})
	resp, err := (Broker{Store: st}).Process(ctx, Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "done",
		Evidence:         []EvidenceRef{{Type: "analysis_completed", Value: "looks done"}},
		IdempotencyKey:   "plausible",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.NewStatus != "proposed_done" {
		t.Fatalf("expected proposed_done: %+v", resp)
	}
}

func TestVerifiedCodeTaskCanBeDone(t *testing.T) {
	st, ctx := completeTestStore(t)
	itemID := seedItem(t, ctx, st, store.Item{
		ID:         ids.New("item"),
		Kind:       "task",
		Title:      "Fix code",
		Status:     "open",
		Priority:   "high",
		Confidence: 0.95,
		TagsJSON:   `["code"]`,
	})
	workID := insertObservation(t, ctx, st, store.EvidenceObservation{
		ItemID:       itemID,
		ItemRevision: 1,
		SessionID:    "session-1",
		Kind:         "file_changed",
		Subject:      "internal/foo.go",
		Result:       "success",
		PayloadJSON:  "{}",
		CreatedAt:    time.Now().UTC(),
	})
	testID := insertObservation(t, ctx, st, store.EvidenceObservation{
		ItemID:       itemID,
		ItemRevision: 1,
		SessionID:    "session-1",
		Kind:         "test_exit",
		Subject:      "go test ./...",
		Result:       "success",
		PayloadJSON:  "{}",
		CreatedAt:    time.Now().UTC(),
	})
	req := Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		SessionID:        "session-1",
		Disposition:      "done",
		Evidence:         []EvidenceRef{{ObservationID: workID}, {ObservationID: testID}},
		IdempotencyKey:   "done-code",
	}
	resp, err := (Broker{Store: st}).Process(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.NewStatus != "done" {
		t.Fatalf("expected done: %+v", resp)
	}
	status, revision := itemState(t, ctx, st, itemID)
	if status != "done" || revision != 2 {
		t.Fatalf("status=%s revision=%d", status, revision)
	}

	again, err := (Broker{Store: st}).Process(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if again != resp {
		t.Fatalf("idempotent response changed: %+v != %+v", again, resp)
	}
	var events, attempts int
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM item_events WHERE item_id = ?", itemID).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM completion_attempts WHERE idempotency_key = ?", "done-code").Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if events != 1 || attempts != 1 {
		t.Fatalf("events=%d attempts=%d", events, attempts)
	}
}

func TestCodeTaskCanBeDoneWithCombinedFilesAndChecksObservation(t *testing.T) {
	st, ctx := completeTestStore(t)
	itemID := seedItem(t, ctx, st, store.Item{
		ID:         ids.New("item"),
		Kind:       "task",
		Title:      "Fix code",
		Status:     "open",
		Priority:   "normal",
		Confidence: 0.95,
		TagsJSON:   `["code"]`,
	})
	obsID := insertObservation(t, ctx, st, store.EvidenceObservation{
		ItemID:       itemID,
		ItemRevision: 1,
		Kind:         "files_changed",
		Subject:      "committed frontend implementation and checks",
		Result:       "verified",
		PayloadJSON:  `{"changed_files":["src/web/App.tsx"],"checks":["npm run test:ci","npm run lint","npm run build"],"ci_run":"https://example.invalid/ci/1"}`,
		CreatedAt:    time.Now().UTC(),
	})
	resp, err := (Broker{Store: st}).Process(ctx, Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "done",
		Evidence:         []EvidenceRef{{ObservationID: obsID}},
		ChangedFiles:     []string{"src/web/App.tsx"},
		IdempotencyKey:   "combined-files-checks",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.NewStatus != "done" {
		t.Fatalf("expected done: %+v", resp)
	}
}

func TestCodeTaskCanBeDoneWithTestsObservationContainingChangedFiles(t *testing.T) {
	st, ctx := completeTestStore(t)
	itemID := seedItem(t, ctx, st, store.Item{
		ID:         ids.New("item"),
		Kind:       "task",
		Title:      "Fix code",
		Status:     "open",
		Priority:   "normal",
		Confidence: 0.95,
		TagsJSON:   `["code"]`,
	})
	obsID := insertObservation(t, ctx, st, store.EvidenceObservation{
		ItemID:       itemID,
		ItemRevision: 1,
		Kind:         "tests_run",
		Subject:      "pushed fix and CI passed",
		Result:       "success",
		PayloadJSON:  `{"changed_files":["src/web/App.tsx"],"checks":["ci success"],"commits":["abc123"]}`,
		CreatedAt:    time.Now().UTC(),
	})
	resp, err := (Broker{Store: st}).Process(ctx, Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "done",
		Evidence:         []EvidenceRef{{ObservationID: obsID}},
		ChangedFiles:     []string{"src/web/App.tsx"},
		IdempotencyKey:   "tests-with-changed-files",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.NewStatus != "done" {
		t.Fatalf("expected done: %+v", resp)
	}
}

func TestUnknownEvidenceKindAndResultReject(t *testing.T) {
	for name, obs := range map[string]store.EvidenceObservation{
		"kind": {
			Kind:        "mystery_kind",
			Subject:     "unknown kind",
			Result:      "success",
			PayloadJSON: "{}",
		},
		"result": {
			Kind:        "other",
			Subject:     "unknown result",
			Result:      "mystery_result",
			PayloadJSON: "{}",
		},
	} {
		t.Run(name, func(t *testing.T) {
			st, ctx := completeTestStore(t)
			itemID := seedItem(t, ctx, st, store.Item{
				ID:         ids.New("item"),
				Kind:       "task",
				Title:      "Generic task",
				Status:     "open",
				Priority:   "normal",
				Confidence: 0.95,
				TagsJSON:   "[]",
			})
			obs.ItemID = itemID
			obs.ItemRevision = 1
			obs.CreatedAt = time.Now().UTC()
			obsID := insertObservation(t, ctx, st, obs)
			resp, err := (Broker{Store: st}).Process(ctx, Request{
				ItemID:           itemID,
				ExpectedRevision: 1,
				Disposition:      "done",
				Evidence:         []EvidenceRef{{ObservationID: obsID}},
				IdempotencyKey:   "unknown-evidence-" + name,
			})
			if err != nil {
				t.Fatal(err)
			}
			if resp.Accepted {
				t.Fatalf("expected rejection: %+v", resp)
			}
		})
	}
}

func TestOtherEvidenceKindAndResultAllowedButOnlyPlausible(t *testing.T) {
	st, ctx := completeTestStore(t)
	itemID := seedItem(t, ctx, st, store.Item{
		ID:         ids.New("item"),
		Kind:       "task",
		Title:      "Generic task",
		Status:     "open",
		Priority:   "normal",
		Confidence: 0.95,
		TagsJSON:   "[]",
	})
	obsID := insertObservation(t, ctx, st, store.EvidenceObservation{
		ItemID:       itemID,
		ItemRevision: 1,
		Kind:         "other",
		Subject:      "explicit escape hatch",
		Result:       "other",
		PayloadJSON:  "{}",
		CreatedAt:    time.Now().UTC(),
	})
	resp, err := (Broker{Store: st}).Process(ctx, Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "done",
		Evidence:         []EvidenceRef{{ObservationID: obsID}},
		IdempotencyKey:   "other-evidence",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.NewStatus != "proposed_done" {
		t.Fatalf("expected proposed_done: %+v", resp)
	}
}

func TestCompletionSkippedWidgetWriteReconcilesOnNextCapture(t *testing.T) {
	st, ctx := completeTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	if err := os.WriteFile(todoPath, []byte(`[{"content":"complete with skipped write","done":false}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.CaptureFile(ctx, st, config.CaptureConfig{ExpandedTodoPath: todoPath}); err != nil {
		t.Fatal(err)
	}
	var itemID string
	if err := st.DB().QueryRowContext(ctx, "SELECT item_id FROM todo_entries LIMIT 1").Scan(&itemID); err != nil {
		t.Fatal(err)
	}
	obsID := insertObservation(t, ctx, st, store.EvidenceObservation{
		ItemID:       itemID,
		ItemRevision: 1,
		Kind:         "user_confirmation",
		Subject:      "confirmed done",
		Result:       "success",
		PayloadJSON:  "{}",
		CreatedAt:    time.Now().UTC(),
	})
	old := markLinkedItemDone
	markLinkedItemDone = func(context.Context, *store.Store, string) (todosync.DoneWriteResult, error) {
		return todosync.DoneWriteResult{Linked: true, Skipped: true}, nil
	}
	t.Cleanup(func() { markLinkedItemDone = old })

	resp, err := (Broker{Store: st}).Process(ctx, Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "done",
		Evidence:         []EvidenceRef{{ObservationID: obsID}},
		IdempotencyKey:   "skipped-widget-write",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Accepted || resp.NewStatus != "done" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	doc := readTestTodoDoc(t, todoPath)
	if len(doc.Entries) != 1 || doc.Entries[0].Done {
		t.Fatalf("stubbed widget write should leave stale visible entry: %+v", doc.Entries)
	}
	if _, err := ingest.CaptureFile(ctx, st, config.CaptureConfig{ExpandedTodoPath: todoPath}); err != nil {
		t.Fatal(err)
	}
	doc = readTestTodoDoc(t, todoPath)
	if len(doc.Entries) != 0 {
		t.Fatalf("next capture should prune stale done entry, got %d", len(doc.Entries))
	}
	var deleted int
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM todo_entries WHERE item_id = ? AND deleted_at IS NOT NULL", itemID).Scan(&deleted); err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("deleted links = %d", deleted)
	}
	var audits int
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_events WHERE entity_id = ? AND event_type IN ('todo_done_write_skipped', 'todo_done_stale_pruned')", itemID).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 2 {
		t.Fatalf("audit events = %d", audits)
	}
}

func readTestTodoDoc(t *testing.T, path string) *todowidget.Document {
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

func TestStaleRevisionRejects(t *testing.T) {
	st, ctx := completeTestStore(t)
	itemID := seedItem(t, ctx, st, store.Item{
		ID:         ids.New("item"),
		Kind:       "task",
		Title:      "Task",
		Status:     "open",
		Priority:   "normal",
		Confidence: 0.95,
		TagsJSON:   "[]",
	})
	resp, err := (Broker{Store: st}).Process(ctx, Request{
		ItemID:           itemID,
		ExpectedRevision: 2,
		Disposition:      "done",
		IdempotencyKey:   "stale",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Accepted || resp.Reason != "Expected revision is stale." {
		t.Fatalf("expected stale rejection: %+v", resp)
	}
}

func TestWrongObservationRevisionRejects(t *testing.T) {
	st, ctx := completeTestStore(t)
	itemID := seedItem(t, ctx, st, store.Item{
		ID:         ids.New("item"),
		Kind:       "task",
		Title:      "Task",
		Status:     "open",
		Priority:   "normal",
		Confidence: 0.95,
		TagsJSON:   "[]",
	})
	obsID := insertObservation(t, ctx, st, store.EvidenceObservation{
		ItemID:       itemID,
		ItemRevision: 2,
		Kind:         "file_changed",
		Subject:      "file",
		Result:       "success",
		PayloadJSON:  "{}",
	})
	resp, err := (Broker{Store: st}).Process(ctx, Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "done",
		Evidence:         []EvidenceRef{{ObservationID: obsID}},
		IdempotencyKey:   "wrong-revision",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Accepted || resp.Reason != "Evidence observation revision mismatch." {
		t.Fatalf("expected revision mismatch: %+v", resp)
	}
}

func TestHighRiskRequiresUserConfirmation(t *testing.T) {
	st, ctx := completeTestStore(t)
	itemID := seedItem(t, ctx, st, store.Item{
		ID:         ids.New("item"),
		Kind:       "task",
		Title:      "Deploy production",
		Status:     "open",
		Priority:   "urgent",
		Confidence: 0.95,
		TagsJSON:   `["deploy"]`,
	})
	obsID := insertObservation(t, ctx, st, store.EvidenceObservation{
		ItemID:       itemID,
		ItemRevision: 1,
		Kind:         "file_changed",
		Subject:      "deploy",
		Result:       "success",
		PayloadJSON:  "{}",
	})
	resp, err := (Broker{Store: st}).Process(ctx, Request{
		ItemID:           itemID,
		ExpectedRevision: 1,
		Disposition:      "done",
		Evidence:         []EvidenceRef{{ObservationID: obsID}},
		IdempotencyKey:   "high-risk",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Accepted || !resp.RequiresUserConfirmation {
		t.Fatalf("expected high-risk user confirmation requirement: %+v", resp)
	}
}
