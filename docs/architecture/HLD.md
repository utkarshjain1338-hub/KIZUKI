# KIZUKI — High-Level Design (HLD)

| Field | Value |
| --- | --- |
| **Product** | KIZUKI (気づき) — Personal Learning Intelligence |
| **Architecture Style** | Modular Monolith (Single-User Local Linux Daemon + Thin Clients) |
| **Status** | Draft — Pending Architecture Review |
| **Last Updated** | 2026-12-18 |

---

## 1. Architectural Overview

KIZUKI is designed as a **modular monolith** consisting of three cleanly separated Linux executables:

1. **`kizukid` (`~/.local/bin/kizukid`)** — The single-user background daemon owning SQLite writes, background job workers, session lifecycle, and two capability-scoped Unix domain sockets (`control.sock` and `ingest.sock`, both `0600`).
2. **`kizuki` (`~/.local/bin/kizuki`)** — Thin user-facing CLI communicating with `kizukid` over `control.sock`. When `kizukid` is stopped, read-only commands (`notes search`, `today`, `status` DB checks) may fall back to opening SQLite in read-only mode (`mode=ro&_query_only=1`); all mutating commands require `kizukid` and exit with code `3` if unreachable.
3. **`kizuki-native-host` (`~/.local/bin/kizuki-native-host`)** — Lightweight Browser Native Messaging (`stdio`) proxy for the TypeScript WebExtensions MV3 extension, restricted to connecting **only** to `ingest.sock` (activity ingestion & privacy policy sync; zero administrative or deletion access).
4. **Optional Inference Backends** — Invoked **strictly asynchronously** by background workers inside `kizukid` (default: `NoopProvider` / disabled). If all AI services are unavailable or disabled, activity collection, session tracking, search, and reporting continue uninterrupted.

> **Why a Modular Monolith?**
> At single-user desktop scale, microservices add IPC overhead, deployment fragility, distributed transaction headaches, and higher memory footprint — directly violating Principle 5 (minimal resource consumption) and Principle 8 (maintainable architecture). Strict Go `internal/` package boundaries preserve the option to extract an optional Python ML sidecar later without rewriting core domains. See [ADR-0001](ADR/0001-modular-monolith-vs-microservices.md).

---

## 2. System Context Diagram

```mermaid
flowchart LR
    User["Learner (Terminal / Editor)"]
    Browser["Web Browser (Chromium / Firefox)"]
    Ext["KIZUKI Browser Extension (MV3, TS)"]
    NativeHost["kizuki-native-host (stdio proxy)"]
    CLI["kizuki CLI"]
    Daemon["kizukid Daemon (Go Modular Monolith)"]
    SQLite[("SQLite DB + FTS5\n($XDG_DATA_HOME/kizuki)")]
    Vault[("Markdown Vault\n(Human-Readable Notes)")]
    Systemd["systemd --user"]
    Ollama["Ollama Local Server\n(Optional, 127.0.0.1)"]
    CloudAI["Cloud LLM API\n(Optional, HTTPS)"]
    OpenCode["OpenCode v2.5.1\n(Dev Tool; Optional Opt-In Only)"]
    PyLab["Python ML Lab\n(Future Offline Experimentation)"]

    User -->|"commands / feedback"| CLI
    User -->|"read / edit notes"| Vault
    User -->|"browses docs & articles"| Browser
    Browser --> Ext
    Ext -->|"Native Messaging\n(4-byte len + JSON, stdio)"| NativeHost
    NativeHost -->|"ingest.sock (0600)\n+ SO_PEERCRED (ingest only)"| Daemon
    CLI -->|"control.sock (0600)\n+ SO_PEERCRED (full CLI)"| Daemon
    Systemd -->|"supervises lifecycle"| Daemon
    Daemon --> SQLite
    Daemon --> Vault
    Daemon -.->|"async HTTP (optional)"| Ollama
    Daemon -.->|"async HTTPS (optional)"| CloudAI
    Daemon -.->|"disabled by default\nread-only opt-in (ADR-0009)"| OpenCode
    PyLab -.->|"offline snapshot export"| SQLite
```

---

## 3. Component Architecture (Modular Monolith)

KIZUKI enforces **two distinct intelligence domains** — **Content Intelligence** and **Learner Intelligence** — sharing a common Storage, Privacy, and Job Queue foundation without coupling their internal heuristics.

```mermaid
flowchart TB
    subgraph Clients["Thin Edge Clients (Zero Business Logic)"]
        CLI["CLI Interface\n(internal/cli)"]
        Ext["Browser Extension\n(extension/)"]
        NH["Native Messaging Shim\n(cmd/kizuki-native-host)"]
    end

    subgraph Daemon["kizukid Modular Monolith (Go)"]
        API["Local IPC Server\n(Unix Socket, HTTP/JSON)"]
        Sec["Security & Privacy Guard\n(Exclusion Rules, Scrubbing,\nPrompt Guard, Validation)"]

        subgraph Core["Core Activity & Session Domain"]
            AC["Activity Collection"]
            CE["Content Extraction\n& Sanitization"]
            SM["Session Management"]
        end

        subgraph ContentIntel["Content Intelligence Domain"]
            TC["Topic Classification"]
            KM["Knowledge Management\n(Concepts & Links)"]
            NG["Note Generation\n(Markdown Renderer)"]
        end

        subgraph LearnerIntel["Learner Intelligence Domain"]
            LA["Learning Analytics\n(Observations & Metrics)"]
            PE["Personalization Engine\n(Confidence-Weighted Profile)"]
            RE["Recommendation Engine\n(Gaps & Revision Scheduler)"]
        end

        subgraph Infra["Platform Infrastructure"]
            JQ["Async Job Queue\n(Worker Pool & Leasing)"]
            AI["AI Provider Integration\n(Noop / Ollama / OpenAI-Compat)"]
            ST["Storage Layer\n(SQLite + FTS5 + Vault FS)"]
        end
    end

    CLI --> API
    Ext --> NH --> API
    API --> Sec
    Sec --> AC
    AC --> CE
    AC --> SM
    SM --> ST
    CE --> ST
    AC -.->|"enqueue jobs"| JQ
    CE -.->|"enqueue jobs"| JQ
    SM -.->|"enqueue jobs"| JQ

    JQ --> TC
    JQ --> KM
    JQ --> NG
    JQ --> LA
    JQ --> PE
    JQ --> RE

    TC --> AI
    KM --> AI
    NG --> AI
    NG --> PE
    TC --> ST
    KM --> ST
    NG --> ST
    LA --> ST
    PE --> ST
    RE --> ST
```

---

## 4. Module Responsibilities

All 13 required architectural boundaries map cleanly to isolated internal modules:

| # | Module | Core Responsibility | Must NOT Do |
| --- | --- | --- | --- |
| 1 | **Activity Collection** | Accept validated study events from CLI/extension, deduplicate heartbeats, enforce pause state, persist events, trigger session updates and async jobs. | Parse raw HTML heavily in the hot path; call AI providers; bypass privacy filter. |
| 2 | **Content Extraction** | Strip scripts, styles, hidden DOM nodes, ads, and nav chrome; extract clean text, code/command blocks (escaped), formulas, headings; compute `SHA-256` content hash. | Execute scripts or fetched URLs; store unredacted secrets/tokens; run AI calls inline. |
| 3 | **Session Management** | Maintain active study session lifecycle, idle timeouts, manual start/stop/label, pause/resume transitions, and topic-transition markers. | Assume dwell time equals comprehension; fail when AI queue is backed up. |
| 4 | **Topic Classification** | Classify sources/sessions into Subject → Topic → Subtopic hierarchy using deterministic rules first, optional AI structured classification second. | Mutate Learner Intelligence mastery scores directly. |
| 5 | **Knowledge Management** | Normalize and store atomic concepts (definitions, examples, formulas, commands), cross-source concept links, provenance, and FTS5 search orchestration. | Overwrite human-verified definitions without versioning. |
| 6 | **Note Generation** | Render structured Markdown notes with YAML frontmatter, consume bounded learner directives via a narrow `PreferenceDirectiveReader` interface (wired in `internal/app`), validate outputs, track `note_versions`, detect external file edits. | Silently overwrite user-edited `.md` files; execute embedded commands; import `internal/learner` directly. |
| 7 | **AI Provider Integration** | Provide uniform `AIProvider` interface, prompt-injection delimiters, JSON schema enforcement, rate/timeout budgets, token accounting, and circuit breaking. | Leak secrets into prompts; let provider SDK types leak into domain packages. |
| 8 | **Personalization Engine** | Maintain Learner Profile combining explicit preferences (`confidence=1.0`) and decayed, evidence-backed implicit signals. Output bounded prompt parameters. | Confuse inferred preference with explicit user choice; generate personality diagnoses. |
| 9 | **Learning Analytics** | Aggregate objective behavioral observations (revisit frequency, session cadence, dwell buckets, topic switches, edit ratios) and exposure/familiarity updates. | Equate repeated visits or reading time with mastery or enjoyment. |
| 10 | **Recommendation Engine** | Compute explainable knowledge gap hypotheses and prioritized revision schedules (SM-2/FSRS-inspired) with provenance rationale and snooze/dismiss handling. | Present opaque scores without explanation; ignore explicit user dismissals. |
| 11 | **Storage** | Encapsulate SQLite connection lifecycle (WAL, migrations, transactions, FTS5), atomic Markdown vault writes, hash checks, backup/export, and cascading deletions. | Embed business/classification rules in SQL triggers or repository callers. |
| 12 | **CLI Interface** | Parse flags/args, format human/JSON output, handle exit codes, manage `systemd` / daemon start-stop convenience wrappers. | Contain domain logic, direct SQL writes bypassing services, or AI prompt construction. |
| 13 | **Security & Privacy** | Domain allow/deny matching, query-param scrubbing, incognito drop, IPC peer/token auth, path traversal prevention, prompt-injection sanitizers, output validators, secret lookup. | Log sensitive URLs, page contents, or credentials; silently fall back to insecure TCP. |

---

## 5. Key Component Interactions & Data Flows

### 5.1 Activity Ingestion Flow (Non-Blocking, Offline-Safe)

```mermaid
sequenceDiagram
    participant Ext as Browser Extension
    participant NH as Native Host Shim
    participant API as kizukid IPC Server
    participant Sec as Privacy Guard
    participant AC as Activity Collector
    participant SM as Session Manager
    participant DB as SQLite (WAL)
    participant JQ as Async Job Queue

    Ext->>Ext: Check paused? incognito? domain allow/deny?
    alt Excluded / Incognito / Paused
        Ext-->>Ext: Drop locally (zero IPC)
    else Permitted
        Ext->>Ext: Strip tracking params & hidden DOM
        Ext->>NH: Framed JSON event (stdio)
        NH->>API: POST /v1/events (ingest.sock 0600)
        API->>Sec: Re-validate URL, size limits, schema
        Sec-->>API: Canonical event (or 403/422)
        API->>AC: IngestEvent(ctx, event)
        AC->>DB: TX: upsert source + insert activity_event
        AC->>SM: TouchSession(ctx, event)
        SM->>DB: TX: create/extend study_session + observation
        AC->>JQ: Enqueue extraction/classification job (idempotent)
        JQ->>DB: Insert ai_jobs row (status=pending)
        API-->>NH: 202 Accepted {event_id, session_id}
        NH-->>Ext: ACK
    end
```

**Critical invariant:** Zero AI calls happen in this request path. Even if Ollama or the network is dead, ingestion completes in < 50 ms p99 and durably persists the event. When `NoopProvider` is active (the default), AI-only jobs (`classify_topic`, `extract_concepts`, `generate_note`) are **not** enqueued, preventing unbounded `ai_jobs` growth.

### 5.2 Asynchronous Content & Learner Intelligence Flow

```mermaid
flowchart LR
    Pending["ai_jobs (pending)"]
    Worker["Job Worker Pool\n(lease + timeout + backoff)"]
    Sanitize["HTML/Text Sanitizer\n+ Injection Guard"]
    Provider["AIProvider\n(Noop / Ollama / OpenAI-Compat)"]
    Validate["JSON Schema &\nSafety Validator"]
    Classify["Topic Classifier &\nConcept Extractor"]
    Profile["Personalization Engine\n(Bounded Params)"]
    Render["Markdown Note Renderer\n(Conflict-Safe Writer)"]
    DB[("SQLite:\ntopics, concepts,\nnote_versions")]
    Vault[("Markdown Vault\n(draft status)")]
    DLQ["Dead Letter State\n(inspectable via CLI)"]

    Pending --> Worker
    Worker --> Sanitize
    Sanitize --> Profile
    Profile --> Provider
    Provider --> Validate
    Validate -->|"valid"| Classify
    Validate -->|"invalid / policy fail"| Retry["Retry (max N)\nwith backoff"]
    Retry -->|"exhausted"| DLQ
    Classify --> DB
    Classify --> Render
    Render --> DB
    Render --> Vault
```

### 5.3 Human-in-the-Loop Edit & Feedback Flow

1. KIZUKI writes generated note `notes/<subject>/<slug>.md` with `status: draft` and stores `content_sha256` in `note_versions`.
2. User edits the file in Neovim/VS Code/etc.
3. Before any subsequent update, `VaultStore` compares current disk hash against `notes.disk_sha256`.
4. If hashes diverge: KIZUKI records the user's version as `author_kind=user_edit` (never discarding it), and writes any new AI suggestion as a separate conflict draft (`status=conflict_draft`, e.g., `<slug>.conflict.md`) until the user resolves it via CLI (`notes diff` / `notes approve`).
5. User runs `kizuki notes feedback`, `kizuki topic mark`, or `kizuki review rate` → records explicit feedback in `user_feedback` → updates `learner_preferences` (`signal_source=explicit_user`, `confidence=1.0`) or `mastery_evidence` (`evidence_source=self_reported`).

---

## 6. Deployment Architecture (Linux-First)

```mermaid
flowchart TB
    subgraph UserSpace["Linux User Session (UID = learner)"]
        Systemd["systemd --user\n(kizukid.service)"]
        Bin["~/.local/bin/kizuki (CLI)\n~/.local/bin/kizukid (Daemon)\n~/.local/bin/kizuki-native-host (Shim)"]
        Config["$XDG_CONFIG_HOME/kizuki/\nconfig.toml (0600)\nexclusion_rules.toml"]
        Runtime["$XDG_RUNTIME_DIR/kizuki/\ncontrol.sock (0600)\ningest.sock (0600)\nkizukid.pid"]
        Data["$XDG_DATA_HOME/kizuki/\nkizuki.db (+ -wal/-shm, 0600)\nvault/ (0700)"]
        State["$XDG_STATE_HOME/kizuki/\nlogs (or journald)"]
        NMManifest["Browser NativeMessagingHosts/\ncom.kizuki.host.json"]
        Secrets["OS Keyring (Secret Service)\nor env/0600 secrets file"]
    end

    Systemd -->|"MemoryMax=256M, CPUQuota=50%\nNoNewPrivileges=yes"| Bin
    Bin --> Config
    Bin --> Runtime
    Bin --> Data
    Bin --> State
    Bin --> Secrets
    NMManifest -->|"points to absolute path"| Bin
```

### 6.1 Resource & Hardening Guardrails (`systemd --user`)

Recommended unit hardening properties (documented for Milestone 1 implementation):
- `Restart=on-failure`, `RestartSec=5s`
- `NoNewPrivileges=yes`
- `PrivateTmp=yes`
- `ProtectSystem=strict` (with `ReadWritePaths` restricted to `$XDG_DATA_HOME/kizuki`, `$XDG_STATE_HOME/kizuki`, and any custom configured vault path via a `systemd` drop-in generated by `kizuki init`)
- `UMask=0077` (ensures created DB, sockets, and notes default to owner-only)
- `MemoryMax=256M` (soft target idle < 35 MB RSS)
- `CPUQuota=50%` (leaves laptop responsive during background extraction)

---

## 7. Technology Stack Evaluation

| Technology | Role in KIZUKI | Verdict | Architectural Rationale |
| --- | --- | --- | --- |
| **Go** (`1.27.5` local) | Core backend (`kizukid`), CLI (`kizuki`), native host shim | **Adopt (Primary)** | Single static binary, tiny idle RSS (~10–25 MB), strong concurrency (`context.Context`, goroutines), idiomatic error handling, excellent stdlib (`net/http`, `log/slog`, `crypto/sha256`, `html`). Zero runtime VM overhead. |
| **TypeScript** (Node `26.13.1` build) | Browser Extension (WebExtensions MV3) | **Adopt (Client)** | Type-safe shared message schemas matching Go IPC contracts; smallest attack surface when kept strictly as a thin collector with zero ML/DB logic. |
| **SQLite** (`3.54.1` local) | Persistent DB, job queue, FTS5 search | **Adopt (Primary)** | Zero-ops embedded ACID DB, ideal for single-user local-first apps, WAL mode supports concurrent reads during background writes, native FTS5 full-text search. See [ADR-0002](ADR/0002-sqlite-vs-other-databases.md). |
| **Markdown** | Human-readable notes vault | **Adopt (Primary)** | Open, durable, tool-agnostic format readable in any editor/Obsidian/git. Decouples user knowledge from KIZUKI's database lifecycle. See [ADR-0008](ADR/0008-markdown-storage-strategy.md). |
| **Python** (`3.14.10` local) | Optional ML experimentation & offline evaluation | **Defer (Optional Offline)** | Ideal ecosystem for embeddings/evaluation later, but **excluded from MVP runtime** to prevent packaging bloat and extra memory overhead. Communicate later via offline DB export or optional localhost HTTP sidecar. |
| **Ollama** (not currently installed) | Optional local LLM & embedding inference | **Adopt (Optional Adapter)** | Best local-first privacy option when hardware permits. Must remain strictly optional (`NoopProvider` default): on 8 GB / CPU-only hosts (~2.2 GiB free RAM under desktop load), 7B+ models will swap heavily; recommend `<= 3B` quantized models or cloud API. |
| **OpenCode** (`v2.5.1` local) | AI-assisted development; evaluated for runtime | **Dev Tool Only (Opt-In Restricted Adapter Possible)** | **Verified empirically on v2.5.1**: provides `opencode serve` (v2 HTTP/OpenAPI 3.1 server), `opencode run --format json --archived`, and `opencode acp`. However, it is an interactive *agentic coding harness* with tool execution, session state, and Bun runtime overhead — unsuitable as a default production inference engine. See §8 and [ADR-0009](ADR/0009-opencode-integration-role.md). |
| **Linux `systemd --user`** (`262` local) | Background service management | **Adopt (Primary)** | Native on target Linux distros; provides auto-restart, `journald` structured logging, cgroup memory/CPU limits, and sandbox directives without third-party process managers. |

---

## 8. External Integration Boundaries & OpenCode Investigation

### 8.1 OpenCode (`v2.5.1`) Investigation Findings

Direct inspection of the locally installed `opencode v2.5.1` CLI and official documentation confirmed these integration mechanisms:

1. **Headless HTTP Server (`opencode serve`)**: Exposes a v2 API and web server with OpenAPI 3.1.0 spec, flags `--hostname`, `--port`, `--cors`, `--service`, `--stdio`. Supports HTTP Basic Auth via environment variables (`OPENCODE_SERVER_USERNAME` / `OPENCODE_SERVER_PASSWORD`).
2. **Non-Interactive CLI (`opencode run`)**: Supports `--format json` (JSONL event stream), `--model provider/model#variant`, `--archived` (keep out of session list), `--standalone` (isolated server), `--server <url>`, and `--auto`.
3. **Agent Client Protocol (`opencode acp`)**: Starts an ACP server for editor/agent orchestration.
4. **TypeScript SDKs**: `@opencode/sdk` (v2 in-process embedding) and `@opencode-ai/sdk` (network HTTP client). No official Go SDK.

**Architectural Assessment — Why OpenCode MUST NOT be the default runtime inference API:**
- **Security / Prompt Injection Blast Radius**: OpenCode is designed to execute tools (shell, filesystem edits, MCP). Passing untrusted webpage content to an agentic coding harness invites indirect prompt injection → arbitrary command execution unless all tools are hard-disabled at the server config layer.
- **Resource & State Mismatch**: Spawning Bun/OpenCode sessions for small classification/extraction calls incurs far higher latency, memory, and session-storage bloat than direct stateless HTTP calls to Ollama or cloud LLM APIs.
- **API Churn Risk**: Rapid transition between v1 and v2 API routes and SDK packages increases adapter maintenance cost.
- **Decision**: Use OpenCode for **AI-assisted development** of KIZUKI. Reserve runtime integration for a future **disabled-by-default** experimental `AIProvider` adapter strictly using explicit tool-deny config + `--archived`/isolated workspace + schema validation (see [ADR-0009](ADR/0009-opencode-integration-role.md)).

### 8.2 Other External Boundaries

| Boundary | Protocol | Auth / Trust | Timeout / Failure Policy |
| --- | --- | --- | --- |
| Browser Ext → Native Host | WebExtensions Native Messaging (`stdio`, 4-byte LE uint32 length + UTF-8 JSON) | Manifest `allowed_origins` / `allowed_extensions` | Max host→ext frame 1 MiB; drop malformed frames immediately. |
| Clients → `kizukid` | HTTP/1.1 JSON over dual Unix Domain Sockets (`control.sock` & `ingest.sock`, `0600`) | OS UID peer credential (`SO_PEERCRED`); `ingest.sock` strictly limited to `/v1/events` & `/v1/privacy/policy` | 5s read/write timeout; 1 MiB max body (configurable per ingest route). |
| `kizukid` → Ollama | HTTP JSON (`127.0.0.1:11434` default) | Loopback only; reject non-loopback without explicit opt-in | 60s–180s configurable worker timeout; circuit breaker opens after 3 consecutive failures. |
| `kizukid` → Cloud LLM API | HTTPS JSON (TLS 1.2+) | API key from OS keyring or env var (never in DB/logs) | 60s timeout; bounded retry on 429/5xx; zero retries on 4xx auth/validation errors. |

---

## 9. Architectural Risks & Mitigations

| Risk | Likelihood | Impact | Mitigation |
| --- | --- | --- | --- |
| **SQLite write contention** under concurrent ingestion + job workers | Medium | Medium | WAL mode, single daemon writer process, serialized write channel/mutex or short transactions, `busy_timeout=5000ms`. |
| **CGO portability friction** (`mattn/go-sqlite3` vs pure-Go) | Medium | Medium | Evaluate `modernc.org/sqlite` (pure Go, built-in FTS5 support in recent builds) in Milestone 0 benchmark spike; see ADR-0002. |
| **Indirect prompt injection** via webpage content | High | High | DOM hidden-text stripping, strict prompt delimiting, zero tool execution for extraction models, JSON schema validation, output sanitization. |
| **Silent note overwrite** destroying user edits | Medium | High | Mandatory SHA-256 disk hash comparison before write, atomic temp+rename writes, immutable `note_versions`, conflict draft fallback. |
| **False learner assumptions** (e.g., revisit = mastery) | High | Medium | Separate tables & domain types for `observations`, `preferences`, `familiarity`, and `mastery_evidence`; explicit user overrides win. |
| **Local LLM latency on CPU-only laptop** | High | Medium | AI completely async; default to `disabled` mode; configurable small-context prompts and concurrency=1 for local Ollama. |
