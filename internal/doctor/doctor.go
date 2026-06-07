package doctor

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/contextpacket"
	"github.com/ellentane/qnotesd/internal/hooks"
	"github.com/ellentane/qnotesd/internal/install"
	"github.com/ellentane/qnotesd/internal/store"
)

type Result struct {
	Errors int
}

func Run(ctx context.Context, out io.Writer, configPath string) Result {
	var result Result
	report := func(level, msg string, args ...any) {
		if level == "ERROR" {
			result.Errors++
		}
		fmt.Fprintf(out, "%s %s\n", level, fmt.Sprintf(msg, args...))
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		report("ERROR", "config: %v", err)
		return result
	}
	report("OK", "config loaded: %s", cfg.ConfigPath)
	report("OK", "config TODO path: %s", cfg.Capture.ExpandedTodoPath)
	report("OK", "config database path: %s", cfg.Database.ExpandedPath)
	report("OK", "config classifier model: %s", cfg.Classifier.Model)
	report("WARN", "raw captured widget content is retained locally indefinitely; at-rest encryption is not enabled in v1")

	activePath := cfg.Capture.ExpandedTodoPath
	activeLabel := "TODO widget file"
	if _, err := os.Stat(activePath); err == nil {
		report("OK", "%s exists: %s", activeLabel, activePath)
		if writable(activePath) {
			report("OK", "%s writable", activeLabel)
		} else {
			report("ERROR", "%s is not writable: %s", activeLabel, activePath)
		}
	} else if os.IsNotExist(err) {
		parent := filepath.Dir(activePath)
		if _, parentErr := os.Stat(parent); parentErr == nil {
			report("WARN", "%s is missing but parent exists: %s", activeLabel, activePath)
			if writable(parent) {
				report("OK", "%s parent writable", activeLabel)
			} else {
				report("ERROR", "%s parent is not writable: %s", activeLabel, parent)
			}
		} else {
			report("ERROR", "%s parent missing: %s", activeLabel, parent)
		}
	} else {
		report("ERROR", "%s stat failed: %v", activeLabel, err)
	}

	checkEnv(report, cfg.EnvPath)

	st, err := store.Open(ctx, store.DBConfig{Path: cfg.Database.ExpandedPath})
	if err != nil {
		report("ERROR", "database open failed: %v", err)
		return result
	}
	defer st.Close()
	report("OK", "database opened: %s", st.Path())

	if version, err := st.CurrentSchemaVersion(ctx); err != nil {
		report("WARN", "schema version unavailable; run qnotesd migrate: %v", err)
	} else {
		report("OK", "schema version: %d", version)
	}
	if fk, err := st.PragmaString(ctx, "foreign_keys"); err == nil && fk == "1" {
		report("OK", "sqlite foreign_keys enabled")
	} else if err != nil {
		report("WARN", "sqlite foreign_keys check failed: %v", err)
	} else {
		report("ERROR", "sqlite foreign_keys disabled")
	}
	if wal, err := st.PragmaString(ctx, "journal_mode"); err == nil {
		report("OK", "sqlite journal_mode: %s", wal)
	} else {
		report("WARN", "sqlite journal_mode check failed: %v", err)
	}
	if counts, err := st.Counts(ctx); err == nil {
		report("OK", "raw_events=%d queued_jobs=%d running_jobs=%d failed_jobs=%d quarantined_jobs=%d active_todo_entries=%d",
			counts.RawEvents, counts.QueuedJobs, counts.RunningJobs, counts.FailedJobs,
			counts.QuarantinedJobs, counts.ActiveTodoEntries)
	} else {
		report("WARN", "diagnostic counts unavailable; database may need migration: %v", err)
	}
	checkHooks(report)
	checkSystemd(report)
	checkProcess(report)
	checkPromptHookSmoke(ctx, report, st, cfg)
	return result
}

func checkEnv(report func(string, string, ...any), path string) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			report("WARN", "env file missing: %s", path)
			report("WARN", "OPENROUTER_API_KEY missing; ingestion still works and classifier jobs remain queued")
			return
		}
		report("ERROR", "env file stat failed: %v", err)
		return
	}
	if info.Mode().Perm()&0o077 != 0 {
		report("WARN", "env file should be mode 0600: %s", path)
	} else {
		report("OK", "env file permissions are private")
	}
	secrets, err := config.LoadSecrets(path)
	if err != nil {
		report("ERROR", "env file parse failed: %v", err)
		return
	}
	if secrets.OpenRouterAPIKey == "" {
		report("WARN", "OPENROUTER_API_KEY missing; ingestion still works and classifier jobs remain queued")
	} else {
		report("OK", "OPENROUTER_API_KEY present")
	}
	for _, key := range []string{"OPENROUTER_MODEL", "QNOTESD_TODO_PATH", "QNOTESD_DB_PATH"} {
		if strings.TrimSpace(secrets.Values[key]) == "" {
			report("OK", "%s not set in env file", key)
		} else {
			report("OK", "%s set in env file", key)
		}
	}
}

func writable(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if info.IsDir() {
		tmp, err := os.CreateTemp(path, ".qnotesd-write-test-*")
		if err != nil {
			return false
		}
		name := tmp.Name()
		_ = tmp.Close()
		_ = os.Remove(name)
		return true
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return false
	}
	_ = file.Close()
	return true
}

func checkHooks(report func(string, string, ...any)) {
	status := hooks.PromptHookStatus("")
	if status.Error != nil {
		report("WARN", "Codex hooks check failed: %v", status.Error)
		return
	}
	if status.Installed {
		report("OK", "Codex prompt hook installed: %s", status.Path)
	} else if status.Exists {
		report("WARN", "Codex prompt hook not installed in: %s", status.Path)
	} else {
		report("WARN", "Codex hooks file missing: %s", status.Path)
	}
	agentsStatus := hooks.AgentGuidanceStatus("")
	if agentsStatus.Error != nil {
		report("WARN", "Codex AGENTS guidance check failed: %v", agentsStatus.Error)
		return
	}
	if agentsStatus.Installed {
		report("OK", "Codex AGENTS guidance installed: %s", agentsStatus.Path)
	} else if agentsStatus.Exists {
		report("WARN", "Codex AGENTS guidance not installed in: %s", agentsStatus.Path)
	} else {
		report("WARN", "Codex AGENTS file missing: %s", agentsStatus.Path)
	}
}

func checkSystemd(report func(string, string, ...any)) {
	unitPath := install.UnitPath()
	managed, err := install.ManagedSystemdUnit(unitPath)
	if err != nil {
		if os.IsNotExist(err) {
			report("WARN", "systemd user unit missing: %s", unitPath)
			return
		}
		report("WARN", "systemd user unit check failed: %v", err)
		return
	}
	if managed {
		report("OK", "systemd user unit is qnotesd-managed: %s", unitPath)
	} else {
		report("WARN", "systemd user unit exists but is not qnotesd-managed: %s", unitPath)
	}
	if active, err := systemctl("is-active", "qnotesd.service"); err == nil {
		report("OK", "systemd user service active state: %s", active)
	} else {
		report("WARN", "systemd user service active state unavailable: %v", err)
	}
	if enabled, err := systemctl("is-enabled", "qnotesd.service"); err == nil {
		report("OK", "systemd user service enabled state: %s", enabled)
	} else {
		report("WARN", "systemd user service enabled state unavailable: %v", err)
	}
}

func checkProcess(report func(string, string, ...any)) {
	if _, err := exec.LookPath("pgrep"); err != nil {
		report("WARN", "pgrep unavailable; process status not checked")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pgrep", "-f", "qnotesd daemon").Output()
	if err != nil {
		report("WARN", "qnotesd daemon process not detected")
		return
	}
	pids := strings.Fields(string(out))
	report("OK", "qnotesd daemon process detected: %s", strings.Join(pids, ","))
}

func checkPromptHookSmoke(ctx context.Context, report func(string, string, ...any), st *store.Store, cfg config.Config) {
	if !cfg.Codex.EnablePromptHook {
		report("WARN", "Codex prompt hook disabled by config")
		return
	}
	smokeCtx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := contextpacket.Render(smokeCtx, st, contextpacket.Options{
		Prompt:       "qnotesd doctor smoke",
		CWD:          filepath.Dir(cfg.Capture.ExpandedTodoPath),
		BudgetTokens: cfg.Codex.ContextTokenBudget,
		HardLimit:    cfg.Codex.ContextHardLimit,
	})
	if err != nil {
		report("WARN", "prompt hook render smoke failed: %v", err)
		return
	}
	report("OK", "prompt hook render smoke latency: %s", time.Since(start).Round(time.Millisecond))
}

func systemctl(args ...string) (string, error) {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer cancel()
	cmdArgs := append([]string{"--user"}, args...)
	out, err := exec.CommandContext(ctx, "systemctl", cmdArgs...).CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)), err
	}
	return strings.TrimSpace(string(out)), nil
}
