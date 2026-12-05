# Kurcl Implementation Progress

Updated: 2026-12-05

| Stage | Scope (TASK §17) | Status | Evidence / notes |
|---|---|---|---|
| 1 | Domain, protobuf, core contracts, fake core, neutral selector | COMPLETE (Stage 1 only) | `docs/reports/stage-1.md`; build/test/vet/race green |
| 2 | Mihomo adapter, generic supervisor, private endpoints | NOT STARTED | — |
| 3 | Storage, parsers, transactional subscriptions | NOT STARTED | — |
| 4 | Health-check scheduling, daemon reconciliation | NOT STARTED | — |
| 5 | gRPC server/client, CLI | NOT STARTED | — |
| 6 | Bubble Tea/Bubbles TUI | NOT STARTED | — |
| 7 | systemd/install, integration tests, README | NOT STARTED | — |

## Decisions log (Stage 1)

- Module path: `github.com/Technik12345/kurcl` (repository was empty; no prior identity found).
- Pinned Go version: `go 1.26.0` (supported; minimum declared by the concurrent
  backend research for Charm v2.2.x). Environment verification used Go 1.27.4.
- Node identity: SHA-256 over canonical effective connection settings, excluding display name
  and source/subscription metadata. Opaque extension payload is included because it may carry
  connectivity-affecting options that must not be silently dropped.
- Selector ranking: valid fresh comparable ping first, then healthy before degraded, then
  latency ascending, then node ID for deterministic ties. Missing/stale/mismatched-target ping
  is ranked after valid fresh ping. Active node is sticky; standby speed never preempts it.
- Fail-closed rule: selection attempts confirm `Core.Select` with `Core.Selected` and an injected
  production-path verifier. Any failure calls `Core.Reject` and places the candidate in cooldown.
- Cooldowns: exponential from initial (30s default) to maximum (5m default); successful
  verified selection clears that node's cooldown.
- Proto wire package: `kurcl.v1`; generated bindings committed under `api/gen/kurcl/v1`.
- Backend research (`docs/reports/backend-research.md`) is preserved. It was read to
  shape future Stage 2 constraints only; Stage 1 added no Mihomo code or adapter
  dependencies and remains core-neutral. Charm v2 pins are deferred to Stage 6.

## Open concerns / limitations (Stage 1)

- Only the neutral layer and fake core exist; Mihomo, storage, RPC transport server, CLI and TUI
  are not implemented yet. No MVP claim.
- Real remote protocol interoperability is unverified.
- Selector waits for the bounded round (or deadline) rather than first success, but automatic
  retry/backoff orchestration belongs to the Stage 4 daemon loop.
