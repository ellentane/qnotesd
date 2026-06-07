package ingest

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/fsnotify/fsnotify"
)

type Watcher struct {
	Store  *store.Store
	Config config.CaptureConfig
	Logger *log.Logger
}

func (w Watcher) Run(ctx context.Context) error {
	activePath := w.Config.ExpandedTodoPath
	if err := os.MkdirAll(filepath.Dir(activePath), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(activePath); os.IsNotExist(err) {
		if err := os.WriteFile(activePath, []byte("[]\n"), 0o644); err != nil {
			return err
		}
	}

	fsWatcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer fsWatcher.Close()
	if err := fsWatcher.Add(filepath.Dir(activePath)); err != nil {
		return err
	}

	events := make(chan struct{}, 1)
	signal := func() {
		select {
		case events <- struct{}{}:
		default:
		}
	}
	signal()

	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-fsWatcher.Events:
				if filepath.Clean(ev.Name) == activePath && relevantOp(ev.Op) {
					signal()
				}
			case err := <-fsWatcher.Errors:
				w.logf("component=ingest event=watcher_error severity=warn error=%q", err)
			case <-ticker.C:
				signal()
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-events:
			if err := w.captureWhenStable(ctx, events); err != nil {
				if err == context.Canceled {
					return err
				}
				w.logf("component=ingest event=capture_failed severity=error error=%q", err)
			}
		}
	}
}

func (w Watcher) captureWhenStable(ctx context.Context, events <-chan struct{}) error {
	activePath := w.Config.ExpandedTodoPath
	for {
		first, _ := os.ReadFile(activePath)
		timer := time.NewTimer(w.Config.Debounce)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-events:
			timer.Stop()
			continue
		case <-timer.C:
		}
		second, _ := os.ReadFile(activePath)
		if string(first) != string(second) {
			continue
		}
		_, err := CaptureFile(ctx, w.Store, w.Config)
		return err
	}
}

func relevantOp(op fsnotify.Op) bool {
	return op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) != 0
}

func (w Watcher) logf(format string, args ...any) {
	if w.Logger != nil {
		w.Logger.Printf(format, args...)
	}
}
