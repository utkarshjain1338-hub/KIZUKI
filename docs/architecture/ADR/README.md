# KIZUKI — Architecture Decision Records (ADR) Index

All significant architectural decisions for KIZUKI are recorded here using the standard Context / Decision / Alternatives / Consequences / Uncertainty format.

| ID | Title | Status | Summary |
| --- | --- | --- | --- |
| [ADR-0001](0001-modular-monolith-vs-microservices.md) | Modular Monolith vs. Microservices | Accepted | Single Go daemon (`kizukid`) with strict `internal/` domain boundaries; zero microservices in MVP. |
| [ADR-0002](0002-sqlite-vs-other-databases.md) | SQLite vs. Other Databases | Accepted | Embedded SQLite (WAL + FTS5) for transactional state, queue, and search; CGO vs pure-Go spike in M0. |
| [ADR-0003](0003-cli-first-architecture.md) | CLI-First Architecture | Accepted | Thin `kizuki` CLI over Unix socket + human/JSON output; no React/Tauri GUI in MVP. |
| [ADR-0004](0004-browser-extension-communication.md) | Browser Extension Communication | Accepted | WebExtensions Native Messaging (`stdio`) → `kizuki-native-host` → Unix domain socket (`0600`). |
| [ADR-0005](0005-ai-provider-abstraction.md) | AI Provider Abstraction | Accepted | Stateless `AIProvider` interface with strict JSON schema validation and `NoopProvider` fallback. |
| [ADR-0006](0006-local-vs-cloud-inference.md) | Local vs. Cloud Inference | Accepted | Provider-agnostic async support for both local Ollama and cloud HTTPS APIs; default disabled (`noop`). |
| [ADR-0007](0007-ml-personalization-strategy.md) | ML Personalization Strategy | Accepted | Rule-based + Beta-Bernoulli confidence-weighted profile & SM-2 scheduling in MVP; no custom ML training. |
| [ADR-0008](0008-markdown-storage-strategy.md) | Markdown Storage Strategy | Accepted | Local Markdown vault with YAML frontmatter + SQLite `note_versions` + SHA-256 edit conflict protection. |
| [ADR-0009](0009-opencode-integration-role.md) | OpenCode Integration Role | Accepted | Use OpenCode v2.5.1 for AI-assisted development; do not use as default runtime inference API. |
