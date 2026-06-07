package classify

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
	"github.com/ellentane/qnotesd/internal/todowidget"
)

type fakeClient struct {
	resp ClassifyResponse
	err  error
}

func (f fakeClient) Classify(context.Context, ClassifyRequest) (ClassifyResponse, error) {
	return f.resp, f.err
}

type countingClient struct {
	calls atomic.Int32
	resp  ClassifyResponse
}

func (c *countingClient) Classify(context.Context, ClassifyRequest) (ClassifyResponse, error) {
	c.calls.Add(1)
	return c.resp, nil
}

func classifyTestStore(t *testing.T) (*store.Store, context.Context) {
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

func seedRawJob(t *testing.T, ctx context.Context, st *store.Store, redacted string) string {
	t.Helper()
	rawID := ids.New("raw")
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertRawEvent(ctx, store.RawEvent{
			ID:              rawID,
			CreatedAt:       timeutil.NowUTC(),
			CaptureWindowID: ids.New("win"),
			Source:          "quickshell",
			SourcePath:      "/tmp/notes.txt",
			ContentHash:     todowidget.SHA256Hex(redacted),
			Content:         redacted,
			RedactedContent: redacted,
			IngestStatus:    "captured",
		}); err != nil {
			return err
		}
		return tx.EnqueueClassification(ctx, rawID)
	})
	if err != nil {
		t.Fatal(err)
	}
	return rawID
}

func TestWorkerCreatesItemsAndEvents(t *testing.T) {
	st, ctx := classifyTestStore(t)
	rawID := seedRawJob(t, ctx, st, "please review route dispatch tests tomorrow")
	out, err := ParseOutput([]byte(validPayload("open", 0.91, "review route dispatch tests", nil)))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(time.Minute)
	worker := Worker{
		Store:  st,
		Client: fakeClient{resp: ClassifyResponse{ModelUsed: "fake-model", Output: out}},
		Now:    func() time.Time { return now },
	}
	if err := worker.ProcessOne(ctx); err != nil {
		t.Fatal(err)
	}

	var itemCount, eventCount int
	var rawStatus, jobStatus string
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM items WHERE source_raw_event_id = ?", rawID).Scan(&itemCount); err != nil {
		t.Fatal(err)
	}
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM item_events").Scan(&eventCount); err != nil {
		t.Fatal(err)
	}
	if err := st.DB().QueryRowContext(ctx, "SELECT ingest_status FROM raw_events WHERE id = ?", rawID).Scan(&rawStatus); err != nil {
		t.Fatal(err)
	}
	if err := st.DB().QueryRowContext(ctx, "SELECT status FROM classification_jobs WHERE raw_event_id = ?", rawID).Scan(&jobStatus); err != nil {
		t.Fatal(err)
	}
	if itemCount != 1 || eventCount != 2 || rawStatus != "classified" || jobStatus != "succeeded" {
		t.Fatalf("itemCount=%d eventCount=%d rawStatus=%s jobStatus=%s", itemCount, eventCount, rawStatus, jobStatus)
	}
}

func TestWorkerQuarantinesInvalidClassifierOutput(t *testing.T) {
	st, ctx := classifyTestStore(t)
	rawID := seedRawJob(t, ctx, st, "review route dispatch tests")
	out, err := ParseOutput([]byte(validPayload("open", 0.91, "not in note", nil)))
	if err != nil {
		t.Fatal(err)
	}
	worker := Worker{
		Store:  st,
		Client: fakeClient{resp: ClassifyResponse{ModelUsed: "fake-model", Output: out}},
		Now:    func() time.Time { return time.Now().UTC().Add(time.Minute) },
	}
	if err := worker.ProcessOne(ctx); err != nil {
		t.Fatal(err)
	}

	var rawStatus, jobStatus string
	var quarantineCount int
	if err := st.DB().QueryRowContext(ctx, "SELECT ingest_status FROM raw_events WHERE id = ?", rawID).Scan(&rawStatus); err != nil {
		t.Fatal(err)
	}
	if err := st.DB().QueryRowContext(ctx, "SELECT status FROM classification_jobs WHERE raw_event_id = ?", rawID).Scan(&jobStatus); err != nil {
		t.Fatal(err)
	}
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM classification_quarantines WHERE raw_event_id = ?", rawID).Scan(&quarantineCount); err != nil {
		t.Fatal(err)
	}
	if rawStatus != "quarantined" || jobStatus != "quarantined" || quarantineCount != 1 {
		t.Fatalf("rawStatus=%s jobStatus=%s quarantineCount=%d", rawStatus, jobStatus, quarantineCount)
	}
}

func TestWorkerProviderFailureSchedulesBackoff(t *testing.T) {
	st, ctx := classifyTestStore(t)
	rawID := seedRawJob(t, ctx, st, "review route dispatch tests")
	now := time.Now().UTC().Add(time.Minute)
	worker := Worker{
		Store:  st,
		Client: fakeClient{err: errors.New("provider down")},
		Now:    func() time.Time { return now },
	}
	if err := worker.ProcessOne(ctx); err != nil {
		t.Fatal(err)
	}

	var status, nextAttempt string
	var attempts int
	if err := st.DB().QueryRowContext(ctx, "SELECT status, attempt_count, next_attempt_at FROM classification_jobs WHERE raw_event_id = ?", rawID).Scan(&status, &attempts, &nextAttempt); err != nil {
		t.Fatal(err)
	}
	if status != "queued" || attempts != 1 {
		t.Fatalf("status=%s attempts=%d", status, attempts)
	}
	parsed, err := timeutil.ParseUTC(nextAttempt)
	if err != nil {
		t.Fatal(err)
	}
	if !parsed.After(now) {
		t.Fatalf("next attempt not in future: %s <= %s", parsed, now)
	}
}

func TestConcurrentWorkersDoNotProcessSameJobTwice(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "qnotesd.sqlite")
	st1, err := store.Open(ctx, store.DBConfig{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st1.Close() })
	if err := st1.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	st2, err := store.Open(ctx, store.DBConfig{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st2.Close() })
	rawID := seedRawJob(t, ctx, st1, "please review route dispatch tests tomorrow")
	out, err := ParseOutput([]byte(validPayload("open", 0.91, "review route dispatch tests", nil)))
	if err != nil {
		t.Fatal(err)
	}
	client := &countingClient{resp: ClassifyResponse{ModelUsed: "fake-model", Output: out}}
	now := time.Now().UTC().Add(time.Minute)
	errs := make(chan error, 2)
	for _, st := range []*store.Store{st1, st2} {
		go func(st *store.Store) {
			err := (Worker{
				Store:  st,
				Client: client,
				Now:    func() time.Time { return now },
			}).ProcessOne(ctx)
			if errors.Is(err, store.ErrNotFound) {
				err = nil
			}
			errs <- err
		}(st)
	}
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if got := client.calls.Load(); got != 1 {
		t.Fatalf("classifier calls = %d", got)
	}
	var itemCount int
	if err := st1.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM items WHERE source_raw_event_id = ?", rawID).Scan(&itemCount); err != nil {
		t.Fatal(err)
	}
	if itemCount != 1 {
		t.Fatalf("item count = %d", itemCount)
	}
}
