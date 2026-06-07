package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
)

type Scheduler struct {
	Store        *store.Store
	Sender       Sender
	PollInterval time.Duration
	Logger       *log.Logger
	Now          func() time.Time
}

func (s Scheduler) Run(ctx context.Context) error {
	interval := s.PollInterval
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	if err := s.ProcessDue(ctx); err != nil {
		s.logf("component=notify event=process_failed severity=warn error=%q", err)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := s.ProcessDue(ctx); err != nil {
				s.logf("component=notify event=process_failed severity=warn error=%q", err)
			}
		}
	}
}

func (s Scheduler) ProcessDue(ctx context.Context) error {
	if s.Store == nil {
		return fmt.Errorf("store is nil")
	}
	sender := s.Sender
	if sender == nil {
		sender = NotifySend{Timeout: 5 * time.Second}
	}
	now := s.now()
	items, err := s.Store.DueItems(ctx, now, 50)
	if err != nil {
		return err
	}
	for _, item := range items {
		due := ""
		if item.DueAt != nil {
			due = timeutil.FormatUTC(*item.DueAt)
		}
		notified, err := s.Store.RecentlyNotified(ctx, item.ID, due, now.Add(-24*time.Hour))
		if err != nil {
			return err
		}
		if notified {
			continue
		}
		title := "qnotesd: " + item.Title
		body := notificationBody(item)
		severity := "info"
		eventType := "notification_sent"
		if err := sender.Send(ctx, title, body); err != nil {
			severity = "warn"
			eventType = "notification_failed"
			s.logf("component=notify event=notify_send_failed severity=warn item_id=%s error=%q", item.ID, err)
		}
		payload := mustJSON(map[string]any{
			"due_at": due,
			"title":  item.Title,
		})
		if err := s.Store.WithTx(ctx, func(tx *store.Tx) error {
			if eventType == "notification_sent" {
				if err := tx.InsertItemEvent(ctx, item.ID, item.Revision, "notified", payload, now); err != nil {
					return err
				}
			}
			return tx.InsertAuditEvent(ctx, store.AuditEvent{
				ID:          ids.New("audit"),
				EventType:   eventType,
				EntityType:  "item",
				EntityID:    item.ID,
				Severity:    severity,
				PayloadJSON: payload,
				CreatedAt:   now,
			})
		}); err != nil {
			return err
		}
	}
	return nil
}

func notificationBody(item store.Item) string {
	body := item.Project + " / " + item.Status
	if item.DueAt != nil {
		body += " / due " + item.DueAt.Local().Format("2006-01-02 15:04 MST")
	}
	return body
}

func (s Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return timeutil.NowUTC()
}

func (s Scheduler) logf(format string, args ...any) {
	if s.Logger != nil {
		s.Logger.Printf(format, args...)
	}
}

func mustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(data)
}
