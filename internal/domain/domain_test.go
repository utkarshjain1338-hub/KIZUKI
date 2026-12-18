package domain

import (
	"errors"
	"testing"
	"time"
)

func TestConceptValidate_NonExecutableInvariant(t *testing.T) {
	now := time.Now().UTC()
	valid := Concept{
		ID:            "con_1",
		TopicID:       "top_1",
		CanonicalName: "ip-route",
		Kind:          ConceptCommand,
		Summary:       "Inspect Linux routing table",
		IsExecutable:  false,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid concept, got %v", err)
	}

	execConcept := valid
	execConcept.IsExecutable = true
	if err := execConcept.Validate(); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for executable concept, got %v", err)
	}
}

func TestTopicFamiliarity_CappedWithoutMastery(t *testing.T) {
	fam := TopicFamiliarity{
		TopicID:          "top_1",
		FamiliarityScore: 0.75,
	}
	if err := fam.Validate(false); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation when familiarity exceeds cap without mastery, got %v", err)
	}
	if err := fam.Validate(true); err != nil {
		t.Fatalf("expected valid familiarity when mastery evidence exists, got %v", err)
	}
}

func TestMasteryEvidence_RejectsPassiveSources(t *testing.T) {
	m := MasteryEvidence{
		ID:             "me_1",
		TopicID:        "top_1",
		EvidenceSource: SignalImplicitObs,
		MasteryLevel:   MasteryMastered,
		RecordedAt:     time.Now().UTC(),
	}
	if err := m.Validate(); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for implicit mastery source, got %v", err)
	}

	m.EvidenceSource = SignalSelfReported
	if err := m.Validate(); err != nil {
		t.Fatalf("expected valid self_reported mastery, got %v", err)
	}
}

func TestLearnerPreference_ExplicitConfidenceInvariant(t *testing.T) {
	p := LearnerPreference{
		Key:        "note.length",
		ScopeKind:  "global",
		Value:      "concise",
		Source:     SignalExplicitUser,
		Confidence: 0.8,
	}
	if err := p.Validate(); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation when explicit preference confidence != 1.0, got %v", err)
	}

	p.Confidence = 1.0
	if err := p.Validate(); err != nil {
		t.Fatalf("expected valid explicit preference, got %v", err)
	}
}

func TestExplanationsRequired(t *testing.T) {
	gap := KnowledgeGap{ID: "gap_1", TopicID: "top_1", Rationale: "   "}
	if err := gap.Validate(); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for blank gap rationale, got %v", err)
	}

	rec := RevisionRecommendation{ID: "rec_1", TopicID: "top_1", ReasonSummary: ""}
	if err := rec.Validate(); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for empty recommendation reason, got %v", err)
	}
}
