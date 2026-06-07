package classify

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
)

type Worker struct {
	Store    *store.Store
	Client   ClassifierClient
	Logger   *log.Logger
	Interval time.Duration
	Timeout  time.Duration
	Now      func() time.Time
}

func (w Worker) Run(ctx context.Context) error {
	interval := w.Interval
	if interval == 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := w.ProcessOne(ctx); err != nil && !errors.Is(err, store.ErrNotFound) {
			w.logf("component=classify event=process_failed severity=warn error=%q", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (w Worker) ProcessOne(ctx context.Context) error {
	now := w.now()
	var job *store.ClassificationJob
	if err := w.Store.WithTx(ctx, func(tx *store.Tx) error {
		var err error
		job, err = tx.ClaimClassificationJob(ctx, now)
		return err
	}); err != nil {
		return err
	}

	raw, err := w.Store.GetRawEvent(ctx, job.RawEventID)
	if err != nil {
		return err
	}
	timeout := w.Timeout
	if timeout == 0 {
		timeout = 90 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := w.Client.Classify(callCtx, ClassifyRequest{
		RawEventID:      raw.ID,
		RedactedContent: raw.RedactedContent,
		LocalTime:       now.Local(),
	})
	if err != nil {
		return w.recordProviderFailure(ctx, job, err)
	}
	items, err := ValidateAndNormalize(raw.RedactedContent, resp.Output, raw.ID, now)
	if err != nil {
		return w.recordQuarantine(ctx, job, raw.ID, err)
	}
	return w.Store.WithTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertItemsFromClassification(ctx, raw.ID, items); err != nil {
			return err
		}
		for _, item := range items {
			payload := mustJSON(map[string]any{"raw_event_id": raw.ID})
			if err := tx.InsertItemEvent(ctx, item.ID, item.Revision, "created", payload, now); err != nil {
				return err
			}
			if err := tx.InsertItemEvent(ctx, item.ID, item.Revision, "classified", payload, now); err != nil {
				return err
			}
		}
		if err := tx.MarkClassificationSucceeded(ctx, job.ID, resp.ModelUsed); err != nil {
			return err
		}
		if err := tx.MarkRawClassified(ctx, raw.ID); err != nil {
			return err
		}
		return tx.InsertAuditEvent(ctx, store.AuditEvent{
			ID:          ids.New("audit"),
			EventType:   "classification_succeeded",
			EntityType:  "raw_event",
			EntityID:    raw.ID,
			Severity:    "info",
			PayloadJSON: mustJSON(map[string]any{"job_id": job.ID, "items": len(items), "model": resp.ModelUsed}),
			CreatedAt:   now,
		})
	})
}

func (w Worker) recordProviderFailure(ctx context.Context, job *store.ClassificationJob, err error) error {
	next, terminal := nextAttempt(job.AttemptCount+1, w.now())
	return w.Store.WithTx(ctx, func(tx *store.Tx) error {
		if terminal {
			if err := tx.MarkClassificationTerminalFailed(ctx, job.ID, err.Error()); err != nil {
				return err
			}
		} else if err := tx.MarkClassificationFailed(ctx, job.ID, next, err.Error()); err != nil {
			return err
		}
		return tx.InsertAuditEvent(ctx, store.AuditEvent{
			ID:          ids.New("audit"),
			EventType:   "classification_failed",
			EntityType:  "job",
			EntityID:    job.ID,
			Severity:    "warn",
			PayloadJSON: mustJSON(map[string]any{"error": err.Error(), "terminal": terminal}),
			CreatedAt:   w.now(),
		})
	})
}

func (w Worker) recordQuarantine(ctx context.Context, job *store.ClassificationJob, rawID string, err error) error {
	now := w.now()
	return w.Store.WithTx(ctx, func(tx *store.Tx) error {
		quarantine := store.ClassificationQuarantine{
			ID:          ids.New("quar"),
			JobID:       job.ID,
			RawEventID:  rawID,
			Reason:      err.Error(),
			DetailsJSON: mustJSON(map[string]any{"error": err.Error()}),
			CreatedAt:   now,
		}
		if err := tx.MarkClassificationQuarantined(ctx, job.ID, quarantine); err != nil {
			return err
		}
		if err := tx.MarkRawQuarantined(ctx, rawID, err.Error()); err != nil {
			return err
		}
		return tx.InsertAuditEvent(ctx, store.AuditEvent{
			ID:          ids.New("audit"),
			EventType:   "classification_quarantined",
			EntityType:  "raw_event",
			EntityID:    rawID,
			Severity:    "warn",
			PayloadJSON: mustJSON(map[string]any{"job_id": job.ID, "reason": err.Error()}),
			CreatedAt:   now,
		})
	})
}

func nextAttempt(attempt int, now time.Time) (time.Time, bool) {
	switch attempt {
	case 1:
		return now.Add(30 * time.Second), false
	case 2:
		return now.Add(2 * time.Minute), false
	case 3:
		return now.Add(10 * time.Minute), false
	case 4:
		return now.Add(time.Hour), false
	case 5:
		return now.Add(6 * time.Hour), false
	default:
		return time.Time{}, true
	}
}

func (w Worker) now() time.Time {
	if w.Now != nil {
		return w.Now().UTC()
	}
	return timeutil.NowUTC()
}

func (w Worker) logf(format string, args ...any) {
	if w.Logger != nil {
		w.Logger.Printf(format, args...)
	}
}

func mustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(data)
}
