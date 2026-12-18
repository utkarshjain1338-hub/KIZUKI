# ADR-0004: Browser Extension Communication

- **Status**: Accepted
- **Date**: 2026-12-18

## Context

The TypeScript WebExtensions MV3 browser extension needs a secure, reliable, low-latency mechanism on Linux to transmit permitted study activity events to `kizukid` without opening unauthenticated TCP ports to arbitrary webpages or other local processes.

## Decision

Use **WebExtensions Native Messaging (`stdio`)** between the browser extension (targeting **Chromium/Chrome first, Firefox second** per locked `OQ-02`) and a minimal Go shim (`kizuki-native-host`), which relays validated frames over a dedicated **`0600` ingestion-only Unix domain socket** (`$XDG_RUNTIME_DIR/kizuki/ingest.sock`) to `kizukid` (with `SO_PEERCRED` UID verification). `ingest.sock` exposes only `POST /v1/events` and `GET /v1/privacy/policy`, isolating it from `control.sock`. The MV3 extension uses `runtime.connectNative` with automatic reconnect on service-worker wakeups.

## Alternatives Considered

1. **Direct `fetch("http://127.0.0.1:<port>/...")` from Extension**:
   - *Rejected*: Requires `kizukid` to bind a TCP port on loopback, exposing an attack surface to any local process or malicious browser tab (CSRF/DNS-rebinding) unless complex token-provisioning flows are built.
2. **Writing drop-files to a watched directory**:
   - *Rejected*: Racy file locking, polling latency, and awkward synchronous ACK/pause status feedback to the extension.

## Consequences

- **Positive**: Zero TCP ports exposed; browser enforces `allowed_origins` / `allowed_extensions` in the Native Messaging manifest; `kizukid` enforces `SO_PEERCRED` UID matching; works cleanly with `systemd --user` socket activation or daemon lifecycle.
- **Negative**: Requires installing a Native Messaging host manifest JSON at browser-specific Linux paths (`~/.config/google-chrome/NativeMessagingHosts/`, `~/.config/chromium/NativeMessagingHosts/`, `~/.mozilla/native-messaging-hosts/`) with an **absolute path** to `kizuki-native-host` (handled by `kizuki init`).
- **Negative**: Must respect the browser **1 MiB** host-to-extension message limit (KIZUKI keeps responses < 64 KiB).

## Why Appropriate for KIZUKI

Directly satisfies Security & Privacy by Design (Principle 4) and eliminates localhost network exposure threats.
