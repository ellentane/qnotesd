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
		first, err := os.ReadFile(activePath)
		if err != nil {
			w.logReadError(activePath, "first", err)
			if _, err := waitForStableWindow(ctx, events, w.Config.Debounce); err != nil {
				return err
			}
			continue
		}
		interrupted, err := waitForStableWindow(ctx, events, w.Config.Debounce)
		if err != nil {
			return err
		}
		if interrupted {
			continue
		}
		second, err := os.ReadFile(activePath)
		if err != nil {
			w.logReadError(activePath, "second", err)
			continue
		}
		if string(first) != string(second) {
			w.logf("component=ingest event=todo_read_changed severity=debug path=%q", activePath)
			continue
		}
		_, err = CaptureFile(ctx, w.Store, w.Config)
		return err
	}
}

func waitForStableWindow(ctx context.Context, events <-chan struct{}, delay time.Duration) (bool, error) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-events:
		return true, nil
	case <-timer.C:
		return false, nil
	}
}

func (w Watcher) logReadError(path, phase string, err error) {
	event := "todo_read_failed"
	if os.IsNotExist(err) {
		event = "todo_read_missing"
	} else if os.IsPermission(err) {
		event = "todo_read_permission_denied"
	}
	w.logf("component=ingest event=%s severity=warn phase=%s path=%q error=%q", event, phase, path, err)
}

func relevantOp(op fsnotify.Op) bool {
	return op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) != 0
}

func (w Watcher) logf(format string, args ...any) {
	if w.Logger != nil {
		w.Logger.Printf(format, args...)
	}
}
