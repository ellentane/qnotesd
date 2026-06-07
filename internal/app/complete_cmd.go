package app

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/ellentane/qnotesd/internal/complete"
	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/store"
)

func runComplete(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("complete", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	configPath := fs.String("config", "", "config path")
	jsonMode := fs.Bool("json", false, "read JSON request from stdin")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printCompleteHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "qnotesd complete: %v\n", err)
		return 2
	}
	if !*jsonMode || len(fs.Args()) != 0 {
		fmt.Fprintln(stderr, "qnotesd complete: requires --json")
		return 2
	}
	var req complete.Request
	dec := json.NewDecoder(io.LimitReader(os.Stdin, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeCompletionResponse(stdout, complete.Response{Accepted: false, Reason: "Malformed completion request."})
		return 1
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		writeCompletionResponse(stdout, complete.Response{Accepted: false, Reason: "Config load failed."})
		return 1
	}
	st, err := store.Open(ctx, store.DBConfig{Path: cfg.Database.ExpandedPath})
	if err != nil {
		writeCompletionResponse(stdout, complete.Response{Accepted: false, Reason: "Database open failed."})
		return 1
	}
	defer st.Close()
	resp, err := complete.Broker{
		Store:      st,
		Capture:    cfg.Capture,
		Completion: &cfg.Completion,
	}.Process(ctx, req)
	if err != nil {
		writeCompletionResponse(stdout, complete.Response{Accepted: false, Reason: err.Error()})
		return 1
	}
	writeCompletionResponse(stdout, resp)
	return 0
}

func writeCompletionResponse(stdout io.Writer, resp complete.Response) {
	data, err := json.Marshal(resp)
	if err != nil {
		data = []byte(`{"accepted":false,"new_status":"","reason":"response encoding failed","requires_user_confirmation":false}`)
	}
	fmt.Fprintln(stdout, string(data))
}

func printCompleteHelp(stdout io.Writer) {
	_, _ = io.WriteString(stdout, `usage: qnotesd complete --json [-config path]

Reads one JSON object from stdin and requests an item status transition.
For final done, first record evidence with qnotesd observe --json and pass observation_id values here.
Accepted disposition=done removes the linked Quickshell TODO entry from the widget; proposed_done leaves it visible.
For code tasks, complete.changed_files only declares scope; it is not recorded evidence unless the same paths/checks were recorded with observe.

Request schema:
{
  "item_id": "item_...",
  "expected_revision": 1,
  "session_id": "optional-codex-session-id",
  "disposition": "done|proposed_done|dismissed|reopened|disputed",
  "evidence": [
    {"observation_id": "obs_..."}
  ],
  "summary": "what changed",
  "changed_files": ["path/from/workspace"],
  "idempotency_key": "stable-unique-key-for-this-completion"
}

Example:
printf '%s\n' '{"item_id":"item_...","expected_revision":1,"disposition":"done","evidence":[{"observation_id":"obs_..."}],"summary":"Implemented and validated the task.","changed_files":["internal/example.go"],"idempotency_key":"codex-session:item_...:done"}' | qnotesd complete --json

Combined code-task evidence example:
printf '%s\n' '{"item_id":"item_...","item_revision":1,"kind":"files_changed","subject":"implemented fix and checks passed","result":"success","payload":{"changed_files":["internal/example.go"],"checks":["go test ./..."],"ci_run":"optional-url"}}' | qnotesd observe --json

Response:
{"accepted":true,"new_status":"done","reason":"Completion request accepted.","requires_user_confirmation":false}
`)
}
