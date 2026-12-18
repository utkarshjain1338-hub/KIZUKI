# KIZUKI — Implementation Roadmap, Testing Strategy & Risk Register

| Field | Value |
| --- | --- |
| **Product** | KIZUKI (気づき) — Personal Learning Intelligence |
| **Status** | Draft — Pending Architecture Review |
| **Last Updated** | 2026-12-18 |

---

## 1. MVP Implementation Sequence (Milestones & Dependencies)

> **Rule:** Do not begin Milestone 0 code until `SRS.md`, `HLD.md`, `LLD.md`, `DATABASE.md`, `THREAT-MODEL.md`, and `ADR-0001`–`0009` are reviewed and approved.

```mermaid
flowchart LR
    M0["M0: Repo Bootstrap\n& SQLite Spike"] --> M1["M1: Core Daemon,\nDB, Security & CLI"]
    M1 --> M2["M2: Activity, Sessions,\nExtraction & Extension"]
    M2 --> M3["M3: Durable Jobs,\nAIProvider & Notes Vault"]
    M3 --> M4["M4: Learner Intelligence\n& Review CLI"]
    M4 --> M5["M5: Hardening, Packaging\n& MVP Release"]
```

### Milestone 0 — Repository Bootstrap & Technical Spikes
- **Dependencies**: Architecture docs approved.
- **Deliverables**:
  - Go module (`go.mod`), `Makefile` / task runner, linter config (`golangci-lint`, `go vet`).
  - **SQLite Driver Benchmark Spike** (per ADR-0002): benchmark `modernc.org/sqlite` vs `mattn/go-sqlite3` on FTS5 + WAL write throughput on target Linux host; record final choice in ADR-0002.
  - Core `internal/domain` types, sentinel errors, XDG `internal/config` loader, `slog` redacting logger.
- **Exit Criteria**: `go test ./...` green; driver decision locked.

### Milestone 1 — Core Daemon, Persistence & Session Management
- **Dependencies**: M0.
- **Deliverables**:
  - `cmd/kizukid` and `cmd/kizuki` binaries + `packaging/systemd/kizukid.service` template.
  - `internal/storage/migrations` (`0001_initial_schema.sql` with all tables, indexes, `notes_fts`, `PRAGMA` setup, pre-migration backup).
  - `internal/security` (URL exclusion matcher, query/fragment scrubber, `SO_PEERCRED` check, `os.Root` path-traversal guard, secret loader).
  - `internal/ipc` (dual capability-scoped Unix sockets: `control.sock` & `ingest.sock`) + `internal/session` (auto/manual sessions, idle timeout, pause gate).
  - `internal/cli` lifecycle, session & privacy commands: `init`, `start`, `stop`, `status`, `pause`, `resume`, `today`, `report daily`, `privacy rules`, `privacy test`, `export`, `delete`.
- **Exit Criteria**: `kizukid` starts under `systemd --user`, enforces `0600` dual sockets + `SO_PEERCRED`, manages sessions offline, and passes security/migration tests.

### Milestone 2 — Browser Integration & Activity Ingestion
- **Dependencies**: M1.
- **Deliverables**:
  - `internal/activity` (event ingestion, heartbeat dedup, `NoopProvider` AI-job guard, `GET /v1/privacy/policy`).
  - `cmd/kizuki-native-host` stdio ↔ `ingest.sock` shim + `packaging/native-messaging/` manifests (Chromium/Chrome first, Firefox second per locked `OQ-02`).
  - `extension/` TypeScript WebExtensions MV3 collector (allowlist-first policy per locked `OQ-01`, incognito drop, ReDoS-safe domain/glob exclusion filter, `connectNative` lifecycle, minimal DOM extraction).
  - Manual capture CLI: `kizuki capture`, `kizuki ingest <file>`.
- **Exit Criteria**: End-to-end activity flow from browser extension & CLI into SQLite works 100% offline with < 50 ms ingestion p99 and zero raw history leaks.

### Milestone 3 — Content Extraction, AI Integration & Note Generation
- **Dependencies**: M2.
- **Deliverables**:
  - `internal/extraction` (HTML/DOM hidden-element & script stripping, SHA-256 dedup, 7-day `source_staging` TTL per locked `OQ-05`).
  - `internal/jobs` (SQLite atomic claiming, expired-lease sweeper, exponential backoff + jitter, DLQ, `jobs list/retry`).
  - `internal/ai` (`AIProvider`, prompt-injection delimiter wrapper, JSON Schema validator, `NoopProvider` default per locked `OQ-04`, `OllamaProvider`, `OpenAICompatibleProvider`, circuit breaker).
  - `internal/content` (deterministic + AI-assisted Subject/Topic/Subtopic classification, concept extraction, `is_executable=0` command escaping, cross-source linking, topic archive/merge).
  - `internal/storage/vault` (`os.Root`-confined) + `internal/notes` (Markdown + YAML frontmatter writer, `note_versions`, `notes_fts` rowid sync, SHA-256 conflict draft protection, external image stripping, `notes list/show/search/history/diff/revert/approve`).
- **Exit Criteria**: Full async pipeline produces `draft` notes without blocking ingestion; user-edited `.md` files are never overwritten; `NoopProvider` accumulates zero pending AI jobs.

### Milestone 4 — Learner Intelligence & Revision Recommendations
- **Dependencies**: M3.
- **Deliverables**:
  - `internal/learner` (explicit feedback ingestion, behavioral observation aggregation, Dirichlet-Categorical preference profile with decay & `PreferenceDirectiveReader` interface, `topic_familiarity` capped `< 0.70`, `mastery_evidence`, explainable `knowledge_gaps`, SM-2-inspired `revision_recommendations`, `draft_approval_rate` / `heavy_edit_rate`).
  - CLI commands: `notes feedback`, `topic mark` (locked `OQ-06`), `learning profile/set/reset`, `review recommendations/rate/snooze/dismiss`.
- **Exit Criteria**: Revisions always display `reason_summary`; explicit preferences override inferred signals; repeated visits never auto-promote mastery.

### Milestone 5 — Hardening, Reliability & Release Readiness
- **Dependencies**: M4.
- **Deliverables**:
  - End-to-end integration test suite + memory/RSS profiling (`< 35 MB` idle target) + `govulncheck` / extension dependency audit.
  - `kizuki init` interactive onboarding wizard (allowlist-first setup, vault path + systemd drop-in, native-messaging manifest installer).
  - User documentation, man/help pages, shell completions (`bash`, `zsh`, `fish`).
- **Exit Criteria**: All SRS acceptance criteria (US-01..US-05) and NFR targets verified in CI/local suite.

---

## 2. Testing Strategy

| Test Layer | Scope & Tools | Key Assertions |
| --- | --- | --- |
| **Unit Tests** (`go test ./internal/...`) | Pure domain logic, URL policy, query scrubber, HTML sanitizer, Beta-Bernoulli preference math, SM-2 scheduler, JSON schema validator | Deterministic outputs; edge cases (empty inputs, clock skew, NaN/Inf bounds, invalid slugs). |
| **Database & Migration Tests** | Temp-dir SQLite DBs per test | Forward migrations apply cleanly; checksum tampering fails; `PRAGMA foreign_keys=ON` & `CHECK` constraints enforced; FTS5 search & cascade deletes leave zero orphans. |
| **Concurrency & Crash Recovery Tests** | `-race` detector enabled | Concurrent IPC ingestion + background workers under WAL with zero `SQLITE_BUSY` failures; expired job leases are reclaimed cleanly; `VaultStore` detects external edits. |
| **Security & Adversarial Tests** | Curated adversarial fixture corpus | Path traversal (`../../etc/passwd`), symlink escapes, hidden-DOM prompt injections (`display:none`), `javascript:` links, executable shell command strings (`rm -rf /`), sensitive query tokens (`?token=abc`), incognito events, non-matching UID `SO_PEERCRED` rejection. |
| **Extension Unit Tests** | TypeScript (`vitest` / `node:test`) | URL exclusion parity with Go `URLPolicy`, incognito suppression, frame size limits. |
| **End-to-End Integration Tests** | Real `kizukid` binary + temp `$XDG_*` dirs + mock HTTP `AIProvider` | Full flow: `init` → `start` → `ingest` → async job → `notes search` → user edit conflict → `learning profile` → `review rate` → `export` → `delete`. |

---

## 3. Technical Risks & Unresolved Decisions

| ID | Risk / Uncertainty | Impact | Mitigation / Next Step |
| --- | --- | --- | --- |
| **R-01** | `modernc.org/sqlite` vs `mattn/go-sqlite3` FTS5 & WAL performance | Build portability vs query latency | Resolve via Milestone 0 benchmark spike before writing repositories. |
| **R-02** | Small local Ollama models failing strict JSON schema outputs | High dead-letter rate on CPU laptops | Use constrained JSON/grammar mode where supported + 1 structured repair retry + graceful fallback to deterministic rule-based extraction. |
| **R-03** | Browser Native Messaging manifest installation across distro variants (Flatpak/Snap Chrome/Firefox) | Extension cannot connect to `kizuki-native-host` | Document native vs sandboxed browser caveats; `kizuki init` detects standard `~/.config` / `~/.mozilla` paths and prints exact manual path if sandboxed. |
| **R-04** | Locked **OQ-01** (Allowlist-first + mandatory denylist) | Privacy posture on first install | `kizuki init` guides allowlist setup; mandatory sensitive denylist always active. |
| **R-05** | Locked **OQ-03** (`$XDG_DATA_HOME/kizuki/vault` default) | User workflow integration (e.g., Obsidian) | Configurable in `kizuki init`, which generates a `systemd` `ReadWritePaths` drop-in if customized. |
| **R-06** | Locked **OQ-05** (7-day `source_staging` TTL) | Disk usage vs re-extraction ability | `purge_expired_staging` cleans expired rows; dedup checks staging presence before skipping. |
