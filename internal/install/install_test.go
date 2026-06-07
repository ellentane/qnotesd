package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallSystemdUnitRefusesNonManagedUnit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "qnotesd.service")
	if err := os.WriteFile(path, []byte("[Service]\nExecStart=/bin/true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := InstallSystemdUnit(path, "/usr/local/bin/qnotesd", "")
	if err == nil {
		t.Fatal("expected non-managed unit overwrite rejection")
	}
}

func TestInstallSystemdUnitOverwritesManagedUnit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "qnotesd.service")
	if err := os.WriteFile(path, []byte(unitMarker+"\nold\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := InstallSystemdUnit(path, "/usr/local/bin/qnotesd", "/tmp/qnotesd.toml"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, unitMarker) || !strings.Contains(text, "/usr/local/bin/qnotesd daemon -config /tmp/qnotesd.toml") {
		t.Fatalf("unexpected unit:\n%s", text)
	}
}

func TestEnsureEnvFileContainsSupportedKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "env")
	if err := ensureEnvFile(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, key := range []string{"OPENROUTER_API_KEY=", "OPENROUTER_MODEL=", "QNOTESD_TODO_PATH=", "QNOTESD_DB_PATH="} {
		if !strings.Contains(text, key) {
			t.Fatalf("env placeholder missing %s:\n%s", key, text)
		}
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
}
