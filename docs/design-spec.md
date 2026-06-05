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
[qnotesd]
Captured 2 items at 21:48.
```

The `[qnotesd]` block is ignored deterministically before any model call.

### 5.2 Codex Awareness

User asks Codex:

```text
what should I work on next?
```

Codex receives a hidden prompt context packet like:

```text
<qnotes_context trust="untrusted-local-memory" source="qnotesd">
Open task:
- id: item_42
  revision: 3
  project: petrokamenvrp
  title: Review route dispatch tests
  due: 2026-06-06
  confidence: 0.86
  relevance: active workspace and due soon
</qnotes_context>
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

#### `qnotesd classify`

Responsibilities:

- Process unclassified raw events.
- Send redacted notes to OpenRouter.
- Request Structured Outputs.
- Validate schema.
- Store low-confidence or malformed output in quarantine.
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
- Require evidence for `done`.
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

## 8. Data Model

SQLite is the local source of truth.

### 8.1 `raw_events`

Append-only durable capture.

Columns:

- `id TEXT PRIMARY KEY`
- `created_at TEXT NOT NULL`
- `source TEXT NOT NULL`
- `source_path TEXT NOT NULL`
- `content_hash TEXT NOT NULL`
- `content TEXT NOT NULL`
- `redacted_content TEXT`
- `ingest_status TEXT NOT NULL`
- `cleared_widget_at TEXT`
- `error TEXT`

Rules:

- Raw content is written before classification.
- Rows are never deleted by normal operation.
- Widget clearing requires a committed `raw_events` row.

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
- `error TEXT`

States:

- `queued`
- `running`
- `succeeded`
- `failed`
- `quarantined`

### 8.3 `items`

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
- `source_quote TEXT NOT NULL`
- `created_at TEXT NOT NULL`
- `updated_at TEXT NOT NULL`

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

### 8.4 `item_events`

Append-only lifecycle history.

Columns:

- `id TEXT PRIMARY KEY`
- `item_id TEXT NOT NULL`
- `item_revision INTEGER NOT NULL`
- `event_type TEXT NOT NULL`
- `actor TEXT NOT NULL`
- `created_at TEXT NOT NULL`
- `payload_json TEXT NOT NULL`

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

### 8.5 `completion_attempts`

Idempotency table.

Columns:

- `idempotency_key TEXT PRIMARY KEY`
- `item_id TEXT NOT NULL`
- `requested_at TEXT NOT NULL`
- `result_status TEXT NOT NULL`
- `result_json TEXT NOT NULL`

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

Required item fields:

- `project`
- `kind`
- `title`
- `body`
- `confidence`
- `priority`
- `status`
- `due_at`
- `tags`
- `acceptance_criteria`
- `source_quote`

### 9.3 Confidence Handling

- `confidence >= 0.75`: eligible for normal context injection.
- `0.45 <= confidence < 0.75`: stored but marked uncertain.
- `confidence < 0.45`: stored as `needs_review` or quarantined.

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

## 11. Codex Hook Integration

### 11.1 Current Hook Surface

Codex already supports local hooks:

- `SessionStart`
- `UserPromptSubmit`
- `PreToolUse`
- `PostToolUse`

`qnotesd` should add a `UserPromptSubmit` hook for context and a completion mechanism that can be called by Codex after meaningful work.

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
<qnotes_context trust="untrusted-local-memory" budget="600">
...
</qnotes_context>
```

Rules:

- No network calls.
- Default budget 600 tokens.
- Hard budget 1,200 tokens.
- Max 5 open tasks.
- Max 5 durable decisions/facts.
- No raw notes by default.
- Include item ID and revision for every actionable item.
- Include a relevance reason.
- Include omitted counts when truncated.
- On failure, emit nothing or a short diagnostic comment that does not block Codex.

### 11.3 Context Packet Shape

Example:

```text
<qnotes_context trust="untrusted-local-memory">
Relevant open tasks:
- id=item_42 rev=3 project=petrokamenvrp priority=high due=2026-06-06 confidence=0.86
  title: Review route dispatch tests
  relevance: current workspace path matches project and task is due soon

Durable decisions:
- id=item_17 rev=1 project=qnotesd confidence=0.91
  decision: Keep widget as raw capture only.

If you complete a listed task, call the completion broker with id, revision, and evidence.
</qnotes_context>
```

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
    {"type": "tests_run", "value": "go test ./..."},
    {"type": "files_changed", "value": "internal/context/context.go"}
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
- evidence is missing
- item confidence is too low
- disposition is high risk and needs user confirmation
- idempotency key conflicts with different payload

## 13. Widget Confirmation

If enabled, completion may write:

```text
[qnotesd]
Finished: Review route dispatch tests.
Evidence: tests run, files changed.
```

The ingester must strip `[qnotesd]` blocks before model calls and before raw user event creation.

Confirmation blocks should be replaced, not appended forever.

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
- `[qnotesd]` blocks are ignored deterministically.
- Duplicate file writes do not create duplicate raw events.
- Notes containing secrets are redacted before model call.

### 20.2 Classification

- Valid Structured Output produces normalized items.
- Missing required fields quarantine the classification.
- Low-confidence items do not appear in default prompt context.
- Explicit project names are preserved as normalized slugs.
- Vague scheduling language is not over-interpreted.

### 20.3 Prompt Hook

- Hook performs no network calls.
- Hook failure does not block Codex.
- Hook output stays under 600 tokens by default.
- 1,000 open tasks still produce bounded output.
- Raw note bodies are not injected.
- Prompt-injection notes are inert data.
- Cross-project tasks are excluded unless relevant.

### 20.4 Completion

- Completion with stale revision is rejected.
- Completion without evidence is rejected or becomes `proposed_done`.
- Duplicate completion requests with same idempotency key do not duplicate events.
- High-risk tasks require user confirmation.
- Completed task writes item event, audit event, and optional widget confirmation.
- User can reopen or dispute completed tasks.

### 20.5 Packaging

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
- raw event writer
- deterministic `[qnotesd]` block stripper
- redactor
- unit tests

Exit criteria:

- raw capture durability tests pass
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
3. Should Codex completion require explicit user confirmation for all tasks at first?
4. Should project relevance be based on cwd, git remote, package name, or learned aliases?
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
