package hooks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallAgentGuidancePreservesExistingAndIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AGENTS.md")
	if err := os.WriteFile(path, []byte("# Existing\n\nKeep this.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := InstallAgentGuidance(path); err != nil {
		t.Fatal(err)
	}
	if err := InstallAgentGuidance(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "# Existing") || !strings.Contains(text, "Keep this.") {
		t.Fatalf("existing content was not preserved:\n%s", text)
	}
	if strings.Count(text, agentsBegin) != 1 || strings.Count(text, agentsEnd) != 1 {
		t.Fatalf("managed block was not idempotent:\n%s", text)
	}
	if strings.Contains(text, "do not inspect qnotesd source") {
		t.Fatalf("guidance should not forbid source inspection:\n%s", text)
	}
	if !strings.Contains(text, "qnotesd observe --help") || !strings.Contains(text, "qnotesd complete --help") {
		t.Fatalf("schema help guidance missing:\n%s", text)
	}
	if !strings.Contains(text, "complete.changed_files") || !strings.Contains(text, "checks") || !strings.Contains(text, "ci_run") {
		t.Fatalf("completion evidence guidance missing:\n%s", text)
	}
}

func TestInstallAgentGuidanceReplacesOnlyLegacyQnotesdGuidance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AGENTS.md")
	legacy := "## qnotesd TODO memory\n\nBoth commands read JSON from stdin. do not inspect qnotesd source code just to learn the command payload shape.\n"
	if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := InstallAgentGuidance(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Count(text, "## qnotesd TODO memory") != 1 {
		t.Fatalf("legacy qnotesd block was duplicated:\n%s", text)
	}
	if strings.Contains(text, "do not inspect qnotesd source") {
		t.Fatalf("legacy source-inspection wording survived:\n%s", text)
	}
}

func TestUninstallAgentGuidanceRemovesOnlyManagedBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AGENTS.md")
	if err := os.WriteFile(path, []byte("# Existing\n\nKeep this.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := InstallAgentGuidance(path); err != nil {
		t.Fatal(err)
	}
	if err := UninstallAgentGuidance(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "# Existing") || !strings.Contains(text, "Keep this.") {
		t.Fatalf("existing content was not preserved after uninstall:\n%s", text)
	}
	if strings.Contains(text, agentsBegin) || strings.Contains(text, "qnotesd TODO memory") {
		t.Fatalf("managed guidance was not removed:\n%s", text)
	}
}
