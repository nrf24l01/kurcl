# Kurcl Implementation Progress

Updated: 2026-12-05

| Stage | Scope (TASK §17) | Status | Evidence / notes |
|---|---|---|---|
| 1 | Domain, protobuf, core contracts, fake core, neutral selector | COMPLETE (Stage 1 only) | `docs/reports/stage-1.md`; review P2-1..7 + P3 and re-review R1–R9 fixed; final review **PASS** at `aea988a`; scoped build/test/vet/race green |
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
- Node identity: SHA-256 over canonical effective connection settings, excluding display
  name and source/subscription metadata (`Node.Metadata`). Opaque `Extensions` is
  restricted to effective connection options and included in identity because it may
  carry connectivity-affecting options that must not be silently dropped.
- ALPN order is identity-bearing; protocol option keys preserve case; trimmed-key
  collisions are rejected. Extension payloads are bounded to 64 KiB.
- Selector ranking: valid fresh comparable ping first, then healthy before degraded, then
  latency ascending, then node ID for deterministic ties. Missing/stale/mismatched-target
  ping is ranked after valid fresh ping. Active node is sticky; standby speed never
  preempts it.
- Selector `Connect` rounds are single-flight. `Connect`, `Invalidate` and the
  `ObserveConnectivity` failover path serialize all production-core mutations and
  publish/clear state via a core-operation lock. Publication re-checks the round
  generation under the state lock, so cancellation/invalidation cannot publish a
  stale active node. Health observations also require a non-zero timestamp and are
  guarded by generation, in-progress state and freshness.
- Fail-closed rule: selection attempts confirm `Core.Select` with `Core.Selected` and an
  injected production-path verifier. Any failure calls `Core.Reject` on a bounded
  detached context and places the candidate in cooldown. Incomplete round-deadline
  candidates, caller cancellation and the overall selection deadline do not cool down
  candidates. `Config.SelectionTimeout` bounds probe + apply + verify end-to-end.
- Cooldowns: exponential from initial (30s default) to maximum (5m default); successful
  verified selection clears that node's cooldown.
- Proto wire package: `kurcl.v1`; generated bindings committed under `api/gen/kurcl/v1`.
- Backend research (`docs/reports/backend-research.md`) is preserved. It was read to
  shape future Stage 2 constraints only; Stage 1 added no Mihomo code or adapter
  dependencies and remains core-neutral. Charm v2 pins are deferred to Stage 6.
- Independent review (`docs/reports/stage-1-review.md`) P2-1..7 and tractable P3 items
  were fixed in Stage 1-owned packages. Re-review (`docs/reports/stage-1-rereview.md`)
  R1–R9 were then fixed: serialized observe/failover vs publication, atomic
  generation+publish, cancellation/deadline no-cooldown, end-to-end selection timeout,
  nested adapter import scan, cross-source dedup test, zero-timestamp rejection, fake
  stop-before-start watcher closure, and doc corrections. P3-5 and a possible
  `Status.Generation` field remain deferred because they change the shared
  `internal/core` contract.

## Final review acceptance (Stage 1)

- `docs/reports/stage-1-final-review.md` reviewed commit `aea988a`:
  Stage 1 spec compliance **PASS**, code quality **PASS with non-blocking residuals**,
  R1–R9 **resolved**, no Stage 2 foundation blocker.
- No further Stage 1 implementation changes were made after this acceptance.
- The Stage 1 package set remains the verification scope while Stage 2 WIP
  (`internal/supervisor`, `internal/core/mihomo`) is concurrently incomplete.

### Stage 4 handoff residuals (non-blocking)

These are accepted residuals, not open Stage 1 findings. Stage 4 must handle them:

- **Invalidate/fail-closed error means stop the core.** `Invalidate` can return an
  error if acquiring the core-operation lock or doing the final `Reject` times out.
  State is already cleared, but the backend selection may still be active until the
  in-flight core operation finishes. Treat any Invalidate/fail-closed error as
  “fail-closed unverified” and stop/restart the core; do not report a clean
  disconnect.
- **Cleanup timeout is separate from round timeout.** `Config.SelectionTimeout`
  bounds probe + select/confirm + verify + publish for the overall round.
  `Config.RejectTimeout` separately bounds detached fail-closed cleanup and core-op
  lock acquisition. Do not conflate them or let cleanup extend the selection round.
- **The production-path verifier must obey cancellation/deadline.** Publication does
  not re-check `roundCtx` after a verifier returns nil. A verifier that ignores its
  context and returns success after the deadline could publish a late selection.
  Verifiers used by Stage 4 must return promptly on `ctx.Done()`.
- **Health observations need a real completion timestamp.** `ObserveConnectivity`
  rejects zero `At`; Stage 4 must stamp the completed cycle with monotonic-enough
  time and pass the active generation when available.
- **Neutral helper layout.** The import scanner treats every first-level
  `internal/core/<name>` as an adapter. A future neutral helper under `internal/core`
  must be placed elsewhere or explicitly exempted with review.
- P3-5 (`ProbeRequest` samples/median optional for connectivity checks) and a
  possible `Status.Generation` field remain deferred because they change the shared
  `internal/core` contract.

## Open concerns / limitations (Stage 1)

- Only the neutral layer and fake core exist; Mihomo, storage, RPC transport server, CLI and TUI
  are not implemented yet. No MVP claim.
- Real remote protocol interoperability is unverified.
- Selector internally serializes `Connect`/`Invalidate` and guards stale observations; the
  Stage 4 daemon still owns the single reconciliation loop and event ordering.
- P3-5 (`ProbeRequest` samples/median optional for connectivity checks) and a possible
  `Status.Generation` field require coordination on the shared `internal/core` contract.
- `docs/reports/stage-1-review.md`, `.diff`, `stage-1-rereview.md` and
  `stage-1-final-review.md` are review artifacts, not implementation claims.
- Repository-wide `go test ./...`/`go build ./...`/`make check` is temporarily blocked by
  the concurrently owned Stage 2 `internal/supervisor`/`internal/core/mihomo` WIP; Stage 1
  packages were verified explicitly. Re-run the full suite after Stage 2 lands.
