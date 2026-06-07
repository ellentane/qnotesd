package classify

import (
	"strings"
	"testing"
	"time"
)

func TestParseOutputAcceptsValidPayload(t *testing.T) {
	out, err := ParseOutput([]byte(validPayload("open", 0.9, "review route dispatch tests", nil)))
	if err != nil {
		t.Fatal(err)
	}
	items, err := ValidateAndNormalize("please review route dispatch tests tomorrow", out, "raw_01ARZ3NDEKTSV4RRFFQ69G5FAV", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}
	if items[0].Project != "petrokamen-vrp" {
		t.Fatalf("project = %q", items[0].Project)
	}
	if items[0].Status != "open" {
		t.Fatalf("status = %q", items[0].Status)
	}
}

func TestParseOutputRejectsUnknownFields(t *testing.T) {
	payload := strings.Replace(validPayload("open", 0.9, "review route dispatch tests", nil), `"source_quote"`, `"extra": true, "source_quote"`, 1)
	if _, err := ParseOutput([]byte(payload)); err == nil {
		t.Fatal("expected unknown field rejection")
	}
}

func TestParseOutputRejectsForbiddenStatus(t *testing.T) {
	if _, err := ParseOutput([]byte(validPayload("done", 0.9, "review route dispatch tests", nil))); err == nil {
		t.Fatal("expected forbidden status rejection")
	}
}

func TestValidateAndNormalizeRejectsInvalidDueAt(t *testing.T) {
	due := "tomorrow"
	out, err := ParseOutput([]byte(validPayload("open", 0.9, "review route dispatch tests", &due)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateAndNormalize("review route dispatch tests", out, "raw_01ARZ3NDEKTSV4RRFFQ69G5FAV", time.Now()); err == nil {
		t.Fatal("expected invalid due_at rejection")
	}
}

func TestValidateAndNormalizeRejectsInvalidSourceQuote(t *testing.T) {
	out, err := ParseOutput([]byte(validPayload("open", 0.9, "not in note", nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateAndNormalize("review route dispatch tests", out, "raw_01ARZ3NDEKTSV4RRFFQ69G5FAV", time.Now()); err == nil {
		t.Fatal("expected source_quote rejection")
	}
}

func TestLowConfidenceBecomesNeedsReview(t *testing.T) {
	out, err := ParseOutput([]byte(validPayload("open", 0.4, "review route dispatch tests", nil)))
	if err != nil {
		t.Fatal(err)
	}
	items, err := ValidateAndNormalize("review route dispatch tests", out, "raw_01ARZ3NDEKTSV4RRFFQ69G5FAV", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if items[0].Status != "needs_review" {
		t.Fatalf("status = %q", items[0].Status)
	}
}

func validPayload(status string, confidence float64, sourceQuote string, due *string) string {
	dueValue := "null"
	if due != nil {
		dueValue = `"` + *due + `"`
	}
	return `{
		"schema_version": "qnotesd.classification.v1",
		"items": [{
			"project": "Petrokamen VRP",
			"kind": "task",
			"title": "Review route dispatch tests",
			"body": "Tests are flaky and need review.",
			"confidence": ` + strings.TrimRight(strings.TrimRight(formatFloat(confidence), "0"), ".") + `,
			"priority": "high",
			"status": "` + status + `",
			"due_at": ` + dueValue + `,
			"tags": ["tests"],
			"acceptance_criteria": ["review test failure"],
			"project_aliases": ["petrokamenvrp"],
			"source_quote": "` + sourceQuote + `"
		}]
	}`
}

func formatFloat(v float64) string {
	return strconvFormatFloat(v)
}
