-- KIZUKI Initial Schema (0001)
-- Matches docs/database/DATABASE.md

CREATE TABLE IF NOT EXISTS study_sessions (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK(status IN ('active','paused','closed')),
    started_at INTEGER NOT NULL,
    last_activity_at INTEGER NOT NULL,
    ended_at INTEGER NULL,
    active_duration_sec INTEGER NOT NULL DEFAULT 0 CHECK(active_duration_sec >= 0),
    primary_topic_id TEXT NULL REFERENCES topics(id) ON DELETE SET NULL,
    created_mode TEXT NOT NULL CHECK(created_mode IN ('auto','manual'))
);

CREATE TABLE IF NOT EXISTS sources (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL CHECK(kind IN ('web','local_file','manual_note')),
    canonical_uri TEXT NOT NULL UNIQUE,
    domain TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    content_hash TEXT NOT NULL DEFAULT '',
    primary_topic_id TEXT NULL REFERENCES topics(id) ON DELETE SET NULL,
    first_seen_at INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    visit_count INTEGER NOT NULL DEFAULT 1 CHECK(visit_count >= 1)
);

CREATE TABLE IF NOT EXISTS source_staging (
    source_id TEXT PRIMARY KEY REFERENCES sources(id) ON DELETE CASCADE,
    content_hash TEXT NOT NULL,
    cleaned_text TEXT NOT NULL,
    extracted_meta_json TEXT NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS activity_events (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES study_sessions(id) ON DELETE CASCADE,
    source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    event_type TEXT NOT NULL CHECK(event_type IN ('page_view','heartbeat','scroll_depth','manual_capture','topic_shift')),
    collector TEXT NOT NULL,
    occurred_at INTEGER NOT NULL,
    duration_sec INTEGER NOT NULL DEFAULT 0 CHECK(duration_sec >= 0 AND duration_sec <= 3600),
    active_tab_ratio REAL NOT NULL DEFAULT 1.0 CHECK(active_tab_ratio >= 0.0 AND active_tab_ratio <= 1.0),
    content_hash TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS subjects (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS topics (
    id TEXT PRIMARY KEY,
    subject_id TEXT NOT NULL REFERENCES subjects(id) ON DELETE RESTRICT,
    parent_topic_id TEXT NULL REFERENCES topics(id) ON DELETE SET NULL,
    slug TEXT NOT NULL,
    name TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','archived','merged')),
    merged_into_topic_id TEXT NULL REFERENCES topics(id) ON DELETE SET NULL,
    classification_source TEXT NOT NULL CHECK(classification_source IN ('explicit_user','rule_based','ai_inferred')),
    created_at INTEGER NOT NULL,
    UNIQUE(subject_id, slug)
);

CREATE TABLE IF NOT EXISTS topic_transitions (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES study_sessions(id) ON DELETE CASCADE,
    from_topic_id TEXT NULL REFERENCES topics(id) ON DELETE SET NULL,
    to_topic_id TEXT NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
    detected_at INTEGER NOT NULL,
    detection_method TEXT NOT NULL CHECK(detection_method IN ('rule','ai','manual'))
);

CREATE TABLE IF NOT EXISTS concepts (
    id TEXT PRIMARY KEY,
    topic_id TEXT NOT NULL REFERENCES topics(id) ON DELETE RESTRICT,
    canonical_name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('definition','principle','example','formula','command','pitfall')),
    summary TEXT NOT NULL,
    detail_markdown TEXT NOT NULL DEFAULT '',
    is_executable INTEGER NOT NULL DEFAULT 0 CHECK(is_executable = 0),
    provenance TEXT NOT NULL CHECK(provenance IN ('explicit_user','rule_extracted','ai_extracted')),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE(topic_id, canonical_name, kind)
);

CREATE TABLE IF NOT EXISTS source_concepts (
    source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    concept_id TEXT NOT NULL REFERENCES concepts(id) ON DELETE CASCADE,
    confidence REAL NOT NULL DEFAULT 1.0 CHECK(confidence >= 0.0 AND confidence <= 1.0),
    extracted_at INTEGER NOT NULL,
    PRIMARY KEY(source_id, concept_id)
);

CREATE TABLE IF NOT EXISTS concept_links (
    from_concept_id TEXT NOT NULL REFERENCES concepts(id) ON DELETE CASCADE,
    to_concept_id TEXT NOT NULL REFERENCES concepts(id) ON DELETE CASCADE,
    relation_type TEXT NOT NULL CHECK(relation_type IN ('prerequisite','related','contrasts_with','example_of')),
    weight REAL NOT NULL DEFAULT 0.5 CHECK(weight >= 0.0 AND weight <= 1.0),
    link_source TEXT NOT NULL CHECK(link_source IN ('explicit_user','deterministic','embedding','ai_inferred')),
    PRIMARY KEY(from_concept_id, to_concept_id, relation_type),
    CHECK(from_concept_id <> to_concept_id)
);

CREATE TABLE IF NOT EXISTS notes (
    id TEXT PRIMARY KEY,
    topic_id TEXT NULL REFERENCES topics(id) ON DELETE SET NULL,
    slug TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    vault_rel_path TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL CHECK(status IN ('draft','review_pending','approved','user_edited','conflict_draft','archived')),
    current_version INTEGER NOT NULL DEFAULT 1 CHECK(current_version >= 1),
    disk_sha256 TEXT NOT NULL,
    fts_rowid INTEGER NULL UNIQUE,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS note_versions (
    id TEXT PRIMARY KEY,
    note_id TEXT NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
    version INTEGER NOT NULL CHECK(version >= 1),
    author_kind TEXT NOT NULL CHECK(author_kind IN ('ai_generated','user_edit','template','merge')),
    content_sha256 TEXT NOT NULL,
    content_markdown TEXT NOT NULL,
    provider_name TEXT NULL,
    model_name TEXT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE(note_id, version)
);

CREATE VIRTUAL TABLE IF NOT EXISTS notes_fts USING fts5(
    note_id UNINDEXED,
    title,
    topic_name,
    body,
    tags,
    tokenize='porter unicode61'
);

CREATE TABLE IF NOT EXISTS user_feedback (
    id TEXT PRIMARY KEY,
    target_kind TEXT NOT NULL CHECK(target_kind IN ('note','concept','topic','recommendation')),
    target_id TEXT NOT NULL,
    feedback_code TEXT NOT NULL,
    comment TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS learner_preferences (
    pref_key TEXT NOT NULL,
    scope_kind TEXT NOT NULL DEFAULT 'global' CHECK(scope_kind IN ('global','subject','topic')),
    scope_id TEXT NOT NULL DEFAULT '',
    pref_value TEXT NOT NULL,
    signal_source TEXT NOT NULL CHECK(signal_source IN ('explicit_user','implicit_obs')),
    confidence REAL NOT NULL CHECK(confidence >= 0.0 AND confidence <= 1.0),
    candidate_counts_json TEXT NOT NULL DEFAULT '{}',
    evidence_count INTEGER NOT NULL DEFAULT 0 CHECK(evidence_count >= 0),
    updated_at INTEGER NOT NULL,
    expires_at INTEGER NULL,
    PRIMARY KEY(pref_key, scope_kind, scope_id)
);

CREATE TABLE IF NOT EXISTS learning_observations (
    id TEXT PRIMARY KEY,
    session_id TEXT NULL REFERENCES study_sessions(id) ON DELETE SET NULL,
    topic_id TEXT NULL REFERENCES topics(id) ON DELETE SET NULL,
    obs_type TEXT NOT NULL,
    numeric_value REAL NOT NULL DEFAULT 0,
    metadata_json TEXT NOT NULL DEFAULT '{}',
    observed_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS topic_familiarity (
    topic_id TEXT PRIMARY KEY REFERENCES topics(id) ON DELETE CASCADE,
    familiarity_score REAL NOT NULL DEFAULT 0.0 CHECK(familiarity_score >= 0.0 AND familiarity_score <= 1.0),
    distinct_study_days INTEGER NOT NULL DEFAULT 0,
    revisit_count INTEGER NOT NULL DEFAULT 0,
    total_active_sec INTEGER NOT NULL DEFAULT 0,
    last_studied_at INTEGER NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS mastery_evidence (
    id TEXT PRIMARY KEY,
    topic_id TEXT NOT NULL REFERENCES topics(id) ON DELETE RESTRICT,
    concept_id TEXT NULL REFERENCES concepts(id) ON DELETE SET NULL,
    evidence_source TEXT NOT NULL CHECK(evidence_source IN ('self_reported','verified_check')),
    mastery_level TEXT NOT NULL CHECK(mastery_level IN ('unknown','developing','proficient','mastered')),
    rating TEXT NULL CHECK(rating IN ('again','hard','good','easy')),
    recorded_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS knowledge_gaps (
    id TEXT PRIMARY KEY,
    topic_id TEXT NOT NULL REFERENCES topics(id) ON DELETE RESTRICT,
    concept_id TEXT NULL REFERENCES concepts(id) ON DELETE SET NULL,
    hypothesis_kind TEXT NOT NULL,
    confidence REAL NOT NULL CHECK(confidence >= 0.0 AND confidence <= 1.0),
    rationale TEXT NOT NULL,
    status TEXT NOT NULL CHECK(status IN ('open','addressed','dismissed')),
    detected_at INTEGER NOT NULL,
    resolved_at INTEGER NULL
);

CREATE TABLE IF NOT EXISTS revision_recommendations (
    id TEXT PRIMARY KEY,
    topic_id TEXT NOT NULL REFERENCES topics(id) ON DELETE RESTRICT,
    concept_id TEXT NULL REFERENCES concepts(id) ON DELETE SET NULL,
    priority_score REAL NOT NULL,
    due_at INTEGER NOT NULL,
    interval_days REAL NOT NULL DEFAULT 1.0 CHECK(interval_days >= 0.0),
    ease_factor REAL NOT NULL DEFAULT 2.5 CHECK(ease_factor >= 1.3 AND ease_factor <= 3.0),
    repetitions INTEGER NOT NULL DEFAULT 0 CHECK(repetitions >= 0),
    reason_summary TEXT NOT NULL CHECK(length(reason_summary) > 0),
    evidence_json TEXT NOT NULL DEFAULT '{}',
    status TEXT NOT NULL CHECK(status IN ('pending','accepted','snoozed','dismissed','completed')),
    snoozed_until INTEGER NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS ai_jobs (
    id TEXT PRIMARY KEY,
    job_type TEXT NOT NULL,
    idempotency_key TEXT NOT NULL UNIQUE,
    payload_json TEXT NOT NULL,
    status TEXT NOT NULL CHECK(status IN ('pending','running','completed','dead_letter','cancelled')),
    priority INTEGER NOT NULL DEFAULT 100,
    attempts INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL DEFAULT 3,
    run_after INTEGER NOT NULL,
    locked_by TEXT NULL,
    lease_expires_at INTEGER NULL,
    last_error_code TEXT NULL,
    last_error_msg TEXT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_sessions_status_last_act ON study_sessions(status, last_activity_at);
CREATE INDEX IF NOT EXISTS idx_events_session_occurred  ON activity_events(session_id, occurred_at);
CREATE INDEX IF NOT EXISTS idx_events_source_occurred   ON activity_events(source_id, occurred_at);
CREATE INDEX IF NOT EXISTS idx_sources_domain           ON sources(domain);
CREATE INDEX IF NOT EXISTS idx_staging_expires          ON source_staging(expires_at);
CREATE INDEX IF NOT EXISTS idx_topics_parent            ON topics(parent_topic_id);
CREATE INDEX IF NOT EXISTS idx_concepts_topic           ON concepts(topic_id);
CREATE INDEX IF NOT EXISTS idx_notes_topic_status       ON notes(topic_id, status);
CREATE INDEX IF NOT EXISTS idx_observations_topic_time  ON learning_observations(topic_id, observed_at);
CREATE INDEX IF NOT EXISTS idx_gaps_status_topic        ON knowledge_gaps(status, topic_id);
CREATE INDEX IF NOT EXISTS idx_recs_status_due          ON revision_recommendations(status, due_at, priority_score DESC);
CREATE INDEX IF NOT EXISTS idx_jobs_claim               ON ai_jobs(status, run_after, priority ASC)
    WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_jobs_lease               ON ai_jobs(status, lease_expires_at)
    WHERE status = 'running';
