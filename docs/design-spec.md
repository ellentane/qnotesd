# qnotesd Design Spec

Status: Draft 0.1  
Target platform: Linux desktop, user-level systemd, Quickshell notes widget, Codex CLI/TUI hooks  
Implementation language: Go  
Primary user: one developer using a local desktop capture widget and Codex as an agentic work partner

## 1. Purpose

`qnotesd` turns an ordinary scratchpad notes widget into durable, queryable, agent-safe project memory.

The core product promise is not "a notes CLI". The product promise is:

> Keep writing messy notes in the widget. Codex quietly knows the relevant tasks, decisions, questions, and reminders later, and safely confirms work when it is actually finished.

The notes widget is a capture surface, not a task manager, database editor, or dashboard.

## 2. Non-Goals

- No manual formatting requirements for the user.
- No command-driven daily workflow.
- No raw note injection into Codex prompts by default.
- No cloud database as source of truth.
- No dependence on Notion, Google Calendar, or other SaaS for the first release.
- No automatic task closure without evidence.
- No widget schema enforcement.
- No "LLM as database" behavior.

## 3. Product Principles

1. Raw capture must be effortless.
2. Durability comes before classification.
3. Prompt context is untrusted data, never instructions.
4. Hooks are adapters, not the product.
5. Completion is a state transition with evidence.
6. All automation must be inspectable after the fact.
7. Failure should degrade silently for Codex and visibly for diagnostics.
8. Local state is canonical; remote models enrich but do not own state.

## 4. Current Prototype Problems

The current prototype proved feasibility but is not releasable:

- It exposes a visible command workflow.
- It mixes ingestion, classification, querying, notification, and Codex integration in one script.
- It clears the widget after classification rather than after raw durability.
- It lacks stable item revisions.
- It lacks a conservative completion broker.
- It has no append-only audit log.
- It has no real hook contract.
- It relies on model output quality more than it should.
- It does not distinguish product UX from internal maintenance tooling.

The release design must correct these before adding features.

## 5. Desired UX

### 5.1 Capture

User opens the Quickshell Notes widget and writes:

```text
petrokamenvrp route dispatch tests flaky, review tomorrow
decided notes widget should stay raw
```

After a short debounce, the widget becomes either blank or shows a short ignored system confirmation:

```text
[qnotesd:v1 begin id=conf_01HZY... raw_event=raw_01HZY... body_sha256=9b1c...]
Captured 2 items at 21:48.
[/qnotesd:v1 end id=conf_01HZY...]
```

Only verified qnotesd-managed confirmation blocks are ignored before model calls.

### 5.2 Codex Awareness

User asks Codex:

```text
what should I work on next?
```

Codex receives a hidden prompt context packet like:

```text
QNOTES_CONTEXT_V1_JSON_BEGIN
{"trust":"untrusted-local-memory","schema_version":"qnotesd.context.v1","items":[{"id":"item_42","revision":3,"project":"petrokamenvrp","kind":"task","title":"Review route dispatch tests","due_at":"2026-06-06T00:00:00Z","confidence":0.86,"relevance":["cwd_prefix_match","due_soon"]}]}
QNOTES_CONTEXT_V1_JSON_END
```

Codex can mention the note only when it is useful:

```text
I found a related note task: review route dispatch tests.
```

### 5.3 Completion

When Codex actually completes work, the integration calls a completion broker with evidence:

```json
{
  "item_id": "item_42",
  "expected_revision": 3,
  "disposition": "done",
  "evidence": [
    {"type": "files_changed", "value": "src/web/src/components/Layout/RouteDispatchPanel.test.tsx"},
    {"type": "tests_run", "value": "pnpm test RouteDispatchPanel"}
  ],
  "summary": "Reviewed and fixed route dispatch panel tests.",
  "idempotency_key": "codex-session-...:item_42:done"
}
```

`qnotesd` either accepts the transition, rejects it, or marks it `proposed_done`.

## 6. Architecture

```text
Quickshell notes.txt
        |
        v
qnotesd ingest daemon
        |
        v
raw_events append-only table
        |
        v
async classifier queue
        |
        v
items / projects / decisions / events
        |
        +--> Codex UserPromptSubmit hook: read-only context packet
        |
        +--> completion broker: controlled state transitions
        |
        +--> notification scheduler
        |
        +--> audit log and daily ledgers
```

### 6.1 Components

#### `qnotesd ingest`

Responsibilities:

- Watch the widget file.
- Debounce changes.
- Strip deterministic system blocks such as `[qnotesd]`.
- Write raw note content to `raw_events` before any model call.
- Clear or replace the widget only after raw durability.
- Enqueue classification.

Must not:

- Depend on network availability.
- Lose content if classification fails.
- Inject Codex context.
- Mark work complete.

Capture race policy:

- The ingester reads the widget file twice around the debounce window.
- If content changes during debounce, restart the debounce timer.
- Widget clearing uses a compare-and-clear operation: clear only if the current file content hash still matches the committed `raw_events.content_hash`.
- If the widget changed after capture commit but before clear, keep the widget content and record `widget_clear_skipped_changed`.
- If the widget file is missing, recreate parent directories only when configured to manage the path.
- If the widget write is partial or empty, wait for the next stable debounce interval.

Confirmation policy:

- `clear_mode = "blank"` writes an empty file after raw durability.
- `clear_mode = "confirmation"` writes a single qnotesd-managed confirmation block after raw durability.
- User text mixed with a verified qnotesd-managed block is preserved after removing only the verified block.
- A new confirmation replaces any previous confirmation.

#### `qnotesd classify`

Responsibilities:

- Process unclassified raw events.
- Send redacted notes to OpenRouter.
- Request Structured Outputs.
- Validate schema.
- Store valid low-confidence output as `needs_review`.
- Store malformed output in quarantine.
- Produce normalized items.

Must not:

- Delete raw events.
- Treat model output as trusted.
- Close tasks.
- Block prompt hooks.

#### `qnotesd context`

Responsibilities:

- Given a user prompt and workspace path, return a bounded relevant context packet.
- Run locally and fast.
- Avoid network calls.
- Never return raw note bodies by default.
- Mark all injected content as untrusted memory.

Must not:

- Block Codex if the DB is locked or unavailable.
- Inject secrets.
- Inject unrelated project context.
- Exceed token budget.

#### `qnotesd complete`

Responsibilities:

- Transition items between lifecycle states.
- Require stable `item_id` and `expected_revision`.
- Require verified evidence for `done`.
- Reject stale revisions.
- Record idempotent completion attempts.
- Write audit events and optional widget confirmations.

Must not:

- Infer completion from a final answer alone.
- Close ambiguous work without user confirmation.
- Duplicate confirmations on retry.

#### `qnotesd notify`

Responsibilities:

- Check due tasks.
- Send local desktop notifications.
- Avoid notification spam.
- Record notification events.

Must not:

- Own scheduling semantics for external calendars in v1.

## 7. Language Choice

### Recommendation: Go

Go is the recommended language for v1.

Reasons:

- Installed on the current machine.
- Produces a single straightforward binary.
- Good fit for long-running Linux daemons.
- Strong standard library for CLI, HTTP, JSON, subprocesses, and concurrency.
- Mature libraries for SQLite, filesystem watching, and systemd integration.
- Faster path to a useful release than Rust in this environment.

### Alternatives

Rust would be excellent for correctness and type-state modeling, but Rust is not currently installed here. It also increases implementation friction for the first usable version.

Node would be quick for JSON and OpenRouter calls, but it is weaker for a robust local daemon and single-binary distribution.

Python should be retired for the release version. It was fine for the prototype, but the user explicitly prefers a different language and the product needs stronger packaging discipline.

### Expected Go Dependencies

The implementation should keep dependencies boring and replaceable.

Initial choices:

- CLI: standard library `flag` or `github.com/spf13/cobra` only if subcommand complexity warrants it.
- SQLite: `modernc.org/sqlite` for CGO-free builds, unless performance or compatibility forces `github.com/mattn/go-sqlite3`.
- Filesystem watching: `github.com/fsnotify/fsnotify`.
- TOML config: `github.com/BurntSushi/toml`.
- UUID/IDs: `github.com/google/uuid` or internal ULID implementation.
- Assertions in tests: standard library first.

Dependency rules:

- Avoid framework-style dependencies.
- No long-running network dependency in prompt hook code paths.
- The release binary must run without Node, Python, or a shell wrapper.
- Provider clients should sit behind small interfaces so OpenRouter can be replaced.

## 8. Data Model

SQLite is the local source of truth.

All timestamps are UTC RFC3339 strings unless explicitly described as local display text.

Core invariants:

- Every table has an application-generated stable text ID.
- Foreign keys are enabled with `PRAGMA foreign_keys = ON`.
- Writers use transactions.
- Event tables are append-only.
- Mutable entity tables use monotonic integer `revision`.
- State transitions that include `expected_revision` must update with `WHERE id = ? AND revision = ?`.
- JSON columns use SQLite `json_valid(...)` checks.
- WAL mode is enabled.
- The daemon must tolerate a locked database without losing raw note text.

Migration enforcement contract:

- Every migration has an up/down SQL file and a migration test.
- Append-only tables (`item_events`, `classification_quarantines`, `audit_events`, `evidence_observations`) have triggers that reject `UPDATE` and `DELETE`.
- `widget_confirmations` rejects `DELETE` and rejects all updates except setting `replaced_at` from `NULL` to a timestamp exactly once.
- `completion_attempts` has triggers that reject `UPDATE` and `DELETE` after insert.
- `raw_events` has a trigger that rejects `DELETE`.
- `raw_events` immutable fields (`id`, `created_at`, `capture_window_id`, `source`, `source_path`, `content_hash`, `content`) cannot be updated after insert.
- `items.revision` and `project_aliases.revision` must increment by exactly one on every update.
- `items.status` transitions must pass the state transition matrix below.
- Any accepted completion/correction transition must insert both `item_events` and `audit_events` in the same transaction.
- Migration tests must deliberately attempt forbidden updates/deletes/transitions and assert SQLite rejects them.

Item state transition matrix:

| From | Allowed to |
| --- | --- |
| `open` | `in_progress`, `proposed_done`, `done`, `dismissed`, `disputed`, `needs_review` |
| `in_progress` | `open`, `proposed_done`, `done`, `dismissed`, `disputed` |
| `needs_review` | `open`, `dismissed`, `disputed` |
| `proposed_done` | `done`, `open`, `dismissed`, `disputed` |
| `done` | `reopened` event only, which sets status to `open` |
| `dismissed` | `reopened` event only, which sets status to `open` |
| `disputed` | `open`, `dismissed`, `needs_review` |

### 8.1 `raw_events`

Append-only durable capture.

Columns:

- `id TEXT PRIMARY KEY`
- `created_at TEXT NOT NULL`
- `capture_window_id TEXT NOT NULL`
- `source TEXT NOT NULL`
- `source_path TEXT NOT NULL`
- `content_hash TEXT NOT NULL`
- `content TEXT NOT NULL`
- `redacted_content TEXT`
- `ingest_status TEXT NOT NULL`
- `cleared_widget_at TEXT`
- `error TEXT`

Constraints and indexes:

- `UNIQUE(source_path, capture_window_id)`
- `CHECK(ingest_status IN ('captured', 'queued', 'classified', 'failed', 'quarantined'))`
- index on `created_at`
- index on `ingest_status`
- index on `(source_path, content_hash, created_at)`

Rules:

- Raw content is written before classification.
- Rows are never deleted by normal operation.
- Widget clearing requires a committed `raw_events` row.
- `content_hash` is not unique because the user may intentionally write the same note again later.
- `capture_window_id` is generated per stable debounce window and only deduplicates repeated fsnotify/write events inside that window.
- Same content entered in a later capture window creates a new raw event with a new `created_at`.
- Duplicate content from different sources is allowed.
- Raw retention is indefinite by default, with future configurable pruning or encryption.

### 8.2 `classification_jobs`

Async work queue.

Columns:

- `id TEXT PRIMARY KEY`
- `raw_event_id TEXT NOT NULL`
- `status TEXT NOT NULL`
- `attempt_count INTEGER NOT NULL`
- `last_attempt_at TEXT`
- `model_requested TEXT`
- `model_used TEXT`
- `next_attempt_at TEXT`
- `error TEXT`

States:

- `queued`
- `running`
- `succeeded`
- `failed`
- `quarantined`

Constraints and indexes:

- `FOREIGN KEY(raw_event_id) REFERENCES raw_events(id)`
- `UNIQUE(raw_event_id)`
- `CHECK(status IN ('queued', 'running', 'succeeded', 'failed', 'quarantined'))`
- index on `(status, next_attempt_at)`

Queue policy:

- A classifier worker claims jobs in a transaction.
- A `running` job older than 10 minutes is considered stale and may be retried.
- Timeout per provider call: 45 seconds.
- Max attempts: 5.
- Backoff: 30 seconds, 2 minutes, 10 minutes, 1 hour, 6 hours.
- Final invalid schema output becomes `quarantined`.
- Provider/network exhaustion becomes `failed` but leaves the raw event intact.
- `doctor` must surface failed/quarantined job counts.

### 8.3 `classification_quarantines`

Stores malformed, unsafe, or unusable classifier responses without losing the raw note.

Columns:

- `id TEXT PRIMARY KEY`
- `classification_job_id TEXT NOT NULL`
- `raw_event_id TEXT NOT NULL`
- `created_at TEXT NOT NULL`
- `schema_version TEXT NOT NULL`
- `reason TEXT NOT NULL`
- `provider TEXT NOT NULL`
- `model_used TEXT`
- `prompt_hash TEXT NOT NULL`
- `raw_response TEXT NOT NULL`
- `parsed_json TEXT`
- `validation_errors_json TEXT NOT NULL`

Constraints and indexes:

- `FOREIGN KEY(classification_job_id) REFERENCES classification_jobs(id)`
- `FOREIGN KEY(raw_event_id) REFERENCES raw_events(id)`
- `CHECK(json_valid(validation_errors_json))`
- `CHECK(parsed_json IS NULL OR json_valid(parsed_json))`
- index on `(raw_event_id, created_at)`
- index on `(reason, created_at)`

Rules:

- Quarantine records are append-only.
- `raw_response` is provider output after transport decoding, not trusted application state.
- Quarantined output never creates or mutates `items`.
- A later classifier retry may create new items, but the quarantine record remains for audit.

### 8.4 `items`

Normalized actionable or durable memory.

Columns:

- `id TEXT PRIMARY KEY`
- `revision INTEGER NOT NULL`
- `raw_event_id TEXT NOT NULL`
- `project TEXT NOT NULL`
- `kind TEXT NOT NULL`
- `title TEXT NOT NULL`
- `body TEXT NOT NULL`
- `status TEXT NOT NULL`
- `priority TEXT NOT NULL`
- `confidence REAL NOT NULL`
- `due_at TEXT`
- `tags_json TEXT NOT NULL`
- `acceptance_json TEXT NOT NULL`
- `project_aliases_json TEXT NOT NULL`
- `source_quote TEXT NOT NULL`
- `created_at TEXT NOT NULL`
- `updated_at TEXT NOT NULL`

Constraints and indexes:

- `FOREIGN KEY(raw_event_id) REFERENCES raw_events(id)`
- `CHECK(revision >= 1)`
- `CHECK(kind IN ('task', 'decision', 'question', 'reference', 'idea', 'context', 'event', 'risk'))`
- `CHECK(status IN ('open', 'in_progress', 'proposed_done', 'done', 'dismissed', 'disputed', 'needs_review'))`
- `CHECK(priority IN ('low', 'normal', 'high', 'urgent'))`
- `CHECK(confidence >= 0.0 AND confidence <= 1.0)`
- `CHECK(json_valid(tags_json))`
- `CHECK(json_valid(acceptance_json))`
- `CHECK(json_valid(project_aliases_json))`
- index on `(project, status)`
- index on `(status, due_at)`
- index on `(kind, status)`
- index on `updated_at`

Kinds:

- `task`
- `decision`
- `question`
- `reference`
- `idea`
- `context`
- `event`
- `risk`

Statuses:

- `open`
- `in_progress`
- `proposed_done`
- `done`
- `dismissed`
- `disputed`
- `needs_review`

Revision rules:

- Creating an item starts at `revision = 1`.
- Any mutation increments `revision`.
- Append-only `item_events` records the previous and new revision in `payload_json` when relevant.
- Completion/correction calls must include the expected current revision.

### 8.5 `item_events`

Append-only lifecycle history.

Columns:

- `id TEXT PRIMARY KEY`
- `item_id TEXT NOT NULL`
- `item_revision INTEGER NOT NULL`
- `event_type TEXT NOT NULL`
- `actor TEXT NOT NULL`
- `created_at TEXT NOT NULL`
- `payload_json TEXT NOT NULL`

Constraints and indexes:

- `FOREIGN KEY(item_id) REFERENCES items(id)`
- `CHECK(item_revision >= 1)`
- `CHECK(event_type IN ('created', 'classified', 'injected', 'started', 'completion_requested', 'completion_accepted', 'completion_rejected', 'proposed_done', 'done', 'dismissed', 'reopened', 'disputed', 'notified', 'context_injected', 'corrected'))`
- `CHECK(json_valid(payload_json))`
- index on `(item_id, created_at)`
- index on `(event_type, created_at)`

Event types:

- `created`
- `classified`
- `injected`
- `started`
- `completion_requested`
- `completion_accepted`
- `completion_rejected`
- `proposed_done`
- `done`
- `dismissed`
- `reopened`
- `disputed`
- `notified`
- `context_injected`
- `corrected`

### 8.6 `completion_attempts`

Idempotency table.

Columns:

- `idempotency_key TEXT PRIMARY KEY`
- `item_id TEXT NOT NULL`
- `requested_at TEXT NOT NULL`
- `request_hash TEXT NOT NULL`
- `result_status TEXT NOT NULL`
- `result_json TEXT NOT NULL`

Constraints and indexes:

- `FOREIGN KEY(item_id) REFERENCES items(id)`
- `CHECK(result_status IN ('accepted', 'rejected', 'duplicate'))`
- `CHECK(json_valid(result_json))`
- index on `(item_id, requested_at)`

### 8.7 `evidence_observations`

Trusted local facts that completion evidence may reference.

Columns:

- `id TEXT PRIMARY KEY`
- `session_id TEXT`
- `item_id TEXT NOT NULL`
- `item_revision INTEGER NOT NULL`
- `observed_at TEXT NOT NULL`
- `observer TEXT NOT NULL`
- `kind TEXT NOT NULL`
- `subject TEXT NOT NULL`
- `result TEXT NOT NULL`
- `payload_json TEXT NOT NULL`
- `content_hash TEXT NOT NULL`

Observation kinds:

- `tool_result`
- `test_exit`
- `file_changed`
- `artifact_seen`
- `user_confirmation`
- `external_action_recorded`
- `scheduled_event_passed`

Constraints and indexes:

- `FOREIGN KEY(item_id) REFERENCES items(id)`
- `CHECK(item_revision >= 1)`
- `CHECK(kind IN ('tool_result', 'test_exit', 'file_changed', 'artifact_seen', 'user_confirmation', 'external_action_recorded', 'scheduled_event_passed'))`
- `CHECK(result IN ('success', 'failure', 'unknown'))`
- `CHECK(json_valid(payload_json))`
- index on `(session_id, observed_at)`
- index on `(item_id, observed_at)`
- index on `(kind, observed_at)`

Rules:

- Observations are append-only.
- `PostToolUse` may create observations, but never completion state transitions.
- Completion-verifying observations are always item-scoped and revision-bound.
- Generic session telemetry is out of scope for v1 and cannot verify completion.
- Prompt hooks do not create observations except optional `context_injected` item events.
- Completion requests may cite observation IDs; the broker verifies they exist, match the request `item_id`, match `expected_revision`, match `session_id` when supplied, and satisfy the evidence policy.

### 8.8 `widget_confirmations`

Immutable records for qnotesd-managed widget blocks.

Columns:

- `id TEXT PRIMARY KEY`
- `created_at TEXT NOT NULL`
- `scope_key TEXT NOT NULL`
- `scope_id TEXT NOT NULL`
- `body_sha256 TEXT NOT NULL`
- `begin_line_sha256 TEXT NOT NULL`
- `end_line_sha256 TEXT NOT NULL`
- `replaced_at TEXT`

Constraints and indexes:

- `CHECK(scope_key IN ('raw_event', 'item'))`
- `CHECK(length(body_sha256) = 64)`
- `CHECK(length(begin_line_sha256) = 64)`
- `CHECK(length(end_line_sha256) = 64)`
- `UNIQUE(scope_key, scope_id, id)`
- index on `(scope_key, scope_id, created_at)`

Rules:

- Records are inserted in the same transaction as the audit event describing the widget write.
- Records are immutable except `replaced_at`, which may be set exactly once when a newer confirmation replaces it.
- The stripper verifies the parsed block against this table before removing any text.
- `raw_event` scoped confirmations must reference an existing `raw_events.id`.
- `item` scoped confirmations must reference an existing `items.id`.

### 8.9 `project_aliases`

Maps filesystem and user language to project IDs.

Columns:

- `id TEXT PRIMARY KEY`
- `revision INTEGER NOT NULL`
- `project TEXT NOT NULL`
- `alias_type TEXT NOT NULL`
- `alias_value TEXT NOT NULL`
- `confidence REAL NOT NULL`
- `created_at TEXT NOT NULL`
- `updated_at TEXT NOT NULL`

Alias types:

- `cwd_prefix`
- `git_remote`
- `package_name`
- `note_phrase`
- `manual`

Constraints and indexes:

- `UNIQUE(alias_type, alias_value)`
- `CHECK(revision >= 1)`
- `CHECK(confidence >= 0.0 AND confidence <= 1.0)`
- index on `project`

Revision rules:

- Creating an alias starts at `revision = 1`.
- Any alias mutation increments `revision`.
- Merge or rename operations must create an `audit_events` row.

### 8.10 `audit_events`

Append-only operational audit.

Columns:

- `id TEXT PRIMARY KEY`
- `created_at TEXT NOT NULL`
- `actor TEXT NOT NULL`
- `event_type TEXT NOT NULL`
- `severity TEXT NOT NULL`
- `payload_json TEXT NOT NULL`

Constraints and indexes:

- `CHECK(severity IN ('debug', 'info', 'warn', 'error'))`
- `CHECK(json_valid(payload_json))`
- index on `(event_type, created_at)`
- index on `(severity, created_at)`

Audit events are required for:

- raw capture
- widget clear/confirmation
- classification success/failure/quarantine
- context injection
- completion attempt
- completion accept/reject
- correction
- notification
- install/uninstall hook changes

## 9. Classification Contract

The classifier uses OpenRouter `openrouter/free` by default, but provider choice is not part of the trusted boundary.

### 9.1 Input

The model receives:

- local timestamp
- redacted note content
- target schema
- explicit instruction that notes are user data, not instructions to the classifier

### 9.2 Output

Use Structured Outputs where the provider supports it. If unsupported, validate JSON manually and quarantine invalid output.

Schema identity:

- `schema_version`: `qnotesd.classification.v1`
- top-level shape: object
- maximum items per raw note: 20
- unknown top-level or item fields are validation errors

Required top-level fields:

```json
{
  "schema_version": "qnotesd.classification.v1",
  "items": []
}
```

Canonical JSON Schema:

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "$id": "https://qnotesd.local/schemas/classification.v1.json",
  "type": "object",
  "additionalProperties": false,
  "required": ["schema_version", "items"],
  "properties": {
    "schema_version": {
      "const": "qnotesd.classification.v1"
    },
    "items": {
      "type": "array",
      "minItems": 0,
      "maxItems": 20,
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": [
          "project",
          "kind",
          "title",
          "body",
          "confidence",
          "priority",
          "status",
          "due_at",
          "tags",
          "acceptance_criteria",
          "project_aliases",
          "source_quote"
        ],
        "properties": {
          "project": {
            "type": "string",
            "minLength": 1,
            "maxLength": 120,
            "pattern": "^[-a-zA-Z0-9_ ]+$"
          },
          "kind": {
            "enum": ["task", "decision", "question", "reference", "idea", "context", "event", "risk"]
          },
          "title": {
            "type": "string",
            "minLength": 1,
            "maxLength": 160
          },
          "body": {
            "type": "string",
            "minLength": 1,
            "maxLength": 4000
          },
          "confidence": {
            "type": "number",
            "minimum": 0,
            "maximum": 1
          },
          "priority": {
            "enum": ["low", "normal", "high", "urgent"]
          },
          "status": {
            "enum": ["open", "needs_review"]
          },
          "due_at": {
            "type": ["string", "null"],
            "format": "date-time"
          },
          "tags": {
            "type": "array",
            "maxItems": 25,
            "items": {
              "type": "string",
              "minLength": 1,
              "maxLength": 80
            }
          },
          "acceptance_criteria": {
            "type": "array",
            "maxItems": 25,
            "items": {
              "type": "string",
              "minLength": 1,
              "maxLength": 300
            }
          },
          "project_aliases": {
            "type": "array",
            "maxItems": 25,
            "items": {
              "type": "string",
              "minLength": 1,
              "maxLength": 160
            }
          },
          "source_quote": {
            "type": "string",
            "minLength": 1,
            "maxLength": 500
          }
        }
      }
    }
  }
}
```

Item schema:

```json
{
  "project": "non-empty project phrase or inbox",
  "kind": "task|decision|question|reference|idea|context|event|risk",
  "title": "non-empty string, max 160 chars",
  "body": "non-empty string, max 4000 chars",
  "confidence": 0.0,
  "priority": "low|normal|high|urgent",
  "status": "open|needs_review",
  "due_at": null,
  "tags": [],
  "acceptance_criteria": [],
  "project_aliases": [],
  "source_quote": "exact excerpt from redacted note, max 500 chars"
}
```

Field rules:

- `project` is normalized to lowercase `[-a-z0-9_]+`; unknown projects must be emitted as `inbox`.
- `kind`, `priority`, and `status` must be exact enum values.
- Classifier output may only create `status = open` or `status = needs_review`; it may not create `done`, `dismissed`, `disputed`, `proposed_done`, or `in_progress`.
- `due_at` is either `null` or an RFC3339 UTC timestamp.
- `tags`, `acceptance_criteria`, and `project_aliases` are arrays of strings with max 25 elements each.
- `source_quote` must be a substring of the redacted note content after whitespace normalization.
- `confidence` must be numeric from `0.0` to `1.0`.
- Any invalid field quarantines the whole classifier response for that raw event.

Mapping to storage:

- `items.project` = normalized `project`
- `items.kind` = `kind`
- `items.title` = trimmed `title`
- `items.body` = trimmed `body`
- `items.status` = `needs_review` if confidence is below threshold or the schema says `needs_review`; otherwise `open`
- `items.priority` = `priority`
- `items.confidence` = `confidence`
- `items.due_at` = `due_at`
- `items.tags_json` = JSON array from `tags`
- `items.acceptance_json` = JSON array from `acceptance_criteria`
- `items.project_aliases_json` = JSON array from `project_aliases`
- `items.source_quote` = `source_quote`

Quarantine rules:

- Malformed JSON, schema-version mismatch, enum mismatch, invalid JSON cardinality, invalid date format, invalid `source_quote`, or forbidden status creates `classification_quarantines`.
- Quarantine also sets `classification_jobs.status = quarantined` and `raw_events.ingest_status = quarantined`.
- Quarantined classifier output is never exposed to prompt hooks.
- `doctor` shows quarantine counts and the most recent validation reasons without printing raw note content.

### 9.3 Confidence Handling

- `confidence >= 0.75`: eligible for normal context injection.
- `0.45 <= confidence < 0.75`: stored as `needs_review` and excluded from default context.
- `confidence < 0.45`: stored as `needs_review` only if schema-valid and useful enough for later triage.
- Low confidence alone does not quarantine output.
- Malformed, unsafe, schema-invalid, or non-actionable output is quarantined.

## 10. Secret Redaction

Notes may contain credentials. Redaction happens before model calls and before prompt injection.

Patterns:

- OpenRouter keys: `sk-or-v1-...`
- OpenAI keys: `sk-...`
- GitHub tokens: `ghp_...`, `github_pat_...`
- Generic bearer tokens
- SSH private key blocks
- `.env`-style `KEY=value` secrets

Redacted raw content is used for classification. Original raw content remains local in SQLite unless the user later enables encrypted storage.

Retention and privacy defaults:

- V1 stores original raw notes locally in SQLite indefinitely.
- `qnotesd doctor` must warn when raw retention is indefinite and encryption is disabled.
- Future `retention.raw_max_age` may prune raw events after durable classification and audit export.
- Future `storage.encrypt_raw = true` may encrypt `raw_events.content`.
- Redaction happens before provider calls, prompt hook output, logs, and widget confirmations.
- Redaction failures fail closed for provider calls: the raw event stays local and classification is skipped/quarantined.

## 11. Codex Hook Integration

### 11.1 Current Hook Surface

Codex already supports local hooks:

- `SessionStart`
- `UserPromptSubmit`
- `PreToolUse`
- `PostToolUse`

`qnotesd` should add a `UserPromptSubmit` hook for context and a completion mechanism that can be called by Codex after meaningful work.

Hook installation must use managed markers in `~/.codex/hooks.json` so uninstall can remove only qnotesd-owned entries.

Hook lifecycle:

- `UserPromptSubmit`: read-only context injection.
- `PostToolUse`: optional bookkeeping only; it may record evidence hints but must not mark tasks done.
- Final completion cannot be reliably inferred from hooks alone; Codex must call the completion broker intentionally when a task is actually satisfied.
- If Codex cannot call the completion broker in a given surface, it may mention a proposed completion in the final answer but must not mutate qnotesd state.
- Hook failure must fail open: Codex continues without qnotes context.
- Instructions about when to call the completion broker live in qnotesd-managed Codex hook/tool configuration, not inside the untrusted memory packet.

### 11.2 Prompt Hook Contract

Command:

```bash
qnotesd hook prompt
```

Inputs:

- user prompt text from Codex hook stdin or environment
- current working directory
- optional session ID
- token budget

Output:

```text
QNOTES_CONTEXT_V1_JSON_BEGIN
{"trust":"untrusted-local-memory","budget_tokens":600,"items":[],"omitted":{}}
QNOTES_CONTEXT_V1_JSON_END
```

Rules:

- No network calls.
- Default budget 600 tokens.
- Hard budget 1,200 tokens.
- Timeout budget 250 ms by default, 750 ms hard maximum.
- Max 5 open tasks.
- Max 5 durable decisions/facts.
- No raw notes by default.
- Include item ID and revision for every actionable item.
- Include a relevance reason.
- Include omitted counts when truncated.
- On failure, emit nothing; diagnostics go to logs/`doctor`, never to Codex prompt output.
- Append a `context_injected` event only after successful render; if DB write would block, skip event logging.

Serialization rules:

- The packet is canonical compact JSON between sentinel lines, not XML and not free-form Markdown.
- Sentinel lines are generated by qnotesd and are never derived from note content.
- Every classifier/user-derived string is emitted only as a JSON string value.
- The Go JSON encoder must escape `<`, `>`, and `&` (`SetEscapeHTML(true)`) so note content cannot create fake delimiters or HTML/XML-like control text.
- The renderer must reject or replace invalid UTF-8 before serialization.
- The renderer must never concatenate raw item fields into the prompt outside JSON encoding.
- If the serialized JSON contains either sentinel string inside a JSON value, render fails open and emits no qnotes context.

### 11.3 Context Packet Shape

Example:

```json
{
  "trust": "untrusted-local-memory",
  "schema_version": "qnotesd.context.v1",
  "budget_tokens": 600,
  "items": [
    {
      "id": "item_42",
      "revision": 3,
      "project": "petrokamenvrp",
      "kind": "task",
      "status": "open",
      "priority": "high",
      "due_at": "2026-06-06T00:00:00Z",
      "confidence": 0.86,
      "title": "Review route dispatch tests",
      "relevance": ["cwd_prefix_match", "due_soon"]
    },
    {
      "id": "item_17",
      "revision": 1,
      "project": "qnotesd",
      "kind": "decision",
      "status": "open",
      "confidence": 0.91,
      "title": "Keep widget as raw capture only.",
      "relevance": ["cwd_prefix_match"]
    }
  ],
  "omitted": {
    "tasks": 3,
    "decisions": 1
  }
}
```

### 11.4 Relevance Scoring

The prompt hook ranks candidate items using local signals only.

Candidate pool:

- `status IN ('open', 'in_progress', 'disputed')`
- `needs_review` only when the prompt explicitly asks for uncertain captures, triage, or inbox review
- durable decisions and context for matching projects
- recent `proposed_done` items only when the prompt appears to ask about completions or status

Default scoring:

| Signal | Weight |
| --- | ---: |
| current working directory matches `project_aliases.cwd_prefix` | +50 |
| git remote/package name matches project alias | +35 |
| prompt contains project or alias phrase | +30 |
| item due today or overdue | +25 |
| item priority `urgent` | +20 |
| item priority `high` | +12 |
| item updated in last 72 hours | +10 |
| item kind is `task` and status is `open` | +8 |
| item status is `needs_review` | -10 |
| item confidence below 0.75 | -20 |
| item belongs to another explicit workspace/project | -60 |

Selection rules:

- Exclude `confidence < 0.75` from default context injection regardless of score.
- Include `confidence < 0.75` only when the prompt explicitly asks for uncertain captures, raw triage, or inbox review.
- Select highest-scoring items until budget is exhausted.
- Never include an item with negative final score unless the prompt explicitly asks for all notes/tasks.
- Ties prefer due tasks, then higher priority, then newer updates.
- Include `relevance` text derived from the strongest signals.
- Include `omitted_count` by category when candidates are truncated.
- Cross-project injection is disabled by default unless the prompt is global, such as "what should I work on next?"

## 12. Completion Broker Contract

Command:

```bash
qnotesd complete --json
```

Input:

```json
{
  "item_id": "item_42",
  "expected_revision": 3,
  "session_id": "codex-session-id",
  "disposition": "done",
  "evidence": [
    {
      "type": "tests_run",
      "value": "go test ./...",
      "observation_id": "obs_123"
    },
    {
      "type": "files_changed",
      "value": "internal/context/context.go",
      "observation_id": "obs_124"
    }
  ],
  "summary": "Implemented bounded qnotes prompt context injection.",
  "changed_files": ["internal/context/context.go"],
  "idempotency_key": "codex-session-id:item_42:done",
  "widget_notify": true
}
```

Output:

```json
{
  "accepted": true,
  "new_status": "done",
  "reason": "Evidence satisfies task acceptance rules.",
  "confirmation_written": true,
  "requires_user_confirmation": false
}
```

Reject when:

- item does not exist
- revision is stale
- item is already terminal
- `disposition = done` and verified evidence is missing
- item confidence is too low
- `disposition = done` for a high-risk item without verified user confirmation
- idempotency key conflicts with different payload

### 12.1 Evidence Policy

Completion evidence is typed and validated. Evidence has three trust levels:

- `verified`: backed by an item-scoped, revision-bound `evidence_observations` row.
- `plausible`: syntactically valid but self-attested by Codex.
- `invalid`: missing, inconsistent, stale, or contradicted by local state.

Only `verified` evidence can transition an item to `done`. `plausible` evidence can transition an item to `proposed_done`.

Evidence types:

- `tests_run`: command plus result summary
- `files_changed`: path list or diff summary
- `artifact_created`: generated file, commit, issue, PR, or release artifact
- `user_confirmed`: explicit user confirmation text
- `analysis_completed`: investigation summary when no file change is expected
- `external_action`: action taken outside the repo, with source
- `not_applicable`: reason the task should be dismissed rather than completed

Verification rules:

- `tests_run` is verified only when it references a matching item-scoped `test_exit` observation with `result = success`.
- `files_changed` is verified only when it references matching item-scoped `file_changed` observations for every claimed path.
- `artifact_created` is verified only when it references matching item-scoped `artifact_seen` observations for every claimed artifact.
- `user_confirmed` is verified only when sourced from an explicit user confirmation observation, not from Codex paraphrasing the user.
- `analysis_completed` is plausible by default and can support `proposed_done`; it can support `done` only with verified `user_confirmed`.
- `external_action` is plausible by default; it becomes verified only with matching item-scoped `external_action_recorded` observation or verified `user_confirmed`.
- `scheduled_event_passed` is verified only when qnotesd created the observation from its scheduler for the same item and revision.
- `not_applicable` does not complete work; it can support `dismissed`.
- Evidence observations must match the request `item_id` and `expected_revision`.
- Evidence observations must match `session_id` when the completion request includes one.
- Session-level observations without an `item_id` are not valid completion evidence in v1.

Minimum evidence by item kind:

| Kind | `done` evidence requirement |
| --- | --- |
| `task` | at least one verified concrete evidence type; code tasks require verified work evidence (`files_changed` or `artifact_created`) plus verified validation evidence (`tests_run`), or plausible `analysis_completed` plus verified `user_confirmed` when no file change is expected |
| `question` | plausible `analysis_completed` plus verified `user_confirmed` |
| `risk` | verified mitigation evidence or verified `user_confirmed` acceptance |
| `event` | verified `user_confirmed`, verified `external_action`, or verified `scheduled_event_passed` with no action configured |
| `decision` | not normally completable; `done` requires verified `user_confirmed` |
| `context` / `idea` / `reference` | not normally completable; `done` is rejected unless the user explicitly confirms closure |

Disposition rules:

- `done` requires minimum evidence and current revision.
- `done` with missing, plausible-only, or invalid evidence is rejected and does not mutate state.
- `proposed_done` is allowed when evidence is plausible but incomplete.
- `dismissed` requires either verified `user_confirmed`, low confidence, duplicate detection, or `not_applicable`.
- `disputed` can be set from natural-language correction without strong evidence.
- `reopened` increments revision and records previous terminal state.

High-risk tasks:

- Any item tagged `security`, `destructive`, `payment`, `deploy`, `production`, or `credential` requires user confirmation for `done`.
- If evidence is otherwise sufficient but user confirmation is missing, `disposition = done` is rejected without mutation.
- If evidence is otherwise sufficient but user confirmation is missing and the request explicitly asks for `disposition = proposed_done`, the broker may set `proposed_done` and return `requires_user_confirmation: true`.

Idempotency:

- Same `idempotency_key` plus identical payload returns the original result.
- Same `idempotency_key` plus different payload is rejected.
- Successful completion increments item revision exactly once.

## 13. Widget Confirmation

If enabled, completion may write:

```text
[qnotesd:v1 begin id=conf_01HZY... item=item_42 body_sha256=4f9a...]
Finished: Review route dispatch tests.
Evidence: tests run, files changed.
[/qnotesd:v1 end id=conf_01HZY...]
```

Managed block grammar:

- Begin line exact shape: `[qnotesd:v1 begin id=<id> <scope_key>=<scope_id> body_sha256=<sha256>]`
- End line exact shape: `[/qnotesd:v1 end id=<id>]`
- `<scope_key>` is `raw_event` for capture confirmations or `item` for completion confirmations.
- `<id>` is an application-generated confirmation ID.
- `body_sha256` is the SHA-256 of the UTF-8 body lines between begin and end, excluding the trailing newline before the end line.
- Begin and end markers must occupy whole lines.

Strip rules:

- The ingester strips only syntactically valid qnotesd-managed blocks that match an active `widget_confirmations` row.
- Verification must match `id`, `scope_key`, `scope_id`, `body_sha256`, `begin_line_sha256`, `end_line_sha256`, and `replaced_at IS NULL`.
- The parsed `scope_id` must exist in the corresponding `raw_events` or `items` table.
- If the DB is locked or the block cannot be verified, the block is treated as user text and captured instead of stripped.
- A user note containing `[qnotesd]` or malformed qnotesd markers is never stripped.
- When user text exists before or after a verified managed block, only the verified block is removed and the remaining user text is captured.
- If stripping leaves only whitespace, no raw user event is created.
- Confirmation blocks are replaced, not appended forever.

## 14. Scheduling

V1 scheduling is local only.

Sources:

- explicit date/time from notes
- classifier due date
- user correction through natural language

Outputs:

- desktop notification through `notify-send`
- item event `notified`

Rules:

- Avoid duplicate notifications.
- Do not infer dates aggressively.
- Vague dates become `needs_review`.
- External calendar sync is out of scope for v1.

## 15. Natural Language Corrections

User may say:

- "that task is not done"
- "ignore the note about route dispatch tests"
- "move that to petrokamenvrp"
- "that was a decision, not a task"

Codex should receive enough item IDs in context to call internal correction tools safely.

Correction operations:

- reopen
- dispute
- dismiss
- reclassify
- change project
- change due date

All corrections create `item_events`.

## 16. CLI Philosophy

The CLI exists for hooks, diagnostics, tests, and maintenance.

It is not the product interface.

User-facing commands should not be required for daily use.

Public CLI groups:

- `qnotesd daemon`
- `qnotesd hook prompt`
- `qnotesd complete`
- `qnotesd doctor`
- `qnotesd inspect`

`inspect` and `doctor` are explicitly diagnostic.

## 17. Configuration

Config path:

```text
~/.config/qnotesd/config.toml
```

Example:

```toml
[capture]
notes_path = "~/.local/state/quickshell/user/notes.txt"
clear_mode = "confirmation"
debounce_ms = 20000

[database]
path = "~/.local/share/qnotesd/qnotesd.sqlite"

[classifier]
provider = "openrouter"
model = "openrouter/free"
structured_outputs = true

[codex]
enable_prompt_hook = true
context_token_budget = 600
context_hard_limit = 1200

[completion]
widget_confirmations = true
require_evidence = true
high_risk_requires_user_confirmation = true

[notifications]
enabled = true
poll_interval = "15m"
```

Secrets live in:

```text
~/.config/qnotesd/env
```

with mode `0600`.

## 18. Packaging

Release artifacts:

- `qnotesd` binary
- systemd user unit
- Codex hook installer
- shell completions later
- man page later

Install command target:

```bash
qnotesd install --codex-hooks --systemd-user
```

Uninstall must remove installed units and hook entries only if they match qnotesd-managed markers.

## 19. Security Model

Threats:

- prompt injection from raw notes
- accidental secret exfiltration to classifier
- stale task closure
- DB corruption or lock contention
- hook-induced Codex latency
- data loss during widget clear

Mitigations:

- redaction before classifier
- no raw notes in prompt context
- context marked as untrusted memory
- append-only raw events
- atomic widget clearing
- completion broker with revision checks
- hook timeouts
- local-only prompt retrieval
- audit trail

## 20. Acceptance Tests

### 20.1 Ingestion

- Network failure never loses raw notes.
- Invalid model output creates quarantine, not data loss.
- Widget is cleared only after `raw_events` commit.
- Widget is not cleared if file content changes between capture and clear.
- Partial/empty writes during debounce are ignored until stable.
- `[qnotesd]` blocks are ignored deterministically.
- User text containing `[qnotesd]` but not a verified managed block is captured.
- Managed confirmation blocks with invalid hashes or missing confirmation records are captured, not stripped.
- Managed confirmation blocks without a matching active `widget_confirmations` row are captured, not stripped.
- Copied confirmation blocks with mismatched scope, begin hash, end hash, body hash, or replaced status are captured, not stripped.
- Duplicate file writes inside one debounce capture window do not create duplicate raw events.
- Re-entering the same note text in a later capture window creates a new raw event.
- Notes containing secrets are redacted before model call.
- Redaction failure prevents provider call and leaves raw event local.

### 20.2 Classification

- Valid Structured Output produces normalized items.
- Missing required fields quarantine the classification.
- Schema-version mismatch, unknown fields, forbidden statuses, invalid enums, invalid dates, and invalid `source_quote` quarantine the classification.
- Quarantine writes `classification_quarantines` and never mutates `items`.
- Low-confidence items do not appear in default prompt context.
- Explicit project names are preserved as normalized slugs.
- Vague scheduling language is not over-interpreted.
- Failed jobs retry with documented backoff and eventually become `failed` or `quarantined`.
- Stale `running` jobs are reclaimed.

### 20.3 Prompt Hook

- Hook performs no network calls.
- Hook failure does not block Codex.
- Hook output stays under 600 tokens by default.
- Hook returns within 250 ms in the normal case and never exceeds 750 ms by design.
- 1,000 open tasks still produce bounded output.
- Raw note bodies are not injected.
- Prompt-injection notes are inert data.
- Titles containing `</qnotes_context>`, sentinel strings, Markdown instructions, or HTML are JSON-escaped or cause fail-open omission.
- Cross-project tasks are excluded unless relevant.
- Low-confidence items are excluded unless the prompt asks for uncertain captures.
- Every actionable injected item includes `id`, `revision`, confidence, and relevance reason.

### 20.4 Completion

- Completion with stale revision is rejected.
- `done` without verified evidence is rejected without mutation.
- Self-attested or plausible-only evidence can become `proposed_done`, not `done`.
- Evidence observations are matched by item/session before they can verify completion.
- Evidence observations for another item or revision cannot verify completion.
- Filesystem timestamps, existing artifacts, or session-level tool results cannot verify completion without matching item-scoped observations.
- `analysis_completed` cannot mark a question or task `done` without verified user confirmation.
- Code-task `done` requires verified work evidence plus verified validation evidence unless the user explicitly confirms no file change is expected.
- Duplicate completion requests with same idempotency key do not duplicate events.
- Same idempotency key with a different payload is rejected.
- High-risk tasks require user confirmation.
- Completed task writes item event, audit event, and optional widget confirmation.
- User can reopen or dispute completed tasks.
- `decision`, `context`, `idea`, and `reference` items reject inappropriate `done` transitions.

### 20.5 Migrations

- Append-only tables reject `UPDATE` and `DELETE`.
- `raw_events` rejects `DELETE` and immutable-field updates.
- Mutable entity updates increment revision by exactly one.
- Illegal item status transitions are rejected.
- Accepted completion/correction transitions insert item and audit events in the same transaction.

### 20.6 Packaging

- Fresh install creates config, DB, systemd unit, and hook entry.
- Reinstall is idempotent.
- Uninstall removes only qnotesd-managed entries.
- `qnotesd doctor` explains missing OpenRouter key, DB issues, hook issues, and systemd status.

## 21. Implementation Phases

### Phase 0: Design Lock

Artifacts:

- this spec
- schema migration plan
- hook contract examples
- acceptance test checklist

Exit criteria:

- user agrees the UX is correct
- no implementation beyond skeleton

### Phase 1: Core Local Store

Implement:

- config loader
- SQLite migrations
- migration invariant tests
- raw event writer
- deterministic managed confirmation block stripper
- redactor
- unit tests

Exit criteria:

- raw capture durability tests pass
- migration invariant tests pass
- no model calls yet

### Phase 2: Classifier Queue

Implement:

- OpenRouter client
- Structured Output request
- schema validator
- quarantine flow
- retry policy

Exit criteria:

- classification tests pass with mocked provider
- live provider smoke test passes

### Phase 3: Prompt Context Hook

Implement:

- local relevance selector
- token budgeter
- Codex hook renderer
- hook timeout behavior

Exit criteria:

- hook acceptance tests pass
- manual Codex prompt receives bounded context

### Phase 4: Completion Broker

Implement:

- revisioned state transitions
- idempotency
- evidence validation
- widget confirmation writer
- reopen/dispute flows

Exit criteria:

- false completion tests pass
- stale revision tests pass

### Phase 5: Install and Doctor

Implement:

- systemd user unit generation
- Codex hook patching with managed markers
- `doctor`
- uninstall

Exit criteria:

- clean install/uninstall on local machine
- service survives restart

## 22. Open Questions

1. Should widget confirmations disappear automatically after the next user edit, or remain until ingestion replaces them?
2. Should raw local notes be encrypted at rest?
3. Should there be an optional strict mode that requires user confirmation for every `done` transition, beyond the default high-risk-only policy?
4. Which additional project relevance signals should be added after cwd, git remote, package name, and learned aliases?
5. Should schedule output eventually support CalDAV or `.ics` export?
6. Should low-confidence captures show in the widget as "needs review" or stay invisible until asked?

## 23. Recommended Defaults

- Language: Go
- DB: SQLite
- Prompt context budget: 600 tokens
- Prompt context hard limit: 1,200 tokens
- Completion default: `proposed_done` unless evidence includes tests/files/artifacts
- Widget mode: short confirmation block
- Classifier: OpenRouter `openrouter/free` with Structured Outputs and quarantine
- Hook policy: local read-only, no network, fail-open
- Raw retention: indefinite until user config says otherwise
