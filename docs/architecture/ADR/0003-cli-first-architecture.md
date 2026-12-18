# ADR-0003: CLI-First Architecture

- **Status**: Accepted
- **Date**: 2026-12-18

## Context

KIZUKI's target audience in MVP is Linux power users who study in browsers, terminals, and text editors. Building a rich GUI (React, Electron, Tauri) early risks shifting engineering effort toward UI state, packaging, and cross-platform rendering rather than core intelligence, privacy, and reliability.

## Decision

Adopt a **CLI-first architecture** (`kizuki` binary) communicating with `kizukid` over a capability-scoped local Unix domain socket (`control.sock`), supporting both human-readable terminal output and `--json` machine-readable output. When `kizukid` is stopped, read-only CLI commands may fall back to opening SQLite in read-only mode (`mode=ro&_query_only=1`), while all mutating commands require `kizukid` (exit code `3` if unreachable). No graphical frontend (React/Tauri/web UI) will be built in the MVP.

## Alternatives Considered

1. **Tauri + React Desktop App**:
   - *Rejected for MVP*: Adds WebKit/Node build complexity, higher memory footprint, and UI maintenance before the underlying domain models and learner intelligence are validated.
2. **Local Web Dashboard served by `kizukid`**:
   - *Rejected for MVP*: Exposes an HTTP port on `localhost` (increasing CSRF/DNS-rebinding surface) and violates Principle 1.

## Consequences

- **Positive**: Fast iteration on core intelligence, scriptable workflows (`--json`), tiny footprint, and clean separation of presentation (`internal/cli`) from domain logic.
- **Positive**: Any future TUI or GUI can consume the exact same Unix socket IPC contract without rewriting backend services.
- **Negative**: Less visual discoverability for non-CLI users (acceptable per MVP scope).

## Why Appropriate for KIZUKI

Matches Product Principle 1 ("CLI-first, no graphical frontend in the MVP") and keeps KIZUKI unobtrusive while studying.
