package ingest

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ellentane/qnotesd/internal/config"
)

func TestWatcherCaptureWhenStableRetriesMissingFile(t *testing.T) {
	st, ctx := captureTestStore(t)
	todoPath := filepath.Join(t.TempDir(), "todo.json")
	events := make(chan struct{}, 1)
	w := Watcher{
		Store:  st,
		Config: config.CaptureConfig{ExpandedTodoPath: todoPath, Debounce: 10 * time.Millisecond},
	}
	captureCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	go func() {
		time.Sleep(30 * time.Millisecond)
		if err := os.WriteFile(todoPath, []byte(`[{"content":"appeared later","done":false}]`), 0o644); err != nil {
			t.Error(err)
			return
		}
		events <- struct{}{}
	}()
	if err := w.captureWhenStable(captureCtx, events); err != nil {
		t.Fatal(err)
	}
	assertRawCount(t, ctx, st, 1)
}

func TestWatcherCaptureWhenStableDoesNotCaptureReadErrors(t *testing.T) {
	st, ctx := captureTestStore(t)
	var logs bytes.Buffer
	w := Watcher{
		Store:  st,
		Config: config.CaptureConfig{ExpandedTodoPath: t.TempDir(), Debounce: 5 * time.Millisecond},
		Logger: log.New(&logs, "", 0),
	}
	captureCtx, cancel := context.WithTimeout(ctx, 35*time.Millisecond)
	defer cancel()
	err := w.captureWhenStable(captureCtx, make(chan struct{}))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline while retrying read error, got %v", err)
	}
	assertRawCount(t, ctx, st, 0)
	if !strings.Contains(logs.String(), "todo_read_failed") {
		t.Fatalf("expected read failure log, got %q", logs.String())
	}
}
