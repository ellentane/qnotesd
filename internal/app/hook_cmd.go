package app

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"

	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/contextpacket"
	"github.com/ellentane/qnotesd/internal/store"
)

func runHook(ctx context.Context, stdout io.Writer, args []string) int {
	if len(args) == 0 || args[0] != "prompt" {
		return 2
	}
	configPath, rest, err := parseGlobal(args[1:])
	if err != nil || len(rest) != 0 {
		return 0
	}
	hookCtx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	prompt, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if err != nil {
		return 0
	}
	cwd, err := os.Getwd()
	if err != nil {
		return 0
	}
	promptText, hookCWD := parsePromptHookInput(prompt)
	if hookCWD != "" {
		cwd = hookCWD
	}
	if suppressPromptHookContext(promptText) {
		return 0
	}
	cfg, err := config.Load(configPath)
	if err != nil || !cfg.Codex.EnablePromptHook {
		return 0
	}
	st, err := store.Open(hookCtx, store.DBConfig{Path: cfg.Database.ExpandedPath, ReadOnly: true, BusyTimeout: 50 * time.Millisecond})
	if err != nil {
		return 0
	}
	defer st.Close()
	packet, err := contextpacket.Render(hookCtx, st, contextpacket.Options{
		Prompt:       promptText,
		CWD:          cwd,
		BudgetTokens: cfg.Codex.ContextTokenBudget,
		HardLimit:    cfg.Codex.ContextHardLimit,
	})
	if err != nil || len(packet) == 0 {
		return 0
	}
	if !contextpacket.HasItems(packet) {
		return 0
	}
	_, _ = stdout.Write(contextpacket.Wrap(packet))
	return 0
}

func parsePromptHookInput(input []byte) (prompt, cwd string) {
	prompt = string(input)
	var payload struct {
		Prompt string `json:"prompt"`
		CWD    string `json:"cwd"`
	}
	if err := json.Unmarshal(input, &payload); err == nil {
		if payload.Prompt != "" {
			prompt = payload.Prompt
		}
		if payload.CWD != "" {
			cwd = payload.CWD
		}
	}
	return prompt, cwd
}

func suppressPromptHookContext(prompt string) bool {
	prompt = strings.ToLower(prompt)
	for _, marker := range []string{
		`"rollout_summary"`,
		`"raw_memory"`,
		"qnotes_context_v1_json_begin",
		"hook output:::",
		"codebase memory",
		"mcp",
	} {
		if strings.Contains(prompt, marker) {
			return true
		}
	}
	return false
}
