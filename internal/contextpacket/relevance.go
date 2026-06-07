package contextpacket

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ellentane/qnotesd/internal/store"
)

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func scoreItem(item store.Item, promptLower, cwdProject string, now time.Time) (int, []string) {
	score := 0
	var relevance []string
	if lexicalOverlap(promptLower, item.Title) >= 2 {
		score += 45
		relevance = append(relevance, "prompt_title_match")
	}
	if cwdProject != "" && item.Project == cwdProject {
		score += 50
		relevance = append(relevance, "cwd_prefix_match")
	}
	if item.Project != "" && strings.Contains(promptLower, strings.ReplaceAll(item.Project, "-", " ")) {
		score += 30
		relevance = append(relevance, "prompt_project_match")
	}
	if item.DueAt != nil && !item.DueAt.After(endOfLocalDay(now)) {
		score += 25
		relevance = append(relevance, "due_today_or_overdue")
	}
	switch item.Priority {
	case "urgent":
		score += 20
		relevance = append(relevance, "urgent")
	case "high":
		score += 12
		relevance = append(relevance, "high_priority")
	}
	if now.Sub(item.UpdatedAt) <= 72*time.Hour {
		score += 10
		relevance = append(relevance, "recent")
	}
	if item.Status == "open" {
		score += 8
		relevance = append(relevance, "open_task")
	}
	if item.Status == "needs_review" {
		score -= 10
		relevance = append(relevance, "needs_review")
	}
	if item.Confidence < 0.75 {
		score -= 20
		relevance = append(relevance, "low_confidence")
	}
	if cwdProject != "" && item.Project != "" && item.Project != cwdProject {
		score -= 60
		relevance = append(relevance, "different_project")
	}
	return score, relevance
}

func shouldIncludeScoredItem(scored scoredItem, promptLower string, global, includeUncertain bool) bool {
	if global || includeUncertain || asksForTaskContext(promptLower) {
		return true
	}
	for _, relevance := range scored.relevance {
		switch relevance {
		case "prompt_title_match", "prompt_project_match":
			return true
		}
	}
	return false
}

func sortScored(items []scoredItem) {
	sort.SliceStable(items, func(i, j int) bool {
		a := items[i]
		b := items[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if a.item.DueAt != nil && b.item.DueAt != nil && !a.item.DueAt.Equal(*b.item.DueAt) {
			return a.item.DueAt.Before(*b.item.DueAt)
		}
		if a.item.DueAt != nil && b.item.DueAt == nil {
			return true
		}
		if priorityRank(a.item.Priority) != priorityRank(b.item.Priority) {
			return priorityRank(a.item.Priority) > priorityRank(b.item.Priority)
		}
		return a.item.UpdatedAt.After(b.item.UpdatedAt)
	})
}

func priorityRank(priority string) int {
	switch priority {
	case "urgent":
		return 4
	case "high":
		return 3
	case "normal":
		return 2
	default:
		return 1
	}
}

func asksForUncertain(prompt string) bool {
	for _, phrase := range []string{"uncertain", "needs review", "triage", "inbox review"} {
		if strings.Contains(prompt, phrase) {
			return true
		}
	}
	return false
}

func asksForGlobal(prompt string) bool {
	for _, phrase := range []string{"all notes", "all tasks", "all projects", "what should i work on", "what should i work on?", "what should i do", "what should i fix", "work on next", "everything"} {
		if strings.Contains(prompt, phrase) {
			return true
		}
	}
	return false
}

func asksForTaskContext(prompt string) bool {
	for _, phrase := range []string{
		"todo",
		"todos",
		"task",
		"tasks",
		"backlog",
		"current work",
		"relevant here",
		"qnotesd context",
		"qnotes context",
	} {
		if strings.Contains(prompt, phrase) {
			return true
		}
	}
	return false
}

func lexicalOverlap(promptLower, title string) int {
	promptTokens := tokenSet(promptLower)
	if len(promptTokens) == 0 {
		return 0
	}
	var overlap int
	for token := range tokenSet(strings.ToLower(title)) {
		if promptTokens[token] {
			overlap++
		}
	}
	return overlap
}

func tokenSet(value string) map[string]bool {
	parts := slugRe.Split(strings.ToLower(value), -1)
	tokens := make(map[string]bool, len(parts))
	for _, part := range parts {
		if isUsefulToken(part) {
			tokens[part] = true
		}
	}
	return tokens
}

func isUsefulToken(token string) bool {
	if len(token) < 4 {
		return false
	}
	switch token {
	case "this", "that", "with", "from", "have", "there", "should", "would", "could", "hook", "prompt", "context":
		return false
	default:
		return true
	}
}

func endOfLocalDay(now time.Time) time.Time {
	local := now.Local()
	y, m, d := local.Date()
	return time.Date(y, m, d, 23, 59, 59, int(time.Second-time.Nanosecond), local.Location()).UTC()
}

func projectSlug(project string) string {
	project = strings.TrimSpace(strings.ToLower(project))
	if project == "" {
		return ""
	}
	project = slugRe.ReplaceAllString(project, "-")
	return strings.Trim(project, "-")
}

func hasSentinel(value string) bool {
	return strings.Contains(value, BeginSentinel) || strings.Contains(value, EndSentinel)
}

func appendReason(reasons []string, reason string) []string {
	for _, existing := range reasons {
		if existing == reason {
			return reasons
		}
	}
	return append(reasons, reason)
}

func estimatedTokens(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	return len(data)/4 + 1
}
