# KIZUKI — Low-Level Design (LLD)

| Field | Value |
| --- | --- |
| **Product** | KIZUKI (気づき) — Personal Learning Intelligence |
| **Status** | Draft — Pending Architecture Review |
| **Companion Docs** | [HLD.md](HLD.md) · [DATABASE.md](../database/DATABASE.md) · [THREAT-MODEL.md](../security/THREAT-MODEL.md) |
| **Last Updated** | 2026-12-18 |

---

## 1. Proposed Repository & Package Layout

The Go codebase follows standard project layout with strict `internal/` boundaries. **Do not create these files until architecture review is approved.**

```text
KIZUKI/
├── cmd/
│   ├── kizuki/                  # CLI entrypoint (thin Cobra/stdlib flag wrapper)
│   ├── kizukid/                 # Background daemon entrypoint (owns SQLite writes & workers)
│   └── kizuki-native-host/      # Browser Native Messaging stdio <-> ingest.sock shim
├── internal/
│   ├── app/                     # Composition root: wires config, storage, services, workers
│   ├── config/                  # TOML/env config loading, XDG paths, validation
│   ├── domain/                  # Pure domain types, IDs, enums, sentinel errors (no I/O)
│   ├── security/                # URL exclusion matcher, query scrubber, SO_PEERCRED,
│   │                            # path guard, secret loader, prompt-injection sanitizer
│   ├── activity/                # Activity ingestion service, pause gate, heartbeat dedup
│   ├── extraction/              # HTML/DOM sanitizer, text/code/formula extractor, SHA-256
│   ├── session/                 # Session lifecycle state machine, idle timeout, transitions
│   ├── content/                 # Content Intelligence: classification, concept extraction,
│   │                            # deterministic cross-source linking
│   ├── notes/                   # Note generation, YAML frontmatter, version diffing,
│   │                            # conflict-safe Markdown vault writer
│   ├── learner/                 # Learner Intelligence: observations, preference profiles,
│   │                            # familiarity estimates, gap hypotheses, revision scheduler
│   ├── ai/                      # AIProvider interface, schema validator, prompt templates,
│   │                            # circuit breaker, adapters (noop, ollama, openaicompat)
│   ├── jobs/                    # Durable SQLite job queue, worker pool, leasing, backoff, DLQ
│   ├── storage/                 # SQLite driver wrapper, migrations, FTS5, transactions,
│   │   ├── sqlite/              # Repository implementations
│   │   ├── migrations/          # Embedded versioned SQL migrations (go:embed)
│   │   └── vault/               # Safe filesystem note store (atomic writes, hash checks)
│   ├── ipc/                     # Unix domain socket HTTP/JSON server & typed client
│   └── cli/                     # CLI command handlers, output formatters (text/json/md)
├── extension/                   # TypeScript WebExtensions MV3 browser extension
│   ├── manifest.json            # Chromium/Firefox MV3 manifests
│   └── src/                     # Minimal privacy filter, content extractor, native port
├── packaging/
│   ├── systemd/kizukid.service  # User systemd unit template
│   └── native-messaging/        # Host manifest templates (Chrome/Chromium/Firefox)
├── docs/                        # SRS, HLD, LLD, DATABASE, THREAT-MODEL, ADRs, ROADMAP
├── tests/
│   └── integration/             # End-to-end daemon + SQLite + vault + security tests
└── AGENTS.md                    # Persistent engineering rules
```

### Dependency Direction Rules

- `internal/domain` imports **nothing** from other `internal/` packages (only stdlib).
- `internal/security` imports only stdlib and `internal/domain`.
- `internal/storage/*` implements repository interfaces defined by domain services (or shared small interfaces); never imports `internal/cli`, `internal/ipc`, or `internal/ai`.
- `internal/content` and `internal/learner` **do not import each other**. `internal/notes` defines a narrow consumer-owned `PreferenceDirectiveReader` interface satisfied by `internal/learner` and wired in `internal/app`.
- `internal/cli` imports only `internal/ipc` client (plus an optional read-only SQLite fallback for offline read queries when `kizukid` is stopped), `internal/config`, and `internal/domain`. Zero business logic in `internal/cli`; mutating commands always require `kizukid` via `control.sock`.
- `internal/app` is the **sole composition root** (explicit constructor wiring; no DI frameworks, no `init()` registration magic, no global singletons).

---

## 2. Core Domain Models (Representative Go Definitions)

```go
package domain

import "time"

// Typed string IDs prevent accidental argument swapping across repositories.
type SessionID string
type EventID string
type SourceID string
type SubjectID string
type TopicID string
type ConceptID string
type NoteID string
type JobID string

// SessionStatus represents the lifecycle state of a StudySession.
type SessionStatus string

const (
    SessionActive SessionStatus = "active"
    SessionPaused SessionStatus = "paused"
    SessionClosed SessionStatus = "closed"
)

// SignalSource strictly separates confirmed user intent from inferred signals.
type SignalSource string

const (
    SignalExplicitUser  SignalSource = "explicit_user"  // Direct user setting / feedback
    SignalImplicitObs   SignalSource = "implicit_obs"   // Observed behavioral telemetry
    SignalAIInferred    SignalSource = "ai_inferred"    // Model hypothesis (never truth)
    SignalSelfReported  SignalSource = "self_reported"  // User self-rating (not quiz-verified)
    SignalVerifiedCheck SignalSource = "verified_check" // Future recall/quiz evidence
)

// NoteStatus governs human control over generated notes.
type NoteStatus string

const (
    NoteDraft         NoteStatus = "draft"
    NoteReviewPending NoteStatus = "review_pending"
    NoteApproved      NoteStatus = "approved"
    NoteUserEdited    NoteStatus = "user_edited"
    NoteConflictDraft NoteStatus = "conflict_draft"
    NoteArchived      NoteStatus = "archived"
)

// ActivityEvent represents a privacy-filtered study observation.
type ActivityEvent struct {
    ID             EventID
    SessionID      SessionID
    SourceID       SourceID
    EventType      string // "page_view" | "heartbeat" | "scroll_depth" | "manual_capture" | "topic_shift"
    OccurredAt     time.Time
    DurationSec    int    // Clamped non-negative interval since last heartbeat
    ActiveTabRatio float64
    ContentHash    string // SHA-256 of extracted text, empty if heartbeat-only
    Collector      string // "extension_chrome" | "extension_firefox" | "cli_manual"
}

// CanonicalSource holds a scrubbed URL or local file reference (no raw secrets/trackers).
type CanonicalSource struct {
    ID           SourceID
    Kind         string // "web" | "local_file" | "manual_note"
    CanonicalURI string // Normalized scheme+host+path + safe query allowlist
    Domain       string
    Title        string
    ContentHash  string
    FirstSeenAt  time.Time
    LastSeenAt   time.Time
}

// StudySession represents a bounded interval of coherent study activity.
type StudySession struct {
    ID                SessionID
    Title             string
    Status            SessionStatus
    StartedAt         time.Time
    LastActivityAt    time.Time
    EndedAt           *time.Time
    ActiveDurationSec int
    PrimaryTopicID    *TopicID
    CreatedMode       string // "auto" | "manual"
}

// Subject groups related topics in a top-level discipline.
type Subject struct {
    ID          SubjectID
    Slug        string
    Name        string
    Description string
    CreatedAt   time.Time
}

// Topic represents a subject's topic or subtopic (when ParentTopicID != nil).
type Topic struct {
    ID                   TopicID
    SubjectID            SubjectID
    ParentTopicID        *TopicID
    Slug                 string
    Name                 string
    Status               string // "active" | "archived" | "merged"
    MergedIntoTopicID    *TopicID
    ClassificationSource string // "explicit_user" | "rule_based" | "ai_inferred"
    CreatedAt            time.Time
}

// Concept is an atomic unit of knowledge extracted from permitted sources.
type Concept struct {
    ID             ConceptID
    TopicID        TopicID
    CanonicalName  string
    Kind           string // "definition" | "principle" | "example" | "formula" | "command" | "pitfall"
    Summary        string
    DetailMarkdown string
    IsExecutable   bool // Hard invariant: always false
    Provenance     string
    CreatedAt      time.Time
    UpdatedAt      time.Time
}

// Note and NoteVersion track Markdown vault state and immutable history.
type Note struct {
    ID             NoteID
    TopicID        *TopicID
    Slug           string
    Title          string
    VaultRelPath   string
    Status         NoteStatus
    CurrentVersion int
    DiskSHA256     string
    CreatedAt      time.Time
    UpdatedAt      time.Time
}

type NoteVersion struct {
    ID              string
    NoteID          NoteID
    Version         int
    AuthorKind      string // "ai_generated" | "user_edit" | "template" | "merge"
    ContentSHA256   string
    ContentMarkdown string
    ProviderName    string
    ModelName       string
    CreatedAt       time.Time
}

// LearnerPreference explicitly distinguishes explicit overrides from inferred weights.
type LearnerPreference struct {
    Key             string             // e.g. "note.length", "explanation.depth", "include.examples"
    ScopeKind       string             // "global" | "subject" | "topic"
    ScopeID         string             // "" for global, or SubjectID/TopicID
    Value           string             // Bounded enum/scalar (never free-form prompt injection)
    Source          SignalSource       // explicit_user overrides implicit_obs
    Confidence      float64            // [0.0, 1.0]; explicit_user is always 1.0
    CandidateCounts map[string]float64 // Dirichlet-Categorical decayed pseudo-counts
    EvidenceCnt     int
    UpdatedAt       time.Time
    ExpiresAt       *time.Time // Inferred preferences decay/expire if unconfirmed
}

// LearningObservation records factual behavioral telemetry (never mastery).
type LearningObservation struct {
    ID           string
    SessionID    *SessionID
    TopicID      *TopicID
    ObsType      string
    NumericValue float64
    MetadataJSON string
    ObservedAt   time.Time
}

// TopicFamiliarity estimates prior exposure (capped < 0.70 without MasteryEvidence).
type TopicFamiliarity struct {
    TopicID           TopicID
    FamiliarityScore  float64
    DistinctStudyDays int
    RevisitCount      int
    TotalActiveSec    int
    LastStudiedAt     *time.Time
    UpdatedAt         time.Time
}

// MasteryEvidence records explicit self-reported or quiz-verified mastery.
type MasteryEvidence struct {
    ID             string
    TopicID        TopicID
    ConceptID      *ConceptID
    EvidenceSource SignalSource // SignalSelfReported | SignalVerifiedCheck
    MasteryLevel   string       // "unknown" | "developing" | "proficient" | "mastered"
    Rating         string       // optional "again" | "hard" | "good" | "easy"
    RecordedAt     time.Time
}

// KnowledgeGap represents an explainable gap hypothesis.
type KnowledgeGap struct {
    ID             string
    TopicID        TopicID
    ConceptID      *ConceptID
    HypothesisKind string
    Confidence     float64
    Rationale      string // Mandatory human-readable explanation
    Status         string // "open" | "addressed" | "dismissed"
    DetectedAt     time.Time
    ResolvedAt     *time.Time
}

// UserFeedback records explicit user reactions to notes, concepts, topics, or reviews.
type UserFeedback struct {
    ID           string
    TargetKind   string // "note" | "concept" | "topic" | "recommendation"
    TargetID     string
    FeedbackCode string
    Comment      string
    CreatedAt    time.Time
}

// RevisionRecommendation is always explainable and user-controllable.
type RevisionRecommendation struct {
    ID            string
    TopicID       TopicID
    ConceptID     *ConceptID
    PriorityScore float64
    DueAt         time.Time
    ReasonSummary string   // Human-readable explanation (mandatory)
    EvidenceJSON  string   // Structured metrics backing the rationale
    Status        string   // "pending" | "accepted" | "snoozed" | "dismissed" | "completed"
    SnoozedUntil  *time.Time
}
```

### Key Domain Invariants

1. `explicit_user` preference **always** takes precedence over `implicit_obs` or `ai_inferred` regardless of evidence count.
2. `TopicFamiliarity` (`exposure_score`, `revisit_count`, `recency_decay`) **never** auto-promotes `DemonstratedMastery`. Mastery requires `SignalSelfReported` (explicitly labeled as such) or `SignalVerifiedCheck`.
3. `RevisionRecommendation.ReasonSummary` must be non-empty; opaque recommendations are rejected at construction time.
4. Generated notes default to `NoteDraft`; transitioning to `NoteApproved` requires an explicit user command.
5. Extracted CLI/shell commands inside notes are stored strictly as quoted data (`kind = "command"`, `executable = false`) and rendered inside fenced code blocks with an untrusted-reference caveat.

---

## 3. Core Interface Definitions

Interfaces are kept small, consumer-owned where practical, and strictly limited to genuine abstraction boundaries (no redundant interface-per-struct boilerplate).

```go
// AIProvider abstracts local and remote inference backends.
// Implementations MUST be stateless with respect to KIZUKI domain rules and
// MUST NOT execute shell commands or modify the filesystem.
type AIProvider interface {
    // Name returns a stable provider identifier (e.g., "noop", "ollama", "openai_compat").
    Name() string

    // Capabilities reports supported features (JSON mode, max context tokens, local vs remote).
    Capabilities() ProviderCapabilities

    // HealthCheck verifies reachability without mutating state.
    HealthCheck(ctx context.Context) error

    // CompleteStructured sends separated system instructions and untrusted user content,
    // returning raw JSON bytes constrained to req.SchemaName plus token accounting.
    CompleteStructured(ctx context.Context, req CompletionRequest) (CompletionResponse, error)
}

type CompletionRequest struct {
    SystemPrompt   string // Trusted KIZUKI instructions only
    UntrustedData  string // Delimited, sanitized webpage/source content
    UserDirectives string // Bounded learner preferences (allowlisted key/values)
    SchemaName     string // e.g., "topic_classification.v1"
    JSONSchema     []byte // Strict JSON Schema document
    MaxTokens      int
    Temperature    float64
    Timeout        time.Duration
}

type CompletionResponse struct {
    RawJSON          []byte
    ProviderName     string
    ModelName        string
    PromptTokens     int
    CompletionTokens int
    Latency          time.Duration
}

// JobHandler executes a single background job type idempotently.
type JobHandler interface {
    Type() string
    Handle(ctx context.Context, job Job) error
}

// URLPolicy enforces privacy exclusions consistently at ingestion boundaries.
type URLPolicy interface {
    Evaluate(rawURL string, isIncognito bool) PolicyDecision
}

// VaultStore provides atomic, hash-checked Markdown persistence.
type VaultStore interface {
    WriteNew(ctx context.Context, relPath string, content []byte) (sha256Hex string, err error)
    Read(ctx context.Context, relPath string) (content []byte, sha256Hex string, err error)
    WriteIfMatch(ctx context.Context, relPath string, expectedSHA256 string, content []byte) (newSHA256 string, err error)
    WriteConflictDraft(ctx context.Context, baseRelPath string, content []byte) (draftRelPath string, sha256Hex string, err error)
}
```

---

## 4. Service Boundaries & Package Interaction

| Service | Collaborators | Key Transactions |
| --- | --- | --- |
| `activity.Service` | `security.URLPolicy`, `activity.Repository`, `session.Service`, `jobs.Queue` | Atomic TX: upsert `sources` + insert `activity_events` + update `study_sessions` + insert idempotent `ai_jobs` row. |
| `session.Service` | `session.Repository`, `learner.ObservationWriter` | Idle-close expired sessions inside a TX and emit `session_summary` observation rows. |
| `extraction.Service` | `security.Sanitizer`, `extraction.Repository` | Pure CPU HTML/DOM stripping; writes transient staging payload with `expires_at` TTL; rejects inputs > configured max bytes. |
| `content.Service` | `ai.Runner` (optional), `content.Repository`, `notes.Service` | Validates AI output against strict JSON schema; links concepts deterministically inside a single TX. |
| `notes.Service` | `notes.Repository`, `storage.VaultStore`, `PreferenceDirectiveReader` | Renders Markdown with frontmatter; checks disk SHA-256 *outside* long DB lock; updates `notes` + `note_versions` + `notes_fts` atomically; falls back to `WriteConflictDraft` on hash mismatch. |
| `learner.Service` | `learner.Repository`, `learner.Scheduler` | Updates confidence-weighted profiles (Bayesian / rule-based decay); computes explainable `knowledge_gaps` and SM-2/FSRS-inspired `revision_recommendations`. |

---

## 5. Learner Intelligence Algorithms (MVP — No Custom ML)

### 5.1 Confidence-Weighted Preference Updates (Dirichlet-Categorical & Decay)

KIZUKI uses **Dirichlet-Categorical** inference for multi-valued preference enums (e.g., `note.length` $\in \{\text{concise}, \text{balanced}, \text{detailed}\}$, `explanation.depth` $\in \{\text{intro}, \text{intermediate}, \text{deep}\}$) and **Beta-Bernoulli** (the $K=2$ special case) for binary preferences (`include.examples` $\in \{\text{true}, \text{false}\}$):

- **Symmetric Prior**: Each candidate value $k \in \{1..K\}$ starts with weak symmetric prior $\alpha_{k,0} = 2.0$ (so total prior mass $\sum_j \alpha_{j,0} = 2K$). With $K=3$, initial posterior probability is $\frac{2}{6} = 0.333$, preventing premature lock-in from 1–2 noisy signals.
- **Evidence Weights**:
  - Implicit observation (e.g., user shortens generated note > 30%): $w = 0.25$ added to $\alpha_{\text{concise}}$.
  - Explicit note feedback (`too_long` / `too_short`): $w = 1.0$ added to the corresponding candidate.
  - Direct preference command (`kizuki learning set`): sets `signal_source = explicit_user`, `confidence = 1.0`, bypassing inference entirely.
- **Exponential Recency Decay**: Before applying a new signal at time $t$, existing pseudo-counts above prior decay toward $\alpha_{k,0}$ with half-life $H = 60\text{ days}$:
  $$\alpha_k(t) = \alpha_{k,0} + \big(\alpha_k(t_{\text{prev}}) - \alpha_{k,0}\big) \cdot 2^{-(t - t_{\text{prev}}) / H}$$
- **Confidence Calculation**: For winning candidate $k^* = \arg\max_k \alpha_k$:
  $$\text{confidence} = \frac{\alpha_{k^*}}{\sum_{j=1}^K \alpha_j}$$
- **Contradictory Feedback & Hysteresis**: Opposing signals naturally increase competing $\alpha_j$, lowering $\text{confidence}$ below the injection threshold. Switching the active inferred winner requires exceeding the runner-up by a minimum margin ($\Delta \hat{p} \ge 0.10$) to prevent oscillation.
- **Context Scoping & Cold Start**: Preferences resolve in order: `(topic) → (subject) → (global)`. Cold-start users (`evidence_count < 3` or `confidence < 0.70`) receive balanced neutral defaults with zero inferred prompt overrides.
- **Prompt Injection Gate**: Only inject an inferred preference into `UserDirectives` when `confidence >= 0.70` and `evidence_count >= 3` (configurable). Always emit structured allowlisted `key=enum` pairs, never arbitrary prose.

### 5.1.1 Personalization Quality Evaluation (No Custom ML)

To measure whether personalization improves note usefulness without training ML models, `learning_observations` tracks:
- **`draft_approval_rate`**: $\frac{\text{approved without heavy edit}}{\text{approved} + \text{archived/dismissed}}$ over rolling 30-day windows.
- **`heavy_edit_rate`**: fraction of generated drafts where user edits change > 30% of lines (normalized Levenshtein/line-diff ratio) before approval.
These metrics are inspectable via `kizuki learning profile` and inform threshold tuning or future offline Python evaluation.

### 5.2 Exposure Familiarity vs. Demonstrated Mastery

- **Familiarity Estimate** (`[0.0, 1.0]`): Derived from spaced exposure events (distinct study days, active reading duration buckets, concept cross-links), capped at `< 0.70` if zero recall/mastery evidence exists. Explicitly named `familiarity_estimate` in CLI/DB so users never mistake exposure for comprehension.
- **Demonstrated Mastery** (`unknown | developing | proficient | mastered`): Updated **only** by `self_reported` CLI ratings or future `verified_check` recall/quiz outcomes.

### 5.3 Explainable Knowledge Gap Hypotheses

Candidate gap rules (deterministic, inspectable, each generating a structured rationale):
1. **Repeated Unresolved Revisits**: ≥ 3 visits across ≥ 2 distinct days within 14 days with no `approved` note or `self_reported` understanding.
2. **High Concept Density / Low Exposure**: Referenced across ≥ 3 sources as a prerequisite concept, yet direct study sessions = 0.
3. **Stale Exposure**: Last studied > current spaced-repetition interval ($I_n$) without recall check.
4. **Explicit User Flag**: User marked `needs_review` or gave negative feedback ("confusing").

### 5.4 Revision Scheduling (SM-2 / FSRS-Inspired)

MVP uses a transparent SM-2-derived interval schedule per `(topic_id, concept_id)`:
- Inputs: `last_reviewed_at`, `interval_days`, `ease_factor` (default `2.5`, clamped `[1.3, 3.0]`), `repetitions`, and user rating (`again | hard | good | easy`).
- Every scheduled item stores `reason_summary` + `evidence_json` so `kizuki review recommendations` always explains *why* it appears.
- Snoozing sets `snoozed_until`; dismissing records a permanent/scoped suppression event so the engine respects user agency.

---

## 6. Error-Handling Strategy

1. **Sentinel & Wrapped Domain Errors**: Define explicit sentinel errors in `internal/domain/errors.go` (`ErrNotFound`, `ErrPaused`, `ErrExcludedURL`, `ErrUnauthorized`, `ErrConflict`, `ErrValidation`, `ErrProviderUnavailable`, `ErrSchemaViolation`). Wrap errors with `fmt.Errorf("operation: %w", err)` — never discard errors or return bare strings.
2. **Retryability Classification** for background jobs:
   - **Transient / Retryable**: Network timeout, HTTP 429, HTTP 5xx, SQLite busy after timeout, temporary Ollama restart → exponential backoff + jitter (`min(base * 2^attempt, 30m) ± 20%`).
   - **Permanent / Non-Retryable**: JSON schema violation after 1 repair attempt, invalid API key (401/403), malformed payload, excluded URL → immediately mark `failed` or `dead_letter` with sanitized error code.
3. **No Silent Panics**: HTTP handlers and worker goroutines recover panics *only* at top-level boundaries, log stack traces via `slog` (with redaction), and mark the job failed cleanly.
4. **Safe User Messages**: CLI and IPC return structured error objects `{code, message, hint}` without exposing API keys, stack traces, or raw webpage payloads.

---

## 7. Concurrency Model

- **Process Model**: Single `kizukid` process owns SQLite writes; `context.Context` rooted at OS signal handler (`SIGINT`, `SIGTERM`) propagates cancellation everywhere.
- **SQLite Connections**:
  - One **writer pool** (`MaxOpenConns(1)`) for serialized deterministic writes with zero intra-process `SQLITE_BUSY` storms.
  - One **reader pool** (`MaxOpenConns(4)`) in read-only mode (`_query_only=1`) over WAL so CLI reads (`today`, `notes search`) never stall behind an extraction write transaction.
- **Background Worker Pool**:
  - Bounded goroutines: default `2` lightweight local workers (hashing/linking/analytics) + `1` AI worker (strictly configurable, default `1` for local Ollama so CPU-only laptop stays responsive).
  - Polling via ticker (e.g., 2s idle interval) + buffered notification channel (`cap=1`, non-blocking send) for immediate wake-up after job enqueue without busy-waiting.
- **Graceful Shutdown Sequence** (max 15s deadline):
  1. Stop accepting new IPC connections (drain in-flight ingestion ACKs).
  2. Cancel worker pool contexts (in-flight AI HTTP calls abort cleanly).
  3. Release active job leases back to `pending` (or rely on lease timeout on hard crash).
  4. Flush active session heartbeat timestamp.
  5. Close SQLite reader then writer pools cleanly (`WAL` checkpoint passive).

---

## 8. Background Job Processing

### 8.1 Job State Machine

```mermaid
stateDiagram-v2
    [*] --> pending: enqueue (idempotency_key unique)
    pending --> running: claim lease (locked_by, lease_expires_at)
    running --> completed: handler returns nil
    running --> pending: transient error (attempts < max) / backoff run_after
    running --> dead_letter: permanent error OR attempts >= max
    running --> pending: lease expired (daemon crash recovery)
    dead_letter --> pending: manual CLI retry
    pending --> cancelled: source deleted / user cancel
    completed --> [*]
    cancelled --> [*]
```

- **NoopProvider Queue Guard**: When `AIProvider.Name() == "noop"` (AI disabled), `activity.Service` / `extraction.Service` **must not** enqueue `classify_topic`, `extract_concepts`, or `generate_note` into `ai_jobs` (preventing unbounded queue growth while AI is disabled).
- **Atomic Claim & Expired-Lease Sweeper**:
  - Claiming uses a single atomic SQLite `UPDATE ... WHERE id = (SELECT id FROM ai_jobs WHERE status = 'pending' AND run_after <= ? ORDER BY priority ASC, created_at ASC LIMIT 1) RETURNING *` on the serialized writer pool.
  - A periodic sweeper (every 30s) resets crashed leases (`UPDATE ai_jobs SET status = 'pending', locked_by = NULL, lease_expires_at = NULL WHERE status = 'running' AND lease_expires_at < ?`).

### 8.2 Job Types (MVP)

| `job_type` | Pool | Idempotency Key | Trigger |
| --- | --- | --- | --- |
| `extract_content` | Local | `extract:<source_id>:<content_hash>` | New/changed content payload |
| `classify_topic` | AI (or rule fallback) | `classify:<source_id>:<content_hash>:<policy_ver>` | After `extract_content` |
| `extract_concepts` | AI (or rule fallback) | `concepts:<source_id>:<content_hash>:<prompt_ver>` | After `classify_topic` |
| `generate_note` | AI (optional) | `note:<session_id>:<topic_id>:<input_hash>` | Session close / manual trigger |
| `update_learner_metrics` | Local | `metrics:<session_id>:<closed_at_unix>` | Session close / explicit feedback |
| `recompute_recommendations` | Local | `recs:<date_bucket>` | Daily timer / explicit feedback |
| `purge_expired_staging` | Local | `purge:<date_bucket>` | Periodic housekeeping (hourly) |

---

## 9. API Contracts

### 9.1 Local IPC (Dual Unix Domain Sockets — HTTP/1.1 JSON)

`kizukid` exposes **two capability-scoped Unix domain sockets** inside `$XDG_RUNTIME_DIR/kizuki/` (`0700`):
1. **`ingest.sock` (`0600`, `SO_PEERCRED`)**: Used exclusively by `kizuki-native-host`. Exposes **only** `POST /v1/events` and `GET /v1/privacy/policy`. Any other route returns `403 Forbidden`.
2. **`control.sock` (`0600`, `SO_PEERCRED`)**: Used by `kizuki` CLI for all query, control, feedback, and deletion routes.

All responses use `Content-Type: application/json`. Error format:

```json
{
  "error": {
    "code": "excluded_url",
    "message": "URL matches configured privacy exclusion rule",
    "hint": "Inspect rules with: kizuki privacy rules"
  }
}
```

| Method & Path | Purpose | Key Request / Response Fields |
| --- | --- | --- |
| `GET /v1/health` | Liveness + subsystem status | `state` (`running`/`paused`), `uptime_sec`, `db_ok`, `ai_provider`, `ai_reachable`, `pending_jobs`, `dead_letter_jobs` |
| `POST /v1/control/pause` | Pause activity collection | Resp: `{state: "paused", paused_at}` |
| `POST /v1/control/resume` | Resume activity collection | Resp: `{state: "running", resumed_at}` |
| `POST /v1/control/shutdown` | Graceful daemon stop | Resp: `{accepted: true}` |
| `POST /v1/events` | Ingest activity event (`ingest.sock` & `control.sock`) | Req: `{url, title, event_type, duration_sec, incognito, extracted_html?, collector, occurred_at}` · Resp `202`: `{event_id, session_id, source_id, queued_jobs}` |
| `GET /v1/privacy/policy` | Fetch current allowlist/denylist & pause state (`ingest.sock` & `control.sock`) | Resp: `{paused, mode, allowlist: [...], denylist: [...], policy_version}` |
| `POST /v1/ingest` | Manual local text/file capture | Req: `{title, content, format, source_uri?, topic_hint?}` · Resp `202` |
| `GET /v1/sessions/today` | Today's sessions & totals | Resp: `{date, total_active_sec, sessions: [...]}` |
| `GET /v1/reports/daily?date=YYYY-MM-DD` | Daily study report | Resp: `{date, summary, by_subject, topic_transitions, concepts_extracted, pending_reviews}` |
| `POST /v1/topics/{id}/mastery` | Record explicit `self_reported` mastery | Req: `{mastery_level, concept_id?, rating?}` · Resp `201` |
| `POST /v1/topics/{id}/archive` | Archive topic without destroying evidence | Resp: `{topic_id, status: "archived"}` |
| `POST /v1/topics/{id}/merge` | Merge source topic into target topic | Req: `{target_topic_id}` · Resp: `{merged_into}` |
| `GET /v1/notes?topic=&status=&limit=` | List notes metadata | Resp: `{notes: [{id, title, path, status, topic, updated_at, version}]}` |
| `GET /v1/notes/search?q=&limit=` | FTS5 ranked search | Resp: `{query, results: [{id, title, snippet, rank, topic, status}]}` |
| `GET /v1/notes/{id}` | Read note metadata + body | Resp: `{note, content, frontmatter}` |
| `GET /v1/notes/{id}/history` | List immutable versions | Resp: `{versions: [{version, sha256, author_kind, status, created_at}]}` |
| `GET /v1/notes/{id}/diff?from=&to=` | Diff two note versions | Resp: `{from, to, unified_diff}` |
| `POST /v1/notes/{id}/revert` | Revert note to prior version (safe hash check) | Req: `{target_version}` · Resp `200` |
| `POST /v1/notes/{id}/feedback` | Record explicit feedback | Req: `{feedback_type, value, comment?}` |
| `GET /v1/learner/profile` | View explicit vs inferred profile | Resp: `{confirmed: [...], inferred: [...], familiarity: [...], mastery: [...]}` |
| `PUT /v1/learner/preferences/{key}` | Set explicit preference | Req: `{value}` |
| `DELETE /v1/learner/preferences/{key}` | Reset/delete preference | Resp: `{deleted: true}` |
| `GET /v1/reviews/recommendations` | List prioritized revisions | Resp: `{items: [{id, topic, concept, priority, due_at, reason, evidence, status}]}` |
| `POST /v1/reviews/{id}/action` | Accept / snooze / dismiss / rate | Req: `{action, rating?, snooze_hours?}` |
| `GET /v1/jobs?status=&limit=` | Inspect queue / DLQ | Resp: `{counts_by_status, jobs: [...]}` |
| `POST /v1/jobs/{id}/retry` | Re-enqueue DLQ job | Resp: `{job_id, status: "pending"}` |
| `POST /v1/data/export` | Trigger JSON/Markdown export | Req: `{dest_path, include_observations}` |
| `POST /v1/data/delete` | Scoped/full deletion (requires confirm token) | Req: `{scope, target_id, confirm: true}` |

### 9.2 Browser Native Messaging Contract (`stdio`)

Wire format: 4-byte little-endian `uint32` length prefix followed by UTF-8 JSON payload.  
- Extension → Host request size capped at **2 MiB** (reject larger frames even though browser permits more).
- Host → Extension response capped well below the **1 MiB** browser hard limit (target < 64 KiB ACK/control frames).
- Envelope:
```json
{
  "v": 1,
  "id": "uuid-v4",
  "type": "event" | "ping" | "policy_sync",
  "payload": {}
}
```
- `kizuki-native-host` performs **zero** SQLite writes and **zero** AI calls; it validates frame length, forwards **only** `event` and `policy_sync` requests to `kizukid` over `ingest.sock`, and streams back the compact JSON response.
- **MV3 Service Worker Lifecycle**: Extension uses `runtime.connectNative` with automatic reconnect on MV3 service-worker wakeups (falling back to `runtime.sendNativeMessage` for single manual captures), avoiding process-spawn churn on 15s heartbeats while tolerating worker suspension.

### 9.3 CLI Command Matrix (Standardized Proposal)

Global flags: `--json`, `--config <path>`, `--no-color`, `--verbose`.

| Command | Description | Mutating? |
| --- | --- | --- |
| `kizuki init` | First-run setup (XDG dirs, vault path, privacy mode, optional systemd unit) | Yes |
| `kizuki start` / `stop` / `status` | Daemon lifecycle & health overview | Yes / Yes / No |
| `kizuki pause` / `resume` | Pause or resume activity collection | Yes |
| `kizuki capture` / `ingest <file>` | Manual study note or file ingestion | Yes |
| `kizuki today` | Summary of today's study activity & pending jobs | No |
| `kizuki notes list [--topic --status]` | List tracked Markdown notes | No |
| `kizuki notes show <id>` | Display note content and metadata | No |
| `kizuki notes search "<query>"` | Offline FTS5 search across knowledge base | No |
| `kizuki notes history <id>` | Show version history and authorship | No |
| `kizuki notes diff <id> [--from --to]` | Diff two note versions | No |
| `kizuki notes revert <id> <version>` | Revert note to a prior version (with disk hash check) | Yes |
| `kizuki notes approve <id>` | Promote draft note to `approved` | Yes |
| `kizuki notes feedback <id> ...` | Record explicit feedback (length/depth/accuracy) | Yes |
| `kizuki topic mark <topic> --mastery <lvl>` | Record explicit `self_reported` mastery | Yes |
| `kizuki topic archive <id>` / `merge <src> <dst>` | Archive or merge topics preserving mastery evidence | Yes |
| `kizuki report daily [--date --format]` | Daily structured learning report | No |
| `kizuki learning profile` | Inspect confirmed vs inferred profile & familiarity | No |
| `kizuki learning set <key> <value>` | Explicitly set preference (overrides inferred) | Yes |
| `kizuki learning reset [key\|--inferred]` | Clear learned or explicit preference | Yes |
| `kizuki review recommendations` | List explainable revision suggestions | No |
| `kizuki review rate <id> <again\|hard\|good\|easy>` | Record recall outcome & reschedule | Yes |
| `kizuki review snooze <id> <dur>` / `dismiss <id>` | Postpone or dismiss a recommendation | Yes |
| `kizuki privacy rules` / `test <url>` | Inspect rules and test whether a URL is excluded | No |
| `kizuki jobs list [--status]` / `retry <id>` | Inspect queue / dead-letter jobs | No / Yes |
| `kizuki export` / `delete <scope> <id>` | Full data export or transactional deletion | No / Yes |

Standard exit codes: `0` success · `1` general error · `2` invalid usage/arguments · `3` daemon unreachable · `4` privacy/policy rejected · `5` conflict detected (e.g., user-edited note) · `6` confirmation required.
