package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
	"github.com/ellentane/qnotesd/internal/todowidget"
)

func TestRunInvalidArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run(context.Background(), nil, &stdout, &stderr); code != 2 {
		t.Fatalf("empty args code = %d", code)
	}
	if !strings.Contains(stderr.String(), "usage: qnotesd") {
		t.Fatalf("usage missing from stderr: %q", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"complete"}, &stdout, &stderr); code != 2 {
		t.Fatalf("complete without --json code = %d", code)
	}
	if !strings.Contains(stderr.String(), "requires --json") {
		t.Fatalf("json requirement missing: %q", stderr.String())
	}
}

func TestRunMigrateAndInspectItems(t *testing.T) {
	ctx := context.Background()
	cfgPath, dbPath := writeTestConfig(t)
	var stdout, stderr bytes.Buffer
	if code := Run(ctx, []string{"migrate", "-config", cfgPath}, &stdout, &stderr); code != 0 {
		t.Fatalf("migrate code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "version 3") {
		t.Fatalf("migrate output = %q", stdout.String())
	}
	itemID := seedAppItem(t, ctx, dbPath)
	stdout.Reset()
	stderr.Reset()
	if code := Run(ctx, []string{"inspect", "-config", cfgPath, "items", "-status", "open"}, &stdout, &stderr); code != 0 {
		t.Fatalf("inspect code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), itemID) || !strings.Contains(stdout.String(), "status=open") {
		t.Fatalf("inspect output = %q", stdout.String())
	}
}

func TestRunObserveAndCompleteJSON(t *testing.T) {
	ctx := context.Background()
	cfgPath, dbPath := writeTestConfig(t)
	var stdout, stderr bytes.Buffer
	if code := Run(ctx, []string{"migrate", "-config", cfgPath}, &stdout, &stderr); code != 0 {
		t.Fatalf("migrate code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	itemID := seedAppItem(t, ctx, dbPath)

	stdout.Reset()
	stderr.Reset()
	observeReq := `{"item_id":"` + itemID + `","item_revision":1,"kind":"user_confirmation","subject":"confirmed","result":"success","payload":{}}`
	if code := runWithStdin(t, observeReq, func() int {
		return Run(ctx, []string{"observe", "--json", "-config", cfgPath}, &stdout, &stderr)
	}); code != 0 {
		t.Fatalf("observe code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var observeResp struct {
		Accepted      bool   `json:"accepted"`
		ObservationID string `json:"observation_id"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &observeResp); err != nil {
		t.Fatal(err)
	}
	if !observeResp.Accepted || observeResp.ObservationID == "" {
		t.Fatalf("observe response = %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	completeReq := `{"item_id":"` + itemID + `","expected_revision":1,"disposition":"done","evidence":[{"observation_id":"` + observeResp.ObservationID + `"}],"idempotency_key":"app-run-complete"}`
	if code := runWithStdin(t, completeReq, func() int {
		return Run(ctx, []string{"complete", "--json", "-config", cfgPath}, &stdout, &stderr)
	}); code != 0 {
		t.Fatalf("complete code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var completeResp struct {
		Accepted  bool   `json:"accepted"`
		NewStatus string `json:"new_status"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &completeResp); err != nil {
		t.Fatal(err)
	}
	if !completeResp.Accepted || completeResp.NewStatus != "done" {
		t.Fatalf("complete response = %q", stdout.String())
	}
}

func writeTestConfig(t *testing.T) (cfgPath, dbPath string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	todoPath := filepath.Join(home, "todo.json")
	dbPath = filepath.Join(home, "qnotesd.sqlite")
	cfgPath = filepath.Join(home, "config.toml")
	cfg := `[capture]
todo_path = "` + slashPath(todoPath) + `"
debounce_ms = 500
allow_non_default_path = true

[database]
path = "` + slashPath(dbPath) + `"

[classifier]
provider = "openrouter"
model = "openrouter/free"
structured_outputs = true
timeout = "90s"

[codex]
enable_prompt_hook = false
context_token_budget = 600
context_hard_limit = 1200

[completion]
require_evidence = true
high_risk_requires_user_confirmation = false

[notifications]
enabled = false
poll_interval = "15m"
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(todoPath, []byte("[]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return cfgPath, dbPath
}

func slashPath(path string) string {
	return strings.ReplaceAll(path, `\`, `/`)
}

func seedAppItem(t *testing.T, ctx context.Context, dbPath string) string {
	t.Helper()
	st, err := store.Open(ctx, store.DBConfig{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rawID := ids.New("raw")
	itemID := ids.New("item")
	err = st.WithTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertRawEvent(ctx, store.RawEvent{
			ID:              rawID,
			CreatedAt:       timeutil.NowUTC(),
			CaptureWindowID: ids.New("win"),
			Source:          "quickshell",
			SourcePath:      "/tmp/app-run-test",
			ContentHash:     todowidget.SHA256Hex("task"),
			Content:         "task",
			RedactedContent: "task",
			IngestStatus:    "classified",
		}); err != nil {
			return err
		}
		return tx.InsertItemsFromClassification(ctx, rawID, []store.Item{{
			ID:         itemID,
			Kind:       "task",
			Title:      "App command test task",
			Status:     "open",
			Priority:   "normal",
			Confidence: 0.95,
			TagsJSON:   "[]",
		}})
	})
	if err != nil {
		t.Fatal(err)
	}
	return itemID
}

func runWithStdin(t *testing.T, input string, fn func() int) int {
	t.Helper()
	old := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString(input); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old })
	code := fn()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	os.Stdin = old
	return code
}
