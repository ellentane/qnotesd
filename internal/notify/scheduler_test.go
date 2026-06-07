package notify

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
	"github.com/ellentane/qnotesd/internal/todowidget"
)

type fakeSender struct {
	count  int
	titles []string
}

func (f *fakeSender) Send(_ context.Context, title, _ string) error {
	f.count++
	f.titles = append(f.titles, title)
	return nil
}

func TestProcessDueSuppressesDuplicateNotifications(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.DBConfig{Path: filepath.Join(t.TempDir(), "qnotesd.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 6, 10, 0, 0, 0, time.UTC)
	rawID := ids.New("raw")
	itemID := ids.New("item")
	due := now.Add(-time.Hour)
	if err := st.WithTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertRawEvent(ctx, store.RawEvent{
			ID:              rawID,
			CreatedAt:       now,
			CaptureWindowID: ids.New("win"),
			Source:          "quickshell",
			SourcePath:      "/tmp/notes.txt",
			ContentHash:     todowidget.SHA256Hex("due"),
			Content:         "due",
			RedactedContent: "due",
			IngestStatus:    "classified",
		}); err != nil {
			return err
		}
		return tx.InsertItemsFromClassification(ctx, rawID, []store.Item{{
			ID:         itemID,
			Kind:       "task",
			Title:      "Due task",
			Status:     "open",
			Priority:   "urgent",
			DueAt:      &due,
			Confidence: 0.95,
		}})
	}); err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{}
	scheduler := Scheduler{Store: st, Sender: sender, Now: func() time.Time { return now }}
	if err := scheduler.ProcessDue(ctx); err != nil {
		t.Fatal(err)
	}
	if err := scheduler.ProcessDue(ctx); err != nil {
		t.Fatal(err)
	}
	if sender.count != 1 {
		t.Fatalf("send count = %d", sender.count)
	}
	var events int
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM item_events WHERE item_id = ? AND event_type = 'notified'", itemID).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 1 {
		t.Fatalf("notified events = %d due=%s", events, timeutil.FormatUTC(due))
	}
}

func TestProcessDueOrdersByDueDateThenPriorityRank(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.DBConfig{Path: filepath.Join(t.TempDir(), "qnotesd.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 6, 10, 0, 0, 0, time.UTC)
	rawID := ids.New("raw")
	olderDue := now.Add(-2 * time.Hour)
	sameDue := now.Add(-time.Hour)
	if err := st.WithTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertRawEvent(ctx, store.RawEvent{
			ID:              rawID,
			CreatedAt:       now,
			CaptureWindowID: ids.New("win"),
			Source:          "quickshell",
			SourcePath:      "/tmp/notes.txt",
			ContentHash:     todowidget.SHA256Hex("due"),
			Content:         "due",
			RedactedContent: "due",
			IngestStatus:    "classified",
		}); err != nil {
			return err
		}
		return tx.InsertItemsFromClassification(ctx, rawID, []store.Item{
			{
				ID:         ids.New("item"),
				Kind:       "task",
				Title:      "Older low",
				Status:     "open",
				Priority:   "low",
				DueAt:      &olderDue,
				Confidence: 0.95,
			},
			{
				ID:         ids.New("item"),
				Kind:       "task",
				Title:      "Same normal",
				Status:     "open",
				Priority:   "normal",
				DueAt:      &sameDue,
				Confidence: 0.95,
			},
			{
				ID:         ids.New("item"),
				Kind:       "task",
				Title:      "Same urgent",
				Status:     "open",
				Priority:   "urgent",
				DueAt:      &sameDue,
				Confidence: 0.95,
			},
			{
				ID:         ids.New("item"),
				Kind:       "task",
				Title:      "Same high",
				Status:     "open",
				Priority:   "high",
				DueAt:      &sameDue,
				Confidence: 0.95,
			},
		})
	}); err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{}
	scheduler := Scheduler{Store: st, Sender: sender, Now: func() time.Time { return now }}
	if err := scheduler.ProcessDue(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"qnotesd: Older low",
		"qnotesd: Same urgent",
		"qnotesd: Same high",
		"qnotesd: Same normal",
	}
	if len(sender.titles) != len(want) {
		t.Fatalf("titles = %#v", sender.titles)
	}
	for i := range want {
		if sender.titles[i] != want[i] {
			t.Fatalf("titles = %#v", sender.titles)
		}
	}
}
