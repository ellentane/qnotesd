package hooks

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

const (
	agentsBegin = "# >>> qnotesd managed guidance v1 >>>"
	agentsEnd   = "# <<< qnotesd managed guidance v1 <<<"
)

func AgentsPath() string {
	return filepath.Join(CodexHome(), "AGENTS.md")
}

func AgentGuidanceStatus(path string) Status {
	if path == "" {
		path = AgentsPath()
	}
	status := Status{Path: path}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return status
		}
		status.Error = err
		return status
	}
	status.Exists = !info.IsDir()
	data, err := os.ReadFile(path)
	if err != nil {
		status.Error = err
		return status
	}
	status.Count = strings.Count(string(data), agentsBegin)
	status.Installed = status.Count > 0
	return status
}

func InstallAgentGuidance(path string) error {
	if path == "" {
		path = AgentsPath()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		data = nil
	}
	next := appendManagedGuidance(data)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, next, 0o644)
}

func UninstallAgentGuidance(path string) error {
	if path == "" {
		path = AgentsPath()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	next := removeManagedGuidance(data)
	if len(bytes.TrimSpace(next)) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(path, next, 0o644)
}

func appendManagedGuidance(data []byte) []byte {
	cleaned := removeManagedGuidance(data)
	if isOnlyLegacyQnotesdGuidance(cleaned) {
		cleaned = nil
	}
	var out bytes.Buffer
	if len(bytes.TrimSpace(cleaned)) > 0 {
		out.Write(bytes.TrimRight(cleaned, "\n"))
		out.WriteString("\n\n")
	}
	out.WriteString(agentGuidanceBlock())
	return out.Bytes()
}

func removeManagedGuidance(data []byte) []byte {
	text := string(data)
	for {
		begin := strings.Index(text, agentsBegin)
		if begin < 0 {
			break
		}
		end := strings.Index(text[begin:], agentsEnd)
		if end < 0 {
			break
		}
		end += begin + len(agentsEnd)
		for end < len(text) && (text[end] == '\n' || text[end] == '\r') {
			end++
		}
		text = strings.TrimRight(text[:begin], "\n") + "\n" + text[end:]
	}
	return []byte(strings.Trim(text, "\n") + "\n")
}

func isOnlyLegacyQnotesdGuidance(data []byte) bool {
	text := strings.TrimSpace(string(data))
	if text == "" {
		return false
	}
	return strings.HasPrefix(text, "## qnotesd TODO memory") &&
		!strings.Contains(text, agentsBegin) &&
		strings.Count(text, "\n## ") == 0 &&
		strings.Count(text, "\n# ") == 0
}

func agentGuidanceBlock() string {
	return agentsBegin + `
## qnotesd TODO memory

The user's Quickshell TODO widget is synced by ` + "`qnotesd`" + ` from:

` + "```text" + `
~/.local/state/quickshell/user/todo.json
` + "```" + `

Use qnotesd for local task memory:

` + "```bash" + `
qnotesd inspect todo
qnotesd inspect items --status open --limit 80
qnotesd hook prompt -config ~/.config/qnotesd/config.toml
` + "```" + `

When completing a qnotesd item, record item-scoped evidence first and then complete it:

` + "```bash" + `
qnotesd observe --json
qnotesd complete --json
` + "```" + `

Both commands read JSON from stdin. Use ` + "`qnotesd observe --help`" + ` and ` + "`qnotesd complete --help`" + ` for request schemas and examples.

For code tasks, ` + "`complete.changed_files`" + ` declares scope but is not proof by itself. Record observed evidence first; a ` + "`files_changed`" + ` observation whose payload includes ` + "`changed_files`" + ` plus ` + "`checks`" + `/` + "`commands`" + `/` + "`ci_run`" + ` can satisfy both work and validation evidence.

Final accepted ` + "`done`" + ` removes the linked TODO widget entry. ` + "`proposed_done`" + ` leaves it visible.

Ignore retired legacy notes-mode artifacts. Never print ` + "`OPENROUTER_API_KEY`" + `.
` + agentsEnd + `
`
}
