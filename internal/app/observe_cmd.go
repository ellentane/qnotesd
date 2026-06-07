package app

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/observe"
	"github.com/ellentane/qnotesd/internal/store"
)

func runObserve(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("observe", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	configPath := fs.String("config", "", "config path")
	jsonMode := fs.Bool("json", false, "read JSON request from stdin")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printObserveHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "qnotesd observe: %v\n", err)
		return 2
	}
	if !*jsonMode || len(fs.Args()) != 0 {
		fmt.Fprintln(stderr, "qnotesd observe: requires --json")
		return 2
	}
	var req observe.Request
	dec := json.NewDecoder(io.LimitReader(os.Stdin, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeObserveResponse(stdout, observe.Response{Accepted: false, Reason: "Malformed observe request."})
		return 1
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		writeObserveResponse(stdout, observe.Response{Accepted: false, Reason: "Config load failed."})
		return 1
	}
	st, err := store.Open(ctx, store.DBConfig{Path: cfg.Database.ExpandedPath})
	if err != nil {
		writeObserveResponse(stdout, observe.Response{Accepted: false, Reason: "Database open failed."})
		return 1
	}
	defer st.Close()
	resp, err := observe.Recorder{Store: st}.Record(ctx, req)
	if err != nil {
		writeObserveResponse(stdout, observe.Response{Accepted: false, Reason: err.Error()})
		return 1
	}
	writeObserveResponse(stdout, resp)
	return 0
}

func writeObserveResponse(stdout io.Writer, resp observe.Response) {
	data, err := json.Marshal(resp)
	if err != nil {
		data = []byte(`{"accepted":false,"reason":"response encoding failed"}`)
	}
	fmt.Fprintln(stdout, string(data))
}

func printObserveHelp(stdout io.Writer) {
	_, _ = io.WriteString(stdout, `usage: qnotesd observe --json [-config path]

Reads one JSON object from stdin and records item-scoped evidence.

Request schema:
{
  "session_id": "optional-codex-session-id",
  "item_id": "item_...",
  "item_revision": 1,
  "kind": "files_changed|tests_run|ci_passed|user_confirmation|analysis_completed|other",
  "subject": "short evidence subject",
  "result": "success|failed|other",
  "payload": {}
}

For code tasks, final done needs observed work evidence and observed validation evidence.
One observation can satisfy both if payload includes changed_files plus checks/commands/ci_run.

Example:
printf '%s\n' '{"item_id":"item_...","item_revision":1,"kind":"tests_run","subject":"go test ./...","result":"success","payload":{"command":"go test ./..."}}' | qnotesd observe --json

Response:
{"accepted":true,"observation_id":"obs_...","reason":"Evidence observation recorded."}
`)
}
