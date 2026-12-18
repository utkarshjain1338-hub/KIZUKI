# KIZUKI — Database Design (`DATABASE.md`)

| Field | Value |
| --- | --- |
| **Product** | KIZUKI (気づき) — Personal Learning Intelligence |
| **Engine** | SQLite 3 (WAL mode, Foreign Keys ON, FTS5) |
| **Status** | Draft — Pending Architecture Review |
| **Last Updated** | 2026-12-18 |

---

## 1. Design Principles & SQLite Configuration

1. **Privacy by Minimization**: Store canonicalized educational `sources` and `activity_events` only for permitted study domains. Transient extracted text is stored in `source_staging` with a strict `expires_at` TTL and purged automatically; raw browsing history and full HTML are **never** persisted long-term.
2. **Domain Separation**: Content Intelligence (`subjects`, `topics`, `concepts`, `notes`) and Learner Intelligence (`learner_preferences`, `learning_observations`, `topic_familiarity`, `mastery_evidence`, `knowledge_gaps`, `revision_recommendations`) live in distinct tables with explicit provenance columns (`signal_source`).
3. **Mandatory Connection Pragmas** (applied on every SQLite connection open):
   - `PRAGMA journal_mode = WAL;`
   - `PRAGMA synchronous = NORMAL;` (or `FULL` if user configures maximum durability)
   - `PRAGMA foreign_keys = ON;`
   - `PRAGMA busy_timeout = 5000;`
   - `PRAGMA temp_store = MEMORY;`
   - `PRAGMA secure_delete = ON;` (ensures deleted sensitive/private records are overwritten rather than left in freelist pages)

---

## 2. Entity-Relationship Diagram

```mermaid
erDiagram
    STUDY_SESSIONS ||--o{ ACTIVITY_EVENTS : "contains"
    STUDY_SESSIONS ||--o{ TOPIC_TRANSITIONS : "records"
    STUDY_SESSIONS ||--o{ LEARNING_OBSERVATIONS : "emits"
    SOURCES ||--o{ ACTIVITY_EVENTS : "observed_in"
    SOURCES ||--o| SOURCE_STAGING : "transient_text"
    SOURCES ||--o{ SOURCE_CONCEPTS : "mentions"

    SUBJECTS ||--o{ TOPICS : "groups"
    TOPICS ||--o{ TOPICS : "parent_subtopic"
    TOPICS ||--o{ CONCEPTS : "organizes"
    TOPICS ||--o{ NOTES : "scopes"
    TOPICS ||--o| TOPIC_FAMILIARITY : "estimates"
    TOPICS ||--o{ MASTERY_EVIDENCE : "verifies"
    TOPICS ||--o{ KNOWLEDGE_GAPS : "hypothesizes"
    TOPICS ||--o{ REVISION_RECOMMENDATIONS : "schedules"

    CONCEPTS ||--o{ SOURCE_CONCEPTS : "extracted_from"
    CONCEPTS ||--o{ CONCEPT_LINKS : "relates_from"
    CONCEPTS ||--o{ CONCEPT_LINKS : "relates_to"
    CONCEPTS ||--o{ KNOWLEDGE_GAPS : "targets"
    CONCEPTS ||--o{ REVISION_RECOMMENDATIONS : "targets"

    NOTES ||--o{ NOTE_VERSIONS : "tracks"
    NOTES ||--o{ USER_FEEDBACK : "receives"
    TOPICS ||--o{ USER_FEEDBACK : "receives"
```

---

## 3. Core Tables & Schema Specification

All timestamps are stored as **UTC ISO-8601 strings** (`YYYY-MM-DDTHH:MM:SS.fffZ`) or **Unix epoch milliseconds** consistently — KIZUKI standardizes on **UTC Unix milliseconds (`INTEGER`)** for range-index efficiency and timezone-agnostic sorting, with `TEXT` IDs (UUIDv7 / ULID for time-ordered primary keys).

### 3.1 Sessions, Sources & Activity

#### `study_sessions`
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `title` | `TEXT` | `NOT NULL DEFAULT ''` | Optional user or derived label |
| `status` | `TEXT` | `NOT NULL CHECK(status IN ('active','paused','closed'))` | Session state |
| `started_at` | `INTEGER` | `NOT NULL` | UTC ms |
| `last_activity_at` | `INTEGER` | `NOT NULL` | Used for idle timeout |
| `ended_at` | `INTEGER` | `NULL` | Set when `closed` |
| `active_duration_sec` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK(active_duration_sec >= 0)` | Accumulated active seconds |
| `primary_topic_id` | `TEXT` | `NULL REFERENCES topics(id) ON DELETE SET NULL` | Dominant topic if known |
| `created_mode` | `TEXT` | `NOT NULL CHECK(created_mode IN ('auto','manual'))` | How session began |

#### `sources`
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `kind` | `TEXT` | `NOT NULL CHECK(kind IN ('web','local_file','manual_note'))` | Source origin |
| `canonical_uri` | `TEXT` | `NOT NULL UNIQUE` | Normalized URL (scrubbed query) or file URI |
| `domain` | `TEXT` | `NOT NULL DEFAULT ''` | Hostname for web sources |
| `title` | `TEXT` | `NOT NULL DEFAULT ''` | Page/document title |
| `content_hash` | `TEXT` | `NOT NULL DEFAULT ''` | SHA-256 of latest cleaned text |
| `primary_topic_id` | `TEXT` | `NULL REFERENCES topics(id) ON DELETE SET NULL` | Classified topic |
| `first_seen_at` | `INTEGER` | `NOT NULL` | UTC ms |
| `last_seen_at` | `INTEGER` | `NOT NULL` | UTC ms |
| `visit_count` | `INTEGER` | `NOT NULL DEFAULT 1 CHECK(visit_count >= 1)` | Aggregate counter |

#### `source_staging` *(Transient Extraction Buffer)*
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `source_id` | `TEXT` | `PRIMARY KEY REFERENCES sources(id) ON DELETE CASCADE` | One active payload per source |
| `content_hash` | `TEXT` | `NOT NULL` | Matches `sources.content_hash` |
| `cleaned_text` | `TEXT` | `NOT NULL` | Sanitized educational text only |
| `extracted_meta_json` | `TEXT` | `NOT NULL DEFAULT '{}'` | Headings, code/command blocks |
| `created_at` | `INTEGER` | `NOT NULL` | UTC ms |
| `expires_at` | `INTEGER` | `NOT NULL` | 7-day default TTL; purged by `purge_expired_staging` |

> **TTL vs. Deduplication Invariant**: Before skipping content extraction based on matching `sources.content_hash`, `activity.Service` / `extraction.Service` **must** verify that a non-expired `source_staging` row still exists if downstream extraction/note generation is needed. If `source_staging` was purged after 7 days, re-populate it from the new payload.

#### `activity_events`
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `session_id` | `TEXT` | `NOT NULL REFERENCES study_sessions(id) ON DELETE CASCADE` | Owning session |
| `source_id` | `TEXT` | `NOT NULL REFERENCES sources(id) ON DELETE CASCADE` | Canonical source (see deletion rule below) |
| `event_type` | `TEXT` | `NOT NULL CHECK(event_type IN ('page_view','heartbeat','scroll_depth','manual_capture','topic_shift'))` | Event kind |
| `collector` | `TEXT` | `NOT NULL` | e.g., `extension_chrome`, `cli_manual` |
| `occurred_at` | `INTEGER` | `NOT NULL` | UTC ms |
| `duration_sec` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK(duration_sec >= 0 AND duration_sec <= 3600)` | Clamped delta |
| `active_tab_ratio` | `REAL` | `NOT NULL DEFAULT 1.0 CHECK(active_tab_ratio >= 0.0 AND active_tab_ratio <= 1.0)` | Focus ratio |
| `content_hash` | `TEXT` | `NOT NULL DEFAULT ''` | Hash at time of event |

> **Source Deletion Integrity Rule**: When `kizuki delete source <id>` deletes a `sources` row (cascading its `activity_events`), the deletion transaction **must** recompute `study_sessions.active_duration_sec` for every affected `session_id` from the remaining `activity_events` so session totals never drift out of sync.

---

### 3.2 Content Intelligence Tables

#### `subjects`
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `slug` | `TEXT` | `NOT NULL UNIQUE` | URL/filename safe identifier |
| `name` | `TEXT` | `NOT NULL UNIQUE` | e.g., `Computer Networks` |
| `description` | `TEXT` | `NOT NULL DEFAULT ''` | Brief scope |
| `created_at` | `INTEGER` | `NOT NULL` | UTC ms |

#### `topics` *(Supports Topics, Subtopics, Archive & Merge)*
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `subject_id` | `TEXT` | `NOT NULL REFERENCES subjects(id) ON DELETE RESTRICT` | Parent subject |
| `parent_topic_id` | `TEXT` | `NULL REFERENCES topics(id) ON DELETE SET NULL` | `NULL` = top-level topic; non-null = subtopic |
| `slug` | `TEXT` | `NOT NULL` | Unique within subject |
| `name` | `TEXT` | `NOT NULL` | e.g., `TLS Handshake` |
| `status` | `TEXT` | `NOT NULL DEFAULT 'active' CHECK(status IN ('active','archived','merged'))` | Prefer archive/merge over delete |
| `merged_into_topic_id` | `TEXT` | `NULL REFERENCES topics(id) ON DELETE SET NULL` | Target topic when `status = 'merged'` |
| `classification_source` | `TEXT` | `NOT NULL CHECK(classification_source IN ('explicit_user','rule_based','ai_inferred'))` | Provenance |
| `created_at` | `INTEGER` | `NOT NULL` | UTC ms |
| *Constraint* | | `UNIQUE(subject_id, slug)` | Prevents duplicate topic slugs per subject |

> **Topic Archival, Merging & Deletion Policy**:
> - Normal reorganization uses **archive** (`status = 'archived'`) or **merge** (`kizuki topic merge <src> <dst>`), which atomically re-parents `concepts`, `notes`, `mastery_evidence`, `knowledge_gaps`, `revision_recommendations`, and `topic_familiarity` to `<dst>` before marking `<src>` as `merged`.
> - `concepts.topic_id`, `mastery_evidence.topic_id`, `knowledge_gaps.topic_id`, and `revision_recommendations.topic_id` use **`ON DELETE RESTRICT`** so historical learning evidence can never be silently destroyed by accidental topic deletion. Explicit `kizuki delete topic <id>` is permitted only after re-parenting or with `--force` explicit purge confirmation.

#### `topic_transitions`
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `session_id` | `TEXT` | `NOT NULL REFERENCES study_sessions(id) ON DELETE CASCADE` | Session |
| `from_topic_id` | `TEXT` | `NULL REFERENCES topics(id) ON DELETE SET NULL` | Previous topic |
| `to_topic_id` | `TEXT` | `NOT NULL REFERENCES topics(id) ON DELETE CASCADE` | New topic |
| `detected_at` | `INTEGER` | `NOT NULL` | UTC ms |
| `detection_method` | `TEXT` | `NOT NULL CHECK(detection_method IN ('rule','ai','manual'))` | How detected |

#### `concepts`
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `topic_id` | `TEXT` | `NOT NULL REFERENCES topics(id) ON DELETE RESTRICT` | Primary topic (protected from accidental cascade) |
| `canonical_name` | `TEXT` | `NOT NULL` | Normalized concept name |
| `kind` | `TEXT` | `NOT NULL CHECK(kind IN ('definition','principle','example','formula','command','pitfall'))` | Educational type |
| `summary` | `TEXT` | `NOT NULL` | Accurate concise content |
| `detail_markdown` | `TEXT` | `NOT NULL DEFAULT ''` | Escaped Markdown body (commands fenced) |
| `is_executable` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK(is_executable = 0)` | Hard invariant: always 0 |
| `provenance` | `TEXT` | `NOT NULL CHECK(provenance IN ('explicit_user','rule_extracted','ai_extracted'))` | Origin |
| `created_at` | `INTEGER` | `NOT NULL` | UTC ms |
| `updated_at` | `INTEGER` | `NOT NULL` | UTC ms |
| *Constraint* | | `UNIQUE(topic_id, canonical_name, kind)` | Deduplication key |

#### `source_concepts` *(Many-to-Many Provenance)*
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `source_id` | `TEXT` | `NOT NULL REFERENCES sources(id) ON DELETE CASCADE` | Source |
| `concept_id` | `TEXT` | `NOT NULL REFERENCES concepts(id) ON DELETE CASCADE` | Concept |
| `confidence` | `REAL` | `NOT NULL DEFAULT 1.0 CHECK(confidence >= 0.0 AND confidence <= 1.0)` | Extraction confidence |
| `extracted_at` | `INTEGER` | `NOT NULL` | UTC ms |
| *Constraint* | | `PRIMARY KEY(source_id, concept_id)` | Composite PK |

#### `concept_links` *(Cross-Source Knowledge Graph)*
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `from_concept_id` | `TEXT` | `NOT NULL REFERENCES concepts(id) ON DELETE CASCADE` | Source node |
| `to_concept_id` | `TEXT` | `NOT NULL REFERENCES concepts(id) ON DELETE CASCADE` | Target node |
| `relation_type` | `TEXT` | `NOT NULL CHECK(relation_type IN ('prerequisite','related','contrasts_with','example_of'))` | Edge label |
| `weight` | `REAL` | `NOT NULL DEFAULT 0.5 CHECK(weight >= 0.0 AND weight <= 1.0)` | Link strength |
| `link_source` | `TEXT` | `NOT NULL CHECK(link_source IN ('explicit_user','deterministic','embedding','ai_inferred'))` | Provenance |
| *Constraint* | | `PRIMARY KEY(from_concept_id, to_concept_id, relation_type)` | Composite PK |
| *Constraint* | | `CHECK(from_concept_id <> to_concept_id)` | No self-loops |

---

### 3.3 Notes, Versions & Full-Text Search

#### `notes`
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `topic_id` | `TEXT` | `NULL REFERENCES topics(id) ON DELETE SET NULL` | Primary topic |
| `slug` | `TEXT` | `NOT NULL UNIQUE` | Unique slug |
| `title` | `TEXT` | `NOT NULL` | Note title |
| `vault_rel_path` | `TEXT` | `NOT NULL UNIQUE` | Relative path inside vault |
| `status` | `TEXT` | `NOT NULL CHECK(status IN ('draft','review_pending','approved','user_edited','conflict_draft','archived'))` | Human control gate |
| `current_version` | `INTEGER` | `NOT NULL DEFAULT 1 CHECK(current_version >= 1)` | Latest version number |
| `disk_sha256` | `TEXT` | `NOT NULL` | Last known file hash on disk |
| `fts_rowid` | `INTEGER` | `NULL UNIQUE` | Maps directly to `notes_fts.rowid` for O(1) updates/deletes |
| `created_at` | `INTEGER` | `NOT NULL` | UTC ms |
| `updated_at` | `INTEGER` | `NOT NULL` | UTC ms |

#### `note_versions` *(Immutable History)*
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `note_id` | `TEXT` | `NOT NULL REFERENCES notes(id) ON DELETE CASCADE` | Parent note |
| `version` | `INTEGER` | `NOT NULL CHECK(version >= 1)` | Monotonic per note |
| `author_kind` | `TEXT` | `NOT NULL CHECK(author_kind IN ('ai_generated','user_edit','template','merge'))` | Who produced it |
| `content_sha256` | `TEXT` | `NOT NULL` | SHA-256 of version body |
| `content_markdown` | `TEXT` | `NOT NULL` | Full snapshot for diff/revert |
| `provider_name` | `TEXT` | `NULL` | e.g., `ollama` |
| `model_name` | `TEXT` | `NULL` | e.g., `qwen2.5:7b` |
| `created_at` | `INTEGER` | `NOT NULL` | UTC ms |
| *Constraint* | | `UNIQUE(note_id, version)` | Unique version per note |

#### `notes_fts` *(SQLite FTS5 Virtual Table)*
- `CREATE VIRTUAL TABLE notes_fts USING fts5(note_id UNINDEXED, title, topic_name, body, tags, tokenize='porter unicode61');`
- Updated synchronously inside the same transaction as `notes` / `note_versions` writes. Storing `notes.fts_rowid` enables `DELETE FROM notes_fts WHERE rowid = ?` in O(1) time without full-table FTS5 scans.

---

### 3.4 Learner Intelligence Tables

#### `user_feedback`
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `target_kind` | `TEXT` | `NOT NULL CHECK(target_kind IN ('note','concept','topic','recommendation'))` | Entity kind |
| `target_id` | `TEXT` | `NOT NULL` | Entity ID |
| `feedback_code` | `TEXT` | `NOT NULL` | e.g., `too_long`, `too_shallow`, `helpful`, `inaccurate`, `needs_review` |
| `comment` | `TEXT` | `NOT NULL DEFAULT ''` | Optional user note |
| `created_at` | `INTEGER` | `NOT NULL` | UTC ms |

#### `learner_preferences`
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `pref_key` | `TEXT` | `NOT NULL` | Allowlisted key (e.g., `note.length`, `explanation.depth`) |
| `scope_kind` | `TEXT` | `NOT NULL DEFAULT 'global' CHECK(scope_kind IN ('global','subject','topic'))` | Context scope |
| `scope_id` | `TEXT` | `NOT NULL DEFAULT ''` | `''` for global, else `subject_id`/`topic_id` |
| `pref_value` | `TEXT` | `NOT NULL` | Winning/explicit bounded scalar/enum |
| `signal_source` | `TEXT` | `NOT NULL CHECK(signal_source IN ('explicit_user','implicit_obs'))` | Explicit always wins |
| `confidence` | `REAL` | `NOT NULL CHECK(confidence >= 0.0 AND confidence <= 1.0)` | `1.0` for `explicit_user`; Dirichlet max posterior otherwise |
| `candidate_counts_json` | `TEXT` | `NOT NULL DEFAULT '{}'` | Decayed Dirichlet-Categorical pseudo-counts `{"concise":2.5,...}` |
| `evidence_count` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK(evidence_count >= 0)` | Supporting signals |
| `updated_at` | `INTEGER` | `NOT NULL` | UTC ms |
| `expires_at` | `INTEGER` | `NULL` | Decay horizon for `implicit_obs` |
| *Constraint* | | `PRIMARY KEY(pref_key, scope_kind, scope_id)` | Supports global + per-subject/topic preferences |

#### `learning_observations` *(Factual Behavioral Telemetry)*
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `session_id` | `TEXT` | `NULL REFERENCES study_sessions(id) ON DELETE SET NULL` | Related session |
| `topic_id` | `TEXT` | `NULL REFERENCES topics(id) ON DELETE SET NULL` | Related topic |
| `obs_type` | `TEXT` | `NOT NULL` | e.g., `topic_revisit`, `note_shortened`, `dwell_bucket`, `topic_switch` |
| `numeric_value` | `REAL` | `NOT NULL DEFAULT 0` | Measured metric |
| `metadata_json` | `TEXT` | `NOT NULL DEFAULT '{}'` | Structured non-PII context |
| `observed_at` | `INTEGER` | `NOT NULL` | UTC ms |

#### `topic_familiarity` *(Exposure Estimate — Never Mastery)*
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `topic_id` | `TEXT` | `PRIMARY KEY REFERENCES topics(id) ON DELETE CASCADE` | Topic |
| `familiarity_score` | `REAL` | `NOT NULL DEFAULT 0.0 CHECK(familiarity_score >= 0.0 AND familiarity_score <= 1.0)` | Capped `< 0.70` without mastery evidence |
| `distinct_study_days` | `INTEGER` | `NOT NULL DEFAULT 0` | Exposure breadth |
| `revisit_count` | `INTEGER` | `NOT NULL DEFAULT 0` | Total revisits |
| `total_active_sec` | `INTEGER` | `NOT NULL DEFAULT 0` | Cumulative study seconds |
| `last_studied_at` | `INTEGER` | `NULL` | UTC ms |
| `updated_at` | `INTEGER` | `NOT NULL` | UTC ms |

#### `mastery_evidence` *(Explicit Verification Only)*
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `topic_id` | `TEXT` | `NOT NULL REFERENCES topics(id) ON DELETE RESTRICT` | Topic (protected from cascade) |
| `concept_id` | `TEXT` | `NULL REFERENCES concepts(id) ON DELETE SET NULL` | Optional specific concept |
| `evidence_source` | `TEXT` | `NOT NULL CHECK(evidence_source IN ('self_reported','verified_check'))` | Never inferred |
| `mastery_level` | `TEXT` | `NOT NULL CHECK(mastery_level IN ('unknown','developing','proficient','mastered'))` | Level |
| `rating` | `TEXT` | `NULL CHECK(rating IN ('again','hard','good','easy'))` | Optional recall rating |
| `recorded_at` | `INTEGER` | `NOT NULL` | UTC ms |

#### `knowledge_gaps` *(Explainable Hypotheses)*
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `topic_id` | `TEXT` | `NOT NULL REFERENCES topics(id) ON DELETE RESTRICT` | Topic (protected from cascade) |
| `concept_id` | `TEXT` | `NULL REFERENCES concepts(id) ON DELETE SET NULL` | Optional concept |
| `hypothesis_kind` | `TEXT` | `NOT NULL` | e.g., `unresolved_revisits`, `stale_exposure`, `missing_prereq`, `user_flagged` |
| `confidence` | `REAL` | `NOT NULL CHECK(confidence >= 0.0 AND confidence <= 1.0)` | Hypothesis confidence |
| `rationale` | `TEXT` | `NOT NULL` | Human-readable explanation |
| `status` | `TEXT` | `NOT NULL CHECK(status IN ('open','addressed','dismissed'))` | Lifecycle |
| `detected_at` | `INTEGER` | `NOT NULL` | UTC ms |
| `resolved_at` | `INTEGER` | `NULL` | UTC ms |

#### `revision_recommendations`
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `topic_id` | `TEXT` | `NOT NULL REFERENCES topics(id) ON DELETE RESTRICT` | Topic (protected from cascade) |
| `concept_id` | `TEXT` | `NULL REFERENCES concepts(id) ON DELETE SET NULL` | Optional concept |
| `priority_score` | `REAL` | `NOT NULL` | Higher = more urgent |
| `due_at` | `INTEGER` | `NOT NULL` | UTC ms |
| `interval_days` | `REAL` | `NOT NULL DEFAULT 1.0 CHECK(interval_days >= 0.0)` | SM-2 interval |
| `ease_factor` | `REAL` | `NOT NULL DEFAULT 2.5 CHECK(ease_factor >= 1.3 AND ease_factor <= 3.0)` | SM-2 ease |
| `repetitions` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK(repetitions >= 0)` | Successful reps |
| `reason_summary` | `TEXT` | `NOT NULL CHECK(length(reason_summary) > 0)` | Mandatory explanation |
| `evidence_json` | `TEXT` | `NOT NULL DEFAULT '{}'` | Supporting metrics |
| `status` | `TEXT` | `NOT NULL CHECK(status IN ('pending','accepted','snoozed','dismissed','completed'))` | User control |
| `snoozed_until` | `INTEGER` | `NULL` | UTC ms |
| `updated_at` | `INTEGER` | `NOT NULL` | UTC ms |

---

### 3.5 AI Processing Job Queue

#### `ai_jobs`
| Column | Type | Constraints | Notes |
| --- | --- | --- | --- |
| `id` | `TEXT` | `PRIMARY KEY` | ULID |
| `job_type` | `TEXT` | `NOT NULL` | `extract_content`, `classify_topic`, etc. |
| `idempotency_key` | `TEXT` | `NOT NULL UNIQUE` | Prevents duplicate work |
| `payload_json` | `TEXT` | `NOT NULL` | References IDs only (no secrets) |
| `status` | `TEXT` | `NOT NULL CHECK(status IN ('pending','running','completed','dead_letter','cancelled'))` | State |
| `priority` | `INTEGER` | `NOT NULL DEFAULT 100` | Lower = higher priority |
| `attempts` | `INTEGER` | `NOT NULL DEFAULT 0` | Current attempt count |
| `max_attempts` | `INTEGER` | `NOT NULL DEFAULT 3` | Retry budget |
| `run_after` | `INTEGER` | `NOT NULL` | Backoff eligibility (UTC ms) |
| `locked_by` | `TEXT` | `NULL` | Worker instance ID |
| `lease_expires_at` | `INTEGER` | `NULL` | Crash recovery deadline |
| `last_error_code` | `TEXT` | `NULL` | Sanitized error code |
| `last_error_msg` | `TEXT` | `NULL` | Redacted error summary |
| `created_at` | `INTEGER` | `NOT NULL` | UTC ms |
| `updated_at` | `INTEGER` | `NOT NULL` | UTC ms |

- **Atomic Claim & Expired-Lease Recovery Queries**:
```sql
-- Claim next eligible job (executed on serialized writer pool)
UPDATE ai_jobs
SET status = 'running', locked_by = ?, lease_expires_at = ?, updated_at = ?
WHERE id = (
    SELECT id FROM ai_jobs
    WHERE status = 'pending' AND run_after <= ?
    ORDER BY priority ASC, created_at ASC
    LIMIT 1
)
RETURNING *;

-- Periodic expired-lease reaper (every 30s)
UPDATE ai_jobs
SET status = 'pending', locked_by = NULL, lease_expires_at = NULL, updated_at = ?
WHERE status = 'running' AND lease_expires_at < ?;
```

---

## 4. Key Indexes

```sql
CREATE INDEX idx_sessions_status_last_act ON study_sessions(status, last_activity_at);
CREATE INDEX idx_events_session_occurred  ON activity_events(session_id, occurred_at);
CREATE INDEX idx_events_source_occurred   ON activity_events(source_id, occurred_at);
CREATE INDEX idx_sources_domain           ON sources(domain);
CREATE INDEX idx_staging_expires          ON source_staging(expires_at);
CREATE INDEX idx_topics_parent            ON topics(parent_topic_id);
CREATE INDEX idx_concepts_topic           ON concepts(topic_id);
CREATE INDEX idx_notes_topic_status       ON notes(topic_id, status);
CREATE INDEX idx_observations_topic_time  ON learning_observations(topic_id, observed_at);
CREATE INDEX idx_gaps_status_topic        ON knowledge_gaps(status, topic_id);
CREATE INDEX idx_recs_status_due          ON revision_recommendations(status, due_at, priority_score DESC);
CREATE INDEX idx_jobs_claim               ON ai_jobs(status, run_after, priority ASC)
    WHERE status = 'pending';
CREATE INDEX idx_jobs_lease               ON ai_jobs(status, lease_expires_at)
    WHERE status = 'running';
```

---

## 5. Migration Strategy

1. **Embedded Forward-Only SQL**: Migration files live in `internal/storage/migrations/` (`0001_initial_schema.sql`, `0002_...`) and are embedded into the Go binary via `//go:embed`.
2. **Tracking Table**: `schema_migrations(version INTEGER PRIMARY KEY, name TEXT NOT NULL, checksum_sha256 TEXT NOT NULL, applied_at INTEGER NOT NULL)`.
3. **Startup Behavior**:
   - Acquire exclusive migration lock.
   - Verify checksums of already-applied migrations (fail loudly if tampered).
   - If pending migrations exist, create an automatic pre-migration SQLite backup (`sqlite3 .backup` / online backup API) under `$XDG_DATA_HOME/kizuki/backups/` before applying inside a transaction.
4. **No Destructive Down-Migrations in Production**: Rollbacks restore the pre-migration backup rather than running risky `DROP COLUMN` / `DROP TABLE` down scripts.
