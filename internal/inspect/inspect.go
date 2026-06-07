package inspect

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/hooks"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
	"github.com/ellentane/qnotesd/internal/todowidget"
)

func Run(ctx context.Context, out io.Writer, configPath string, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("inspect requires a subcommand: raw, items, todo, jobs, quarantines, hooks")
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	if args[0] == "hooks" {
		return inspectHooks(out)
	}
	st, err := store.Open(ctx, store.DBConfig{Path: cfg.Database.ExpandedPath, ReadOnly: true})
	if err != nil {
		return err
	}
	defer st.Close()

	switch args[0] {
	case "raw":
		return raw(ctx, out, st, args[1:])
	case "items":
		return items(ctx, out, st, args[1:])
	case "todo":
		return todo(ctx, out, st, cfg, args[1:])
	case "jobs":
		counts, err := st.Counts(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "queued=%d running=%d failed=%d quarantined=%d\n",
			counts.QueuedJobs, counts.RunningJobs, counts.FailedJobs, counts.QuarantinedJobs)
		return nil
	case "quarantines":
		return quarantines(ctx, out, st, args[1:])
	default:
		return fmt.Errorf("unknown inspect subcommand %q", args[0])
	}
}

func todo(ctx context.Context, out io.Writer, st *store.Store, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("inspect todo", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("limit", 20, "limit")
	history := fs.Bool("history", false, "include deleted TODO links")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *limit <= 0 || *limit > 200 {
		*limit = 20
	}
	fmt.Fprintf(out, "TODO widget path=%s\n", cfg.Capture.ExpandedTodoPath)
	live := readLiveTodoState(cfg.Capture.ExpandedTodoPath)
	where := "source_path = ? AND deleted_at IS NULL"
	if *history {
		where = "source_path = ?"
	}
	rows, err := st.DB().QueryContext(ctx, `SELECT todo_id, item_id, last_done, deleted_at
		FROM todo_entries WHERE `+where+`
		ORDER BY updated_at DESC LIMIT ?`, cfg.Capture.ExpandedTodoPath, *limit)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var todoID, itemID string
		var lastDone int
		var deletedAt any
		if err := rows.Scan(&todoID, &itemID, &lastDone, &deletedAt); err != nil {
			return err
		}
		state := "linked"
		if deletedAt != nil {
			state = "deleted"
		}
		widgetState := live.describe(todoID, itemID)
		fmt.Fprintf(out, "%s item=%s done=%t state=%s widget=%s\n", todoID, itemID, lastDone == 1, state, widgetState)
	}
	return rows.Err()
}

type liveTodoState struct {
	known  bool
	byTodo map[string]bool
	byItem map[string]bool
}

func readLiveTodoState(path string) liveTodoState {
	data, err := os.ReadFile(path)
	if err != nil {
		return liveTodoState{}
	}
	doc, err := todowidget.Parse(data)
	if err != nil {
		return liveTodoState{}
	}
	state := liveTodoState{
		known:  true,
		byTodo: map[string]bool{},
		byItem: map[string]bool{},
	}
	for i := range doc.Entries {
		entry := doc.Entries[i]
		if entry.Metadata == nil {
			continue
		}
		state.byTodo[entry.Metadata.TodoID] = entry.Done
		state.byItem[entry.Metadata.ItemID] = entry.Done
	}
	return state
}

func (s liveTodoState) describe(todoID, itemID string) string {
	if !s.known {
		return "unknown"
	}
	if done, ok := s.byTodo[todoID]; ok {
		return fmt.Sprintf("present done=%t", done)
	}
	if done, ok := s.byItem[itemID]; ok {
		return fmt.Sprintf("present done=%t", done)
	}
	return "missing"
}

func raw(ctx context.Context, out io.Writer, st *store.Store, args []string) error {
	fs := flag.NewFlagSet("inspect raw", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("limit", 20, "limit")
	showRaw := fs.Bool("show-raw", false, "show raw content")
	if err := fs.Parse(args); err != nil {
		return err
	}
	events, err := st.ListRawEvents(ctx, *limit, *showRaw)
	if err != nil {
		return err
	}
	for _, ev := range events {
		content := strings.ReplaceAll(ev.Content, "\n", "\\n")
		if len(content) > 160 {
			content = content[:160] + "..."
		}
		fmt.Fprintf(out, "%s %s %s %s %q\n", ev.ID, ev.CreatedAt.Format("2006-01-02T15:04:05Z07:00"), ev.IngestStatus, ev.ContentHash, content)
	}
	return nil
}

func items(ctx context.Context, out io.Writer, st *store.Store, args []string) error {
	fs := flag.NewFlagSet("inspect items", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("limit", 20, "limit")
	project := fs.String("project", "", "project")
	status := fs.String("status", "", "status")
	if err := fs.Parse(args); err != nil {
		return err
	}
	items, err := st.ListItems(ctx, *project, *status, *limit)
	if err != nil {
		return err
	}
	for _, item := range items {
		due := "-"
		if item.DueAt != nil {
			due = timeutil.FormatUTC(*item.DueAt)
		}
		fmt.Fprintf(out, "%s rev=%d project=%s kind=%s status=%s priority=%s due=%s confidence=%.2f title=%q\n",
			item.ID, item.Revision, item.Project, item.Kind, item.Status, item.Priority, due, item.Confidence, trimOneLine(item.Title, 120))
	}
	return nil
}

func quarantines(ctx context.Context, out io.Writer, st *store.Store, args []string) error {
	fs := flag.NewFlagSet("inspect quarantines", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("limit", 20, "limit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	quarantines, err := st.ListClassificationQuarantines(ctx, *limit)
	if err != nil {
		return err
	}
	for _, q := range quarantines {
		fmt.Fprintf(out, "%s job=%s raw=%s at=%s reason=%q\n",
			q.ID, q.JobID, q.RawEventID, timeutil.FormatUTC(q.CreatedAt), trimOneLine(q.Reason, 160))
	}
	return nil
}

func inspectHooks(out io.Writer) error {
	status := hooks.PromptHookStatus("")
	if status.Error != nil {
		return status.Error
	}
	if status.Installed {
		fmt.Fprintf(out, "codex_prompt_hook=installed count=%d path=%s\n", status.Count, status.Path)
	} else if status.Exists {
		fmt.Fprintf(out, "codex_prompt_hook=missing path=%s\n", status.Path)
	} else {
		fmt.Fprintf(out, "codex_hooks_file=missing path=%s\n", status.Path)
	}
	agentsStatus := hooks.AgentGuidanceStatus("")
	if agentsStatus.Error != nil {
		return agentsStatus.Error
	}
	if agentsStatus.Installed {
		fmt.Fprintf(out, "codex_agents_guidance=installed count=%d path=%s\n", agentsStatus.Count, agentsStatus.Path)
	} else if agentsStatus.Exists {
		fmt.Fprintf(out, "codex_agents_guidance=missing path=%s\n", agentsStatus.Path)
	} else {
		fmt.Fprintf(out, "codex_agents_file=missing path=%s\n", agentsStatus.Path)
	}
	return nil
}

func trimOneLine(value string, limit int) string {
	value = strings.ReplaceAll(value, "\n", "\\n")
	if len(value) > limit {
		return value[:limit] + "..."
	}
	return value
}
