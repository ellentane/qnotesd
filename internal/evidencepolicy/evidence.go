package evidencepolicy

import "strings"

var allowedKinds = map[string]bool{
	"analysis_completed":       true,
	"artifact_created":         true,
	"artifact_seen":            true,
	"build_passed":             true,
	"checks_passed":            true,
	"ci_green":                 true,
	"ci_passed":                true,
	"ci_success":               true,
	"external_action_recorded": true,
	"file_changed":             true,
	"files_changed":            true,
	"lint_passed":              true,
	"other":                    true,
	"scheduled_event_passed":   true,
	"test_exit":                true,
	"tests_run":                true,
	"user_confirmation":        true,
	"user_confirmed":           true,
	"validation_passed":        true,
	"work_done":                true,
}

var allowedResults = map[string]bool{
	"canceled":  true,
	"cancelled": true,
	"error":     true,
	"failed":    true,
	"failure":   true,
	"other":     true,
	"passed":    true,
	"recorded":  true,
	"success":   true,
	"verified":  true,
}

var successfulResults = map[string]bool{
	"other":    true,
	"passed":   true,
	"recorded": true,
	"success":  true,
	"verified": true,
}

func Normalize(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func KindAllowed(kind string) bool {
	return allowedKinds[Normalize(kind)]
}

func ResultAllowed(result string) bool {
	return allowedResults[Normalize(result)]
}

func ResultSuccessful(result string) bool {
	return successfulResults[Normalize(result)]
}
