package complete

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/ellentane/qnotesd/internal/evidencepolicy"
	"github.com/ellentane/qnotesd/internal/store"
)

type evidenceState struct {
	recordedKinds map[string]bool
	plausible     bool
	invalidReason string
}

func (b Broker) evaluateEvidence(ctx context.Context, tx *store.Tx, req Request) evidenceState {
	state := evidenceState{recordedKinds: map[string]bool{}}
	var ids []string
	for _, ev := range req.Evidence {
		if ev.ObservationID == "" {
			if ev.Type != "" || ev.Value != "" {
				state.plausible = true
			}
			continue
		}
		ids = append(ids, ev.ObservationID)
	}
	if len(req.ChangedFiles) > 0 {
		state.plausible = true
	}
	observations, err := tx.GetEvidenceObservations(ctx, ids)
	if err != nil {
		state.invalidReason = "Evidence lookup failed."
		return state
	}
	if len(observations) != len(ids) {
		state.invalidReason = "Evidence observation is missing."
		return state
	}
	for _, obs := range observations {
		if obs.ItemID != req.ItemID {
			state.invalidReason = "Evidence observation item mismatch."
			return state
		}
		if obs.ItemRevision != req.ExpectedRevision {
			state.invalidReason = "Evidence observation revision mismatch."
			return state
		}
		if req.SessionID != "" && obs.SessionID != "" && obs.SessionID != req.SessionID {
			state.invalidReason = "Evidence observation session mismatch."
			return state
		}
		if !evidencepolicy.KindAllowed(obs.Kind) {
			state.invalidReason = "Evidence observation kind is unsupported."
			return state
		}
		if !evidencepolicy.ResultAllowed(obs.Result) {
			state.invalidReason = "Evidence observation result is unsupported."
			return state
		}
		if evidencepolicy.Normalize(obs.Kind) == "other" || evidencepolicy.Normalize(obs.Result) == "other" {
			state.plausible = true
			continue
		}
		if !observationResultOK(obs.Result) {
			state.invalidReason = "Evidence observation result is not successful."
			return state
		}
		for _, kind := range evidenceKinds(obs) {
			state.recordedKinds[kind] = true
		}
	}
	return state
}

func (e evidenceState) has(kind string) bool {
	return e.recordedKinds[kind]
}

func (e evidenceState) anyRecorded() bool {
	return len(e.recordedKinds) > 0
}

func canonicalEvidenceKinds(kind string) []string {
	switch kind {
	case "file_changed", "files_changed", "artifact_created", "artifact_seen", "work_done":
		return []string{"work"}
	case "test_exit", "tests_run", "ci_passed", "ci_success", "ci_green", "checks_passed", "lint_passed", "build_passed", "validation_passed":
		return []string{"validation"}
	case "user_confirmation", "user_confirmed":
		return []string{"user_confirmation"}
	case "external_action_recorded":
		return []string{"external_action"}
	case "scheduled_event_passed":
		return []string{"scheduled_event"}
	default:
		return []string{kind}
	}
}

func evidenceKinds(obs store.EvidenceObservation) []string {
	kinds := canonicalEvidenceKinds(strings.ToLower(strings.TrimSpace(obs.Kind)))
	payload := evidencePayloadSignals(obs.PayloadJSON)
	if payload.hasWork {
		kinds = append(kinds, "work")
	}
	if payload.hasValidation {
		kinds = append(kinds, "validation")
	}
	return dedupeKinds(kinds)
}

type evidencePayloadSignal struct {
	hasWork       bool
	hasValidation bool
}

func evidencePayloadSignals(payloadJSON string) evidencePayloadSignal {
	var payload map[string]any
	if err := json.Unmarshal([]byte(payloadJSON), &payload); err != nil {
		return evidencePayloadSignal{}
	}
	var signal evidencePayloadSignal
	for key, value := range payload {
		key = strings.ToLower(strings.TrimSpace(key))
		switch key {
		case "changed_files", "files", "commits", "artifacts":
			if hasNonEmptyEvidenceValue(value) {
				signal.hasWork = true
			}
		case "check", "checks", "command", "commands", "additional_checks", "ci_run", "ci_url", "test_files", "tests", "lint", "build", "validation":
			if hasNonEmptyEvidenceValue(value) {
				signal.hasValidation = true
			}
		}
	}
	return signal
}

func hasNonEmptyEvidenceValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(v) != ""
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	case bool:
		return v
	default:
		return true
	}
}

func dedupeKinds(kinds []string) []string {
	seen := make(map[string]bool, len(kinds))
	out := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		kind = strings.TrimSpace(kind)
		if kind == "" || seen[kind] {
			continue
		}
		seen[kind] = true
		out = append(out, kind)
	}
	return out
}

func observationResultOK(result string) bool {
	return evidencepolicy.ResultSuccessful(result)
}

func doneSatisfied(item *store.Item, req Request, evidence evidenceState) bool {
	switch item.Kind {
	case "task":
		if isCodeTask(item, req) {
			return evidence.has("work") && evidence.has("validation")
		}
		return evidence.anyRecorded()
	case "question":
		return evidence.has("user_confirmation")
	case "risk":
		return evidence.has("work") || evidence.has("external_action") || evidence.has("user_confirmation")
	case "event":
		return evidence.has("user_confirmation") || evidence.has("external_action") || evidence.has("scheduled_event")
	case "decision", "context", "idea", "reference":
		return evidence.has("user_confirmation")
	default:
		return evidence.anyRecorded()
	}
}

func isCodeTask(item *store.Item, req Request) bool {
	if len(req.ChangedFiles) > 0 {
		return true
	}
	for _, tag := range itemTags(item) {
		if tag == "code" || tag == "tests" || tag == "bug" {
			return true
		}
	}
	return false
}

func isHighRisk(item *store.Item) bool {
	for _, tag := range itemTags(item) {
		switch tag {
		case "security", "destructive", "payment", "deploy", "production", "credential":
			return true
		}
	}
	return false
}

func itemTags(item *store.Item) []string {
	var tags []string
	if err := json.Unmarshal([]byte(item.TagsJSON), &tags); err != nil {
		return nil
	}
	for i := range tags {
		tags[i] = strings.ToLower(strings.TrimSpace(tags[i]))
	}
	return tags
}
