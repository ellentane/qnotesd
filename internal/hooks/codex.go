package hooks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	managedBy       = "qnotesd"
	managedID       = "qnotesd.prompt.v1"
	managedVersion  = 1
	userPromptEvent = "UserPromptSubmit"
)

type Status struct {
	Path      string
	Exists    bool
	Installed bool
	Count     int
	Error     error
}

func CodexHome() string {
	if home := os.Getenv("CODEX_HOME"); home != "" {
		return home
	}
	userHome, err := os.UserHomeDir()
	if err != nil || userHome == "" {
		return ".codex"
	}
	return filepath.Join(userHome, ".codex")
}

func HooksPath() string {
	return filepath.Join(CodexHome(), "hooks.json")
}

func InstallPromptHook(path, qnotesdPath, configPath string) error {
	if path == "" {
		path = HooksPath()
	}
	if qnotesdPath == "" {
		return fmt.Errorf("qnotesd path is empty")
	}
	doc, err := readHooks(path)
	if err != nil {
		return err
	}
	installManagedPromptHook(doc, qnotesdPath, configPath)
	return writeHooks(path, doc)
}

func UninstallPromptHook(path string) error {
	if path == "" {
		path = HooksPath()
	}
	doc, err := readHooks(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	removeManagedHooks(doc)
	return writeHooks(path, doc)
}

func PromptHookStatus(path string) Status {
	if path == "" {
		path = HooksPath()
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
	doc, err := readHooks(path)
	if err != nil {
		status.Error = err
		return status
	}
	status.Count = countManagedPromptHooks(doc)
	status.Installed = status.Count > 0
	return status
}

func installManagedPromptHook(doc map[string]any, qnotesdPath, configPath string) {
	removeManagedHooks(doc)
	hooksObj := ensureObject(doc, "hooks")
	entries := arrayValue(hooksObj[userPromptEvent])
	entries = append(entries, map[string]any{
		"matcher":    "*",
		"managed_by": managedBy,
		"managed_id": managedID,
		"version":    managedVersion,
		"hooks": []any{
			map[string]any{
				"type":       "command",
				"command":    promptCommand(qnotesdPath, configPath),
				"timeout":    2,
				"managed_by": managedBy,
				"managed_id": managedID,
				"version":    managedVersion,
			},
		},
	})
	hooksObj[userPromptEvent] = entries
}

func removeManagedHooks(doc map[string]any) {
	hooksObj, ok := doc["hooks"].(map[string]any)
	if !ok {
		return
	}
	for event, rawEntries := range hooksObj {
		entries := arrayValue(rawEntries)
		filtered := entries[:0]
		for _, entry := range entries {
			if !isManagedEntry(entry) {
				filtered = append(filtered, entry)
			}
		}
		if len(filtered) == 0 {
			delete(hooksObj, event)
		} else {
			hooksObj[event] = filtered
		}
	}
}

func countManagedPromptHooks(doc map[string]any) int {
	hooksObj, ok := doc["hooks"].(map[string]any)
	if !ok {
		return 0
	}
	var count int
	for _, entry := range arrayValue(hooksObj[userPromptEvent]) {
		if isManagedEntry(entry) {
			count++
		}
	}
	return count
}

func isManagedEntry(entry any) bool {
	obj, ok := entry.(map[string]any)
	if !ok {
		return false
	}
	if hasManagedMarker(obj) {
		return true
	}
	for _, hook := range arrayValue(obj["hooks"]) {
		hookObj, ok := hook.(map[string]any)
		if !ok {
			continue
		}
		if hasManagedMarker(hookObj) {
			return true
		}
	}
	return false
}

func hasManagedMarker(obj map[string]any) bool {
	if obj["managed_by"] != managedBy {
		return false
	}
	if id, ok := obj["managed_id"].(string); ok && id != managedID {
		return false
	}
	return markerVersion(obj["version"]) == managedVersion
}

func markerVersion(value any) int {
	switch v := value.(type) {
	case int:
		return v
	case float64:
		return int(v)
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	default:
		return 0
	}
}

func readHooks(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{"hooks": map[string]any{}}, nil
		}
		return nil, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{"hooks": map[string]any{}}, nil
	}
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if doc == nil {
		doc = map[string]any{}
	}
	ensureObject(doc, "hooks")
	return doc, nil
}

func writeHooks(path string, doc map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

func ensureObject(parent map[string]any, key string) map[string]any {
	if obj, ok := parent[key].(map[string]any); ok {
		return obj
	}
	obj := map[string]any{}
	parent[key] = obj
	return obj
}

func arrayValue(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	default:
		return nil
	}
}

func promptCommand(qnotesdPath, configPath string) string {
	parts := []string{shellQuote(qnotesdPath), "hook", "prompt"}
	if configPath != "" {
		parts = append(parts, "-config", shellQuote(configPath))
	}
	return strings.Join(parts, " ")
}

func shellQuote(value string) string {
	if value == "" {
		return "''"
	}
	if strings.IndexFunc(value, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z') &&
			!(r >= 'a' && r <= 'z') &&
			!(r >= '0' && r <= '9') &&
			!strings.ContainsRune("/._:-", r)
	}) < 0 {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
