# ADR-0006: Local vs. Cloud Inference

- **Status**: Accepted
- **Date**: 2026-12-18

## Context

Users have varying privacy requirements and hardware capabilities. For example, the target development machine (`Intel Core i5-8365U`, 4C/8T, no dedicated GPU, Ollama not installed) cannot run large local models quickly, whereas a workstation user may want 100% air-gapped local Ollama inference, and another user may prefer a fast cloud API with an explicit API key.

## Decision

Support **both** local inference (Ollama on `127.0.0.1`) and cloud HTTPS inference (OpenAI-compatible / provider adapters) behind `AIProvider`, with **default mode set to `disabled` (`NoopProvider`)** on fresh install until the user explicitly configures a provider.

## Alternatives Considered

1. **Local-Only (Mandatory Ollama)**:
   - *Rejected*: Unusable or sluggish on CPU-only laptops without GPU acceleration; blocks adoption for users without local models installed.
2. **Cloud-Only**:
   - *Rejected*: Violates local-first privacy preferences for users studying proprietary/sensitive material.

## Consequences

- **Positive**: Zero unexpected network egress or CPU saturation on first install; users explicitly opt into local or cloud inference and can even route per task or fall back cleanly.
- **Positive**: `ai_jobs` queue and worker concurrency (`default=1` for Ollama) prevent local CPU thrashing.
- **Negative**: Prompts must be concise enough to work reliably on smaller local models (e.g., 7B–8B quantized) as well as cloud models.

## Why Appropriate for KIZUKI

Respects user privacy, hardware diversity, and offline-first reliability without sacrificing capability.
