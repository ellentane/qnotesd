# qnotesd

`qnotesd` is a local-first capture and task-memory daemon for turning a simple desktop notes widget into reliable agent context.

The intended experience:

1. Write messy notes in the Quickshell Notes widget.
2. Stop thinking about the widget.
3. `qnotesd` durably captures, classifies, and indexes the note.
4. Codex receives a small relevant context packet automatically.
5. When Codex finishes related work, `qnotesd` records completion with evidence and optional widget confirmation.

The design spec is the source of truth for now:

- [Design Spec](docs/design-spec.md)

This repository is intentionally design-first. Implementation should not outrun the product contract.
