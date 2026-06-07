package classify

const SchemaVersion = "qnotesd.classification.v1"

const schemaJSON = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["schema_version", "items"],
  "properties": {
    "schema_version": { "const": "qnotesd.classification.v1" },
    "items": {
      "type": "array",
      "maxItems": 20,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["project", "kind", "title", "body", "confidence", "priority", "status", "due_at", "tags", "acceptance_criteria", "project_aliases", "source_quote"],
        "properties": {
          "project": { "type": "string", "maxLength": 80 },
          "kind": { "enum": ["task", "decision", "question", "risk", "reference", "event", "context", "idea"] },
          "title": { "type": "string", "minLength": 1, "maxLength": 240 },
          "body": { "type": "string", "maxLength": 4000 },
          "confidence": { "type": "number", "minimum": 0, "maximum": 1 },
          "priority": { "enum": ["low", "normal", "high", "urgent"] },
          "status": { "enum": ["open", "needs_review"] },
          "due_at": { "type": ["string", "null"] },
          "tags": { "type": "array", "maxItems": 25, "items": { "type": "string", "maxLength": 64 } },
          "acceptance_criteria": { "type": "array", "maxItems": 25, "items": { "type": "string", "maxLength": 240 } },
          "project_aliases": { "type": "array", "maxItems": 25, "items": { "type": "string", "maxLength": 80 } },
          "source_quote": { "type": "string", "maxLength": 1000 }
        }
      }
    }
  }
}`
