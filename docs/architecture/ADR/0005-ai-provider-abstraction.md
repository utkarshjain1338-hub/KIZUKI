# ADR-0005: AI Provider Abstraction

- **Status**: Accepted
- **Date**: 2026-12-18

## Context

KIZUKI relies on AI for optional async classification, concept extraction, and note drafting, but must remain **AI-provider independent** (Principle 9), function fully when AI is offline (FR-005, NFR-004), and protect against prompt injection and malformed model outputs.

## Decision

Define a narrow, stateless `AIProvider` interface in `internal/ai` whose primary operation is `CompleteStructured(ctx, CompletionRequest) (CompletionResponse, error)` enforcing:
1. Separated `SystemPrompt`, `UntrustedData` (delimited), and `UserDirectives` (bounded allowlist).
2. Strict JSON Schema output validation before any domain persistence.
3. First-class `NoopProvider` (for offline/disabled mode), `OllamaProvider`, and `OpenAICompatibleProvider`.

## Alternatives Considered

1. **Direct SDK coupling (e.g., official OpenAI/Anthropic/OpenCode SDK types across domain services)**:
   - *Rejected*: Leaks vendor schemas, retry semantics, and tool-calling concepts into Content Intelligence.
2. **Heavy multi-agent orchestration framework (LangChain-style abstractions)**:
   - *Rejected*: Unnecessary complexity, opaque prompts, and poor fit for deterministic Go services.

## Consequences

- **Positive**: Domain services (`content`, `notes`) never know which model or vendor fulfilled a request; providers can be swapped via `config.toml`; `NoopProvider` makes offline testing and AI-disabled operation trivial.
- **Negative**: Lowest-common-denominator structured JSON contract requires careful prompt/schema design for smaller local models.

## Why Appropriate for KIZUKI

Guarantees AI-provider independence, testability, and strict containment of untrusted model outputs.
