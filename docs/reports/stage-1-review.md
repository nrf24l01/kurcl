# Stage 1 Review — Kurcl

Date: 2026-12-05
Reviewed commit: `ccd337b` (`feat(stage1): domain model, core contracts, fake core, selector and API`)
Review scope: Stage 1 only (TASK §17 item 1). Later-stage omissions are not treated as defects.
Review artifacts: this report; filtered commit diff in `docs/reports/stage-1-review.diff`.

## Verdict

| Area | Verdict | Summary |
|---|---|---|
| Stage 1 spec compliance | **PASS with caveats (no blockers)** | All Stage 1 deliverables exist and are usable. The selector covers the TASK §7 acceptance table; the import-boundary test and fake stream contract are partial. |
| Code quality | **FOUNDATION-SOUND, NOT PRODUCTION-READY** | Good boundaries and typed contracts. Several P2 robustness/contract issues should be fixed before Stage 4 wires the selector to the daemon. |
| Canonical secret preservation | **PASS with caveats** | Credentials and security settings are preserved in effective settings and identity; redaction removes secrets. Caveats: `Canonical` is a secret-bearing API, and opaque extensions in identity can undermine dedup. |
| Core neutrality | **PASS** | No concrete adapter is imported by domain code; factory registry is neutral; fake core is test-only. Boundary test coverage is weak (P2-6). |
| Fake semantics | **PARTIAL** | Lifecycle, selection, probe control and recorded calls work. Watch streams violate the documented context/closure contract; probe/select fidelity and restart semantics are incomplete. |
| Sticky selector | **PASS on policy, PARTIAL on robustness** | Sticky behavior, fail-closed selection, cooldown, fallback-only success, missing-latency ordering and all-down recovery are implemented. Concurrency, round-timeout and cancellation-cleanup issues remain. |
| Protobuf usability | **PASS / GOOD with gaps** | Services and generated bindings are complete and reproducible. Node detail omits some preserved settings; log cursor and secret-echo edges need attention. |
| Blockers | **None for Stage 1** | Highest-risk item is selector concurrency (P2-1). It is a documented Stage 4 integration prerequisite, not a Stage 1 acceptance blocker. |

## Method

- Read `TASK.md`, `docs/reports/stage-1.md`, the plan, and the full `ccd337b` diff.
- Inspected all hand-written Stage 1 packages and protobuf definitions.
- Verified generation reproducibility in a throwaway copy: `make generate` exited 0 and `diff -rq api/gen <repo>/api/gen` produced no output.
- Ran targeted probes in a throwaway copy (not in this worktree) to confirm the concurrency, fake-watch, fake-probe, redaction and `ObserveConnectivity` findings.
- Did not rerun the already-evidenced full build/test/vet/race suite, per instruction.

## Spec compliance detail

| TASK §17.1 deliverable | Status | Evidence / caveat |
|---|---|---|
| Go module, pinned Go, `go.sum`, git | PASS | `go.mod` `go 1.26.0`; `go.sum` committed; repository initialized. |
| `internal/node` neutral model, canonical settings, stable IDs, opaque extensions, credential/security preservation | PASS | `model.go`, `canonical.go`; tests cover ID stability, IPv6, ordering, credential/security preservation, redaction. Caveats P2-7, P3-1/2/3. |
| `internal/core` typed contracts, capabilities, probes, selection, rejection, typed errors, registry | PASS | `core.go`, `types.go`, `errors.go`, `registry.go`, `doc.go`. Caveats P3-5, P3-6. |
| `internal/core/fake` controllable test core | PARTIAL | Lifecycle/select/probe controls are good. Watch-context and fidelity gaps P2-5, P3-7. |
| `internal/selector` sticky-lowest-latency policy | PASS policy; PARTIAL robustness | TASK §7 cases are covered by tests. Robustness gaps P2-1..4, P3-4. |
| `api/proto/kurcl/v1` complete API, generated bindings, reproducible generation | PASS | Services/messages present; `make generate` reproduces committed bindings. Gaps P3-6. |
| Import-boundary test | PARTIAL | Existing three domain packages are covered, but the test is hardcoded and the composition test is vacuous. P2-6. |
| Ledger and Stage 1 report | PASS | `docs/implementation-progress.md`, `docs/reports/stage-1.md`. Minor wording/tooling issues P3-8. |
| Git commit | PASS | Single Stage 1 commit `ccd337b`. |

No missing later-stage implementation is counted as a Stage 1 defect: Mihomo, supervisor, storage, parsers, health scheduler, daemon reconciliation, gRPC transport, CLI, TUI and systemd are explicitly deferred.

## Prioritized findings

### P1 — blocker

None. Stage 1 can be accepted as a foundation.

### P2 — high priority; fix before Stage 4 integration

**P2-1. Selector calls are not internally serialized; concurrent rounds can publish contradictory state.**
- Files: `internal/selector/selector.go:141-246`, success state update `:232-243`, `failAttempt` `:248-260`; documented precondition `docs/reports/stage-1.md:184-185`.
- Finding: two concurrent `Connect` calls can both return `OutcomeConnected` for different nodes; the first result is immediately stale. A failed concurrent round can also call `Core.Reject` after another round succeeded, leaving `Selector.Active()` set while `Core.Selected()` reports `ErrNoSelection`. The selector's active node and the core's actual selection then disagree.
- Evidence: throwaway tests produced both outcomes: two `CONNECTED` results with different node IDs, and `Active()=A` while `Selected()` returned `ErrNoSelection`.
- Impact: fail-closed production is preserved in the rejected case, but the daemon can report `CONNECTED` for a node the core is not routing to. This is a correctness bug if Stage 4 ever calls `Connect`/`ObserveConnectivity` from more than one goroutine.
- Action: add an internal single-flight/round mutex or round-generation token; clear `active` when a round ends fail-closed; enforce and test the single-coordinator precondition in Stage 4. The current documentation is honest, but the API does not enforce it.

**P2-2. `ObserveConnectivity` ignores `ConnectivityResult.Status` and treats zero-value booleans as a dual failure.**
- Files: `internal/selector/selector.go:108-137`, `internal/selector/types.go:38-44`.
- Finding: `ConnectivityResult{Status: HealthHealthy}` with zero `PrimaryOK`/`FallbackOK` increments failures and eventually triggers failover. There is no freshness/`At`/generation guard; a stale or in-progress result can be counted if the caller passes it.
- Evidence: throwaway test observed `ConsecutiveFailures: 2` and `Failover: true` for two `HealthHealthy` results with unset booleans.
- Impact: an API misuse or an incompletely populated health result can cause an unnecessary failover and cooldown.
- Action: either derive success from `Status` or validate that `Status` agrees with the booleans; ignore `UNKNOWN`/in-progress results; add an observation generation or timestamp guard.

**P2-3. Round deadline handling can penalize candidates that were never probed and does not report incomplete rounds.**
- Files: `internal/selector/selector.go:293-341` (semaphore timeout `:302-307`, round timeout `:319-325`), failed-probe handling `:180-196`.
- Finding: a candidate that never acquires the probe semaphore before the round deadline can return `roundCtx.Err()` and be cooled down as if it failed. If the timeout result is not drained in time, the candidate is silently omitted from `Outcome.Attempts`. `Outcome` has no `Incomplete`/`TimedOut` marker.
- Impact: healthy nodes can receive an undeserved 30s+ cooldown, and diagnostics can omit candidates. This is a bounded-round correctness/fairness issue.
- Action: distinguish "not started / round deadline" from a real probe failure; do not cool down unprobed candidates; report round completion status; consider a worker pool so goroutine count is bounded independently of candidate count.

**P2-4. Fail-closed rejection uses the same possibly-canceled context as the selection operation.**
- Files: `internal/selector/selector.go:145`, `:248-260`; contract `internal/core/doc.go:25-27`.
- Finding: if `ctx` is canceled during `Select`/`Selected`/`Verify`, `failAttempt` calls `Core.Reject(ctx)` with the canceled context. A backend that honors cancellation will fail the rejection, so the previously selected node can remain active while the selector returns an error with `FailClosed: false`.
- Impact: fail-closed is not guaranteed on cancellation, which is exactly when cleanup matters.
- Action: use a short bounded cleanup context for `Reject` (and clear `active` first), or stop the listener/Stop the core when rejection cannot be confirmed. Stage 4 must not assume rejection happened just because an error was returned.

**P2-5. Fake watch streams do not honor context or channel-closure semantics.**
- Files: `internal/core/fake/fake.go:336-349`; contract `internal/core/doc.go:32-35`.
- Finding: `WatchTraffic`, `WatchLogs` and `WatchLifecycle` return a shared channel and ignore `ctx`. Canceling the context does not close the channel; all watchers compete on the same channel. `Stop` closes the channels, but a later `Start` reuses the closed channels and permanently suppresses emissions (`fake.go:466-474`).
- Evidence: throwaway test canceled a `WatchLogs` context and observed neither a value nor a closed channel after 200ms.
- Impact: tests written against the fake will not exercise the documented stream lifecycle; Stage 4 event handling can be tested against a fake that behaves unlike a real adapter.
- Action: implement per-watch goroutines/channels with close-on-context and close-on-stop; either support restart by recreating channels or document the fake as non-restartable.

**P2-6. Import-boundary test does not scale beyond the current three packages and the composition test is vacuous.**
- Files: `internal/archtest/imports_test.go:16-20` (hardcoded `../node`, `../core`, `../selector`), `:46-58` (only checks prefix strings; scans nothing).
- Finding: Stage 2+ packages such as `internal/supervisor`, `internal/healthcheck`, `internal/daemon`, `internal/storage` and `internal/rpc` are not covered. A future domain package can import `internal/core/mihomo` and the test remains green. The second test does not verify that only the composition root imports an adapter.
- Impact: the TASK §4.1 boundary is only demonstrated for Stage 1, not enforced for the code that will actually wire the adapter.
- Action: walk `internal/` or use `go list -f` over `./...`; allow concrete adapter imports only in the composition root (and the adapter package itself); fail on any other importer.

**P2-7. Opaque `Extensions` are included in identity while being described as source-specific, which can break dedup and name independence.**
- Files: `internal/node/model.go:107-113`, `internal/node/canonical.go:195-198`, decision `docs/reports/stage-1.md:43-49`.
- Finding: `Extensions` is documented as a payload for "source-specific fields", yet its format and bytes are part of the stable ID. If a parser stores display names, source metadata or a raw provider proxy object there, two otherwise identical nodes get different IDs and never deduplicate; changing a display name in the extension would also change the ID, violating the "exclude display name and subscription metadata" requirement.
- Impact: this is a Stage 3 dedup/source-association foundation risk.
- Action: split identity-bearing effective options from non-identity source metadata, or require and test that `Extensions` contains only effective connection settings. Add a dedup test with two sources carrying different metadata for the same effective connection.

### P3 — polish / follow-up

**P3-1. `Canonical` is an exported secret-bearing API.**
- `internal/node/canonical.go:23-34` returns JSON containing UUIDs, passwords and opaque extension bytes. Any caller that logs it leaks credentials. Consider unexporting it, returning a digest only, or documenting "never log".

**P3-2. `Node.Redacted()` output no longer passes `Node.Validate()`.**
- `internal/node/model.go:221-229` keeps the ID but clears credentials/extensions/extra. Confirmed in a throwaway test: `Validate()` reports "id does not match canonical connection settings". This is acceptable for display-only use, but should be documented or separated into a summary type to avoid a later storage/RPC round-trip bug.

**P3-3. Identity normalization may merge distinct effective settings.**
- `internal/node/canonical.go:126-130` sorts ALPN; `:220-238` lowercases/trims `ProtocolOptions.Extra` keys and silently overwrites equal-value collisions; `:202-218` canonicalizes hosts. ALPN ordering can influence TLS negotiation preference, and backend option keys may be case-sensitive. Preserve ALPN order in identity unless the pinned backend proves order is irrelevant; reject equal-value normalized-key collisions rather than silently collapsing them.

**P3-4. Ping freshness/validity edge cases.**
- `internal/selector/selector.go:149` captures `now` before probing; `:383-389` accepts future `MeasuredAt` (negative age) and zero/negative latency. A result can also be older than `MaxResultAge` by the round duration at ranking time. Require `age >= 0` and a positive latency, and evaluate freshness at ranking time.

**P3-5. `ProbeRequest` requires samples/median for connectivity checks.**
- `internal/core/types.go:181-210` requires `Samples > 0` and `Aggregate == median` for all three kinds, including `vpn_connect`/`fallback_connect`. Callers must set artificial values. Allow/ignore these fields for connectivity probes or use separate request types.

**P3-6. Protobuf usability gaps.**
- `api/proto/kurcl/v1/common.proto:186-204`: `NodeConnection` omits REALITY public key/short ID, transport service name, headers and protocol extras, so node detail cannot display all preserved security/transport settings.
- `api/proto/kurcl/v1/monitor.proto:28-34` + `common.proto:252-258`: `WatchLogs` accepts an `EventCursor`, but `LogEntry` has no sequence field, so a client cannot advance/resume a log cursor from received entries.
- `common.proto:115-119`: `FieldError.rejected_value` can echo secrets if populated from a rejected URI/config value; add an explicit redaction rule.
- `common.proto:154-165`: `HealthCheckResult` lacks per-sample failure counts/details and sample count; useful for the TUI and for proving "failures recorded separately, not as zero".

**P3-7. Fake fidelity.**
- `internal/core/fake/fake.go:302-334` accepts `Probe` for a node ID that is not loaded; `:252-270` `Select` does not consult `Supports`; `:92-110` default capabilities advertise exact HTTP status, latency, UDP and atomic reload that the fake does not itself implement. Add `ErrNotFound` checks, consult `Supports`, and make the default capability claims clearly test-only.

**P3-8. Documentation/tooling nits.**
- `docs/reports/stage-1.md:8-10` says the Go version is the minimum required by "pinned Charm v2 modules", but no Charm modules are pinned in Stage 1.
- `Makefile:39` `check` runs test/vet/race but not `build`, despite the Stage 1 report including a build result. Add `build` to `check`.
- `internal/core/types.go:122-138`: `Status` has no `Generation`, while `Selection` does. A core adapter may need the active generation in status for reliable reload/selection confirmation.

## Verification notes

- Generation reproducibility: verified with `make generate` in `/tmp/opencode/kurcl-review`; exit 0, no diff in `api/gen`.
- Targeted throwaway tests confirmed: concurrent selector contradiction (P2-1), `ObserveConnectivity` status/boolean mismatch (P2-2), fake watch context violation (P2-5), fake probe accepting an unknown node (P3-7), and `Redacted` failing `Validate` (P3-2).
- The full `go build`, `go test`, `go vet`, and `go test -race` results in `docs/reports/stage-1.md` were not rerun; they are treated as reported evidence, not independently re-verified.
