package install

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/hooks"
	"github.com/ellentane/qnotesd/internal/store"
)

const (
	unitName       = "qnotesd.service"
	unitMarker     = "# Managed by qnotesd v1"
	envPlaceholder = `OPENROUTER_API_KEY=
OPENROUTER_MODEL=openrouter/free
QNOTESD_TODO_PATH=$HOME/.local/state/quickshell/user/todo.json
QNOTESD_DB_PATH=$HOME/.local/share/qnotesd/qnotesd.sqlite
`
)

type Options struct {
	ConfigPath  string
	BinaryPath  string
	CodexHooks  bool
	SystemdUser bool
	Enable      bool
	Start       bool
}

type Result struct {
	Lines []string
}

func Run(ctx context.Context, opts Options) (Result, error) {
	cfg, err := config.Load(opts.ConfigPath)
	if err != nil {
		return Result{}, err
	}
	if opts.BinaryPath == "" {
		opts.BinaryPath, err = currentBinary()
		if err != nil {
			return Result{}, err
		}
	}
	var result Result
	add := func(format string, args ...any) {
		result.Lines = append(result.Lines, fmt.Sprintf(format, args...))
	}

	if err := ensureConfigFile(cfg.ConfigPath); err != nil {
		return result, err
	}
	add("config ready: %s", cfg.ConfigPath)
	if err := ensureEnvFile(cfg.EnvPath); err != nil {
		return result, err
	}
	add("env ready: %s", cfg.EnvPath)

	st, err := store.Open(ctx, store.DBConfig{Path: cfg.Database.ExpandedPath})
	if err != nil {
		return result, err
	}
	if err := st.Migrate(ctx); err != nil {
		_ = st.Close()
		return result, err
	}
	_ = st.Close()
	add("database migrated: %s", cfg.Database.ExpandedPath)

	if opts.SystemdUser {
		unitPath := UnitPath()
		if err := InstallSystemdUnit(unitPath, opts.BinaryPath, cfg.ConfigPath); err != nil {
			return result, err
		}
		add("systemd user unit ready: %s", unitPath)
		reloadSystemd(add)
		if opts.Enable {
			if err := runSystemctl(add, "enable", unitName); err != nil {
				return result, err
			}
		}
		if opts.Start {
			if err := runSystemctl(add, "start", unitName); err != nil {
				return result, err
			}
		}
	}
	if opts.CodexHooks {
		if err := hooks.InstallPromptHook("", opts.BinaryPath, cfg.ConfigPath); err != nil {
			return result, err
		}
		add("Codex prompt hook ready: %s", hooks.HooksPath())
		if err := hooks.InstallAgentGuidance(""); err != nil {
			return result, err
		}
		add("Codex AGENTS guidance ready: %s", hooks.AgentsPath())
	}
	return result, nil
}

func Uninstall(opts Options) (Result, error) {
	var result Result
	add := func(format string, args ...any) {
		result.Lines = append(result.Lines, fmt.Sprintf(format, args...))
	}
	if opts.CodexHooks {
		if err := hooks.UninstallPromptHook(""); err != nil {
			return result, err
		}
		add("Codex qnotesd hook entries removed from: %s", hooks.HooksPath())
		if err := hooks.UninstallAgentGuidance(""); err != nil {
			return result, err
		}
		add("Codex qnotesd AGENTS guidance removed from: %s", hooks.AgentsPath())
	}
	if opts.SystemdUser {
		unitPath := UnitPath()
		managed, err := ManagedSystemdUnit(unitPath)
		if err != nil {
			if os.IsNotExist(err) {
				add("systemd user unit absent: %s", unitPath)
			} else {
				return result, err
			}
		} else if !managed {
			add("systemd user unit preserved because it is not qnotesd-managed: %s", unitPath)
		} else {
			if err := runSystemctl(add, "stop", unitName); err != nil {
				return result, err
			}
			if err := runSystemctl(add, "disable", unitName); err != nil {
				return result, err
			}
			if err := os.Remove(unitPath); err != nil && !os.IsNotExist(err) {
				return result, err
			}
			add("systemd user unit removed: %s", unitPath)
			reloadSystemd(add)
		}
	}
	cfg := config.Default()
	add("left config in place: %s", cfg.ConfigPath)
	add("left data in place: %s", cfg.Database.Path)
	return result, nil
}

func UnitPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".config", "systemd", "user", unitName)
	}
	return filepath.Join(home, ".config", "systemd", "user", unitName)
}

func InstallSystemdUnit(path, binaryPath, configPath string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		managed, err := ManagedSystemdUnit(path)
		if err != nil {
			return err
		}
		if !managed {
			return fmt.Errorf("refusing to overwrite non-qnotesd-managed systemd unit %s", path)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.WriteFile(path, []byte(systemdUnit(binaryPath, configPath)), 0o644)
}

func ManagedSystemdUnit(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	return bytes.Contains(data, []byte(unitMarker)), nil
}

func ensureConfigFile(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var buf bytes.Buffer
	cfg := config.Default()
	if err := toml.NewEncoder(&buf).Encode(cfg); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func ensureEnvFile(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(envPlaceholder); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func currentBinary() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Abs(exe)
}

func systemdUnit(binaryPath, configPath string) string {
	execStart := systemdQuote(binaryPath) + " daemon"
	if configPath != "" {
		execStart += " -config " + systemdQuote(configPath)
	}
	return unitMarker + `
[Unit]
Description=qnotesd local TODO memory daemon

[Service]
ExecStart=` + execStart + `
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`
}

func systemdQuote(value string) string {
	if value == "" {
		return `""`
	}
	if strings.IndexFunc(value, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '"' || r == '\\'
	}) < 0 {
		return value
	}
	return `"` + strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), `"`, `\"`) + `"`
}

func reloadSystemd(add func(string, ...any)) {
	_ = runSystemctl(add, "daemon-reload")
}

func runSystemctl(add func(string, ...any), args ...string) error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		add("systemctl unavailable; skipped: systemctl --user %s", strings.Join(args, " "))
		return err
	}
	cmdArgs := append([]string{"--user"}, args...)
	cmd := exec.Command("systemctl", cmdArgs...)
	if out, err := cmd.CombinedOutput(); err != nil {
		output := strings.TrimSpace(string(out))
		add("systemctl --user %s failed: %s", strings.Join(args, " "), output)
		if output == "" {
			output = err.Error()
		}
		return fmt.Errorf("systemctl --user %s failed: %s", strings.Join(args, " "), output)
	} else {
		add("systemctl --user %s ok", strings.Join(args, " "))
	}
	return nil
}
