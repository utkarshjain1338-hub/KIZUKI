# ADR-0009: OpenCode Integration Role

- **Status**: Accepted
- **Date**: 2026-12-18

## Context

The proposed stack lists OpenCode for "AI-assisted development and potential agent integration" with the explicit requirement to investigate actual supported OpenCode integration mechanisms before designing runtime integration.

Direct inspection of `opencode v2.5.1` installed on the target host and official OpenCode documentation verified:
- `opencode serve` exposes a v2 headless HTTP server (OpenAPI 3.1.0, `--hostname`, `--port`, `--cors`, `--service`, `--stdio`, HTTP Basic Auth via `OPENCODE_SERVER_USERNAME` / `OPENCODE_SERVER_PASSWORD`).
- `opencode run --format json --archived --standalone|--server` supports non-interactive JSONL event streaming.
- `opencode acp` provides an Agent Client Protocol server.
- Official SDKs target TypeScript (`@opencode/sdk`, `@opencode-ai/sdk`); there is no official Go SDK.

## Decision

1. **Primary Role — Development Tooling**: Use OpenCode for AI-assisted software development of KIZUKI (coding, refactoring, test generation), governed by `AGENTS.md`.
2. **Runtime Inference — Excluded from MVP Default Path**: Do **not** use OpenCode as KIZUKI's default runtime inference backend. Use direct, stateless HTTP adapters (`OllamaProvider`, `OpenAICompatibleProvider`, `NoopProvider`) behind `AIProvider`.
3. **Optional Future Adapter (Post-MVP, Disabled by Default)**: Any future `OpenCodeProvider` adapter must be strictly opt-in, connect only to loopback `opencode serve`, enforce an explicit tool-deny configuration (`"permission": "deny"` for shell/file/MCP tools), use `--archived` / isolated workspace, and validate outputs through KIZUKI's JSON Schema validator.

## Alternatives Considered

1. **Use `opencode serve` or `opencode run` as KIZUKI's primary runtime AI backend**:
   - *Rejected*: OpenCode is an interactive *agentic coding harness* with workspace sessions, tool-calling loops, and Bun runtime overhead. Feeding untrusted scraped webpage text into an agent capable of shell/file tool execution creates an unacceptable prompt-injection-to-RCE blast radius, high memory/latency overhead, and tight coupling to an evolving v1→v2 agent API.

## Consequences

- **Positive**: Eliminates agentic RCE risk from untrusted web content, keeps `kizukid` lightweight and fast, and avoids Bun/OpenCode runtime dependency for KIZUKI end users.
- **Negative**: If a user specifically wants to route KIZUKI extraction through an existing OpenCode subscription later, they must wait for the post-MVP hardened opt-in adapter.

## Why Appropriate for KIZUKI

Follows Security by Design (Principle 4), Minimal Resource Consumption (Principle 5), and AI-Provider Independence (Principle 9).
