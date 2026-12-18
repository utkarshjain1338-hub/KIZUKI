# ADR-0008: Markdown Storage Strategy

- **Status**: Accepted
- **Date**: 2026-12-18

## Context

KIZUKI generates structured study notes and also allows users to edit notes directly in their preferred editor (Neovim, VS Code, Obsidian, etc.). Storing notes solely inside SQLite blobs locks the user in, while storing notes solely as loose Markdown files loses version history, fast FTS5 search, and edit-conflict detection.

## Decision

Adopt a **dual-synchronized Markdown Vault + SQLite Metadata/Versions** strategy:
1. Human-readable `.md` files with deterministic YAML frontmatter live in a user-accessible local vault directory (`$XDG_DATA_HOME/kizuki/vault` by default, configurable by the user per locked `OQ-03`), confined against symlink/path-traversal escapes via Go stdlib `os.Root`.
2. SQLite stores `notes` metadata, `disk_sha256`, immutable `note_versions` snapshots, and `notes_fts` (FTS5).
3. Before writing any AI-generated update, `VaultStore` checks the disk file's `SHA-256` against `notes.disk_sha256`. On mismatch (user edited externally), KIZUKI preserves the user's file, records a `user_edit` version, and writes the AI update to a separate conflict draft.

## Alternatives Considered

1. **SQLite-only storage (export on demand)**:
   - *Rejected*: Prevents seamless editing in the user's native Linux workflow and creates lock-in.
2. **Markdown-only (no SQLite `note_versions` / FTS5)**:
   - *Rejected*: Slow search across thousands of files, fragile frontmatter parsing on every query, and no atomic version history.

## Consequences

- **Positive**: True human ownership of plain-text Markdown, zero lock-in, sub-150 ms offline FTS5 search, and guaranteed protection against silent overwrites.
- **Negative**: Requires an explicit sync/hash-check step when reading/writing notes and careful path-traversal confinement.

## Why Appropriate for KIZUKI

Directly fulfills Principles 3 (local-first), 7 (accurate content), and 10 (human control over automatically generated content).
