# AGENTS.md — KIZUKI Engineering Rules

This file defines persistent, project-specific engineering rules for all human and AI contributors (including OpenCode) working in `/home/naruto/KIZUKI`.

---

## 1. Project Identity & Scope

- **KIZUKI (気づき)** is a Linux-first, CLI-driven Personal Learning Intelligence System.
- **Architectural Style**: Go modular monolith (`kizukid` daemon + thin `kizuki` CLI + `kizuki-native-host` shim) + TypeScript WebExtensions MV3 browser extension.
- **Explicit Non-Goals (MVP)**: No React/web frontend, no Tauri/Electron, no microservices, no custom ML model training, no mandatory Python runtime in the MVP critical path.

---

## 2. Architectural & Package Boundaries

1. **Follow `docs/architecture/LLD.md` dependency direction**:
   - `internal/domain` imports **only** Go stdlib.
   - `internal/content` and `internal/learner` **must never import each other**. Coordinate via persisted events/read models or orchestration in `internal/app`.
   - `internal/cli` and `extension/` must contain **zero business logic** (presentation, parsing, and thin privacy pre-filtering only).
   - `internal/app` is the sole composition root — **no DI frameworks**, **no `init()` magic**, **no global mutable state**.
2. **Offline & Async Invariant**:
   - Activity collection (`POST /v1/events`, `kizuki capture`, `kizuki ingest`) and session management **must never** perform synchronous AI calls and **must** continue working when all AI providers are disabled or unreachable.
3. **Human Control Invariant**:
   - Generated notes default to `draft`. Never silently overwrite a user-edited Markdown file on disk; always verify `disk_sha256` and fall back to a conflict draft + immutable `note_versions` entry.

---

## 3. Learner Intelligence Rules

1. **Never conflate**:
   - `explicit_user` preference (`confidence = 1.0`, always wins)
   - `implicit_obs` behavioral observation (decays over time)
   - `topic_familiarity` (exposure estimate, capped `< 0.70` without mastery evidence)
   - `mastery_evidence` (requires `self_reported` or `verified_check` — **never** inferred from reading time or revisit count)
2. Every `knowledge_gaps` hypothesis and `revision_recommendations` item **must** include a non-empty, human-readable explanation (`rationale` / `reason_summary`).
3. Never generate psychological profiles, personality labels, or medical/cognitive diagnoses.

---

## 4. Security & Privacy Rules (Non-Negotiable)

1. **No Unauthenticated TCP Listeners & Dual-Socket Isolation**: Local IPC uses capability-scoped `0600` Unix domain sockets (`ingest.sock` for `kizuki-native-host` limited to event ingestion & policy sync; `control.sock` for `kizuki` CLI) with `SO_PEERCRED` UID verification.
2. **Defense-in-Depth Privacy Filtering**: Enforce allowlist-first capture, URL exclusions, private/loopback IP blocks, incognito drop, and sensitive query-param scrubbing in **both** the browser extension (domain/glob only, no JS `RegExp` ReDoS) and `kizukid` (RE2 regexes allowed). Never store raw full-page browsing history.
3. **Prompt Injection & Untrusted Content**:
   - Strip hidden DOM elements, scripts, and styles before extraction.
   - Wrap untrusted webpage text in explicit delimited blocks separated from `SystemPrompt`.
   - Validate all AI outputs against strict JSON Schemas before persistence, and strip/escape external Markdown image embeds (`![]()`).
4. **Never Execute AI-Generated or Extracted Commands**: Extracted commands must be stored with `is_executable = 0` and rendered strictly inside fenced Markdown blocks. Never pass extracted or AI-generated strings to `os/exec`, `sh -c`, or `eval`.
5. **Vault Confinement & Secrets**: Use Go stdlib `os.Root` for `VaultStore` filesystem confinement. Never store API keys in SQLite, `ai_jobs`, or Git. Redact credentials, URLs, page titles, raw content, and upstream provider error bodies from structured logs (`log/slog`).
6. **OpenCode Usage**: Use OpenCode for development assistance only; do not introduce runtime dependence on OpenCode's interactive agent loop in MVP (see `docs/architecture/ADR/0009-opencode-integration-role.md`).

---

## 5. Go & Database Engineering Standards

- Write idiomatic Go; pass `context.Context` as first argument for cancellable/I/O operations.
- Handle every error explicitly (`fmt.Errorf("...: %w", err)`); no ignored errors, no panics for control flow.
- Keep interfaces small and use them only at real abstraction boundaries (`AIProvider`, `JobHandler`, `URLPolicy`, `VaultStore`).
- Document all exported types, functions, and interfaces with GoDoc comments.
- Use embedded forward-only SQLite migrations (`internal/storage/migrations/`), explicit transactions for multi-table writes, `WAL` mode, `foreign_keys = ON`, and `secure_delete = ON`.
- Validate all external inputs (IPC payloads, Native Messaging frames, file paths, config values).
- Run `go test -race ./...` and `go vet ./...` on every change; include unit + integration tests for migrations, privacy filters, conflict safety, and prompt-injection guards.
- When changing architectural decisions, add or update an ADR in `docs/architecture/ADR/` before modifying code.
