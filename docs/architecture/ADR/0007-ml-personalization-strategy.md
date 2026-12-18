# ADR-0007: ML Personalization Strategy

- **Status**: Accepted
- **Date**: 2026-12-18

## Context

KIZUKI's Learner Intelligence domain aims to learn preferred note structures/depths, detect potential knowledge gaps, and recommend revisions. A common pitfall is prematurely training custom ML models on sparse single-user data or conflating passive behavioral telemetry (e.g., opening a page 5 times) with comprehension or preference.

## Decision

In the MVP, implement Learner Intelligence using **transparent, rule-based heuristics, Dirichlet-Categorical confidence-weighted updates (with Beta-Bernoulli for binary flags) with exponential recency decay ($H=60\text{d}$), and SM-2/FSRS-inspired revision scheduling**. **Do not train a custom ML model in the MVP.**

Explicitly separate four concepts in schema and code:
1. **Explicit User Preference** (`confidence = 1.0`, always wins)
2. **Observed Behavior** (`learning_observations`)
3. **Familiarity Estimate** (`topic_familiarity`, capped `< 0.70` without verification)
4. **Demonstrated Mastery** (`mastery_evidence`, entered in MVP via `kizuki topic mark` as `self_reported` per locked `OQ-06`, never inferred passively)

Personalization quality is evaluated without ML via `draft_approval_rate` and `heavy_edit_rate` tracked in `learning_observations`.

## Alternatives Considered

1. **Train a custom classifier / RL recommender from day one**:
   - *Rejected*: Cold-start failure on single-user data, opaque recommendations, high Python/ML runtime overhead, and high risk of overfitting to noisy dwell time.
2. **Purely static templates (no personalization)**:
   - *Rejected*: Fails KIZUKI's core vision of progressively adapting to how the user learns.

## Consequences

- **Positive**: Every recommendation and preference weight is 100% explainable (`reason_summary` + `evidence_json`), zero-shot functional on day one, lightweight in pure Go, and free of pseudoscientific personality diagnoses.
- **Positive**: Structured `learning_observations` and `user_feedback` tables create a clean, labeled dataset for **optional** post-MVP offline Python evaluation before any ML model is ever promoted.
- **Negative**: Requires thoughtful threshold tuning (decay half-life, confidence gate `>= 0.70`).

## Why Appropriate for KIZUKI

Matches Section 6 ("Do not train a custom ML model in the initial implementation") and builds user trust through transparency and control.
