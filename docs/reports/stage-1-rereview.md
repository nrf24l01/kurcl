# Stage 1 Re-review — Commit `66e6780`

Date: 2026-12-05
Reviewed commit: `66e6780` (`fix(stage1): review robustness, watch semantics and API gaps`)
Baseline review: `docs/reports/stage-1-review.md` (findings P2-1..7, P3-1..8)
Scope: fixes and regressions for Stage 1-owned packages only. No implementation edits. No subagents.
Stage 2 WIP (`internal/supervisor`, untracked) was not reviewed and broad `./...` was not run.

## Verdict

| Area | Verdict | Notes |
|---|---|---|
| Stage 1 spec compliance | **PASS** | P2-1..7 are addressed in substance; generated bindings are reproducible; targeted build/vet/test/race evidence holds. |
| Code quality | **CONDITIONAL PASS** | One confirmed state-consistency race remains between `ObserveConnectivity` and `Connect` (R1), plus small residuals. Fail-closed is preserved; the defect is stale `Active()`/false `CONNECTED`, not a traffic leak. |
| Foundation blocker for Stage 2 | **None** | Adapter/supervisor work is independent of these residuals. R1/R2 must be fixed, or `ObserveConnectivity` explicitly serialized by Stage 4, before wiring the daemon loop. |
| Fake stream lifecycle | **PASS** | Per-subscriber, context/stop closure and restart verified by tests and inspection. One minor edge (R8). |
| Protobuf usability | **PASS** | REALITY/service/header/options, `LogEntry.sequence`, sample details and `FieldError.redacted` added; `make generate` reproduces committed bindings exactly. |

## P2 status

| ID | Status | Assessment |
|---|---|---|
| P2-1 | **PARTIAL** | `Connect`/`Invalidate` are correctly single-flight and the originally reported concurrent-round contradiction is fixed (`TestConnectIsSerializedSingleFlight`, `TestInvalidateCancelsInflightRoundAndFailsClosed`). However a detached-reject race with `ObserveConnectivity` remains: R1/R2. |
| P2-2 | **PASS** | `Status` is authoritative (`classifyConnectivity`), in-progress/unknown/obsolete/pre-selection/future/stale results are ignored; threshold resets on success. Minor R7 (zero `At` bypasses freshness). |
| P2-3 | **PASS with residuals** | Worker pool + `AttemptSkipped`/`Incomplete` correctly avoid cooldowns for unprobed/deadline candidates. Residuals: cancellation still cools down a node (R3) and `SelectionTimeout` does not bound Select/Selected/Verify (R4). |
| P2-4 | **PASS** | All fail-closed rejects use `rejectBounded` (`context.WithoutCancel` + `Config.RejectTimeout`, default 3s). Verified by the new canceled-context tests and by inspection of `Invalidate`, `Connect`, `failAttempt`, `ObserveConnectivity`. |
| P2-5 | **PASS** | Fake watchers are per-subscriber, broadcast without competing, close on ctx/Stop and restart after Stop. `fake.Select` now consults `Supports`, `Probe` rejects unknown nodes, default capabilities no longer claim exact status/latency/UDP. Minor R8. |
| P2-6 | **PASS with residual** | Scanner walks all `internal/`, `pkg/`, `cmd/`; adapter imports allowed only in the adapter tree and `cmd/kurcld`/`internal/app`; fake is test-only. Residual R5: nested adapter subpackages evade the check (confirmed). |
| P2-7 | **PASS with residual** | `Extensions` is now documented/validated as effective-options-only and bounded (64 KiB); `SourceMetadata` is non-identity. Residual R6: no automated enforcement or cross-source dedup test. |

## Confirmed outstanding findings

### R1 (high, P2) — `ObserveConnectivity` reject can clear a selection published by a concurrent `Connect`
- Files: `internal/selector/selector.go:152-226` (observe path; threshold clears state at `:216-219`, then rejects outside the lock at `:222`), `:394-405` (publish).
- Finding: `ObserveConnectivity` may run concurrently with `Connect` by design/code comment. At threshold it clears `active` under the mutex, unlocks, then calls `rejectBounded`. A concurrent `Connect` can complete `Select`/`Selected`/`Verify` and publish its node before that detached reject lands. The reject then clears the core selection while `Selector.Active()` still reports the newly published node. Result: `Active()` = node, `Core.Selected()` = `ErrNoSelection`; Connect already returned `OutcomeConnected`.
- Evidence: deterministic throwaway test with a wrapper core that gates the Observe reject. Observed:
  `Connect(B) => connected`, `Active()=B`, then after release `Selected() => no_selection`.
- Impact: fail-closed is preserved (production route rejected) but the daemon can report a false `CONNECTED` and a stale active node. This contradicts the report/code comments that obsolete results "can never publish" (`docs/reports/stage-1.md:95-96`, `:204`; `docs/implementation-progress.md:30-31`; `selector.go:231-232`).
- Fix direction: make the threshold path advance the round generation/cancel the in-flight round under the same mutex before unlocking (as `Invalidate` does), and have `Connect` check that generation while holding the publish lock. Alternatively, require and document Stage 4 serialization of `ObserveConnectivity` and remove the "may run concurrently" claim.

### R2 (medium, P2) — publish does not re-check the round generation under the publish lock
- Files: `internal/selector/selector.go:394-405`.
- Finding: `roundCurrent(gen)` is checked before `s.mu.Lock()`; an `Invalidate` that increments `roundGen`/clears `active` between that check and the publish assignment can still be followed by a stale `active` publish. The subsequent reject then leaves `Active()` set while the core has no selection (same symptom as R1, narrower window).
- Fix direction: inside the publish critical section, re-check `s.roundGen == gen`; if stale, do not assign, reject and return canceled. The generation bump in R1 should use the same guard.

### R3 (medium, P2) — caller cancellation still cools down a healthy candidate
- Files: `internal/selector/selector.go:417-432` (`failAttempt` always calls `s.cooldown(id)`), call sites `:380-392`.
- Finding: if `Select`/`Selected`/`Verify` returns due to caller-context cancellation, `failAttempt` rejects and places the node in recovery cooldown before `Connect` returns the cancellation error. Confirmed in a throwaway test: canceled round returned an error while `Cooldown(A)` was active. Cancellation is not a node failure and should not penalize it.
- Fix direction: skip `s.cooldown(id)` when `ctx.Err() != nil`, or classify cancellation separately from probe/verify failure.

### R4 (medium, P2) — selection phase is outside the documented round deadline
- Files: `internal/selector/selector.go:292-313`, `:354-405`; `Config.SelectionTimeout` only bounds `probeRound`.
- Finding: `Select`/`Selected`/`Verify` use the caller context, not a round deadline. A slow verifier can exceed `SelectionTimeout` indefinitely; `Outcome.DeadlineExceeded` describes only the probe phase, and is `true` even when a candidate connected after a partially incomplete round (`:293-294`).
- Fix direction: derive a round context with the remaining selection budget for the apply/verify phase, or document explicitly that `SelectionTimeout` covers probing only. Consider naming `ProbeDeadlineExceeded` if partial-round semantics stay.

### R5 (low/medium, P2-6 residual) — nested adapter subpackages are not flagged
- Files: `internal/archtest/imports_test.go:115-141`, especially `:140` (`!strings.Contains(subpackage, "/")`).
- Finding: a domain package importing `internal/core/mihomo/config` (or any nested adapter package) is not a violation. Confirmed with a throwaway test: `violations=[]` for `internal/daemon` importing `internal/core/mihomo/config`.
- Fix direction: treat any import under a concrete adapter root (e.g. `internal/core/mihomo`, prefix match) as adapter-specific, exempting only packages inside that adapter tree and the composition root.

### R6 (low, P2-7 residual) — extension misuse is documented but not enforced/tested
- Files: `internal/node/model.go:111-125`, `:195-202`; `internal/node/node_test.go`.
- Finding: `Extensions` remains identity-bearing. Documentation now says it must contain only effective connection options, and `SourceMetadata` exists, but there is no cross-source dedup test proving metadata/provenance cannot leak into `Extensions`. Stage 3 parsers can still store raw provider/display metadata there and break dedup/name independence.
- Fix direction: add a parser-facing contract test (two sources, different names/metadata, same effective settings → same ID) and consider splitting a free-form provider payload out of identity.

### R7 (low) — zero `At` bypasses freshness checks in `ObserveConnectivity`
- Files: `internal/selector/selector.go:175-194`.
- Finding: freshness/future/pre-selection checks only run when `At` is non-zero. A caller that forgets `At` can report arbitrarily old results. Intentional legacy compatibility, but should be documented or replaced with an explicit "unknown time" rejection for Stage 4 callers.

### R8 (low, fake fidelity) — `Stop` on a never-started core leaves registered watchers open
- Files: `internal/core/fake/fake.go:232-250`, `:411-431`.
- Finding: `WatchLogs`/`WatchTraffic` can be registered before `Start`; `Stop` early-returns for `StateStopped` without closing those watchers. Contract says Stop closes all watch channels. Not exercised by current tests.
- Fix direction: close watchers before the `StateStopped` early return, or reject watches unless started.

### R9 (low, docs) — evidence wording overclaims
- `docs/reports/stage-1.md:8-9` still claims Go `1.26.0` is the minimum required by "the pinned Charm v2 modules"; no Charm modules are pinned in Stage 1 (P3-8 only partially fixed).
- The "obsolete results can never publish" claims should be corrected or made true (R1/R2).
- Verification section correctly discloses that `go test ./...`/`make check` was blocked by the test-only Stage 2 supervisor at fix time; acceptable, but the full suite must be rerun once Stage 2 lands.

## Fake stream lifecycle assessment (P2-5)

Verified correct by inspection and existing tests:
- One watcher per `Watch*` call; broadcast fan-out under the core mutex; never blocks emitters (buffered, drop-on-full).
- Channel close on context cancellation via `removeWatcher`; close on `Stop`/`CloseChannels`; no send-on-closed race because emit and close share the mutex.
- `Start` after `Stop` re-enables emission and new watchers work; pre-Stop watchers stay closed.
- `WatcherCount` and restart tests pass; `-race` is clean.
Only R8 remains (stop-before-start edge).

## Regression checks

- `make generate` in a clean archival checkout: exit 0, `diff -rq` against the committed `api/gen` is empty.
- `go test -count=1 ./api/... ./internal/archtest ./internal/core ./internal/core/fake ./internal/node ./internal/selector`: all pass.
- `go vet` on the same set: exit 0.
- `go test -race -count=1` on the same set: all pass (no data races; the R1 defect is semantic, not detected by `-race`).
- R1, R3, R5 were reproduced with throwaway tests in `/tmp/opencode/kurcl-rereview`; those tests were not added to the repository.
- P3-5 (`ProbeRequest` samples/median for connectivity probes) and `Status.Generation` remain intentionally deferred; both require shared `internal/core` contract changes and do not block Stage 2.

## Ordering

1. R1/R2 before Stage 4 daemon integration (or add explicit serialization of `ObserveConnectivity` and correct the docs).
2. R3/R4 next; both are selector robustness/observability issues.
3. R5/R6 before Stage 3 parser/adapter work grows the import graph.
4. R7/R8/R9 low priority; fold into Stage 4 cleanup.
