package install

import (
	"context"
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

func TestInstallStartFailurePropagates(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(binDir, "systemctl")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nif [ \"$2\" = \"start\" ]; then echo start failed >&2; exit 9; fi\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	result, err := Run(context.Background(), Options{
		ConfigPath:  filepath.Join(home, ".config", "qnotesd", "config.toml"),
		BinaryPath:  "/usr/local/bin/qnotesd",
		SystemdUser: true,
		Start:       true,
	})
	if err == nil || !strings.Contains(err.Error(), "systemctl --user start") {
		t.Fatalf("expected start failure, got %v", err)
	}
	joined := strings.Join(result.Lines, "\n")
	if !strings.Contains(joined, "systemctl --user daemon-reload ok") || !strings.Contains(joined, "systemctl --user start qnotesd.service failed") {
		t.Fatalf("unexpected install lines:\n%s", joined)
	}
}
