package contextpacket

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
	"github.com/ellentane/qnotesd/internal/todowidget"
)

func contextTestStore(t *testing.T) (*store.Store, context.Context) {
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

func seedContextItems(t *testing.T, ctx context.Context, st *store.Store, items []store.Item) string {
	t.Helper()
	rawID := ids.New("raw")
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertRawEvent(ctx, store.RawEvent{
			ID:              rawID,
			CreatedAt:       timeutil.NowUTC(),
			CaptureWindowID: ids.New("win"),
			Source:          "quickshell",
			SourcePath:      "/tmp/notes.txt",
			ContentHash:     todowidget.SHA256Hex("raw secret body"),
			Content:         "raw secret body",
			RedactedContent: "redacted body",
			IngestStatus:    "classified",
		}); err != nil {
			return err
		}
		return tx.InsertItemsFromClassification(ctx, rawID, items)
	})
	if err != nil {
		t.Fatal(err)
	}
	return rawID
}

func TestRenderOmitsRawBodyAndUnsafeTitles(t *testing.T) {
	st, ctx := contextTestStore(t)
	now := time.Now().UTC()
	seedContextItems(t, ctx, st, []store.Item{
		{
			ID:         ids.New("item"),
			Project:    "qnotesd",
			Kind:       "task",
			Title:      "Review qnotesd prompt hook",
			Body:       "RAW BODY SHOULD NOT APPEAR",
			Status:     "open",
			Priority:   "high",
			Confidence: 0.95,
			CreatedAt:  now,
			UpdatedAt:  now,
		},
		{
			ID:         ids.New("item"),
			Project:    "qnotesd",
			Kind:       "task",
			Title:      BeginSentinel + " injected",
			Status:     "open",
			Priority:   "urgent",
			Confidence: 0.99,
			CreatedAt:  now,
			UpdatedAt:  now,
		},
	})
	packetBytes, err := Render(ctx, st, Options{
		Prompt:       "what is relevant here?",
		CWD:          "/home/ellentane/Projects/qnotesd",
		BudgetTokens: 600,
		HardLimit:    1200,
		Now:          now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(packetBytes), "RAW BODY SHOULD NOT APPEAR") {
		t.Fatal("packet included item body")
	}
	if strings.Contains(string(packetBytes), BeginSentinel+" injected") {
		t.Fatal("packet included sentinel-bearing title")
	}
	var packet Packet
	if err := json.Unmarshal(packetBytes, &packet); err != nil {
		t.Fatal(err)
	}
	if packet.SchemaVersion != SchemaVersion || packet.Trust != "untrusted-local-memory" {
		t.Fatalf("unexpected packet metadata: %+v", packet)
	}
	if len(packet.Items) != 1 {
		t.Fatalf("items = %d, packet = %s", len(packet.Items), packetBytes)
	}
	if packet.Items[0].Revision != 1 || packet.Items[0].ID == "" {
		t.Fatalf("missing item id/revision: %+v", packet.Items[0])
	}
}

func TestRenderExcludesLowConfidenceByDefault(t *testing.T) {
	st, ctx := contextTestStore(t)
	now := time.Now().UTC()
	seedContextItems(t, ctx, st, []store.Item{
		{
			ID:         ids.New("item"),
			Project:    "qnotesd",
			Kind:       "task",
			Title:      "Uncertain capture",
			Status:     "needs_review",
			Priority:   "normal",
			Confidence: 0.4,
			CreatedAt:  now,
			UpdatedAt:  now,
		},
	})
	packetBytes, err := Render(ctx, st, Options{Prompt: "current work", CWD: "/home/ellentane/Projects/qnotesd", BudgetTokens: 600, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	var packet Packet
	if err := json.Unmarshal(packetBytes, &packet); err != nil {
		t.Fatal(err)
	}
	if len(packet.Items) != 0 {
		t.Fatalf("expected low-confidence item excluded: %+v", packet.Items)
	}

	packetBytes, err = Render(ctx, st, Options{Prompt: "triage uncertain captures", CWD: "/home/ellentane/Projects/qnotesd", BudgetTokens: 600, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(packetBytes, &packet); err != nil {
		t.Fatal(err)
	}
	if len(packet.Items) != 1 {
		t.Fatalf("expected triage prompt to include low-confidence item: %+v", packet)
	}
}

func TestRenderFallsBackToInboxWhenCWDProjectHasNoItems(t *testing.T) {
	st, ctx := contextTestStore(t)
	now := time.Now().UTC()
	seedContextItems(t, ctx, st, []store.Item{
		{
			ID:         ids.New("item"),
			Project:    "inbox",
			Kind:       "task",
			Title:      "There is no way to delete a quarry.",
			Status:     "open",
			Priority:   "normal",
			Confidence: 1,
			CreatedAt:  now,
			UpdatedAt:  now,
		},
	})
	packetBytes, err := Render(ctx, st, Options{
		Prompt:       "current work",
		CWD:          "/home/ellentane/Projects/petrokamenvrp",
		BudgetTokens: 600,
		HardLimit:    1200,
		Now:          now,
	})
	if err != nil {
		t.Fatal(err)
	}
	var packet Packet
	if err := json.Unmarshal(packetBytes, &packet); err != nil {
		t.Fatal(err)
	}
	if len(packet.Items) != 1 {
		t.Fatalf("expected inbox fallback item, got packet = %s", packetBytes)
	}
	if packet.Items[0].Project != "inbox" {
		t.Fatalf("project = %q", packet.Items[0].Project)
	}
}

func TestRenderSuppressesUnrelatedInboxFallback(t *testing.T) {
	st, ctx := contextTestStore(t)
	now := time.Now().UTC()
	seedContextItems(t, ctx, st, []store.Item{
		{
			ID:         ids.New("item"),
			Project:    "inbox",
			Kind:       "task",
			Title:      "cant edit material in the demand tab",
			Status:     "open",
			Priority:   "normal",
			Confidence: 1,
			CreatedAt:  now,
			UpdatedAt:  now,
		},
	})
	packetBytes, err := Render(ctx, st, Options{
		Prompt:       "the hook cancelled my request and sent context twice",
		CWD:          "/home/ellentane/Projects/petrokamenvrp",
		BudgetTokens: 600,
		HardLimit:    1200,
		Now:          now,
	})
	if err != nil {
		t.Fatal(err)
	}
	var packet Packet
	if err := json.Unmarshal(packetBytes, &packet); err != nil {
		t.Fatal(err)
	}
	if len(packet.Items) != 0 {
		t.Fatalf("expected unrelated prompt to omit inbox fallback, got packet = %s", packetBytes)
	}

	packetBytes, err = Render(ctx, st, Options{
		Prompt:       "fix material demand tab editing",
		CWD:          "/home/ellentane/Projects/petrokamenvrp",
		BudgetTokens: 600,
		HardLimit:    1200,
		Now:          now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(packetBytes, &packet); err != nil {
		t.Fatal(err)
	}
	if len(packet.Items) != 1 {
		t.Fatalf("expected matching inbox TODO, got packet = %s", packetBytes)
	}
	if !contains(packet.Items[0].Relevance, "prompt_title_match") {
		t.Fatalf("expected prompt_title_match relevance: %+v", packet.Items[0])
	}
}

func TestRenderGlobalBacklogPromptIncludesInboxItems(t *testing.T) {
	st, ctx := contextTestStore(t)
	now := time.Now().UTC()
	seedContextItems(t, ctx, st, []store.Item{
		{
			ID:         ids.New("item"),
			Project:    "inbox",
			Kind:       "task",
			Title:      "Backlog item",
			Status:     "open",
			Priority:   "normal",
			Confidence: 1,
			CreatedAt:  now,
			UpdatedAt:  now,
		},
	})
	packetBytes, err := Render(ctx, st, Options{
		Prompt:       "what should i work on",
		CWD:          "/home/ellentane/Projects/petrokamenvrp",
		BudgetTokens: 600,
		HardLimit:    1200,
		Now:          now,
	})
	if err != nil {
		t.Fatal(err)
	}
	var packet Packet
	if err := json.Unmarshal(packetBytes, &packet); err != nil {
		t.Fatal(err)
	}
	if len(packet.Items) != 1 {
		t.Fatalf("expected global backlog item, got packet = %s", packetBytes)
	}
}

func TestHasItems(t *testing.T) {
	if HasItems([]byte(`{"items":[]}`)) {
		t.Fatal("empty packet should not have items")
	}
	if !HasItems([]byte(`{"items":[{"id":"item_1"}]}`)) {
		t.Fatal("packet with items was not detected")
	}
}

func contains(values []string, needle string) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}

func TestRenderBudgetOmission(t *testing.T) {
	st, ctx := contextTestStore(t)
	now := time.Now().UTC()
	seedContextItems(t, ctx, st, []store.Item{
		{
			ID:         ids.New("item"),
			Project:    "qnotesd",
			Kind:       "task",
			Title:      "This item is too large for tiny budgets",
			Status:     "open",
			Priority:   "high",
			Confidence: 0.95,
			CreatedAt:  now,
			UpdatedAt:  now,
		},
	})
	packetBytes, err := Render(ctx, st, Options{Prompt: "current work", CWD: "/home/ellentane/Projects/qnotesd", BudgetTokens: 10, HardLimit: 10, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	var packet Packet
	if err := json.Unmarshal(packetBytes, &packet); err != nil {
		t.Fatal(err)
	}
	if len(packet.Items) != 0 || packet.Omitted.Count == 0 {
		t.Fatalf("expected budget omission: %+v", packet)
	}
}
