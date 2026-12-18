// Package domain defines KIZUKI's pure, infrastructure-free core types and invariants.
package domain

import (
	"fmt"
	"strings"
	"time"
)

// Typed string IDs prevent accidental argument swapping across repositories and services.
type (
	SessionID string
	EventID   string
	SourceID  string
	SubjectID string
	TopicID   string
	ConceptID string
	NoteID    string
	JobID     string
)

// FamiliarityCapWithoutMastery enforces that passive exposure alone never implies mastery.
const FamiliarityCapWithoutMastery = 0.69

// SessionStatus represents the lifecycle state of a StudySession.
type SessionStatus string

const (
	SessionActive SessionStatus = "active"
	SessionPaused SessionStatus = "paused"
	SessionClosed SessionStatus = "closed"
)

// Valid reports whether s is a recognized SessionStatus.
func (s SessionStatus) Valid() bool {
	switch s {
	case SessionActive, SessionPaused, SessionClosed:
		return true
	default:
		return false
	}
}

// SignalSource strictly separates confirmed user intent from inferred or observed signals.
type SignalSource string

const (
	SignalExplicitUser  SignalSource = "explicit_user"
	SignalImplicitObs   SignalSource = "implicit_obs"
	SignalAIInferred    SignalSource = "ai_inferred"
	SignalSelfReported  SignalSource = "self_reported"
	SignalVerifiedCheck SignalSource = "verified_check"
)

// Valid reports whether s is a recognized SignalSource.
func (s SignalSource) Valid() bool {
	switch s {
	case SignalExplicitUser, SignalImplicitObs, SignalAIInferred, SignalSelfReported, SignalVerifiedCheck:
		return true
	default:
		return false
	}
}

// NoteStatus governs human control over generated and user-edited notes.
type NoteStatus string

const (
	NoteDraft         NoteStatus = "draft"
	NoteReviewPending NoteStatus = "review_pending"
	NoteApproved      NoteStatus = "approved"
	NoteUserEdited    NoteStatus = "user_edited"
	NoteConflictDraft NoteStatus = "conflict_draft"
	NoteArchived      NoteStatus = "archived"
)

// Valid reports whether s is a recognized NoteStatus.
func (s NoteStatus) Valid() bool {
	switch s {
	case NoteDraft, NoteReviewPending, NoteApproved, NoteUserEdited, NoteConflictDraft, NoteArchived:
		return true
	default:
		return false
	}
}

// MasteryLevel represents explicit self-reported or verified understanding.
type MasteryLevel string

const (
	MasteryUnknown    MasteryLevel = "unknown"
	MasteryDeveloping MasteryLevel = "developing"
	MasteryProficient MasteryLevel = "proficient"
	MasteryMastered   MasteryLevel = "mastered"
)

// Valid reports whether m is a recognized MasteryLevel.
func (m MasteryLevel) Valid() bool {
	switch m {
	case MasteryUnknown, MasteryDeveloping, MasteryProficient, MasteryMastered:
		return true
	default:
		return false
	}
}

// ConceptKind categorizes an extracted atomic unit of knowledge.
type ConceptKind string

const (
	ConceptDefinition ConceptKind = "definition"
	ConceptPrinciple  ConceptKind = "principle"
	ConceptExample    ConceptKind = "example"
	ConceptFormula    ConceptKind = "formula"
	ConceptCommand    ConceptKind = "command"
	ConceptPitfall    ConceptKind = "pitfall"
)

// Valid reports whether k is a recognized ConceptKind.
func (k ConceptKind) Valid() bool {
	switch k {
	case ConceptDefinition, ConceptPrinciple, ConceptExample, ConceptFormula, ConceptCommand, ConceptPitfall:
		return true
	default:
		return false
	}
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

// Validate checks StudySession invariants.
func (s StudySession) Validate() error {
	if s.ID == "" {
		return fmt.Errorf("%w: session id is required", ErrValidation)
	}
	if !s.Status.Valid() {
		return fmt.Errorf("%w: invalid session status %q", ErrValidation, s.Status)
	}
	if s.ActiveDurationSec < 0 {
		return fmt.Errorf("%w: negative active duration", ErrValidation)
	}
	if s.CreatedMode != "auto" && s.CreatedMode != "manual" {
		return fmt.Errorf("%w: invalid created mode %q", ErrValidation, s.CreatedMode)
	}
	return nil
}

// CanonicalSource holds a scrubbed URL or local file reference (never raw secrets or trackers).
type CanonicalSource struct {
	ID             SourceID
	Kind           string // "web" | "local_file" | "manual_note"
	CanonicalURI   string
	Domain         string
	Title          string
	ContentHash    string
	PrimaryTopicID *TopicID
	FirstSeenAt    time.Time
	LastSeenAt     time.Time
	VisitCount     int
}

// ActivityEvent represents a privacy-filtered study observation.
type ActivityEvent struct {
	ID             EventID
	SessionID      SessionID
	SourceID       SourceID
	EventType      string // "page_view" | "heartbeat" | "scroll_depth" | "manual_capture" | "topic_shift"
	OccurredAt     time.Time
	DurationSec    int
	ActiveTabRatio float64
	ContentHash    string
	Collector      string // "extension_chrome" | "extension_firefox" | "cli_manual"
}

// Validate checks ActivityEvent bounds and required fields.
func (e ActivityEvent) Validate() error {
	if e.ID == "" || e.SessionID == "" || e.SourceID == "" {
		return fmt.Errorf("%w: event, session, and source ids are required", ErrValidation)
	}
	if e.DurationSec < 0 || e.DurationSec > 3600 {
		return fmt.Errorf("%w: duration_sec %d out of [0, 3600]", ErrValidation, e.DurationSec)
	}
	if e.ActiveTabRatio < 0.0 || e.ActiveTabRatio > 1.0 {
		return fmt.Errorf("%w: active_tab_ratio %v out of [0, 1]", ErrValidation, e.ActiveTabRatio)
	}
	if e.OccurredAt.IsZero() {
		return fmt.Errorf("%w: occurred_at is required", ErrValidation)
	}
	return nil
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
	ClassificationSource string
	CreatedAt            time.Time
}

// Concept is an atomic unit of knowledge extracted from permitted sources.
type Concept struct {
	ID             ConceptID
	TopicID        TopicID
	CanonicalName  string
	Kind           ConceptKind
	Summary        string
	DetailMarkdown string
	IsExecutable   bool // Hard invariant: must always be false
	Provenance     string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Validate enforces Concept safety and structural invariants.
func (c Concept) Validate() error {
	if c.ID == "" || c.TopicID == "" {
		return fmt.Errorf("%w: concept and topic ids are required", ErrValidation)
	}
	if !c.Kind.Valid() {
		return fmt.Errorf("%w: invalid concept kind %q", ErrValidation, c.Kind)
	}
	if c.IsExecutable {
		return fmt.Errorf("%w: extracted concepts must never be executable", ErrValidation)
	}
	if strings.TrimSpace(c.CanonicalName) == "" || strings.TrimSpace(c.Summary) == "" {
		return fmt.Errorf("%w: canonical_name and summary are required", ErrValidation)
	}
	return nil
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

// NoteVersion stores an immutable snapshot of a Note.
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

// LearnerPreference distinguishes explicit overrides from decayed inferred weights.
type LearnerPreference struct {
	Key             string
	ScopeKind       string // "global" | "subject" | "topic"
	ScopeID         string
	Value           string
	Source          SignalSource // explicit_user | implicit_obs
	Confidence      float64
	CandidateCounts map[string]float64
	EvidenceCnt     int
	UpdatedAt       time.Time
	ExpiresAt       *time.Time
}

// Validate enforces explicit preference confidence=1.0 and bounds.
func (p LearnerPreference) Validate() error {
	if strings.TrimSpace(p.Key) == "" || strings.TrimSpace(p.Value) == "" {
		return fmt.Errorf("%w: preference key and value are required", ErrValidation)
	}
	if p.Source != SignalExplicitUser && p.Source != SignalImplicitObs {
		return fmt.Errorf("%w: invalid preference signal source %q", ErrValidation, p.Source)
	}
	if p.Confidence < 0.0 || p.Confidence > 1.0 {
		return fmt.Errorf("%w: confidence %v out of [0, 1]", ErrValidation, p.Confidence)
	}
	if p.Source == SignalExplicitUser && p.Confidence != 1.0 {
		return fmt.Errorf("%w: explicit_user preference must have confidence 1.0", ErrValidation)
	}
	return nil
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

// Validate ensures familiarity score bounds and passive-exposure cap.
func (f TopicFamiliarity) Validate(hasMasteryEvidence bool) error {
	if f.TopicID == "" {
		return fmt.Errorf("%w: topic_id is required", ErrValidation)
	}
	if f.FamiliarityScore < 0.0 || f.FamiliarityScore > 1.0 {
		return fmt.Errorf("%w: familiarity_score %v out of [0, 1]", ErrValidation, f.FamiliarityScore)
	}
	if !hasMasteryEvidence && f.FamiliarityScore > FamiliarityCapWithoutMastery {
		return fmt.Errorf("%w: familiarity_score cannot exceed %.2f without mastery evidence", ErrValidation, FamiliarityCapWithoutMastery)
	}
	return nil
}

// MasteryEvidence records explicit self-reported or quiz-verified mastery.
type MasteryEvidence struct {
	ID             string
	TopicID        TopicID
	ConceptID      *ConceptID
	EvidenceSource SignalSource // SignalSelfReported | SignalVerifiedCheck
	MasteryLevel   MasteryLevel
	Rating         string // optional "again" | "hard" | "good" | "easy"
	RecordedAt     time.Time
}

// Validate ensures mastery evidence is never passively inferred.
func (m MasteryEvidence) Validate() error {
	if m.ID == "" || m.TopicID == "" {
		return fmt.Errorf("%w: id and topic_id are required", ErrValidation)
	}
	if m.EvidenceSource != SignalSelfReported && m.EvidenceSource != SignalVerifiedCheck {
		return fmt.Errorf("%w: mastery evidence cannot use source %q", ErrValidation, m.EvidenceSource)
	}
	if !m.MasteryLevel.Valid() {
		return fmt.Errorf("%w: invalid mastery level %q", ErrValidation, m.MasteryLevel)
	}
	return nil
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

// Validate ensures every gap hypothesis includes an explanation.
func (g KnowledgeGap) Validate() error {
	if g.ID == "" || g.TopicID == "" {
		return fmt.Errorf("%w: id and topic_id are required", ErrValidation)
	}
	if strings.TrimSpace(g.Rationale) == "" {
		return fmt.Errorf("%w: knowledge gap rationale is required", ErrValidation)
	}
	return nil
}

// RevisionRecommendation is always explainable and user-controllable.
type RevisionRecommendation struct {
	ID            string
	TopicID       TopicID
	ConceptID     *ConceptID
	PriorityScore float64
	DueAt         time.Time
	ReasonSummary string // Mandatory human-readable explanation
	EvidenceJSON  string
	Status        string // "pending" | "accepted" | "snoozed" | "dismissed" | "completed"
	SnoozedUntil  *time.Time
}

// Validate ensures every recommendation carries a non-empty ReasonSummary.
func (r RevisionRecommendation) Validate() error {
	if r.ID == "" || r.TopicID == "" {
		return fmt.Errorf("%w: id and topic_id are required", ErrValidation)
	}
	if strings.TrimSpace(r.ReasonSummary) == "" {
		return fmt.Errorf("%w: recommendation reason_summary is required", ErrValidation)
	}
	return nil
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
