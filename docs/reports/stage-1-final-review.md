# Stage 1 Final Review — Commit `aea988a`

Date: 2026-12-05
Reviewed commit: `aea988a` (`fix(stage1): serialize selector publication and close re-review gaps`)
Baseline: `docs/reports/stage-1-rereview.md` findings R1–R9.
Scope: only the fixes for R1–R9 and regressions they introduce. No implementation edits, no subagents, no broad suite (Stage 2 WIP is present).

## Verdict

| Area | Verdict |
|---|---|
| Stage 1 spec compliance | **PASS** |
| Code quality | **PASS with non-blocking residuals** |
| Unresolved prior IDs | **None — R1 through R9 are resolved** |
| Stage 2 foundation blocker | **None** |

The selector consistency model is now coherent: `Connect`, `Invalidate` and the threshold path of `ObserveConnectivity` serialize production-core mutations, publication re-checks the round generation under the state lock, and the round deadline covers apply/verify as well as probing. The prior R1 contradiction (`Active()` set while `Core.Selected()` reports no selection) no longer reproduces in the intended interleaving.

## R1 — operation-lock order and core-state protection

**Resolved.** `internal/selector/selector.go:37-62`, `:132-171`, `:178-290`, `:296-519`, `:521-574`.

Lock order is acyclic:

```text
Connect:      roundLock -> opsSem -> mu
Invalidate:   mu (brief, released) -> roundLock -> opsSem -> mu
Observe:      observeMu -> mu (brief) -> opsSem -> mu
```

- No path holds `mu` while waiting for `roundLock` or `opsSem`.
- No path holds `opsSem` while waiting for `roundLock`.
- `Connect` already owns `roundLock` before it takes `opsSem`; `Invalidate` takes `roundLock` before `opsSem`, so the two cannot invert.
- `ObserveConnectivity` never takes `roundLock`, so it cannot participate in a cycle with `Connect`/`Invalidate`.

Core selection protection:

- `Select`, `Selected`, the production-path verifier and `Reject` are all executed while holding `opsSem` (`selector.go:431-500`, `:559-574`).
- `publish` checks `roundGen` under `mu` before assigning `active` (`:505-519`), so a generation bumped by `Invalidate` or `Observe` cannot be overwritten by a stale round.
- The threshold path re-checks both active node ID and active generation after acquiring `opsSem` (`:262-273`), bumps the round generation, cancels the in-flight round, clears state and rejects while still holding `opsSem` (`:274-289`). A concurrent `Connect` therefore either publishes before the observation and causes it to be ignored, or observes the bumped generation and refuses to publish.
- `Invalidate` bumps the generation and clears active before waiting (`:136-141`); `Connect`'s publication guard makes that safe.

Regression test `TestObserveThresholdCannotRaceConnectPublication` covers the original interleaving; `TestInvalidateDuringVerificationPreventsPublish` covers invalidation during verification; the operation-lock stress run in a clean archive completed without deadlock.

**Residual (non-blocking):** in `Invalidate`, if `acquireOps` times out after `roundLock` was acquired (`selector.go:158-162`), the function returns without a final `Reject`. State is already cleared, but a core operation still holding `opsSem` could leave the core selection active until that operation finishes. The caller receives an error, so this is not a silent success; it is a narrow timeout path, not the original R1 race.

## R2 — generation check under the publish lock

**Resolved.** `publish` (`selector.go:505-519`) re-checks `s.roundGen != gen` while holding `s.mu` and refuses to mutate `active`/`activeGen` on a stale round. Regression tests `TestPublishRejectsStaleGenerationUnderLock` and `TestInvalidateDuringVerificationPreventsPublish` pass. The previous pre-lock `roundCurrent` check remains as a fast path but is no longer the only guard.

## R3 — cancellation must not cool down a candidate

**Resolved.** In the apply path, `canceled` is derived from the round context or a canceled typed error (`selector.go:482`). The fail-closed `Reject` still runs, but the candidate is returned as canceled/timeout without `s.cooldown` (`:483-499`). `TestCancellationDuringVerifyDoesNotCooldown` passes and verifies no cooldown plus no core selection.

## R4 — overall round timeout

**Resolved.** `Connect` creates one `roundCtx` with `SelectionTimeout` at the start (`selector.go:305-306`). `probeRound` no longer creates its own nested timeout (`:617-621`); `Select`/`Selected`/`Verify` and `acquireOps` all use `roundCtx` (`:431`, `:447-459`); deadline exhaustion returns a timeout error with `Incomplete`/`DeadlineExceeded` set (`:330-334`, `:411-424`, `:431-435`, `:462-468`). `TestSelectionTimeoutBoundsApplyAndVerify` and `TestProbeConsumingSelectionBudgetFailsClosedWithoutCooldown` pass.

**Residual (non-blocking):** the initial `Reject` uses `rejectBounded(roundCtx)`, which deliberately detaches cancellation and is bounded by `RejectTimeout`, not `SelectionTimeout` (`:324`). Publication also does not re-check `roundCtx` after a verifier returns `nil`; a verifier that ignores its context and returns success after the deadline could still publish. Both are cleanup/edge semantics, not the prior unbounded-verify defect.

## R5 — nested adapter import detection

**Resolved.** `concreteAdapterRoot` reduces any `internal/core/<adapter>/...` import to its adapter root (`imports_test.go:129-145`), and `forbiddenImport` exempts only that adapter tree and the composition root (`:118-128`). The regression test now covers `internal/core/mihomo/config` imported by both `internal/daemon` and `cmd/kurcld`, and asserts exactly the two daemon violations (`:35-60`). Targeted run passes.

**Residual (non-blocking):** the rule treats every first-level `internal/core/<name>` as an adapter. A future neutral helper package under `internal/core` would need to be placed elsewhere or explicitly exempted; no such package exists in Stage 1.

## R6 — cross-source dedup test

**Resolved.** `TestDedupAcrossSourcesIgnoresNamesAndMetadata` (`internal/node/node_test.go:423-453`) creates the same effective connection under different names and different `SourceMetadata`, asserts equal IDs, and asserts canonical identity contains none of the names/source strings. This directly covers the prior gap.

## R7 — zero timestamp bypass

**Resolved.** `ObserveConnectivity` now rejects a zero `At` before freshness checks (`selector.go:193-198`), and existing tests were updated to supply timestamps. `TestObserveConnectivityRejectsMissingTimestamp` passes. Stage 4 callers must stamp completion time; this is documented in the Stage 1 report.

## R8 — fake Stop before Start

**Resolved.** `fake.Stop` closes watchers before the `StateStopped` early return (`internal/core/fake/fake.go:236-241`). `TestFakeStopClosesWatchersRegisteredBeforeStart` passes and checks both channel closure and `WatcherCount() == 0`.

## R9 — documentation corrections

**Resolved.** The Charm/Go wording is corrected to say the pins are planned, not present (`docs/reports/stage-1.md:8-10`). The concurrency and deadline claims now match the implementation: serialized core mutations, generation-checked publication, end-to-end `SelectionTimeout`, cancellation/deadline without cooldown, and the zero-timestamp requirement (`:93-123`, `:225-260`). The verification section correctly discloses that the repository-wide suite is blocked by Stage 2 WIP.

## Regression and evidence check

- Targeted tests in a clean `git archive aea988a` checkout: R1/R2/R3/R4/R7 selector tests, R5 archtest, R6 node test and R8 fake test all pass.
- A concurrent `Connect`/`Invalidate`/`ObserveConnectivity` stress loop over the new selector completed without deadlock.
- No broad `go test ./...`/`make check` was run because Stage 2 `internal/supervisor` and `internal/core/mihomo` WIP are outside this review and not stable.
- No implementation files were modified by this review.

## Outstanding prior IDs

None. R1, R2, R3, R4, R5, R6, R7, R8 and R9 are resolved. The residuals noted above are narrow timeout/cleanup or future-layout edge cases, not unresolved findings from the previous review.
