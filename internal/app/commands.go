package app

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ellentane/qnotesd/internal/classify"
	"github.com/ellentane/qnotesd/internal/complete"
	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/contextpacket"
	"github.com/ellentane/qnotesd/internal/doctor"
	"github.com/ellentane/qnotesd/internal/ingest"
	"github.com/ellentane/qnotesd/internal/inspect"
	"github.com/ellentane/qnotesd/internal/install"
	"github.com/ellentane/qnotesd/internal/notify"
	"github.com/ellentane/qnotesd/internal/observe"
	"github.com/ellentane/qnotesd/internal/store"
)

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "daemon":
		if err := runDaemon(ctx, stderr, args[1:]); err != nil {
			if errors.Is(err, context.Canceled) {
				return 0
			}
			fmt.Fprintf(stderr, "qnotesd daemon: %v\n", err)
			return 1
		}
		return 0
	case "migrate":
		if err := runMigrate(ctx, stdout, args[1:]); err != nil {
			fmt.Fprintf(stderr, "qnotesd migrate: %v\n", err)
			return 1
		}
		return 0
	case "doctor":
		configPath, rest, err := parseGlobal(args[1:])
		if err != nil || len(rest) != 0 {
			fmt.Fprintln(stderr, "qnotesd doctor: invalid arguments")
			return 2
		}
		result := doctor.Run(ctx, stdout, configPath)
		if result.Errors > 0 {
			return 1
		}
		return 0
	case "inspect":
		configPath, rest, err := parseGlobal(args[1:])
		if err != nil {
			fmt.Fprintf(stderr, "qnotesd inspect: %v\n", err)
			return 2
		}
		if err := inspect.Run(ctx, stdout, configPath, rest); err != nil {
			fmt.Fprintf(stderr, "qnotesd inspect: %v\n", err)
			return 1
		}
		return 0
	case "hook":
		return runHook(ctx, stdout, args[1:])
	case "complete":
		return runComplete(ctx, stdout, stderr, args[1:])
	case "observe":
		return runObserve(ctx, stdout, stderr, args[1:])
	case "install":
		return runInstall(ctx, stdout, stderr, args[1:])
	case "uninstall":
		return runUninstall(stdout, stderr, args[1:])
	default:
		usage(stderr)
		return 2
	}
}

func runMigrate(ctx context.Context, stdout io.Writer, args []string) error {
	configPath, rest, err := parseGlobal(args)
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return fmt.Errorf("unexpected arguments: %v", rest)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, store.DBConfig{Path: cfg.Database.ExpandedPath})
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	version, err := st.CurrentSchemaVersion(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "migrated %s to version %d\n", st.Path(), version)
	return nil
}

func runDaemon(ctx context.Context, stderr io.Writer, args []string) error {
	configPath, rest, err := parseGlobal(args)
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return fmt.Errorf("unexpected arguments: %v", rest)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, store.DBConfig{Path: cfg.Database.ExpandedPath})
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger := log.New(stderr, "", log.LstdFlags|log.LUTC)
	logger.Printf("component=daemon event=start capture_path=%q db_path=%q", cfg.Capture.ExpandedTodoPath, cfg.Database.ExpandedPath)
	startClassifier(ctx, logger, st, cfg)
	startNotifications(ctx, logger, st, cfg)
	return ingest.Watcher{Store: st, Config: cfg.Capture, Logger: logger}.Run(ctx)
}

func startClassifier(ctx context.Context, logger *log.Logger, st *store.Store, cfg config.Config) {
	secrets, err := config.LoadSecrets(cfg.EnvPath)
	if err != nil {
		if !os.IsNotExist(err) {
			logger.Printf("component=classify event=env_load_failed severity=warn error=%q", err)
		}
		return
	}
	if secrets.OpenRouterAPIKey == "" {
		return
	}
	worker := classify.Worker{
		Store:   st,
		Logger:  logger,
		Timeout: cfg.Classifier.TimeoutDuration,
		Client: classify.OpenRouterClient{
			APIKey: secrets.OpenRouterAPIKey,
			Model:  cfg.Classifier.Model,
		},
	}
	go func() {
		if err := worker.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Printf("component=classify event=worker_stopped severity=warn error=%q", err)
		}
	}()
}

func startNotifications(ctx context.Context, logger *log.Logger, st *store.Store, cfg config.Config) {
	if !cfg.Notifications.Enabled {
		return
	}
	scheduler := notify.Scheduler{
		Store:        st,
		Logger:       logger,
		PollInterval: cfg.Notifications.PollIntervalDuration,
	}
	go func() {
		if err := scheduler.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Printf("component=notify event=scheduler_stopped severity=warn error=%q", err)
		}
	}()
}

func runHook(ctx context.Context, stdout io.Writer, args []string) int {
	if len(args) == 0 || args[0] != "prompt" {
		return 2
	}
	configPath, rest, err := parseGlobal(args[1:])
	if err != nil || len(rest) != 0 {
		return 0
	}
	hookCtx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	prompt, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if err != nil {
		return 0
	}
	cwd, err := os.Getwd()
	if err != nil {
		return 0
	}
	promptText, hookCWD := parsePromptHookInput(prompt)
	if hookCWD != "" {
		cwd = hookCWD
	}
	if suppressPromptHookContext(promptText) {
		return 0
	}
	cfg, err := config.Load(configPath)
	if err != nil || !cfg.Codex.EnablePromptHook {
		return 0
	}
	st, err := store.Open(hookCtx, store.DBConfig{Path: cfg.Database.ExpandedPath, ReadOnly: true, BusyTimeout: 50 * time.Millisecond})
	if err != nil {
		return 0
	}
	defer st.Close()
	packet, err := contextpacket.Render(hookCtx, st, contextpacket.Options{
		Prompt:       promptText,
		CWD:          cwd,
		BudgetTokens: cfg.Codex.ContextTokenBudget,
		HardLimit:    cfg.Codex.ContextHardLimit,
	})
	if err != nil || len(packet) == 0 {
		return 0
	}
	if !contextpacket.HasItems(packet) {
		return 0
	}
	_, _ = stdout.Write(contextpacket.Wrap(packet))
	return 0
}

func parsePromptHookInput(input []byte) (prompt, cwd string) {
	prompt = string(input)
	var payload struct {
		Prompt string `json:"prompt"`
		CWD    string `json:"cwd"`
	}
	if err := json.Unmarshal(input, &payload); err == nil {
		if payload.Prompt != "" {
			prompt = payload.Prompt
		}
		if payload.CWD != "" {
			cwd = payload.CWD
		}
	}
	return prompt, cwd
}

func suppressPromptHookContext(prompt string) bool {
	prompt = strings.ToLower(prompt)
	for _, marker := range []string{
		`"rollout_summary"`,
		`"raw_memory"`,
		"qnotes_context_v1_json_begin",
		"hook output:::",
		"codebase memory",
		"mcp",
	} {
		if strings.Contains(prompt, marker) {
			return true
		}
	}
	return false
}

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

func runInstall(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	configPath := fs.String("config", "", "config path")
	binaryPath := fs.String("binary", "", "qnotesd binary path")
	all := fs.Bool("all", false, "install Codex hooks and systemd user unit")
	codexHooks := fs.Bool("codex-hooks", false, "install Codex hooks")
	systemdUser := fs.Bool("systemd-user", false, "install systemd user unit")
	enable := fs.Bool("enable", false, "enable systemd user unit")
	start := fs.Bool("start", false, "start systemd user unit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printInstallHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "qnotesd install: %v\n", err)
		return 2
	}
	if len(fs.Args()) != 0 {
		fmt.Fprintf(stderr, "qnotesd install: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if *all {
		*codexHooks = true
		*systemdUser = true
	}
	if *enable || *start {
		*systemdUser = true
	}
	result, err := install.Run(ctx, install.Options{
		ConfigPath:  *configPath,
		BinaryPath:  *binaryPath,
		CodexHooks:  *codexHooks,
		SystemdUser: *systemdUser,
		Enable:      *enable,
		Start:       *start,
	})
	for _, line := range result.Lines {
		fmt.Fprintln(stdout, line)
	}
	if err != nil {
		fmt.Fprintf(stderr, "qnotesd install: %v\n", err)
		return 1
	}
	return 0
}

func runUninstall(stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	all := fs.Bool("all", false, "remove Codex hooks and systemd user unit")
	codexHooks := fs.Bool("codex-hooks", false, "remove Codex hooks")
	systemdUser := fs.Bool("systemd-user", false, "remove systemd user unit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printUninstallHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "qnotesd uninstall: %v\n", err)
		return 2
	}
	if len(fs.Args()) != 0 {
		fmt.Fprintf(stderr, "qnotesd uninstall: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if *all {
		*codexHooks = true
		*systemdUser = true
	}
	result, err := install.Uninstall(install.Options{
		CodexHooks:  *codexHooks,
		SystemdUser: *systemdUser,
	})
	for _, line := range result.Lines {
		fmt.Fprintln(stdout, line)
	}
	if err != nil {
		fmt.Fprintf(stderr, "qnotesd uninstall: %v\n", err)
		return 1
	}
	return 0
}

func parseGlobal(args []string) (string, []string, error) {
	var configPath string
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-config" || arg == "--config":
			if i+1 >= len(args) {
				return "", nil, fmt.Errorf("%s requires a value", arg)
			}
			if configPath != "" {
				return "", nil, fmt.Errorf("config specified multiple times")
			}
			configPath = args[i+1]
			i++
		case strings.HasPrefix(arg, "-config="):
			if configPath != "" {
				return "", nil, fmt.Errorf("config specified multiple times")
			}
			configPath = strings.TrimPrefix(arg, "-config=")
		case strings.HasPrefix(arg, "--config="):
			if configPath != "" {
				return "", nil, fmt.Errorf("config specified multiple times")
			}
			configPath = strings.TrimPrefix(arg, "--config=")
		default:
			rest = append(rest, arg)
		}
	}
	return configPath, rest, nil
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: qnotesd <daemon|migrate|doctor|inspect|hook|complete|observe|install|uninstall> [-config path]")
}

func printInstallHelp(stdout io.Writer) {
	_, _ = io.WriteString(stdout, `usage: qnotesd install [options]

Creates missing qnotesd config/env files, applies database migrations, and optionally installs Codex and systemd integration.

Options:
  -config path       config path, default ~/.config/qnotesd/config.toml
  -binary path       qnotesd binary path, default current executable
  -all               install Codex hooks and systemd user unit
  -codex-hooks       install managed ~/.codex/hooks.json entry and managed ~/.codex/AGENTS.md guidance
  -systemd-user      install managed ~/.config/systemd/user/qnotesd.service
  -enable            enable the systemd user service; implies -systemd-user
  -start             start the systemd user service; implies -systemd-user

Typical install:
  qnotesd install --all --enable --start
`)
}

func printUninstallHelp(stdout io.Writer) {
	_, _ = io.WriteString(stdout, `usage: qnotesd uninstall [options]

Removes only qnotesd-managed integration files. Config and SQLite data are left in place.

Options:
  -all               remove Codex hooks and systemd user unit
  -codex-hooks       remove managed qnotesd hook entries and managed qnotesd AGENTS.md guidance
  -systemd-user      stop, disable, and remove the managed qnotesd systemd user unit

Typical uninstall:
  qnotesd uninstall --all
`)
}
