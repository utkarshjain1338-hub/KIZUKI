# ADR-0002: SQLite vs. Other Databases

- **Status**: Accepted — Driver Selected (`modernc.org/sqlite`)
- **Date**: 2026-12-18

## Context

KIZUKI needs persistent ACID storage for study sessions, activity events, hierarchical topics, concept graphs, note versions, learner profiles, full-text search, and a durable background job queue — all running locally on a user's Linux machine with minimal memory and zero database administration.

## Decision

1. Use **SQLite 3** in **WAL mode** with **FTS5** full-text search as the sole persistent database for MVP, including the durable `ai_jobs` queue.
2. Based on the Milestone 0 empirical benchmark spike, select **`modernc.org/sqlite`** (`v1.64.0`) as KIZUKI's production driver, isolated behind `database/sql` in `internal/storage/sqlite` so switching drivers remains straightforward if needed.

## Alternatives Considered

1. **PostgreSQL**:
   - *Rejected*: Requires a separate server daemon, heavier RAM/disk footprint, user provisioning, and backup orchestration — excessive for single-user local desktop usage.
2. **DuckDB / Embedded Key-Value (BadgerDB / BoltDB)**:
   - *Rejected*: DuckDB targets OLAP rather than frequent small OLTP writes/job leasing; KV stores lack relational constraints, FTS5, and ad-hoc SQL reporting.
3. **Separate Queue (Redis / SQLite + external broker)**:
   - *Rejected*: Splitting activity ingestion and job enqueue across two engines breaks atomic transactional enqueueing (`activity_event` + `ai_job` in one transaction).

## Milestone 0 Driver Benchmark Spike (`modernc.org/sqlite` vs `github.com/mattn/go-sqlite3`)

### Environment & Methodology
- **Hardware**: Intel Core i5-8365U (4 cores / 8 threads), 7.6 GiB RAM, no GPU, local SSD (`/dev/mapper/root`).
- **OS / Toolchain**: Linux `7.3.6-17-omarchy` `x86_64`, `go1.27.5 linux/amd64`, `CGO_ENABLED=1` (`gcc` / `clang` available).
- **Driver Versions**: `modernc.org/sqlite v1.64.0` vs `github.com/mattn/go-sqlite3 v1.14.55` (compiled with `-tags fts5`).
- **Fairness Controls**: Identical schema, SQL queries, deterministic 10,000-note corpus (~3 KB/note), transaction boundaries, `MaxOpenConns(1)` writer + `MaxOpenConns(4)` reader pools, and pragmas (`WAL`, `synchronous=NORMAL`, `foreign_keys=ON`, `busy_timeout=5000`, `temp_store=MEMORY`, `secure_delete=ON`). Each driver ran in a fresh isolated OS process (`benchmarks/cmd/main.go`).

### Raw Results

| Metric | `modernc.org/sqlite v1.64.0` | `github.com/mattn/go-sqlite3 v1.14.55` | Target (NFR) |
| --- | --- | --- | --- |
| **Bench A: 1,000 Sequential TX** | `78 ms` (`12,806.6 tx/s`) · p50 `71.3µs` · p95 `118.3µs` · p99 `154.2µs` | `55 ms` (`18,175.4 tx/s`) · p50 `55.2µs` · p95 `71.3µs` · p99 `103.1µs` | p99 `< 50 ms` |
| **Bench A: 10×100 Concurrent TX** | `93 ms` (`10,781.6 tx/s`) · p50 `635.3µs` · p95 `2.43 ms` · p99 `4.03 ms` | `56 ms` (`17,952.4 tx/s`) · p50 `391.0µs` · p95 `1.45 ms` · p99 `2.35 ms` | p99 `< 50 ms` |
| **Bench A: Errors / `SQLITE_BUSY`** | `0` / `0` | `0` / `0` | `0` |
| **Bench Contention: 10x100 TX (10 Writer Conns, `busy_timeout=5000ms`, max 2 retries)** | `122 ms` (`8,178.0 tx/s`) · `1,000` commits · p50 `68.5µs` · p95 `141.1µs` · p99 `10.04 ms` · `0` errs / `0` busy / `0` retries | `88 ms` (`11,349.4 tx/s`) · `1,000` commits · p50 `46.2µs` · p95 `91.1µs` · p99 `8.30 ms` · `0` errs / `0` busy / `0` retries | p99 `< 50 ms` |
| **Bench B: Populate 10k FTS5 Notes** | `1.332 s` (DB `46.08 MB`, WAL `6.47 MB`) | `631 ms` (DB `46.08 MB`, WAL `6.47 MB`) | — |
| **Bench B: 200 FTS5 `MATCH` Queries** | `897 ms` (`222.9 q/s`) · p50 `4.92 ms` · p95 `8.09 ms` · p99 `9.46 ms` | `411 ms` (`486.1 q/s`) · p50 `2.32 ms` · p95 `3.05 ms` · p99 `3.68 ms` | p95 `< 150 ms` |
| **Bench C: Peak RSS (post-10k FTS5)** | `61.59 MB` (`HeapAlloc 0.36 MB`, `TotalAlloc 46.49 MB`, `6` GCs) | `60.04 MB` (`HeapAlloc 0.39 MB`, `TotalAlloc 46.80 MB`, `6` GCs) | Idle `< 35 MB` |
| **Bench C: Process CPU (`user` / `sys`)** | `2.339 s` / `127.6 ms` | `1.080 s` / `144.7 ms` | — |
| **Bench D: `go test -race`** | Pass (`0` data races, TX rollback & FTS sync verified) | Pass (`0` data races, ~2m48s initial `-race` CGO compile) | Pass |

*Measurement Limitation*: Bench C RSS (`~60 MB`) was measured immediately after bulk-inserting and querying 10,000 ~3 KB notes in a single process; idle daemon RSS without a 10k-note bulk load in flight will be substantially lower and will be re-verified in M5.

### Single-Writer Pool vs. Multi-Connection Contention Analysis
- **Original `Bench A Concurrent` (`MaxOpenConns(1)`)**: Measures Go `database/sql` connection-pool serialization throughput and latency when all goroutines share one writer connection (how `kizukid` operates in production). Tail latency stays tight (`~2–4 ms` p99).
- **New `Bench Contention` (10 independent writer connections)**: Measures actual SQLite WAL file-lock contention and `busy_timeout=5000ms` backoff across 10 independent writers. Both drivers achieved `1,000/1,000` commits with `0` `SQLITE_BUSY` errors and `0` application retries, while SQLite's internal lock-sleep pushed p99 tail latency to `10.04 ms` (`modernc.org/sqlite`) vs `8.30 ms` (`mattn/go-sqlite3`).
- **Conclusion**: **`modernc.org/sqlite` remains the recommended production driver**. Its multi-connection contention p99 (`10.04 ms`) is still ~5x below the `50 ms` NFR, and KIZUKI's single-writer `MaxOpenConns(1)` pool eliminates file-lock sleep tails in normal daemon operation while keeping pure-Go builds and cross-compilation intact.

### Trade-Off Analysis & Recommendation
- **`mattn/go-sqlite3`** is ~1.4x faster on WAL writes and ~2.2x faster on FTS5 search/CPU time, but requires CGO (`gcc`), `-tags fts5` on every build/test command, a ~2m48s initial `-race` C compile on this 4C/8T laptop, and a C cross-compiler for `linux/arm64` releases.
- **`modernc.org/sqlite`** is ~2.1x slower on FTS5 search (`8.09 ms` p95 vs `3.05 ms`), yet still **18x faster** than KIZUKI's `150 ms` NFR target and **12x faster** than the `50 ms` ingestion p99 target. It ships FTS5 out-of-the-box with zero build tags, zero CGO, fast `go test -race` cycles, and trivial `linux/amd64` + `linux/arm64` cross-compilation.
- **Recommendation**: Adopt **`modernc.org/sqlite`** for KIZUKI's production binary.

## Consequences

- **Positive**: Zero-ops embedded storage, pure-Go builds (`CGO_ENABLED=0` supported), native FTS5 without `-tags fts5`, atomic transactions between domain writes and job enqueues, and `PRAGMA secure_delete = ON`.
- **Negative / Risk**: Single-writer concurrency model requires discipline (one writer pool `MaxOpenConns(1)`, short transactions, `busy_timeout=5000ms`).

## Why Appropriate for KIZUKI

SQLite + `modernc.org/sqlite` aligns directly with local-first ownership, offline reliability, pure-Go Linux portability, and transactional integrity while comfortably exceeding every latency target.
