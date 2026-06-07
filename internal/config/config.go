package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

type Config struct {
	ConfigPath string `toml:"-"`
	EnvPath    string `toml:"-"`

	Capture       CaptureConfig       `toml:"capture"`
	Database      DatabaseConfig      `toml:"database"`
	Classifier    ClassifierConfig    `toml:"classifier"`
	Codex         CodexConfig         `toml:"codex"`
	Completion    CompletionConfig    `toml:"completion"`
	Notifications NotificationsConfig `toml:"notifications"`
}

type CaptureConfig struct {
	TodoPath         string        `toml:"todo_path"`
	ExpandedTodoPath string        `toml:"-"`
	DebounceMS       int           `toml:"debounce_ms"`
	AllowNonDefault  bool          `toml:"allow_non_default_path"`
	Debounce         time.Duration `toml:"-"`
	envTodoPath      bool          `toml:"-"`
}

type DatabaseConfig struct {
	Path         string `toml:"path"`
	ExpandedPath string `toml:"-"`
}

type ClassifierConfig struct {
	Provider          string        `toml:"provider"`
	Model             string        `toml:"model"`
	StructuredOutputs bool          `toml:"structured_outputs"`
	Timeout           string        `toml:"timeout"`
	TimeoutDuration   time.Duration `toml:"-"`
}

type CodexConfig struct {
	EnablePromptHook   bool `toml:"enable_prompt_hook"`
	ContextTokenBudget int  `toml:"context_token_budget"`
	ContextHardLimit   int  `toml:"context_hard_limit"`
}

type CompletionConfig struct {
	RequireEvidence                  bool `toml:"require_evidence"`
	HighRiskRequiresUserConfirmation bool `toml:"high_risk_requires_user_confirmation"`
}

type NotificationsConfig struct {
	Enabled              bool          `toml:"enabled"`
	PollInterval         string        `toml:"poll_interval"`
	PollIntervalDuration time.Duration `toml:"-"`
}

func Default() Config {
	return Config{
		ConfigPath: DefaultConfigPath(),
		EnvPath:    DefaultEnvPath(),
		Capture: CaptureConfig{
			TodoPath:   "~/.local/state/quickshell/user/todo.json",
			DebounceMS: 20000,
		},
		Database: DatabaseConfig{
			Path: "~/.local/share/qnotesd/qnotesd.sqlite",
		},
		Classifier: ClassifierConfig{
			Provider:          "openrouter",
			Model:             "openrouter/free",
			StructuredOutputs: true,
			Timeout:           "90s",
		},
		Codex: CodexConfig{
			EnablePromptHook:   true,
			ContextTokenBudget: 600,
			ContextHardLimit:   1200,
		},
		Completion: CompletionConfig{
			RequireEvidence:                  true,
			HighRiskRequiresUserConfirmation: true,
		},
		Notifications: NotificationsConfig{
			Enabled:      true,
			PollInterval: "15m",
		},
	}
}

func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		path = cfg.ConfigPath
	}
	cfg.ConfigPath = path
	cfg.EnvPath = DefaultEnvPath()

	if _, err := os.Stat(path); err != nil {
		if !os.IsNotExist(err) {
			return Config{}, err
		}
	} else if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return Config{}, err
	}

	if err := cfg.ApplyEnvFile(); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) ApplyEnvFile() error {
	secrets, err := LoadSecrets(c.EnvPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if value := strings.TrimSpace(secrets.Values["OPENROUTER_MODEL"]); value != "" {
		c.Classifier.Model = value
	}
	if value := strings.TrimSpace(secrets.Values["QNOTESD_TODO_PATH"]); value != "" {
		expanded, err := ExpandEnvPath(value)
		if err != nil {
			return fmt.Errorf("QNOTESD_TODO_PATH: %w", err)
		}
		c.Capture.TodoPath = expanded
		c.Capture.envTodoPath = true
	}
	if value := strings.TrimSpace(secrets.Values["QNOTESD_DB_PATH"]); value != "" {
		expanded, err := ExpandEnvPath(value)
		if err != nil {
			return fmt.Errorf("QNOTESD_DB_PATH: %w", err)
		}
		c.Database.Path = expanded
	}
	return nil
}

func (c *Config) Validate() error {
	if c.Capture.DebounceMS < 500 {
		return fmt.Errorf("capture.debounce_ms must be >= 500")
	}
	if c.Database.Path == "" {
		return fmt.Errorf("database.path must be non-empty")
	}
	classifierTimeout, err := time.ParseDuration(c.Classifier.Timeout)
	if err != nil {
		return fmt.Errorf("classifier.timeout: %w", err)
	}
	if classifierTimeout < 5*time.Second {
		return fmt.Errorf("classifier.timeout must be >= 5s")
	}
	if c.Codex.ContextTokenBudget <= 0 {
		return fmt.Errorf("codex.context_token_budget must be > 0")
	}
	if c.Codex.ContextHardLimit < c.Codex.ContextTokenBudget {
		return fmt.Errorf("codex.context_hard_limit must be >= codex.context_token_budget")
	}
	poll, err := time.ParseDuration(c.Notifications.PollInterval)
	if err != nil {
		return fmt.Errorf("notifications.poll_interval: %w", err)
	}
	todoPath, err := ExpandPath(c.Capture.TodoPath)
	if err != nil {
		return fmt.Errorf("capture.todo_path: %w", err)
	}
	defaultTodoPath, err := ExpandPath(Default().Capture.TodoPath)
	if err != nil {
		return fmt.Errorf("default capture.todo_path: %w", err)
	}
	if todoPath != defaultTodoPath && !c.Capture.AllowNonDefault && !c.Capture.envTodoPath {
		return fmt.Errorf("capture.todo_path differs from default; set capture.allow_non_default_path = true to allow this explicitly")
	}
	dbPath, err := ExpandPath(c.Database.Path)
	if err != nil {
		return fmt.Errorf("database.path: %w", err)
	}
	c.Capture.ExpandedTodoPath = todoPath
	c.Capture.Debounce = time.Duration(c.Capture.DebounceMS) * time.Millisecond
	c.Database.ExpandedPath = dbPath
	c.Classifier.TimeoutDuration = classifierTimeout
	c.Notifications.PollIntervalDuration = poll
	return nil
}
