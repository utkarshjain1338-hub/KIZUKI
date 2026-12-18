# ADR-0001: Modular Monolith vs. Microservices

- **Status**: Accepted
- **Date**: 2026-12-18

## Context

KIZUKI spans 13 distinct functional modules (Activity Collection, Content Extraction, Session Management, Topic Classification, Knowledge Management, Note Generation, AI Provider Integration, Personalization Engine, Learning Analytics, Recommendation Engine, Storage, CLI Interface, Security & Privacy) and two major intelligence domains (Content Intelligence and Learner Intelligence).

We must decide whether to deploy these as independent microservices (separate processes/containers communicating over HTTP/gRPC/brokers) or as a single modular monolith.

## Decision

Build KIZUKI as a **Go modular monolith** (`kizukid` daemon + thin `kizuki` CLI and `kizuki-native-host` shim) with strict `internal/` package boundaries and explicit service interfaces.

## Alternatives Considered

1. **Microservices (separate Go/Python services + Redis/NATS)**:
   - *Rejected*: Introduces multi-process lifecycle complexity, network serialization overhead, distributed transaction failures, higher memory footprint (violating NFR-002's < 35 MB idle RSS target), and slows early domain iteration.
2. **Unstructured Monolith (flat packages, shared global DB handles)**:
   - *Rejected*: Leads to tight coupling between Content Intelligence and Learner Intelligence, making future extraction of an optional Python ML sidecar painful.

## Consequences

- **Positive**: Single static binary, sub-25 MB idle RSS, ACID transactions across session/activity/job tables, simple `systemd --user` supervision, and fast local integration testing.
- **Positive**: Strict Go `internal/` boundaries (`content` and `learner` do not import each other) preserve clean extraction seams if a Python ML sidecar is added post-MVP.
- **Negative**: Requires discipline in code reviews and dependency-direction tests to prevent boundary erosion.

## Why Appropriate for KIZUKI

KIZUKI is a single-user, local-first Linux tool running on a laptop (4C/8T, no GPU). A modular monolith delivers reliability and minimal resource consumption without sacrificing long-term modularity.
