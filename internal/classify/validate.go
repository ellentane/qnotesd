package classify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/ellentane/qnotesd/internal/ids"
	"github.com/ellentane/qnotesd/internal/store"
	"github.com/ellentane/qnotesd/internal/timeutil"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

type Output struct {
	SchemaVersion string `json:"schema_version"`
	Items         []Item `json:"items"`
}

type Item struct {
	Project            string   `json:"project"`
	Kind               string   `json:"kind"`
	Title              string   `json:"title"`
	Body               string   `json:"body"`
	Confidence         float64  `json:"confidence"`
	Priority           string   `json:"priority"`
	Status             string   `json:"status"`
	DueAt              *string  `json:"due_at"`
	Tags               []string `json:"tags"`
	AcceptanceCriteria []string `json:"acceptance_criteria"`
	ProjectAliases     []string `json:"project_aliases"`
	SourceQuote        string   `json:"source_quote"`
}

type ValidationError struct {
	Reason string
}

func (e ValidationError) Error() string {
	return e.Reason
}

func ParseOutput(raw []byte) (Output, error) {
	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return Output{}, ValidationError{Reason: "classifier output is not valid JSON"}
	}
	schema, err := compiledSchema()
	if err != nil {
		return Output{}, err
	}
	if err := schema.Validate(payload); err != nil {
		return Output{}, ValidationError{Reason: "classifier output failed schema validation: " + err.Error()}
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var out Output
	if err := dec.Decode(&out); err != nil {
		return Output{}, ValidationError{Reason: "classifier output failed strict decode: " + err.Error()}
	}
	return out, nil
}

func ValidateAndNormalize(redactedContent string, out Output, rawEventID string, now time.Time) ([]store.Item, error) {
	if out.SchemaVersion != SchemaVersion {
		return nil, ValidationError{Reason: "unsupported schema_version"}
	}
	if len(out.Items) > 20 {
		return nil, ValidationError{Reason: "too many items"}
	}
	normalizedRedacted := normalizeWhitespace(redactedContent)
	items := make([]store.Item, 0, len(out.Items))
	for i, item := range out.Items {
		if strings.TrimSpace(item.Title) == "" {
			return nil, ValidationError{Reason: fmt.Sprintf("item %d title is empty", i)}
		}
		if item.SourceQuote != "" && !strings.Contains(normalizedRedacted, normalizeWhitespace(item.SourceQuote)) {
			return nil, ValidationError{Reason: fmt.Sprintf("item %d source_quote does not appear in note", i)}
		}
		dueAt, err := parseOptionalRFC3339(item.DueAt)
		if err != nil {
			return nil, ValidationError{Reason: fmt.Sprintf("item %d due_at is invalid", i)}
		}
		tagsJSON, err := json.Marshal(item.Tags)
		if err != nil {
			return nil, err
		}
		criteriaJSON, err := json.Marshal(item.AcceptanceCriteria)
		if err != nil {
			return nil, err
		}
		metadataJSON, err := json.Marshal(map[string]any{
			"project_aliases": item.ProjectAliases,
			"source_quote":    item.SourceQuote,
		})
		if err != nil {
			return nil, err
		}
		status := item.Status
		if item.Confidence < 0.75 {
			status = "needs_review"
		}
		createdAt := now
		if createdAt.IsZero() {
			createdAt = timeutil.NowUTC()
		}
		items = append(items, store.Item{
			ID:                     ids.New("item"),
			Revision:               1,
			Project:                projectSlug(item.Project),
			Kind:                   item.Kind,
			Title:                  strings.TrimSpace(item.Title),
			Body:                   item.Body,
			Status:                 status,
			Priority:               item.Priority,
			DueAt:                  dueAt,
			Confidence:             item.Confidence,
			SourceRawEventID:       rawEventID,
			TagsJSON:               string(tagsJSON),
			AcceptanceCriteriaJSON: string(criteriaJSON),
			MetadataJSON:           string(metadataJSON),
			CreatedAt:              createdAt,
			UpdatedAt:              createdAt,
		})
	}
	return items, nil
}

func compiledSchema() (*jsonschema.Schema, error) {
	var doc any
	if err := json.Unmarshal([]byte(schemaJSON), &doc); err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("qnotesd-classification.schema.json", doc); err != nil {
		return nil, err
	}
	return compiler.Compile("qnotesd-classification.schema.json")
}

func parseOptionalRFC3339(value *string) (*time.Time, error) {
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, *value)
	if err != nil {
		return nil, err
	}
	utc := t.UTC()
	return &utc, nil
}

var slugClean = regexp.MustCompile(`[^a-z0-9]+`)

func projectSlug(project string) string {
	project = strings.TrimSpace(strings.ToLower(project))
	if project == "" || project == "unknown" || project == "none" {
		return "inbox"
	}
	project = slugClean.ReplaceAllString(project, "-")
	project = strings.Trim(project, "-")
	if project == "" {
		return "inbox"
	}
	return project
}

func normalizeWhitespace(value string) string {
	var b strings.Builder
	space := false
	for _, r := range value {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		space = false
	}
	return strings.TrimSpace(b.String())
}
