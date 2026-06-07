package store

import (
	"context"
	"strings"
	"testing"

	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/timeutil"
	"github.com/ellentane/qnotesd/internal/todowidget"
)

func testStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	ctx := context.Background()
	st, err := Open(ctx, DBConfig{Path: t.TempDir() + "/qnotesd.sqlite"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("second migrate failed: %v", err)
	}
	return st, ctx
}

func TestMigrateRecordsAndBackfillsChecksums(t *testing.T) {
	st, ctx := testStore(t)
	var withMetadata int
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations
		WHERE filename IS NOT NULL AND filename <> '' AND checksum IS NOT NULL AND checksum <> ''`).Scan(&withMetadata); err != nil {
		t.Fatal(err)
	}
	if withMetadata != 3 {
		t.Fatalf("metadata rows = %d, want 3", withMetadata)
	}
	if _, err := st.DB().ExecContext(ctx, "UPDATE schema_migrations SET filename = NULL, checksum = NULL WHERE version = 2"); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("backfill migrate failed: %v", err)
	}
	var filename, checksum string
	if err := st.DB().QueryRowContext(ctx, "SELECT filename, checksum FROM schema_migrations WHERE version = 2").Scan(&filename, &checksum); err != nil {
		t.Fatal(err)
	}
	if filename != "000002_todo_entries.up.sql" || len(checksum) != 64 {
		t.Fatalf("backfill filename=%q checksum=%q", filename, checksum)
	}
}

func TestMigrateChecksumMismatchFails(t *testing.T) {
	st, ctx := testStore(t)
	if _, err := st.DB().ExecContext(ctx, "UPDATE schema_migrations SET checksum = 'bad' WHERE version = 1"); err != nil {
		t.Fatal(err)
	}
	err := st.Migrate(ctx)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch, got %v", err)
	}
}

func insertTestRaw(t *testing.T, ctx context.Context, st *Store) string {
	t.Helper()
	rawID := ids.New("raw")
	err := st.WithTx(ctx, func(tx *Tx) error {
		return tx.InsertRawEvent(ctx, RawEvent{
			ID:              rawID,
			CreatedAt:       timeutil.NowUTC(),
			CaptureWindowID: ids.New("win"),
			Source:          "quickshell",
			SourcePath:      "/tmp/notes.txt",
			ContentHash:     todowidget.SHA256Hex("note"),
			Content:         "note",
			RedactedContent: "note",
			IngestStatus:    "captured",
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	return rawID
}

func TestRawEventInvariants(t *testing.T) {
	st, ctx := testStore(t)
	rawID := insertTestRaw(t, ctx, st)

	if _, err := st.DB().ExecContext(ctx, "UPDATE raw_events SET content = 'changed' WHERE id = ?", rawID); err == nil {
		t.Fatal("expected immutable content update to fail")
	}
	if _, err := st.DB().ExecContext(ctx, "DELETE FROM raw_events WHERE id = ?", rawID); err == nil {
		t.Fatal("expected raw delete to fail")
	}
	if _, err := st.DB().ExecContext(ctx, "UPDATE raw_events SET ingest_status = 'queued' WHERE id = ?", rawID); err != nil {
		t.Fatalf("status update should be allowed: %v", err)
	}
}

func TestReadOnlyOpenDoesNotCreateMissingDatabase(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/missing.sqlite"
	if st, err := Open(ctx, DBConfig{Path: path, ReadOnly: true}); err == nil {
		_ = st.Close()
		t.Fatal("expected read-only open of missing database to fail")
	}
}

func TestAppendOnlyAndJSONInvariants(t *testing.T) {
	st, ctx := testStore(t)
	err := st.WithTx(ctx, func(tx *Tx) error {
		return tx.InsertAuditEvent(ctx, AuditEvent{
			ID:          ids.New("audit"),
			EventType:   "test",
			EntityType:  "raw_event",
			EntityID:    "raw_test",
			Severity:    "info",
			PayloadJSON: "{}",
			CreatedAt:   timeutil.NowUTC(),
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(ctx, "UPDATE audit_events SET severity = 'warn'"); err == nil {
		t.Fatal("expected audit update to fail")
	}
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO audit_events
		(id, event_type, entity_type, entity_id, severity, payload_json, created_at)
		VALUES (?, 'bad', 'raw_event', 'raw_x', 'info', 'not-json', ?)`,
		ids.New("audit"), timeutil.FormatUTC(timeutil.NowUTC())); err == nil {
		t.Fatal("expected invalid JSON to fail")
	}
}

func TestItemRevisionAndStatusInvariants(t *testing.T) {
	st, ctx := testStore(t)
	rawID := insertTestRaw(t, ctx, st)
	itemID := ids.New("item")
	err := st.WithTx(ctx, func(tx *Tx) error {
		return tx.InsertItemsFromClassification(ctx, rawID, []Item{{
			ID:         itemID,
			Kind:       "task",
			Title:      "Do thing",
			Status:     "open",
			Priority:   "normal",
			Confidence: 0.95,
		}})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(ctx, "UPDATE items SET title = 'Changed' WHERE id = ?", itemID); err == nil {
		t.Fatal("expected revision trigger to reject update")
	}
	if _, err := st.DB().ExecContext(ctx, "UPDATE items SET status = 'done', revision = revision + 1 WHERE id = ?", itemID); err != nil {
		t.Fatalf("legal transition failed: %v", err)
	}
	if _, err := st.DB().ExecContext(ctx, "UPDATE items SET status = 'dismissed', revision = revision + 1 WHERE id = ?", itemID); err == nil {
		t.Fatal("expected illegal transition from done to dismissed to fail")
	}
}
