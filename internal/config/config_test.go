package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadDefaultsWhenConfigMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg, err := Load(filepath.Join(home, ".config", "qnotesd", "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Capture.Debounce != 20*time.Second {
		t.Fatalf("debounce = %s", cfg.Capture.Debounce)
	}
	if cfg.Capture.ExpandedTodoPath != filepath.Join(home, ".local", "state", "quickshell", "user", "todo.json") {
		t.Fatalf("todo path = %q", cfg.Capture.ExpandedTodoPath)
	}
}

func TestLoadTOMLOverride(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	todoPath := filepath.Join(dir, "todo.json")
	dbPath := filepath.Join(dir, "qnotesd.sqlite")
	if err := os.WriteFile(configPath, []byte(`
[capture]
todo_path = "`+todoPath+`"
debounce_ms = 750
allow_non_default_path = true

[database]
path = "`+dbPath+`"

[classifier]
timeout = "30s"

[codex]
context_token_budget = 10
context_hard_limit = 20

[notifications]
poll_interval = "1h"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Capture.Debounce != 750*time.Millisecond {
		t.Fatalf("debounce = %s", cfg.Capture.Debounce)
	}
	if cfg.Capture.ExpandedTodoPath != todoPath {
		t.Fatalf("todo path = %q", cfg.Capture.ExpandedTodoPath)
	}
	if cfg.Database.ExpandedPath != dbPath {
		t.Fatalf("db path = %q", cfg.Database.ExpandedPath)
	}
	if cfg.Classifier.TimeoutDuration != 30*time.Second {
		t.Fatalf("classifier timeout = %s", cfg.Classifier.TimeoutDuration)
	}
}

func TestEnvFileOverridesTOMLValues(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	tomlTodo := filepath.Join(dir, "toml-todo.json")
	tomlDB := filepath.Join(dir, "toml.sqlite")
	envTodo := filepath.Join(dir, "env-todo.json")
	envDB := filepath.Join(dir, "env.sqlite")
	if err := os.WriteFile(configPath, []byte(`
[capture]
todo_path = "`+tomlTodo+`"
allow_non_default_path = true

[database]
path = "`+tomlDB+`"

[classifier]
model = "toml-model"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(home, ".config", "qnotesd", "env")
	if err := os.MkdirAll(filepath.Dir(envPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envPath, []byte("OPENROUTER_MODEL=env-model\nQNOTESD_TODO_PATH="+envTodo+"\nQNOTESD_DB_PATH="+envDB+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Classifier.Model != "env-model" {
		t.Fatalf("model = %q", cfg.Classifier.Model)
	}
	if cfg.Capture.ExpandedTodoPath != envTodo {
		t.Fatalf("todo path = %q", cfg.Capture.ExpandedTodoPath)
	}
	if cfg.Database.ExpandedPath != envDB {
		t.Fatalf("db path = %q", cfg.Database.ExpandedPath)
	}
}

func TestEnvPathExpansionUsesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	envPath := filepath.Join(home, ".config", "qnotesd", "env")
	if err := os.MkdirAll(filepath.Dir(envPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envPath, []byte("QNOTESD_TODO_PATH=$HOME/custom/todo.json\nQNOTESD_DB_PATH=$HOME/custom/qnotesd.sqlite\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(filepath.Join(home, ".config", "qnotesd", "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Capture.ExpandedTodoPath != filepath.Join(home, "custom", "todo.json") {
		t.Fatalf("todo path = %q", cfg.Capture.ExpandedTodoPath)
	}
	if cfg.Database.ExpandedPath != filepath.Join(home, "custom", "qnotesd.sqlite") {
		t.Fatalf("db path = %q", cfg.Database.ExpandedPath)
	}
}

func TestTOMLEnvSyntaxPathIsRejected(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(configPath, []byte(`
[capture]
todo_path = "$HOME/todo.json"
allow_non_default_path = true
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(configPath); err == nil {
		t.Fatal("expected TOML env syntax rejection")
	}
}

func TestEnvTodoPathBypassesNonDefaultTOMLGate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	envPath := filepath.Join(home, ".config", "qnotesd", "env")
	if err := os.MkdirAll(filepath.Dir(envPath), 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "elsewhere", "todo.json")
	if err := os.WriteFile(envPath, []byte("QNOTESD_TODO_PATH="+want+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(filepath.Join(home, ".config", "qnotesd", "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Capture.ExpandedTodoPath != want {
		t.Fatalf("todo path = %q", cfg.Capture.ExpandedTodoPath)
	}
}

func TestBlankEnvKeysPreserveDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	envPath := filepath.Join(home, ".config", "qnotesd", "env")
	if err := os.MkdirAll(filepath.Dir(envPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envPath, []byte("OPENROUTER_MODEL=\nQNOTESD_TODO_PATH=\nQNOTESD_DB_PATH=\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(filepath.Join(home, ".config", "qnotesd", "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Classifier.Model != "openrouter/free" {
		t.Fatalf("model = %q", cfg.Classifier.Model)
	}
	if cfg.Capture.ExpandedTodoPath != filepath.Join(home, ".local", "state", "quickshell", "user", "todo.json") {
		t.Fatalf("todo path = %q", cfg.Capture.ExpandedTodoPath)
	}
}

func TestExpandPathRejectsEnvSyntax(t *testing.T) {
	if _, err := ExpandPath("$HOME/notes.txt"); err == nil {
		t.Fatal("expected env syntax rejection")
	}
}
