package hooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallPromptHookPreservesExistingAndIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	existing := `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {"type": "command", "command": "/bin/true"}
        ]
      }
    ]
  }
}`
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := InstallPromptHook(path, "/usr/local/bin/qnotesd", "/tmp/qnotesd.toml"); err != nil {
		t.Fatal(err)
	}
	if err := InstallPromptHook(path, "/usr/local/bin/qnotesd", "/tmp/qnotesd.toml"); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if countManagedPromptHooks(doc) != 1 {
		t.Fatalf("managed prompt hook count = %d", countManagedPromptHooks(doc))
	}
	hooksObj := doc["hooks"].(map[string]any)
	if len(arrayValue(hooksObj["PreToolUse"])) != 1 {
		t.Fatal("existing PreToolUse hook was not preserved")
	}
}

func TestUninstallPromptHookRemovesOnlyManaged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := InstallPromptHook(path, "/usr/local/bin/qnotesd", ""); err != nil {
		t.Fatal(err)
	}
	if err := UninstallPromptHook(path); err != nil {
		t.Fatal(err)
	}
	status := PromptHookStatus(path)
	if status.Error != nil {
		t.Fatal(status.Error)
	}
	if status.Installed {
		t.Fatal("managed prompt hook still installed")
	}
}
